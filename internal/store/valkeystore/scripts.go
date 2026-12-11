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

// storedHelpersSrc is the global account of declared padded bytes (§9
// SEALBOX_MAX_STORED_BYTES) shared by every secret and every request: one
// string counter (KEYS[#KEYS-1]) and one sorted set (KEYS[#KEYS]) whose
// members are "<record key>:<declared bytes>" scored by the moment the record
// dies. The scripts that add or free bytes prepend it, so the counter moves in
// the same script as the record it belongs to. The expiry index is what lets
// the account reclaim a record whose physical TTL fired with no script
// running: every script that checks the cap reclaims the due entries first,
// and the janitor runs the same reclaim on its sweep.
const storedHelpersSrc = `
local storedCnt = KEYS[#KEYS - 1]
local storedIdx = KEYS[#KEYS]

local function storedMember(recKey, amount)
  return recKey .. ':' .. amount
end

-- reclaimStored frees one batch of due entries and returns how many it
-- removed. The batch keeps a single script short; the caller that checks the
-- cap reclaims one batch, and the janitor calls it again until it returns 0,
-- so a large expiry burst drains without any one script blocking the server.
local function reclaimStored(now)
  local due = redis.call('ZRANGEBYSCORE', storedIdx, '-inf', now, 'LIMIT', 0, 500)
  for i = 1, #due do
    local m = due[i]
    local amount = tonumber(string.match(m, ':(%d+)$')) or 0
    if redis.call('ZREM', storedIdx, m) == 1 then
      redis.call('DECRBY', storedCnt, amount)
    end
  end
  return #due
end

-- addStored reclaims one batch of due entries, then counts amount for the
-- record if it keeps the account at or under the cap. A refusal counts
-- nothing.
local function addStored(recKey, amount, deadline, cap, now)
  if amount <= 0 then return true end
  reclaimStored(now)
  local used = tonumber(redis.call('GET', storedCnt) or '0')
  if cap > 0 and used + amount > cap then return false end
  redis.call('INCRBY', storedCnt, amount)
  redis.call('ZADD', storedIdx, deadline, storedMember(recKey, amount))
  return true
end

-- rescoreStored moves the deadline of a record whose bytes stay counted.
local function rescoreStored(recKey, amount, deadline)
  if amount <= 0 then return end
  redis.call('ZADD', storedIdx, deadline, storedMember(recKey, amount))
end

-- freeStored returns the bytes of a record exactly once: a record already
-- reclaimed, burned or lapsed has no member left, so the paths that free the
-- same record twice cannot subtract twice.
local function freeStored(recKey, amount)
  if amount <= 0 then return end
  if redis.call('ZREM', storedIdx, storedMember(recKey, amount)) == 1 then
    redis.call('DECRBY', storedCnt, amount)
  end
end
`

const reserveScriptSrc = `
-- KEYS[1]=record KEYS[2]=stored counter KEYS[3]=stored expiry index
-- ARGV: now views expiryMs pendingMs maxFailed ch mh srv fileCount (fidB64 size)*
--       fileOrderStr cap declared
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
local cap = tonumber(ARGV[11 + 2 * fileCount])
local declared = tonumber(ARGV[12 + 2 * fileCount])

-- Global account (§9): a reservation that does not fit is refused before the
-- record is written, and nothing is counted for it. The bytes are held until
-- the pending window closes, or until the expiry when that is shorter.
local deadlineMs = now + pendingMs
if now + expiryMs < deadlineMs then deadlineMs = now + expiryMs end
if not addStored(rec, declared, deadlineMs, cap, now) then return -2 end

redis.call('HSET', rec,
  'state', 'pending',
  'ch', ch, 'mh', mh,
  'srv', srv,
  'views', tostring(views), 'fails', '0', 'maxFailed', tostring(maxFailed),
  'createdAt', tostring(now), 'expiresAt', tostring(now + expiryMs),
  'pendingUntil', tostring(now + pendingMs),
  'completed', '0', 'fileCount', tostring(fileCount), 'uploadedCount', '0',
  'fileOrder', fileOrderStr, 'bytes', tostring(declared))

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
-- KEYS[1]=record KEYS[2]=receipt KEYS[3]=stored counter KEYS[4]=stored expiry index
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
  -- The record now lives until its expiry, not until the pending window, so
  -- the global account moves its deadline (§9).
  rescoreStored(rec, tonumber(redis.call('HGET', rec, 'bytes') or '0'), expiresAt)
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
-- KEYS[1]=record KEYS[2]=receipt KEYS[3]=stored counter KEYS[4]=stored expiry index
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
  -- The record now lives until its expiry, not until the pending window, so
  -- the global account moves its deadline (§9).
  rescoreStored(rec, tonumber(redis.call('HGET', rec, 'bytes') or '0'), expiresAt)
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
-- KEYS[5]=envelopeGrantKey (fresh) KEYS[6..5+fileCount]=fileGrantKeys (fresh)
-- KEYS[6+fileCount..#KEYS-2]=existing grant keys read from the grant index
-- KEYS[#KEYS-1]=stored counter KEYS[#KEYS]=stored expiry index
-- ARGV: [1]=now [2]=readHash [3]=grantExpiryMs [4]=fileCount
--       [5]=envGrantHash [6..5+fileCount]=fileGrantHashes
--       [6+fileCount..5+2*fileCount]=fileIds
local rec = KEYS[1]
local rcpt = KEYS[2]
local tomb = KEYS[3]
local gidx = KEYS[4]
local now = tonumber(ARGV[1])
local readHash = ARGV[2]
local grantExpiryMs = tonumber(ARGV[3])
local fileCount = tonumber(ARGV[4])

local fields = redis.call('HMGET', rec,
  'state', 'rh', 'expiresAt', 'pendingUntil', 'views', 'fails', 'maxFailed', 'env', 'srv', 'fileOrder', 'bytes')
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
local recBytes = tonumber(fields[11] or '0')

-- Live: pending past pendingUntil is expired (§3.1, §6.1).
if recState == 'pending' and now >= pendingUntil then return {} end
if now >= expiresAt then return {} end
if recState ~= 'ready' then return {} end

if recRh ~= readHash then
  fails = fails + 1
  redis.call('HSET', rec, 'fails', tostring(fails))
  if maxFailed > 0 and fails >= maxFailed then
    -- Burn on the failed-attempt limit (§5). Delete the grants Go read from
    -- the grant index (KEYS[6+fileCount..]), not the fresh keys generated for
    -- this failed read, so an earlier successful read's grants die with the
    -- secret, exactly like the explicit burn (§6.1).
    local members = redis.call('SMEMBERS', gidx)
    if #members ~= (#KEYS - 7 - fileCount) then
      return -1
    end
    redis.call('DEL', rec)
    redis.call('DEL', tomb)
    for i = 6 + fileCount, #KEYS - 2 do
      redis.call('DEL', KEYS[i])
    end
    freeStored(rec, recBytes)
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
  -- Last view: delete the record and keep a tombstone for the grant TTL. The
  -- declared bytes go back to the global account (§9).
  freeStored(rec, recBytes)
  redis.call('DEL', rec)
  redis.call('SET', tomb, '1')
  redis.call('PEXPIRE', tomb, grantExpiryMs - now)
end
return {recEnv, recSrv, tostring(views), tostring(grantExpiryMs), recFileOrder or ''}
`

