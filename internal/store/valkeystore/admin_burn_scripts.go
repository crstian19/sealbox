package valkeystore

// Admin burn scripts (§5, §11). They are separate from the token-authorised
// burn scripts and carry the allow-oom shebang: they only delete existing
// records and keys, so they must keep working at maxmemory. The secret and
// request scripts use the same grant-index verification protocol as the burn
// scripts; the Go side passes every grant key through KEYS and the script
// retries when the index changed.

const adminBurnScriptSrc = allowOOMShebang + `
-- KEYS[1]=record KEYS[2]=receipt KEYS[3]=tombstone KEYS[4]=grantIndex
-- KEYS[5..#KEYS]=every grant key read from the index
-- ARGV: now
-- Returns {code, freedMember}: code 1 = burned, 0 = ErrNotFound, -1 = the
-- grant index changed and the caller retries. freedMember is the account entry
-- to give back (§9), which the caller moves with releaseStoredSrc.
local rec = KEYS[1]
local rcpt = KEYS[2]
local tomb = KEYS[3]
local gidx = KEYS[4]
local now = tonumber(ARGV[1])

local members = redis.call('SMEMBERS', gidx)
if #members ~= #KEYS - 4 then return {'-1', ''} end
for i = 1, #members do
  if redis.call('SISMEMBER', gidx, members[i]) == 0 then return {'-1', ''} end
end

local fields = redis.call('HMGET', rec, 'state', 'expiresAt', 'pendingUntil', 'views', 'sm')
local hasRecord = fields[1] ~= false
local freed = ''
if hasRecord then
  local recState = fields[1]
  local expiresAt = tonumber(fields[2])
  local pendingUntil = tonumber(fields[3] or '0')
  local live = true
  if recState == 'pending' and now >= pendingUntil then live = false end
  if now >= expiresAt then live = false end
  if live then
    freed = fields[5] or ''
    redis.call('DEL', rec)
    redis.call('DEL', tomb)
    for i = 5, #KEYS do redis.call('DEL', KEYS[i]) end
    redis.call('DEL', gidx)
    if redis.call('EXISTS', rcpt) == 1 then
      redis.call('HSET', rcpt, 'state', 'burned', 'burnedAt', tostring(now), 'viewsLeft', fields[4] or '0')
    end
    return {'1', freed}
  end
  -- Dead record: delete it and let the account keep the bytes if unreclaimed,
  -- but do not report it as burned unless live grants or tombstone remain.
  freed = fields[5] or ''
  redis.call('DEL', rec)
end

local hadLive = false
for i = 5, #KEYS do
  if redis.call('EXISTS', KEYS[i]) == 1 then
    local exp = tonumber(redis.call('HGET', KEYS[i], 'expiresAt') or '0')
    if exp > now then hadLive = true end
  end
  redis.call('DEL', KEYS[i])
end
local tombVal = redis.call('GET', tomb)
if tombVal and tonumber(tombVal) and tonumber(tombVal) > now then hadLive = true end
redis.call('DEL', gidx)
redis.call('DEL', tomb)

local rfields = redis.call('HGETALL', rcpt)
if #rfields == 0 then
  if hadLive then return {'1', freed} end
  return {'0', freed}
end
local rcptMap = {}
for i = 1, #rfields, 2 do rcptMap[rfields[i]] = rfields[i + 1] end
local rcptExpires = tonumber(rcptMap.expiresAt)
if now >= rcptExpires then
  redis.call('DEL', rcpt)
  if hadLive then return {'1', freed} end
  return {'0', freed}
end
if rcptMap.state == 'read' then
  local burnedAt = rcptMap.burnedAt
  if burnedAt == '0' or burnedAt == false then
    redis.call('HSET', rcpt, 'burnedAt', tostring(now))
    return {'1', freed}
  end
  if hadLive then return {'1', freed} end
  return {'0', freed}
end
if hadLive then return {'1', freed} end
return {'0', freed}
`

const adminBurnRequestScriptSrc = allowOOMShebang + `
-- KEYS[1]=request record KEYS[2]=tombstone KEYS[3]=grantIndex KEYS[4]=lapsed
-- KEYS[5..#KEYS]=every grant key read from the index
-- ARGV: now
-- Returns {code, freedMember}: code 1 = burned, 0 = ErrNotFound, -1 = the
-- grant index changed and the caller retries. freedMember is the account entry
-- of a response reservation, which the caller releases (§9).
local rec = KEYS[1]
local tomb = KEYS[2]
local gidx = KEYS[3]
local lapsed = KEYS[4]
local now = tonumber(ARGV[1])

local members = redis.call('SMEMBERS', gidx)
if #members ~= #KEYS - 4 then return {'-1', ''} end
for i = 1, #members do
  if redis.call('SISMEMBER', gidx, members[i]) == 0 then return {'-1', ''} end
end

local f = redis.call('HMGET', rec, 'state', 'expiresAt', 'pendingUntil', 'sm')
local hasRecord = f[1] ~= false
local freed = ''
if hasRecord then
  local state = f[1]
  local expiresAt = tonumber(f[2] or '0')
  local pendingUntil = tonumber(f[3] or '0')
  local live = true
  if state == 'pending' then
    live = now < pendingUntil
  else
    live = now < expiresAt
  end
  if live then
    freed = f[4] or ''
    redis.call('DEL', rec)
    redis.call('DEL', tomb)
    redis.call('DEL', lapsed)
    for i = 5, #KEYS do redis.call('DEL', KEYS[i]) end
    redis.call('DEL', gidx)
    return {'1', freed}
  end
  freed = f[4] or ''
  redis.call('DEL', rec)
end

local hadLive = false
for i = 5, #KEYS do
  if redis.call('EXISTS', KEYS[i]) == 1 then
    local exp = tonumber(redis.call('HGET', KEYS[i], 'expiresAt') or '0')
    if exp > now then hadLive = true end
  end
  redis.call('DEL', KEYS[i])
end
local tombVal = redis.call('GET', tomb)
if tombVal and tonumber(tombVal) and tonumber(tombVal) > now then hadLive = true end
redis.call('DEL', gidx)
redis.call('DEL', tomb)
redis.call('DEL', lapsed)
if hadLive then return {'1', freed} end
return {'0', freed}
`

var (
	adminBurnScript        = luaScript("adminBurn", adminBurnScriptSrc)
	adminBurnRequestScript = luaScript("adminBurnRequest", adminBurnRequestScriptSrc)
)
