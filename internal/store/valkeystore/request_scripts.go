// Request-a-secret scripts (§4). They live next to the secret scripts and
// follow the same rules: every key goes through KEYS, every logical time
// check uses ARGV[1] from the injected clock, and physical TTLs are relative
// so a fake clock in the past cannot delete a key immediately.
//
// The record key is sb:{<id>}:q (see requests.go); no script builds a key
// name itself. A record script touches only the keys of that record's hash
// tag, and the stored-bytes account (§9) moves in its own single-slot scripts,
// so every script is single-slot and a multi-node cluster runs them (§6.1).
// A script that frees a reservation's bytes therefore only reports
// the account member (last slot of its reply) and the caller runs
// releaseStoredSrc.

package valkeystore

const reserveRequestScriptSrc = nearlyFullHelperSrc + `
-- KEYS[1]=request record
-- ARGV: nowMs pendingMs creatorHashHex
local rec = KEYS[1]
local now = tonumber(ARGV[1])
local pendingMs = tonumber(ARGV[2])

if nearlyFull(80) then return -4 end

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

const respondRequestScriptSrc = nearlyFullHelperSrc + `
-- KEYS[1]=request record KEYS[2]=lapsed response files
-- ARGV: nowMs respondHashHex envelopeB64 storedMember graceMs lapseHoldMs
-- The envelope's bytes were counted before this script ran (reserveStoredSrc);
-- sm is the member that gives them back.
-- Returns {code, lapsedMember}: code 1 when applied, 0 for ErrNotFound; the
-- member is what a lapse gave back to the account (§9), which the caller
-- releases.
local rec = KEYS[1]
local now = tonumber(ARGV[1])

local f = redis.call('HMGET', rec, 'state', 'ph', 'expiresAt')
if f[1] == false then return {'0', lapsedMember} end
if now >= tonumber(f[3] or '0') then return {'0', lapsedMember} end
-- First write wins: only an open record accepts a response, and the whole
-- check-and-write is one atomic script (§4.3).
if f[1] ~= 'open' then return {'0', lapsedMember} end
if f[2] ~= ARGV[2] then return {'0', lapsedMember} end
if nearlyFull(80) then return {'-4', lapsedMember} end

redis.call('HSET', rec, 'env', ARGV[3], 'state', 'answered', 'sm', ARGV[4])
return {'1', lapsedMember}
`

const reserveResponseScriptSrc = nearlyFullHelperSrc + `
-- KEYS[1]=request record KEYS[2]=lapsed response files
-- ARGV: nowMs respondHashHex windowMs uploadHashHex fileCount fileOrder
--       (fidB64 size)* declared storedMember graceMs lapseHoldMs
-- Returns {endMs, lapsedMember}: endMs is "0" for ErrNotFound, and the member
-- is what a lapse gave back to the account (§9), which the caller releases.
-- The reservation's own bytes were counted before this script ran
-- (reserveStoredSrc), so a refusal here only reports them back.
local rec = KEYS[1]
local now = tonumber(ARGV[1])
local windowMs = tonumber(ARGV[3])
local fileCount = tonumber(ARGV[5])

local f = redis.call('HMGET', rec, 'state', 'ph', 'expiresAt', 'pendingUntil')
if f[1] == false then return {'0', lapsedMember} end
local state = f[1]
local expiresAt = tonumber(f[3] or '0')
local pendingUntil = tonumber(f[4] or '0')
-- Live: pending past pendingUntil is expired (live() semantics, §6.1).
if state == 'pending' and now >= pendingUntil then
  redis.call('DEL', rec)
  return {'0', lapsedMember}
end
if now >= expiresAt then return {'0', lapsedMember} end
-- First write wins: only an open request accepts a response reservation.
if state ~= 'open' then return {'0', lapsedMember} end
if f[2] ~= ARGV[2] then return {'0', lapsedMember} end
if nearlyFull(80) then return {'-4', lapsedMember} end

local endMs = now + windowMs
if expiresAt < endMs then endMs = expiresAt end

