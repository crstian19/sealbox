// Package valkeystore provides a Valkey-backed implementation of the sealbox
// secrets and request stores. Every multi-key state change runs as one Lua
// script (§6.1). Single-key reads (Meta, Envelope, FileGrant, RequestKey) use
// plain commands.
package valkeystore

import "github.com/valkey-io/valkey-go"

// Multi-key operations use Lua scripts. Single-key reads (Meta, Envelope,
// FileGrant) use plain commands — they don't need atomicity across keys.
//
// Script return protocol: integer 1 = success, 0 = ErrNotFound, or a flat
// array of strings for structured reads. "now" is always ARGV[1] (epoch ms
// from the injected clock); scripts never trust the server clock for logic,
// only for physical TTLs, which the scripts themselves set with relative
// PEXPIRE (a fake clock in the past would make absolute PEXPIREAT delete
// keys immediately).
//
// No script may build key names inside Lua: every key is passed through
// KEYS by the Go side (§6.1). Burn and the failed-attempt burn read the
// grant index in Go (SMEMBERS) and pass every grant key through KEYS; the
// script verifies the index still matches the keys it received.
//
// The grant index (sb:{<id>}:gi) holds prefixed members: "e:<hash>" for
// envelope grants and "g:<hash>" for file grants, so a member alone tells
// which key prefix to build.

const reserveScriptSrc = `
-- KEYS[1]=record
-- ARGV: now views expiryMs pendingMs maxFailed ch mh srv fileCount (fidB64 size)* fileOrderStr
local rec = KEYS[1]
local now = tonumber(ARGV[1])
local views = tonumber(ARGV[2])
local expiryMs = tonumber(ARGV[3])
local pendingMs = tonumber(ARGV[4])
local maxFailed = tonumber(ARGV[5])
local ch = ARGV[6]
local mh = ARGV[7]
local srv = ARGV[8]
local fileCount = tonumber(ARGV[9])
local fileOrderStr = ARGV[10 + 2 * fileCount]

redis.call('HSET', rec,
  'state', 'pending',
  'ch', ch, 'mh', mh,
  'srv', srv,
  'views', tostring(views), 'fails', '0', 'maxFailed', tostring(maxFailed),
  'createdAt', tostring(now), 'expiresAt', tostring(now + expiryMs),
  'pendingUntil', tostring(now + pendingMs),
  'completed', '0', 'fileCount', tostring(fileCount), 'uploadedCount', '0',
  'fileOrder', fileOrderStr)

for i = 10, 9 + 2 * fileCount, 2 do
  redis.call('HSET', rec, 'f:' .. ARGV[i], ARGV[i + 1] .. ':0')
end

-- Physical TTL is relative so a fake clock in the past cannot delete keys
-- immediately; logical expiry is enforced by scripts via now.
-- No receipt created: a reservation that expires while pending leaves no
-- receipt (§3.7). The receipt starts when the secret becomes ready.
redis.call('PEXPIRE', rec, pendingMs)
return 1
`

const completeScriptSrc = `
-- KEYS[1]=record KEYS[2]=receipt
-- ARGV: now creatorHash lookupHash readHash kdfJSON envB64
local rec = KEYS[1]
local rcpt = KEYS[2]
local now = tonumber(ARGV[1])
local creatorHash = ARGV[2]
local lookupHash = ARGV[3]
local readHash = ARGV[4]
local kdf = ARGV[5]
local env = ARGV[6]

local fields = redis.call('HMGET', rec,
  'state', 'ch', 'expiresAt', 'pendingUntil', 'views',
  'mh', 'createdAt', 'completed', 'fileCount', 'uploadedCount')
if fields[1] == false then return 0 end
local recState = fields[1]
local recCh = fields[2]
local expiresAt = tonumber(fields[3])
local pendingUntil = tonumber(fields[4] or '0')
local views = tonumber(fields[5] or '0')
local recMh = fields[6]
local recCreatedAt = fields[7]
local completed = fields[8]
local fileCount = tonumber(fields[9] or '0')
local uploadedCount = tonumber(fields[10] or '0')

-- Writes on dead records are rejected (live() semantics in mem.go, §6.1):
-- pending past pendingUntil is expired, and now >= expiresAt is expired.
if recState == 'pending' and now >= pendingUntil then return 0 end
if now >= expiresAt then return 0 end

if recState ~= 'pending' then return 0 end
if recCh ~= creatorHash then return 0 end

redis.call('HSET', rec, 'lh', lookupHash, 'rh', readHash, 'kdf', kdf, 'env', env, 'completed', '1')

-- Ready requires completed and every declared file uploaded (§3.1).
if uploadedCount >= fileCount then
  redis.call('HSET', rec, 'state', 'ready')
  -- Refresh the record TTL to the full expiry now that it is ready:
  -- otherwise a secret completed before its uploads finish would die at
  -- the pending TTL (15 minutes after Reserve).
  redis.call('PEXPIRE', rec, expiresAt - now)
  -- Create the receipt: it starts when the secret becomes ready (§3.7).
  redis.call('HSET', rcpt,
    'mh', recMh,
    'state', 'ready',
    'viewsLeft', tostring(views), 'viewsTotal', tostring(views),
    'createdAt', recCreatedAt, 'expiresAt', tostring(expiresAt),
    'firstReadAt', '0', 'burnedAt', '0')
  redis.call('PEXPIRE', rcpt, expiresAt - now)
end
return 1
`

