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
-- KEYS[1]=request record KEYS[2]=lapsed response files
-- ARGV: nowMs respondHashHex envelopeB64 graceMs lapseHoldMs
local rec = KEYS[1]
local now = tonumber(ARGV[1])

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
-- KEYS[1]=request record KEYS[2]=lapsed response files
-- KEYS[3]=stored counter KEYS[4]=stored expiry index
-- ARGV: nowMs respondHashHex windowMs uploadHashHex fileCount fileOrder
--       (fidB64 size)* cap declared graceMs lapseHoldMs
-- Returns the reservation end (epoch ms), 0 for ErrNotFound or -2 when the
-- global stored-bytes account is full.
local rec = KEYS[1]
local now = tonumber(ARGV[1])
local windowMs = tonumber(ARGV[3])
local fileCount = tonumber(ARGV[5])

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

-- Global account (§9): the declared bytes are held until the reservation
-- lapses or completes, then until the response dies. A reservation that does
-- not fit is refused before the request changes.
local capStored = tonumber(ARGV[#ARGV - 3])
local declaredStored = tonumber(ARGV[#ARGV - 2])
if not addStored(rec, declaredStored, endMs, capStored, now) then return -2 end

redis.call('HSET', rec,
  'state', 'responding',
  'uh', ARGV[4],
  'respondingUntil', tostring(endMs),
  'fileCount', tostring(fileCount),
  'uploadedCount', '0',
  'fileOrder', ARGV[6],
  'bytes', tostring(declaredStored))
for i = 7, 6 + 2 * fileCount, 2 do
  redis.call('HSET', rec, 'f:' .. ARGV[i], ARGV[i + 1] .. ':0')
  -- A file this claim declares is live again: its blob must not be treated
  -- as the leftovers of an earlier lapsed reservation (§6.2).
  redis.call('HDEL', KEYS[2], ARGV[i])
end
redis.call('PEXPIRE', rec, expiresAt - now)
return endMs
`

const completeResponseScriptSrc = `
-- KEYS[1]=request record KEYS[2]=stored counter KEYS[3]=stored expiry index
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
-- The response now lives until the request expiry, which is later than the
-- reservation window, so the global account moves its deadline (§9).
rescoreStored(rec, tonumber(redis.call('HGET', rec, 'bytes') or '0'), tonumber(f[4]))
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
-- KEYS[#KEYS-1]=stored counter KEYS[#KEYS]=stored expiry index
-- ARGV: nowMs readHashHex grantExpiryMs fileCount (grantHash fileIdB64)*
-- Returns {} for ErrNotFound or {envelopeB64}.
local rec = KEYS[1]
local tomb = KEYS[2]
local gidx = KEYS[3]
local now = tonumber(ARGV[1])
local grantExpiryMs = tonumber(ARGV[3])
local fileCount = tonumber(ARGV[4])

local f = redis.call('HMGET', rec, 'state', 'rh', 'expiresAt', 'env', 'bytes')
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
-- two concurrent readers cannot both win (§4.3). The declared bytes go back
-- to the global account, which the response has held since its reservation
-- (§9).
freeStored(rec, tonumber(f[5] or '0'))
redis.call('DEL', rec)
return {f[4]}
`

var (
	reserveRequestScript       = valkey.NewLuaScript(reserveRequestScriptSrc)
	completeRequestScript      = valkey.NewLuaScript(completeRequestScriptSrc)
	respondRequestScript       = valkey.NewLuaScript(storedHelpersSrc + lapseRespondingPrelude + respondRequestScriptSrc)
	reserveResponseScript      = valkey.NewLuaScript(storedHelpersSrc + lapseRespondingPrelude + reserveResponseScriptSrc)
	completeResponseScript     = valkey.NewLuaScript(storedHelpersSrc + completeResponseScriptSrc)
	markResponseUploadedScript = valkey.NewLuaScript(markResponseUploadedScriptSrc)
	readResponseGrantsScript   = valkey.NewLuaScript(storedHelpersSrc + readResponseGrantsScriptSrc)
	requestKeyScript           = valkey.NewLuaScript(storedHelpersSrc + lapseRespondingPrelude + requestKeyScriptSrc)
)

// lapseRespondingPrelude runs at the top of every request script that may
// observe a response reservation whose window ended, and it is the only place
// that turns such a reservation back into an open request (§4.3). Besides
// clearing the declared files and the upload token it records the file ids of
// the lapsed reservation in the lapsed hash (KEYS[2]), so the janitor can
// collect their blobs once the grace window has passed (§6.2).
//
// Every script that prepends it must pass the record as KEYS[1], the lapsed
// hash as KEYS[2] and the lapse grace and the lapse hold as the last two
// ARGV, in milliseconds (lapseArgs in requests.go).
const lapseRespondingPrelude = `
local lapsed = KEYS[2]
local lapsedNow = tonumber(ARGV[1])
local lapsedArgs = #ARGV
local lapsedRec = redis.call('HMGET', KEYS[1], 'state', 'respondingUntil', 'fileOrder', 'bytes')
if lapsedRec[1] == 'responding' and lapsedNow >= tonumber(lapsedRec[2] or '0') then
  local collectAt = tostring(lapsedNow + tonumber(ARGV[lapsedArgs - 1]))
  local order = lapsedRec[3]
  if order and order ~= '' then
    for fid in string.gmatch(order, '[^,]+') do
      redis.call('HDEL', KEYS[1], 'f:' .. fid)
      redis.call('HSET', lapsed, fid, collectAt)
    end
  end
  -- The lapsed reservation gives its declared bytes back (§9); the blobs it
  -- leaves behind are the janitor's concern (§6.2).
  freeStored(KEYS[1], tonumber(lapsedRec[4] or '0'))
  redis.call('HSET', KEYS[1], 'state', 'open')
  redis.call('HDEL', KEYS[1], 'uh', 'respondingUntil', 'fileCount', 'uploadedCount', 'fileOrder', 'bytes')
  -- The lapsed hash outlives the grace by the hold window, so a sweep has
  -- time to collect the blobs; a later lapse refreshes it.
  redis.call('PEXPIRE', lapsed, tonumber(ARGV[lapsedArgs]))
end
`

const requestKeyScriptSrc = `
-- KEYS[1]=request record KEYS[2]=lapsed response files
-- KEYS[3]=stored counter KEYS[4]=stored expiry index
-- ARGV: nowMs respondHashHex graceMs lapseHoldMs
-- Returns {} for ErrNotFound or {pkB64}.
local rec = KEYS[1]
local now = tonumber(ARGV[1])

local f = redis.call('HMGET', rec, 'state', 'ph', 'expiresAt', 'pk')
if f[1] == false then return {} end
if now >= tonumber(f[3] or '0') then return {} end
if f[1] ~= 'open' then return {} end
if f[2] ~= ARGV[2] then return {} end
return {f[4] or ''}
`