local declaredStored = ARGV[#ARGV - 3]
redis.call('HSET', rec,
  'state', 'responding',
  'uh', ARGV[4],
  'respondingUntil', tostring(endMs),
  'fileCount', tostring(fileCount),
  'uploadedCount', '0',
  'fileOrder', ARGV[6],
  'bytes', declaredStored,
  'sm', ARGV[#ARGV - 2])
for i = 7, 6 + 2 * fileCount, 2 do
  redis.call('HSET', rec, 'f:' .. ARGV[i], ARGV[i + 1] .. ':0')
  -- A file this claim declares is live again: its blob must not be treated
  -- as the leftovers of an earlier lapsed reservation (§6.2).
  redis.call('HDEL', KEYS[2], ARGV[i])
end
redis.call('PEXPIRE', rec, expiresAt - now)
return {tostring(endMs), lapsedMember}
`

const completeResponseScriptSrc = nearlyFullHelperSrc + `
-- KEYS[1]=request record
-- ARGV: nowMs uploadHashHex envelopeB64 indexReady
-- Returns 1 when the response is answered, 0 for ErrNotFound and -3 when the
-- response grows the record's life to the request expiry and the caller has
-- not moved the account entry yet (extendStored, §6.1, §9).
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
-- Asked only before the account entry moves, as in the secret's complete.
if ARGV[4] ~= '1' and nearlyFull(90) then return -4 end

-- The response now lives until the request expiry, which is later than the
-- reservation window, so the account entry moves to it first (§6.1, §9).
if ARGV[4] ~= '1' then return -3 end

redis.call('HSET', rec, 'state', 'answered', 'env', ARGV[3])
-- The upload token stops authorising writes when the reservation ends: the
-- answered state rejects it for every write but the mark of a file this
-- response already committed. That mark reads 'uh' to acknowledge a retried
-- upload instead of deleting its blob (§4.3).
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

local field = 'f:' .. ARGV[3]
local val = redis.call('HGET', rec, field)

-- An answered response takes no new upload, but a file it already committed
-- answers success: a retried upload of the same file must not look like one
-- whose blob was never committed, or the caller deletes the blob the first
-- upload wrote (§4.3).
if f[1] == 'answered' then
  if f[2] ~= ARGV[2] then return 0 end
  if val == false then return 0 end
  local answeredSep = string.find(val, ':')
  if string.sub(val, answeredSep + 1) == '1' then return 1 end
  return 0
end

if now >= tonumber(f[3] or '0') then return 0 end
if f[1] ~= 'responding' then return 0 end
if f[2] ~= ARGV[2] then return 0 end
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

// readResponseGrantsScriptSrc reads the single response view. The normal
// script has no shebang, so at maxmemory it stops at its first grant write
// before changing anything; the caller retries the allow-oom variant from the
// same source with the lean flag, which deletes the record first so the
// envelope is freed before the grants are added.
const readResponseGrantsScriptSrc = `
-- KEYS[1]=request record KEYS[2]=tombstone KEYS[3]=grant index KEYS[4..]=grant keys
-- ARGV: nowMs readHashHex grantExpiryMs fileCount (grantHash fileIdB64)*
--       lean ("1" only for the allow-oom fallback)
-- Returns {} for ErrNotFound or {envelopeB64, freedMember}: the account entry
-- of the response, which the caller releases (§9).
local rec = KEYS[1]
local tomb = KEYS[2]
local gidx = KEYS[3]
local now = tonumber(ARGV[1])
local grantExpiryMs = tonumber(ARGV[3])
local fileCount = tonumber(ARGV[4])
local lean = ARGV[5 + 2 * fileCount] == '1'

local f = redis.call('HMGET', rec, 'state', 'rh', 'expiresAt', 'env', 'sm')
if f[1] == false then return {} end
if now >= tonumber(f[3] or '0') then return {} end
if f[1] ~= 'answered' then return {} end
if f[2] ~= ARGV[2] then return {} end

-- The lean fallback frees the record (and its envelope) before adding the
-- small grants, so peak growth stays inside the record's own bytes.
if lean then
  redis.call('DEL', rec)
end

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
if not lean then
  redis.call('DEL', rec)
end
return {f[4], f[5] or ''}
`

// readResponseGrantsLeanScriptSrc is the same read script with the allow-oom
// shebang, run only after the normal script was refused at maxmemory.
const readResponseGrantsLeanScriptSrc = allowOOMShebang + readResponseGrantsScriptSrc

var (
	reserveRequestScript         = luaScript("reserveRequest", reserveRequestScriptSrc)
	completeRequestScript        = luaScript("completeRequest", completeRequestScriptSrc)
	respondRequestScript         = luaScript("respond", lapseRespondingPrelude+respondRequestScriptSrc)
	reserveResponseScript        = luaScript("reserveResponse", lapseRespondingPrelude+reserveResponseScriptSrc)
	completeResponseScript       = luaScript("completeResponse", completeResponseScriptSrc)
	markResponseUploadedScript   = luaScript("markResponseUploaded", markResponseUploadedScriptSrc)
	readResponseGrantsScript     = luaScript("readResponseGrants", readResponseGrantsScriptSrc)
	readResponseGrantsLeanScript = luaScript("readResponseGrantsLean", readResponseGrantsLeanScriptSrc)
	requestKeyScript             = luaScript("requestKey", allowOOMShebang+lapseRespondingPrelude+requestKeyScriptSrc)
)

// lapseRespondingPrelude runs at the top of every request script that may
// observe a response reservation whose window ended, and it is the only place
// that turns such a reservation back into an open request (§4.3). Besides
// clearing the declared files and the upload token it records the file ids of
// the lapsed reservation in the lapsed hash (KEYS[2]) and reports the account
// member to give back in lapsedMember, so the janitor can collect the blobs
// once the grace window has passed (§6.2) and the caller can release the bytes
// (§9). It touches no key outside the request's slot: the caller releases the
// bytes with releaseStoredSrc after the script returns.
//
// Every script that prepends it must pass the record as KEYS[1], the lapsed
// hash as KEYS[2] and the lapse grace and the lapse hold as the last two
// ARGV, in milliseconds (lapseArgs in requests.go).
const lapseRespondingPrelude = `
local lapsed = KEYS[2]
local lapsedNow = tonumber(ARGV[1])
local lapsedArgs = #ARGV
local lapsedMember = ''
local lapsedRec = redis.call('HMGET', KEYS[1], 'state', 'respondingUntil', 'fileOrder', 'sm')
if lapsedRec[1] == 'responding' and lapsedNow >= tonumber(lapsedRec[2] or '0') then
  local collectAt = tostring(lapsedNow + tonumber(ARGV[lapsedArgs - 1]))
  local order = lapsedRec[3]
  if order and order ~= '' then
    for fid in string.gmatch(order, '[^,]+') do
      -- Write the lapsed entry before deleting the declared field: HSET is
      -- refused when the server is full, so an add-path script that lapses a
      -- reservation at maxmemory stops before changing anything, and only
      -- the allow-oom read script may carry the lapse through.
      redis.call('HSET', lapsed, fid, collectAt)
      redis.call('HDEL', KEYS[1], 'f:' .. fid)
    end
  end
  -- The lapsed reservation gives its declared bytes back (§9); the blobs it
  -- leaves behind are the janitor's concern (§6.2).
  lapsedMember = lapsedRec[4] or ''
  redis.call('HSET', KEYS[1], 'state', 'open')
  redis.call('HDEL', KEYS[1], 'uh', 'respondingUntil', 'fileCount', 'uploadedCount', 'fileOrder', 'bytes', 'sm')
  -- The lapsed hash outlives the grace by the hold window, so a sweep has
  -- time to collect the blobs; a later lapse refreshes it.
  redis.call('PEXPIRE', lapsed, tonumber(ARGV[lapsedArgs]))
end
`

const requestKeyScriptSrc = `
-- KEYS[1]=request record KEYS[2]=lapsed response files
-- ARGV: nowMs respondHashHex graceMs lapseHoldMs
-- Returns {'', lapsedMember} for ErrNotFound or {pkB64, lapsedMember}: the
-- account entry a lapse gave back (§9), which the caller releases.
local rec = KEYS[1]
local now = tonumber(ARGV[1])

local f = redis.call('HMGET', rec, 'state', 'ph', 'expiresAt', 'pk')
if f[1] == false then return {'', lapsedMember} end
if now >= tonumber(f[3] or '0') then return {'', lapsedMember} end
if f[1] ~= 'open' then return {'', lapsedMember} end
if f[2] ~= ARGV[2] then return {'', lapsedMember} end
return {f[4] or '', lapsedMember}
`