const markUploadedScriptSrc = `
-- KEYS[1]=record KEYS[2]=receipt
-- ARGV: now creatorHash fileIdB64
local rec = KEYS[1]
local rcpt = KEYS[2]
local now = tonumber(ARGV[1])
local creatorHash = ARGV[2]
local fileId = ARGV[3]

local fields = redis.call('HMGET', rec,
  'state', 'ch', 'expiresAt', 'pendingUntil', 'views',
  'mh', 'createdAt', 'completed', 'fileCount', 'uploadedCount')
if fields[1] == false then return 0 end
local recState = fields[1]
local recCh = fields[2]
local expiresAt = tonumber(fields[3])
local pendingUntil = tonumber(fields[4] or '0')
local views = tonumber(fields[5] or '0')
local recMh = fields[6]
local recCreatedAt = fields[7]
local completed = fields[8]
local fileCount = tonumber(fields[9] or '0')
local uploadedCount = tonumber(fields[10] or '0')

-- Writes on dead records are rejected (live() semantics in mem.go, §6.1).
if recState == 'pending' and now >= pendingUntil then return 0 end
if now >= expiresAt then return 0 end

if recState ~= 'pending' then return 0 end
if recCh ~= creatorHash then return 0 end

local field = 'f:' .. fileId
local val = redis.call('HGET', rec, field)
if val == false then return 0 end

local sep = string.find(val, ':')
local uploaded = string.sub(val, sep + 1)
if uploaded == '0' then
  local size = string.sub(val, 1, sep - 1)
  redis.call('HSET', rec, field, size .. ':1')
  redis.call('HINCRBY', rec, 'uploadedCount', '1')
end

if uploaded == '0' then uploadedCount = uploadedCount + 1 end

if completed == '1' and uploadedCount >= fileCount then
  redis.call('HSET', rec, 'state', 'ready')
  -- Refresh the record TTL to the full expiry now that it is ready.
  redis.call('PEXPIRE', rec, expiresAt - now)
  -- Create the receipt: it starts when the secret becomes ready (§3.7).
  redis.call('HSET', rcpt,
    'mh', recMh,
    'state', 'ready',
    'viewsLeft', tostring(views), 'viewsTotal', tostring(views),
    'createdAt', recCreatedAt, 'expiresAt', tostring(expiresAt),
    'firstReadAt', '0', 'burnedAt', '0')
  redis.call('PEXPIRE', rcpt, expiresAt - now)
end
return 1
`

