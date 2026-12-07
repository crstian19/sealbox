// Request-a-secret scripts (§4). They live next to the secret scripts and
// follow the same rules: every key goes through KEYS, every logical time
// check uses ARGV[1] from the injected clock, and physical TTLs are relative
// so a fake clock in the past cannot delete a key immediately.
//
// The record key is sb:{<id>}:q (see requests.go); no script builds a key
// name itself.

package valkeystore

import "github.com/valkey-io/valkey-go"

const reserveRequestScriptSrc = `
-- KEYS[1]=request record
-- ARGV: nowMs pendingMs creatorHashHex
local rec = KEYS[1]
local now = tonumber(ARGV[1])
local pendingMs = tonumber(ARGV[2])

redis.call('HSET', rec,
  'state', 'pending',
  'ch', ARGV[3],
  'createdAt', tostring(now),
  'pendingUntil', tostring(now + pendingMs),
  'expiresAt', '0')
redis.call('PEXPIRE', rec, pendingMs)
return 1
`

const completeRequestScriptSrc = `
-- KEYS[1]=request record
-- ARGV: nowMs creatorHashHex pkB64 readHashHex respondHashHex ttlMs
local rec = KEYS[1]
local now = tonumber(ARGV[1])

local f = redis.call('HMGET', rec, 'state', 'ch', 'pendingUntil')
if f[1] == false then return 0 end

-- Writes on dead records are rejected (the memory backend's live()
-- semantics): pending past pendingUntil is expired.
if f[1] ~= 'pending' then return 0 end
if now >= tonumber(f[3] or '0') then
  redis.call('DEL', rec)
  return 0
end
if f[2] ~= ARGV[2] then return 0 end

redis.call('HSET', rec,
  'pk', ARGV[3],
  'rh', ARGV[4],
  'ph', ARGV[5],
  'state', 'open',
  'expiresAt', tostring(now + tonumber(ARGV[6])))
redis.call('PEXPIRE', rec, ARGV[6])
return 1
`

const respondRequestScriptSrc = `
-- KEYS[1]=request record
-- ARGV: nowMs respondHashHex envelopeB64
local rec = KEYS[1]
local now = tonumber(ARGV[1])

-- A response reservation whose window ended without completing is open
-- again (§4.3): clear its files and upload token so a new sender can answer.
local lf = redis.call('HMGET', rec, 'state', 'respondingUntil', 'fileOrder')
if lf[1] == 'responding' and now >= tonumber(lf[2] or '0') then
  local order = lf[3]
  if order and order ~= '' then
    for fid in string.gmatch(order, '[^,]+') do
      redis.call('HDEL', rec, 'f:' .. fid)
    end
  end
  redis.call('HSET', rec, 'state', 'open')
  redis.call('HDEL', rec, 'uh', 'respondingUntil', 'fileCount', 'uploadedCount', 'fileOrder')
end

local f = redis.call('HMGET', rec, 'state', 'ph', 'expiresAt')
if f[1] == false then return 0 end
if now >= tonumber(f[3] or '0') then return 0 end
-- First write wins: only an open record accepts a response, and the whole
-- check-and-write is one atomic script (§4.3).
if f[1] ~= 'open' then return 0 end
if f[2] ~= ARGV[2] then return 0 end

redis.call('HSET', rec, 'env', ARGV[3], 'state', 'answered')
return 1
`

const reserveResponseScriptSrc = `
-- KEYS[1]=request record
-- ARGV: nowMs respondHashHex windowMs uploadHashHex fileCount fileOrder (fidB64 size)*
-- Returns the reservation end (epoch ms) or 0 for ErrNotFound.
local rec = KEYS[1]
local now = tonumber(ARGV[1])
local windowMs = tonumber(ARGV[3])
local fileCount = tonumber(ARGV[5])

-- A response reservation whose window ended without completing is open
-- again (§4.3): clear its files and upload token so a new sender can answer.
local lf = redis.call('HMGET', rec, 'state', 'respondingUntil', 'fileOrder')
if lf[1] == 'responding' and now >= tonumber(lf[2] or '0') then
  local order = lf[3]
  if order and order ~= '' then
    for fid in string.gmatch(order, '[^,]+') do
      redis.call('HDEL', rec, 'f:' .. fid)
    end
  end
  redis.call('HSET', rec, 'state', 'open')
  redis.call('HDEL', rec, 'uh', 'respondingUntil', 'fileCount', 'uploadedCount', 'fileOrder')
end


local f = redis.call('HMGET', rec, 'state', 'ph', 'expiresAt', 'pendingUntil')
if f[1] == false then return 0 end
local state = f[1]
local expiresAt = tonumber(f[3] or '0')
local pendingUntil = tonumber(f[4] or '0')
-- Live: pending past pendingUntil is expired (live() semantics, §6.1).
if state == 'pending' and now >= pendingUntil then
  redis.call('DEL', rec)
  return 0
end
if now >= expiresAt then return 0 end
-- First write wins: only an open request accepts a response reservation.
if state ~= 'open' then return 0 end
if f[2] ~= ARGV[2] then return 0 end

local endMs = now + windowMs
if expiresAt < endMs then endMs = expiresAt end

redis.call('HSET', rec,
  'state', 'responding',
  'uh', ARGV[4],
  'respondingUntil', tostring(endMs),
  'fileCount', tostring(fileCount),
  'uploadedCount', '0',
  'fileOrder', ARGV[6])
for i = 7, 6 + 2 * fileCount, 2 do
  redis.call('HSET', rec, 'f:' .. ARGV[i], ARGV[i + 1] .. ':0')
end
redis.call('PEXPIRE', rec, expiresAt - now)
return endMs
`

