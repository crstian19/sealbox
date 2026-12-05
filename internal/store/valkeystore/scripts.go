// Package valkeystore provides a Valkey-backed implementation of the sealbox
// secrets store. Every multi-key state change runs as one Lua script (§6.1).
// Single-key reads (Meta, Envelope, FileGrant) use plain commands.
package valkeystore

import "github.com/valkey-io/valkey-go"

// Multi-key operations use Lua scripts. Single-key reads (Meta, Envelope,
// FileGrant) use plain commands — they don't need atomicity across keys.
//
// Script return protocol: integer 1 = success, 0 = ErrNotFound, or a flat
// array of strings for structured reads. "now" is always ARGV[1] (epoch ms
// from the injected clock); scripts never trust the server clock for logic,
// only for physical TTLs, which the Go side sets with relative PEXPIRE.

const reserveScriptSrc = `
-- KEYS[1]=record KEYS[2]=receipt
-- ARGV: now views expiryMs pendingMs maxFailed ch mh srv fileCount (fidB64 size)* fileOrderStr
local rec = KEYS[1]
local rcpt = KEYS[2]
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

redis.call('HSET', rcpt,
  'mh', mh, 'state', 'pending',
  'viewsLeft', tostring(views), 'viewsTotal', tostring(views),
  'createdAt', tostring(now), 'expiresAt', tostring(now + expiryMs),
  'firstReadAt', '0', 'burnedAt', '0')

-- Physical TTLs are relative so a fake clock in the past cannot delete keys
-- immediately; logical expiry is enforced by scripts via now.
redis.call('PEXPIRE', rec, pendingMs)
redis.call('PEXPIRE', rcpt, expiryMs)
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

local fields = redis.call('HGETALL', rec)
if #fields == 0 then return 0 end
local recMap = {}
for i = 1, #fields, 2 do recMap[fields[i]] = fields[i + 1] end

if recMap.state ~= 'pending' then return 0 end
if recMap.ch ~= creatorHash then return 0 end

redis.call('HSET', rec, 'lh', lookupHash, 'rh', readHash, 'kdf', kdf, 'env', env, 'completed', '1')

local fileCount = tonumber(recMap.fileCount or '0')
local uploadedCount = tonumber(recMap.uploadedCount or '0')
local expiresAt = tonumber(recMap.expiresAt)

-- Ready requires completed and every declared file uploaded (§3.1).
if uploadedCount >= fileCount then
  redis.call('HSET', rec, 'state', 'ready')
  redis.call('HSET', rcpt, 'state', 'ready')
  -- Refresh the record TTL to the full expiry now that it is ready.
  redis.call('PEXPIRE', rec, expiresAt - now)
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

local fields = redis.call('HGETALL', rec)
if #fields == 0 then return 0 end
local recMap = {}
for i = 1, #fields, 2 do recMap[fields[i]] = fields[i + 1] end

if recMap.state ~= 'pending' then return 0 end
if recMap.ch ~= creatorHash then return 0 end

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

local fileCount = tonumber(recMap.fileCount or '0')
local uploadedCount = tonumber(recMap.uploadedCount or '0')
if uploaded == '0' then uploadedCount = uploadedCount + 1 end
local completed = recMap.completed == '1'

if completed and uploadedCount >= fileCount then
  redis.call('HSET', rec, 'state', 'ready')
  redis.call('HSET', rcpt, 'state', 'ready')
end
return 1
`