const readScriptSrc = `
-- KEYS[1]=record KEYS[2]=receipt KEYS[3]=tombstone KEYS[4]=grantIndex
-- KEYS[5]=envelopeGrantKey KEYS[6..]=fileGrantKeys
-- ARGV: [1]=now [2]=readHash [3]=grantExpiryMs [4]=fileCount
--       [5]=envGrantHash [6..5+fileCount]=fileGrantHashes
--       [6+fileCount..]=fileIds
local rec = KEYS[1]
local rcpt = KEYS[2]
local tomb = KEYS[3]
local gidx = KEYS[4]
local now = tonumber(ARGV[1])
local readHash = ARGV[2]
local grantExpiryMs = tonumber(ARGV[3])
local fileCount = tonumber(ARGV[4])

local fields = redis.call('HMGET', rec,
  'state', 'rh', 'expiresAt', 'pendingUntil', 'views', 'fails', 'maxFailed', 'env', 'srv', 'fileOrder')
if fields[1] == false then return {} end
local recState = fields[1]
local recRh = fields[2]
local expiresAt = tonumber(fields[3])
local pendingUntil = tonumber(fields[4] or '0')
local views = tonumber(fields[5])
local fails = tonumber(fields[6] or '0')
local maxFailed = tonumber(fields[7] or '0')
local recEnv = fields[8]
local recSrv = fields[9]
local recFileOrder = fields[10]

-- Live: pending past pendingUntil is expired (§3.1, §6.1).
if recState == 'pending' and now >= pendingUntil then return {} end
if now >= expiresAt then return {} end
if recState ~= 'ready' then return {} end

if recRh ~= readHash then
  fails = fails + 1
  redis.call('HSET', rec, 'fails', tostring(fails))
  if maxFailed > 0 and fails >= maxFailed then
    -- Burn on the failed-attempt limit (§5). The Go side reads the grant
    -- index and passes every grant key through KEYS[5..]; this script
    -- verifies the index still matches.
    -- Verify the grant index still has the expected size (§6.1, item 3).
    -- Go passed the index size as ARGV[3+fileCount+1]; if the index changed
    -- between Go's read and this script, return -1 so Go retries.
    local expectedSize = tonumber(ARGV[3 + fileCount + 1] or '0')
    if redis.call('SCARD', gidx) ~= expectedSize then
      return -1
    end
    redis.call('DEL', rec)
    redis.call('DEL', tomb)
    for i = 5, #KEYS do
      redis.call('DEL', KEYS[i])
    end
    redis.call('DEL', gidx)
    -- The receipt is only updated if it still exists (§6.1).
    if redis.call('EXISTS', rcpt) == 1 then
      redis.call('HSET', rcpt, 'state', 'burned', 'burnedAt', tostring(now), 'viewsLeft', tostring(views))
    end
  end
  return {}
end

if views <= 0 then return {} end

-- Create the envelope grant (§6.1).
redis.call('HSET', KEYS[5], 'env', recEnv, 'srv', recSrv, 'expiresAt', tostring(grantExpiryMs))
redis.call('PEXPIRE', KEYS[5], grantExpiryMs - now)
redis.call('SADD', gidx, 'e:' .. ARGV[5])

-- Create one grant per declared file (§6.1).
for i = 1, fileCount do
  local fhash = ARGV[5 + i]
  local fileId = ARGV[5 + fileCount + i]
  redis.call('HSET', KEYS[5 + i], 'fileId', fileId, 'expiresAt', tostring(grantExpiryMs))
  redis.call('PEXPIRE', KEYS[5 + i], grantExpiryMs - now)
  redis.call('SADD', gidx, 'g:' .. fhash)
end
redis.call('PEXPIRE', gidx, grantExpiryMs - now)

-- Spend the view (§6.1).
views = views - 1
redis.call('HSET', rec, 'views', tostring(views))

-- Receipt update (§3.7). The receipt is only updated if it still exists.
if redis.call('EXISTS', rcpt) == 1 then
  local firstRead = redis.call('HGET', rcpt, 'firstReadAt')
  if firstRead == '0' or firstRead == false then
    redis.call('HSET', rcpt, 'firstReadAt', tostring(now))
  end
  redis.call('HSET', rcpt, 'viewsLeft', tostring(views))
  if views == 0 then
    redis.call('HSET', rcpt, 'state', 'read')
  end
end
if views == 0 then
  -- Last view: delete the record and keep a tombstone for the grant TTL.
  redis.call('DEL', rec)
  redis.call('SET', tomb, '1')
  redis.call('PEXPIRE', tomb, grantExpiryMs - now)
end
return {recEnv, recSrv, tostring(views), tostring(grantExpiryMs), recFileOrder or ''}
`