const completeResponseScriptSrc = `
-- KEYS[1]=request record
-- ARGV: nowMs uploadHashHex envelopeB64
local rec = KEYS[1]
local now = tonumber(ARGV[1])

local f = redis.call('HMGET', rec, 'state', 'uh', 'respondingUntil', 'expiresAt',
  'fileCount', 'uploadedCount')
if f[1] == false then return 0 end
if now >= tonumber(f[4] or '0') then return 0 end
if now >= tonumber(f[3] or '0') then return 0 end
if f[1] ~= 'responding' then return 0 end
if f[2] ~= ARGV[2] then return 0 end
if tonumber(f[6] or '0') < tonumber(f[5] or '0') then return 0 end

redis.call('HSET', rec, 'state', 'answered', 'env', ARGV[3])
-- The upload token dies with the reservation.
redis.call('HDEL', rec, 'uh')
return 1
`

const markResponseUploadedScriptSrc = `
-- KEYS[1]=request record
-- ARGV: nowMs uploadHashHex fileIdB64
local rec = KEYS[1]
local now = tonumber(ARGV[1])

local f = redis.call('HMGET', rec, 'state', 'uh', 'respondingUntil', 'expiresAt')
if f[1] == false then return 0 end
if now >= tonumber(f[4] or '0') then return 0 end
if now >= tonumber(f[3] or '0') then return 0 end
if f[1] ~= 'responding' then return 0 end
if f[2] ~= ARGV[2] then return 0 end

local field = 'f:' .. ARGV[3]
local val = redis.call('HGET', rec, field)
if val == false then return 0 end

local sep = string.find(val, ':')
local uploaded = string.sub(val, sep + 1)
if uploaded == '0' then
  local size = string.sub(val, 1, sep - 1)
  redis.call('HSET', rec, field, size .. ':1')
  redis.call('HINCRBY', rec, 'uploadedCount', '1')
end
return 1
`

const readResponseGrantsScriptSrc = `
-- KEYS[1]=request record KEYS[2]=tombstone KEYS[3]=grant index KEYS[4..]=grant keys
-- ARGV: nowMs readHashHex grantExpiryMs fileCount (grantHash fileIdB64)*
-- Returns {} for ErrNotFound or {envelopeB64}.
local rec = KEYS[1]
local tomb = KEYS[2]
local gidx = KEYS[3]
local now = tonumber(ARGV[1])
local grantExpiryMs = tonumber(ARGV[3])
local fileCount = tonumber(ARGV[4])

local f = redis.call('HMGET', rec, 'state', 'rh', 'expiresAt', 'env')
if f[1] == false then return {} end
if now >= tonumber(f[3] or '0') then return {} end
if f[1] ~= 'answered' then return {} end
if f[2] ~= ARGV[2] then return {} end

for i = 1, fileCount do
  local fhash = ARGV[4 + 2 * i - 1]
  local fileId = ARGV[4 + 2 * i]
  redis.call('HSET', KEYS[3 + i], 'fileId', fileId, 'expiresAt', tostring(grantExpiryMs))
  redis.call('PEXPIRE', KEYS[3 + i], grantExpiryMs - now)
  redis.call('SADD', gidx, 'g:' .. fhash)
end
if fileCount > 0 then
  -- The tombstone keeps the blobs alive until the last grant dies (§6.2).
  -- Its value is the logical expiry, checked against the injected clock.
  redis.call('SET', tomb, tostring(grantExpiryMs))
  redis.call('PEXPIRE', tomb, grantExpiryMs - now)
  redis.call('PEXPIRE', gidx, grantExpiryMs - now)
end

-- One view: return the envelope and delete the record in the same step, so
-- two concurrent readers cannot both win (§4.3).
redis.call('DEL', rec)
return {f[4]}
`

var (
	reserveRequestScript       = valkey.NewLuaScript(reserveRequestScriptSrc)
	completeRequestScript      = valkey.NewLuaScript(completeRequestScriptSrc)
	respondRequestScript       = valkey.NewLuaScript(respondRequestScriptSrc)
	reserveResponseScript      = valkey.NewLuaScript(reserveResponseScriptSrc)
	completeResponseScript     = valkey.NewLuaScript(completeResponseScriptSrc)
	markResponseUploadedScript = valkey.NewLuaScript(markResponseUploadedScriptSrc)
	readResponseGrantsScript   = valkey.NewLuaScript(readResponseGrantsScriptSrc)
	requestKeyScript           = valkey.NewLuaScript(requestKeyScriptSrc)
)

const requestKeyScriptSrc = `
-- KEYS[1]=request record
-- ARGV: nowMs respondHashHex
-- Returns {} for ErrNotFound or {pkB64}.
local rec = KEYS[1]
local now = tonumber(ARGV[1])

-- A response reservation whose window ended without completing is open
-- again (§4.3): clear its files and upload token so a new sender can answer.
local lf = redis.call('HMGET', rec, 'state', 'respondingUntil', 'fileOrder')
if lf[1] == 'responding' and now >= tonumber(lf[2] or '0') then
  local order = lf[3]
  if order and order ~= '' then
    for fid in string.gmatch(order, '[^,]+') do
      redis.call('HDEL', rec, 'f:' .. fid)
    end
  end
  redis.call('HSET', rec, 'state', 'open')
  redis.call('HDEL', rec, 'uh', 'respondingUntil', 'fileCount', 'uploadedCount', 'fileOrder')
end

local f = redis.call('HMGET', rec, 'state', 'ph', 'expiresAt', 'pk')
if f[1] == false then return {} end
if now >= tonumber(f[3] or '0') then return {} end
if f[1] ~= 'open' then return {} end
if f[2] ~= ARGV[2] then return {} end
return {f[4] or ''}
`