const readScriptSrc = `
-- KEYS[1]=record KEYS[2]=receipt KEYS[3]=tombstone KEYS[4]=grantIndex
-- KEYS[5]=envelopeGrantKey KEYS[6..]=fileGrantKeys
-- ARGV: now readHash grantExpiryMs fileCount (fileIdB64)*
local rec = KEYS[1]
local rcpt = KEYS[2]
local tomb = KEYS[3]
local gidx = KEYS[4]
local now = tonumber(ARGV[1])
local readHash = ARGV[2]
local grantExpiryMs = tonumber(ARGV[3])
local fileCount = tonumber(ARGV[4])

local fields = redis.call('HGETALL', rec)
if #fields == 0 then return {} end
local recMap = {}
for i = 1, #fields, 2 do recMap[fields[i]] = fields[i + 1] end

local expiresAt = tonumber(recMap.expiresAt)
local pendingUntil = tonumber(recMap.pendingUntil or '0')
-- Live: pending past pendingUntil is expired (§3.1, §6.1).
if recMap.state == 'pending' and now >= pendingUntil then return {} end
if now >= expiresAt then return {} end
if recMap.state ~= 'ready' then return {} end

if recMap.rh ~= readHash then
  local fails = tonumber(recMap.fails or '0') + 1
  redis.call('HSET', rec, 'fails', tostring(fails))
  local maxFailed = tonumber(recMap.maxFailed or '0')
  if maxFailed > 0 and fails >= maxFailed then
    -- Burn on the failed-attempt limit (§5): delete record, grants, tombstone.
    redis.call('DEL', rec)
    redis.call('DEL', tomb)
    local id = string.match(rec, 'sb:{(.+)}:s$')
    local hashes = redis.call('SMEMBERS', gidx)
    for _, h in ipairs(hashes) do
      redis.call('DEL', 'sb:{' .. id .. '}:g:' .. h)
      redis.call('DEL', 'sb:{' .. id .. '}:e:' .. h)
    end
    redis.call('DEL', gidx)
    redis.call('HSET', rcpt, 'state', 'burned', 'burnedAt', tostring(now), 'viewsLeft', recMap.views or '0')
  end
  return {}
end

local views = tonumber(recMap.views)
if views <= 0 then return {} end

-- Create the envelope grant (§6.1).
local envKey = KEYS[5]
redis.call('HSET', envKey, 'env', recMap.env, 'srv', recMap.srv, 'expiresAt', tostring(grantExpiryMs))
redis.call('PEXPIRE', envKey, grantExpiryMs - now)
local envHash = string.match(envKey, ':([^:]+)$')
redis.call('SADD', gidx, envHash)

-- Create one grant per declared file (§6.1).
for i = 1, fileCount do
  local fkey = KEYS[5 + i]
  local fileId = ARGV[4 + i]
  redis.call('HSET', fkey, 'fileId', fileId, 'expiresAt', tostring(grantExpiryMs))
  redis.call('PEXPIRE', fkey, grantExpiryMs - now)
  local fhash = string.match(fkey, ':([^:]+)$')
  redis.call('SADD', gidx, fhash)
end
redis.call('PEXPIRE', gidx, grantExpiryMs - now)

-- Spend the view (§6.1).
views = views - 1
redis.call('HSET', rec, 'views', tostring(views))

-- Receipt update (§3.7).
local firstRead = redis.call('HGET', rcpt, 'firstReadAt')
if firstRead == '0' or firstRead == false then
  redis.call('HSET', rcpt, 'firstReadAt', tostring(now))
end
redis.call('HSET', rcpt, 'viewsLeft', tostring(views))
if views == 0 then
  redis.call('HSET', rcpt, 'state', 'read')
  -- Last view: delete the record and keep a tombstone for the grant TTL.
  redis.call('DEL', rec)
  redis.call('SET', tomb, '1')
  redis.call('PEXPIRE', tomb, grantExpiryMs - now)
end
return {recMap.env, recMap.srv, tostring(views), tostring(grantExpiryMs), recMap.fileOrder or ''}
`

const burnScriptSrc = `
-- KEYS[1]=record KEYS[2]=receipt KEYS[3]=tombstone KEYS[4]=grantIndex
-- ARGV: now tokenHash
local rec = KEYS[1]
local rcpt = KEYS[2]
local tomb = KEYS[3]
local gidx = KEYS[4]
local now = tonumber(ARGV[1])
local tokenHash = ARGV[2]

local fields = redis.call('HGETALL', rec)
if #fields > 0 then
  local recMap = {}
  for i = 1, #fields, 2 do recMap[fields[i]] = fields[i + 1] end
  local expiresAt = tonumber(recMap.expiresAt)
  local pendingUntil = tonumber(recMap.pendingUntil or '0')
  -- Live record: not expired, not past pending TTL (§6.1).
  local live = true
  if recMap.state == 'pending' and now >= pendingUntil then live = false end
  if now >= expiresAt then live = false end
  if not live then
    redis.call('DEL', rec)
    fields = {}
  end
end

if #fields > 0 then
  local recMap = {}
  for i = 1, #fields, 2 do recMap[fields[i]] = fields[i + 1] end
  if recMap.rh ~= tokenHash and recMap.mh ~= tokenHash then return 0 end
  -- burnLocked (§5): delete record, grants via the index, tombstone.
  redis.call('DEL', rec)
  redis.call('DEL', tomb)
  local id = string.match(rec, 'sb:{(.+)}:s$')
  local hashes = redis.call('SMEMBERS', gidx)
  for _, h in ipairs(hashes) do
    redis.call('DEL', 'sb:{' .. id .. '}:g:' .. h)
    redis.call('DEL', 'sb:{' .. id .. '}:e:' .. h)
  end
  redis.call('DEL', gidx)
  redis.call('HSET', rcpt, 'state', 'burned', 'burnedAt', tostring(now), 'viewsLeft', recMap.views or '0')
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

local id = string.match(rec, 'sb:{(.+)}:s$')
local hashes = redis.call('SMEMBERS', gidx)
for _, h in ipairs(hashes) do
  redis.call('DEL', 'sb:{' .. id .. '}:g:' .. h)
  redis.call('DEL', 'sb:{' .. id .. '}:e:' .. h)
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

local rfields = redis.call('HGETALL', rcpt)
if #rfields == 0 then return {} end
local rcptMap = {}
for i = 1, #rfields, 2 do rcptMap[rfields[i]] = rfields[i + 1] end
local rcptExpires = tonumber(rcptMap.expiresAt)
if now >= rcptExpires then return {} end
if rcptMap.mh ~= manageHash then return {} end

local state = rcptMap.state
-- A pending record whose pending TTL passed is expired (§3.1, §3.7). The
-- receipt keeps state = pending because no script ran; compute expired here.
if state == 'pending' then
  local cfields = redis.call('HGETALL', rec)
  if #cfields == 0 then
    state = 'expired'
  else
    local cmap = {}
    for i = 1, #cfields, 2 do cmap[cfields[i]] = cfields[i + 1] end
    local pendingUntil = tonumber(cmap.pendingUntil or '0')
    if now >= pendingUntil then state = 'expired' end
  end
end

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