const burnScriptSrc = `
-- KEYS[1]=record KEYS[2]=receipt KEYS[3]=tombstone KEYS[4]=grantIndex
-- KEYS[5..#KEYS-2]=every grant key the Go side read from the index, one per member
-- KEYS[#KEYS-1]=stored counter KEYS[#KEYS]=stored expiry index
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
if #members ~= #KEYS - 6 then return -1 end
for i = 1, #members do
  if redis.call('SISMEMBER', gidx, members[i]) == 0 then return -1 end
end

local fields = redis.call('HMGET', rec, 'state', 'rh', 'mh', 'expiresAt', 'pendingUntil', 'views', 'bytes')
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
    -- The record is dead: its bytes were due, so return them if the account
    -- has not reclaimed them yet (§9).
    freeStored(rec, tonumber(fields[7] or '0'))
    redis.call('DEL', rec)
    hasRecord = false
  end
end

if hasRecord then
  if fields[2] ~= tokenHash and fields[3] ~= tokenHash then return 0 end
  -- burnLocked (§5): delete record, grants via the index, tombstone.
  freeStored(rec, tonumber(fields[7] or '0'))
  redis.call('DEL', rec)
  redis.call('DEL', tomb)
  for i = 5, #KEYS - 2 do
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

for i = 5, #KEYS - 2 do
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

// reclaimStoredSrc frees every entry of the stored-bytes expiry index whose
// deadline passed. It is the janitor's sweep: the record scripts reclaim the
// same entries before they check the cap, so a quiet instance only needs the
// sweep to make the count visible, never to make it correct.
const reclaimStoredSrc = storedHelpersSrc + `
-- KEYS[1]=stored counter KEYS[2]=stored expiry index
-- ARGV: nowMs
-- Returns the number of entries this batch reclaimed, so the caller repeats
-- the script until it returns 0.
local reclaimNow = tonumber(ARGV[1])
return reclaimStored(reclaimNow)
`

var (
	reserveScript       = valkey.NewLuaScript(storedHelpersSrc + reserveScriptSrc)
	completeScript      = valkey.NewLuaScript(storedHelpersSrc + completeScriptSrc)
	markUploadedScript  = valkey.NewLuaScript(storedHelpersSrc + markUploadedScriptSrc)
	readScript          = valkey.NewLuaScript(storedHelpersSrc + readScriptSrc)
	burnScript          = valkey.NewLuaScript(storedHelpersSrc + burnScriptSrc)
	reclaimStoredScript = valkey.NewLuaScript(reclaimStoredSrc)
	envelopeLookup      = valkey.NewLuaScript(envelopeLookupSrc)
	fileGrantLookup     = valkey.NewLuaScript(fileGrantLookupSrc)
	statusScript        = valkey.NewLuaScript(statusScriptSrc)
)