const burnScriptSrc = `
-- KEYS[1]=record KEYS[2]=receipt KEYS[3]=tombstone KEYS[4]=grantIndex
-- KEYS[5..]=every grant key the Go side read from the index, one per member
-- ARGV: now tokenHash
local rec = KEYS[1]
local rcpt = KEYS[2]
local tomb = KEYS[3]
local gidx = KEYS[4]
local now = tonumber(ARGV[1])
local tokenHash = ARGV[2]

-- Verify the grant index still equals the keys passed in (§6.1): if the
-- index changed between the Go SMEMBERS read and this script, the caller
-- must re-read and retry.
local members = redis.call('SMEMBERS', gidx)
if #members ~= #KEYS - 4 then return -1 end
for i = 1, #members do
  if redis.call('SISMEMBER', gidx, members[i]) == 0 then return -1 end
end

local fields = redis.call('HMGET', rec, 'state', 'rh', 'mh', 'expiresAt', 'pendingUntil', 'views')
local hasRecord = fields[1] ~= false
if hasRecord then
  local recState = fields[1]
  local recRh = fields[2]
  local recMh = fields[3]
  local expiresAt = tonumber(fields[4])
  local pendingUntil = tonumber(fields[5] or '0')
  -- Live record: not expired, not past pending TTL (§6.1).
  local live = true
  if recState == 'pending' and now >= pendingUntil then live = false end
  if now >= expiresAt then live = false end
  if not live then
    redis.call('DEL', rec)
    hasRecord = false
  end
end

if hasRecord then
  if fields[2] ~= tokenHash and fields[3] ~= tokenHash then return 0 end
  -- burnLocked (§5): delete record, grants via the index, tombstone.
  redis.call('DEL', rec)
  redis.call('DEL', tomb)
  for i = 5, #KEYS do
    redis.call('DEL', KEYS[i])
  end
  redis.call('DEL', gidx)
  -- The receipt is only updated if it still exists (§6.1).
  if redis.call('EXISTS', rcpt) == 1 then
    redis.call('HSET', rcpt, 'state', 'burned', 'burnedAt', tostring(now), 'viewsLeft', fields[6] or '0')
  end
  return 1
end

-- No live record: receipt branch (§3.7, §6.1). Burn with the manage token
-- deletes grants and the tombstone; a manage burn after the last read keeps
-- state = read and sets burned_at.
local rfields = redis.call('HGETALL', rcpt)
if #rfields == 0 then return 0 end
local rcptMap = {}
for i = 1, #rfields, 2 do rcptMap[rfields[i]] = rfields[i + 1] end
local rcptExpires = tonumber(rcptMap.expiresAt)
if now >= rcptExpires then return 0 end
if rcptMap.mh ~= tokenHash then return 0 end

for i = 5, #KEYS do
  redis.call('DEL', KEYS[i])
end
redis.call('DEL', gidx)
redis.call('DEL', tomb)
if rcptMap.state == 'read' then
  local burnedAt = rcptMap.burnedAt
  if burnedAt == '0' or burnedAt == false then
    redis.call('HSET', rcpt, 'burnedAt', tostring(now))
  end
end
return 1
`

const envelopeLookupSrc = `
-- KEYS[1]=envelopeGrantKey
-- ARGV: now
-- Returns {} for ErrNotFound or {envB64, srvB64}
local gfields = redis.call('HGETALL', KEYS[1])
if #gfields == 0 then return {} end
local gmap = {}
for i = 1, #gfields, 2 do gmap[gfields[i]] = gfields[i + 1] end
local now = tonumber(ARGV[1])
local expiresAt = tonumber(gmap.expiresAt)
if now >= expiresAt then return {} end
return {gmap.env, gmap.srv}
`

const fileGrantLookupSrc = `
-- KEYS[1]=fileGrantKey
-- ARGV: now fileIdB64
-- Returns {} for ErrNotFound or {fileIdB64}
local gfields = redis.call('HGETALL', KEYS[1])
if #gfields == 0 then return {} end
local gmap = {}
for i = 1, #gfields, 2 do gmap[gfields[i]] = gfields[i + 1] end
local now = tonumber(ARGV[1])
local expiresAt = tonumber(gmap.expiresAt)
if now >= expiresAt then return {} end
if gmap.fileId ~= ARGV[2] then return {} end
return {gmap.fileId}
`

const statusScriptSrc = `
-- KEYS[1]=record KEYS[2]=receipt
-- ARGV: now manageHash
-- Returns {} for ErrNotFound or {state viewsLeft viewsTotal createdAt expiresAt firstReadAt burnedAt}
local rec = KEYS[1]
local rcpt = KEYS[2]
local now = tonumber(ARGV[1])
local manageHash = ARGV[2]

-- A missing receipt returns not-found; no Lua tonumber(nil) error (§6.1).
local rfields = redis.call('HGETALL', rcpt)
if #rfields == 0 then return {} end
local rcptMap = {}
for i = 1, #rfields, 2 do rcptMap[rfields[i]] = rfields[i + 1] end
local rcptExpires = tonumber(rcptMap.expiresAt)
if now >= rcptExpires then return {} end
if rcptMap.mh ~= manageHash then return {} end

local state = rcptMap.state

return {state, rcptMap.viewsLeft, rcptMap.viewsTotal, rcptMap.createdAt,
        rcptMap.expiresAt, rcptMap.firstReadAt, rcptMap.burnedAt}
`

var (
	reserveScript      = valkey.NewLuaScript(reserveScriptSrc)
	completeScript     = valkey.NewLuaScript(completeScriptSrc)
	markUploadedScript = valkey.NewLuaScript(markUploadedScriptSrc)
	readScript         = valkey.NewLuaScript(readScriptSrc)
	burnScript         = valkey.NewLuaScript(burnScriptSrc)
	envelopeLookup     = valkey.NewLuaScript(envelopeLookupSrc)
	fileGrantLookup    = valkey.NewLuaScript(fileGrantLookupSrc)
	statusScript       = valkey.NewLuaScript(statusScriptSrc)
)
