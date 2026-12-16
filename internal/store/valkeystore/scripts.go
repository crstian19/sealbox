// Package valkeystore provides a Valkey-backed implementation of the sealbox
// secrets and request stores. Every multi-key state change runs as one Lua
// script (§6.1). Single-key reads (Meta, Envelope, FileGrant, RequestKey) use
// plain commands.
package valkeystore

import (
	"strings"

	"github.com/valkey-io/valkey-go"
)

// Multi-key operations use Lua scripts. Single-key reads (Meta, Envelope,
// FileGrant) use plain commands — they don't need atomicity across keys.
//
// Script return protocol: integer 1 = success, 0 = ErrNotFound, -3 = the
// script would grow a record's life and the caller has not moved the account's
// expiry entry yet (see extendStored), or a flat array of strings for
// structured reads. "now" is always ARGV[1] (epoch ms from the injected
// clock); scripts never trust the server clock for logic, only for physical
// TTLs, which the scripts themselves set with relative PEXPIRE (a fake clock
// in the past would make absolute PEXPIREAT delete keys immediately).
//
// No script may build key names inside Lua: every key is passed through
// KEYS by the Go side (§6.1). Burn and the failed-attempt burn read the
// grant index in Go (SMEMBERS) and pass every grant key through KEYS; the
// script verifies the index still matches the keys it received.
//
// The grant index (sb:{<id>}:gi) holds prefixed members: "e:<hash>" for
// envelope grants, "g:<hash>" for file grants and "e:last" for the record the
// last view moved aside, so a member alone tells which key to build and a burn
// that deletes the indexed keys leaves nothing behind.
//
// One hash tag per script: a record script touches only the keys of that
// record (`sb:{<id>}:*`), and every script of the stored-bytes account (§9)
// touches only `sb:{stored}:*`. No script spans a record and the account, so
// every script is single-slot and the store runs on a multi-node cluster
// (§6.1). The account therefore moves in its own calls: the reserve
// counts the bytes before the record exists, a record that dies reports the
// account member it held, and the caller gives the bytes back.

// allowOOMShebang lets a script run while Valkey is at maxmemory with
// noeviction. Scripts without a flag shebang are stopped at the first write
// that would allocate memory; the script would then fail midway, so only
// scripts that read, spend or free an existing record carry this flag, and
// every script that adds a record or bytes stays without it. Any shebang also
// switches the script to Valkey's flagged-script defaults, which keep the
// single-slot rule the store already follows (§6.1). Valkey and Redis OSS
// have parsed script flags since 7.0.
const allowOOMShebang = "#!lua flags=allow-oom\n"

// readOnlyShebang is for the scripts that never write. allow-oom alone makes
// Valkey treat a script as a writer and refuse it before it starts when a
// background save failed (MISCONF); no-writes keeps it running there too.
const readOnlyShebang = "#!lua flags=no-writes,allow-oom\n"

// isOOMError reports whether Valkey refused a script because maxmemory was
// reached with noeviction. The read paths retry only that error with the
// allow-oom variant; every other backend error stays a 503.
func isOOMError(err error) bool {
	if err == nil {
		return false
	}
	msg := err.Error()
	return strings.Contains(msg, "OOM command not allowed") || strings.Contains(msg, "out of memory")
}

// storedHelpersSrc holds the account of declared padded bytes (§9
// SEALBOX_MAX_STORED_BYTES): one string counter (KEYS[1]) and one sorted set
// (KEYS[2]) of members `<record key>:<reservation token>:<declared bytes>`
// scored by the moment the record dies. Only scripts of the {stored} slot
// include it.
//
// The expiry index is what lets the account reclaim a record whose physical
// TTL fired with no script running, and what heals a reserve whose record
// script never landed: every script that checks the cap reclaims the due
// entries first, and the janitor runs the same reclaim on its sweep.
const storedHelpersSrc = `
local storedCnt = KEYS[1]
local storedIdx = KEYS[2]

-- storedAmount reads back the declared bytes a member holds: always the last
-- field of the member, because the reclaim needs it without a second lookup.
local function storedAmount(member)
  return tonumber(string.match(member, ':(%d+)$')) or 0
end

-- counterSub subtracts amount and never lets the counter go below zero: a
-- member whose bytes were never counted (an entry an older instance wrote, a
-- member a skewed clock re-created) would otherwise leave a negative account,
-- which a cap check would read as free room.
local function counterSub(amount)
  if amount <= 0 then return end
  if redis.call('DECRBY', storedCnt, amount) < 0 then
    redis.call('SET', storedCnt, '0')
  end
end

-- reclaimStored frees one batch of due entries and returns how many it
-- removed. The batch keeps a single script short; the caller that checks the
-- cap reclaims one batch, and the janitor calls it again until it returns 0,
-- so a large expiry burst drains without any one script blocking the server.
local function reclaimStored(now)
  local due = redis.call('ZRANGEBYSCORE', storedIdx, '-inf', now, 'LIMIT', 0, 500)
  for i = 1, #due do
    local m = due[i]
    if redis.call('ZREM', storedIdx, m) == 1 then
      counterSub(storedAmount(m))
    end
  end
  return #due
end
`

// reserveStoredSrc counts the declared bytes of one reservation, and refuses
// it (0) when it does not fit, before the record exists. The entry carries the
// deadline the record dies at, so a reserve whose record script never lands (a
// crash, a lost reply) gives its bytes back on its own.
const reserveStoredSrc = storedHelpersSrc + `
-- KEYS[1]=stored counter KEYS[2]=stored expiry index
-- ARGV: nowMs cap member deadlineMs
-- Returns 1 when the bytes are counted or the member holds no bytes, 0 when
-- the cap refuses them (nothing counted, nothing written).
local now = tonumber(ARGV[1])
local cap = tonumber(ARGV[2])
local member = ARGV[3]
local amount = storedAmount(member)
local deadline = tonumber(ARGV[4])
reclaimStored(now)
if amount <= 0 then return 1 end
local used = tonumber(redis.call('GET', storedCnt) or '0')
if cap > 0 and used + amount > cap then return 0 end
redis.call('INCRBY', storedCnt, amount)
redis.call('ZADD', storedIdx, deadline, member)
return 1
`

// releaseStoredSrc gives the bytes of one reservation back. Only a member that
// was still there subtracts, so the paths that free the same reservation twice
// (an expiry the reclaim already collected and a burn, a lapse and the
// janitor) can never subtract twice.
const releaseStoredSrc = allowOOMShebang + storedHelpersSrc + `
-- KEYS[1]=stored counter KEYS[2]=stored expiry index
-- ARGV: member
-- Returns 1 when this call freed the entry, 0 when it was already gone.
if redis.call('ZREM', storedIdx, ARGV[1]) == 1 then
  counterSub(storedAmount(ARGV[1]))
  return 1
end
return 0
`

// rescoreStoredSrc moves the deadline of a reservation whose bytes stay
// counted, from the pending window (or the response reservation) to the
// record's expiry, and reports whether the account still holds it. ZSCORE
// before ZADD XX never re-creates an entry: a reservation whose entry the
// reclaim already freed has no bytes in the counter, and re-creating the
// member would let the reclaim subtract those bytes a second time. It does not
// read the count ZADD returns: with CH a retried call whose entry already sits
// at that deadline reports no change (0) and would look lost.
const rescoreStoredSrc = storedHelpersSrc + `
-- KEYS[1]=stored counter KEYS[2]=stored expiry index
-- ARGV: member deadlineMs
-- Returns 1 when the entry moved (or already sat at that deadline), 0 when
-- it was gone.
if not redis.call('ZSCORE', storedIdx, ARGV[1]) then return 0 end
redis.call('ZADD', storedIdx, 'XX', ARGV[2], ARGV[1])
return 1
`

// reclaimStoredSrc frees every entry of the stored-bytes expiry index whose
// deadline passed. It is the janitor's sweep: the reserve reclaims the same
// entries before it checks the cap, so a quiet instance only needs the sweep
// to make the count visible, never to make it correct.
const reclaimStoredSrc = allowOOMShebang + storedHelpersSrc + `
-- KEYS[1]=stored counter KEYS[2]=stored expiry index
-- ARGV: nowMs
-- Returns the number of entries this batch reclaimed, so the caller repeats
-- the script until it returns 0.
return reclaimStored(tonumber(ARGV[1]))
`

// reserveScriptSrc writes the record of a new secret, on the record's own
// slot. Its bytes are already counted by reserveStoredSrc, and sm carries the
// account member that gives them back (§9).
const reserveScriptSrc = nearlyFullHelperSrc + `
-- KEYS[1]=record
-- ARGV: now views expiryMs pendingMs maxFailed ch mh srv fileCount (fidB64 size)*
--       fileOrderStr declared storedMember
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
local declared = tonumber(ARGV[11 + 2 * fileCount])
local member = ARGV[12 + 2 * fileCount]

if nearlyFull(80) then return -4 end

redis.call('HSET', rec,
  'state', 'pending',
  'ch', ch, 'mh', mh,
  'srv', srv,
  'views', tostring(views), 'fails', '0', 'maxFailed', tostring(maxFailed),
  'createdAt', tostring(now), 'expiresAt', tostring(now + expiryMs),
  'pendingUntil', tostring(now + pendingMs),
  'completed', '0', 'fileCount', tostring(fileCount), 'uploadedCount', '0',
  'fileOrder', fileOrderStr, 'bytes', tostring(declared), 'sm', member)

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

const completeScriptSrc = nearlyFullHelperSrc + `
-- KEYS[1]=record KEYS[2]=receipt
-- ARGV: now creatorHash lookupHash readHash kdfJSON envB64 indexReady
-- Returns 1 when applied, 0 for ErrNotFound, -4 when the server is nearly full
-- and -3 when this call makes the record ready and the caller has not moved the
-- account entry yet (§6.1, §9).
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
local fileCount = tonumber(fields[9] or '0')
local uploadedCount = tonumber(fields[10] or '0')

-- Writes on dead records are rejected (live() semantics in mem.go, §6.1):
-- pending past pendingUntil is expired, and now >= expiresAt is expired.
if recState == 'pending' and now >= pendingUntil then return 0 end
if now >= expiresAt then return 0 end

if recState ~= 'pending' then return 0 end
if recCh ~= creatorHash then return 0 end

-- Asked only before the account entry moves: refusing after it would leave the
-- bytes counted until the expiry of a record that dies pending.
if ARGV[7] ~= '1' and nearlyFull(90) then return -4 end

-- Ready requires completed and every declared file uploaded (§3.1), and it
-- grows the record's life from the pending window to the expiry. The account
-- entry must sit at that later deadline before the record lives that long, so
-- a caller that has not moved it yet gets -3 and moves it first (§6.1, §9).
local readyNow = uploadedCount >= fileCount
if readyNow and ARGV[7] ~= '1' then return -3 end

redis.call('HSET', rec, 'lh', lookupHash, 'rh', readHash, 'kdf', kdf, 'env', env, 'completed', '1')

if readyNow then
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
-- ARGV: now creatorHash fileIdB64 indexReady
-- Returns 1 when applied, 0 for ErrNotFound and -3 when this call makes the
-- record ready and the caller has not moved the account entry yet.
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

if recCh ~= creatorHash then return 0 end

local field = 'f:' .. fileId
local val = redis.call('HGET', rec, field)
if val == false then return 0 end

local sep = string.find(val, ':')
local uploaded = string.sub(val, sep + 1)

-- A record that left pending takes no new upload, but a file it already
-- committed answers success: a retried upload of the same file must not look
-- like one whose blob was never committed, or the caller deletes the blob the
-- first upload wrote (§3.1 steps 4-5).
if recState ~= 'pending' then
  if recState == 'ready' and uploaded == '1' then return 1 end
  return 0
end
local plus = 0
if uploaded == '0' then plus = 1 end

-- Ready requires completed and every declared file uploaded (§3.1), and it
-- grows the record's life to the expiry: the account entry moves first
-- (§6.1, §9), so a caller that has not moved it gets -3.
local readyNow = completed == '1' and (uploadedCount + plus) >= fileCount
if readyNow and ARGV[4] ~= '1' then return -3 end

if uploaded == '0' then
  local size = string.sub(val, 1, sep - 1)
  redis.call('HSET', rec, field, size .. ':1')
  redis.call('HINCRBY', rec, 'uploadedCount', '1')
end

if readyNow then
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

// readScriptSrc consumes one view. When it deletes the record it reports the
// account member that gives the bytes back: the account lives in another slot,
// so the caller moves it with releaseStoredSrc (§9).
//
// Valkey holds one copy of the envelope. An envelope grant carries only its
// expiry and the lookup reads the record; the last view renames the record to
// the moved key, which costs no memory, strips it to what a grant returns and
// keeps it until the last grant dies.
//
// The normal script has no shebang, so at maxmemory it stops at its first
// memory-growing write (the envelope grant) before changing anything. The
// caller then runs the allow-oom variant built from the same source with the
// lean flag set: a non-last view writes no envelope grant (the record survives,
// so the reader can read again), and a last view frees more of the record than
// its grant takes.
const readScriptSrc = `
-- KEYS[1]=record KEYS[2]=receipt KEYS[3]=tombstone KEYS[4]=grantIndex
-- KEYS[5]=envelopeGrantKey (fresh) KEYS[6]=moved record
-- KEYS[7..6+fileCount]=fileGrantKeys (fresh)
-- KEYS[7+fileCount..#KEYS]=existing grant keys read from the grant index
-- ARGV: [1]=now [2]=readHash [3]=grantExpiryMs [4]=fileCount
--       [5]=envGrantHash [6..5+fileCount]=fileGrantHashes
--       [6+fileCount..5+2*fileCount]=fileIds
--       [6+2*fileCount]=lean ("1" only for the allow-oom fallback)
-- Returns -1 to retry, {} for ErrNotFound, or
-- {envB64, srvB64, viewsLeft, grantExpiryMs, fileOrder, freedMember}.
local rec = KEYS[1]
local rcpt = KEYS[2]
local tomb = KEYS[3]
local gidx = KEYS[4]
local now = tonumber(ARGV[1])
local readHash = ARGV[2]
local grantExpiryMs = tonumber(ARGV[3])
local fileCount = tonumber(ARGV[4])
local lean = ARGV[6 + 2 * fileCount] == '1'

local fields = redis.call('HMGET', rec,
  'state', 'rh', 'expiresAt', 'pendingUntil', 'views', 'fails', 'maxFailed', 'env', 'srv', 'fileOrder', 'sm')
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
local recMember = fields[11] or ''

-- Live: pending past pendingUntil is expired (§3.1, §6.1).
if recState == 'pending' and now >= pendingUntil then return {} end
if now >= expiresAt then return {} end
if recState ~= 'ready' then return {} end

if recRh ~= readHash then
  fails = fails + 1
  redis.call('HSET', rec, 'fails', tostring(fails))
  if maxFailed > 0 and fails >= maxFailed then
    -- Burn on the failed-attempt limit (§5). Delete the grants Go read from
    -- the grant index (KEYS[7+fileCount..]), not the fresh keys generated for
    -- this failed read, so an earlier successful read's grants die with the
    -- secret, exactly like the explicit burn (§6.1).
    local members = redis.call('SMEMBERS', gidx)
    if #members ~= (#KEYS - 6 - fileCount) then
      return -1
    end
    redis.call('DEL', rec)
    redis.call('DEL', tomb)
    for i = 7 + fileCount, #KEYS do
      redis.call('DEL', KEYS[i])
    end
    redis.call('DEL', gidx)
    -- The receipt is only updated if it still exists (§6.1).
    if redis.call('EXISTS', rcpt) == 1 then
      redis.call('HSET', rcpt, 'state', 'burned', 'burnedAt', tostring(now), 'viewsLeft', tostring(views))
    end
    -- Not found, and the record's bytes go back to the account (§9).
    return {'', '', '', '', '', recMember}
  end
  return {}
end

if views <= 0 then return {} end
views = views - 1
local lastView = views == 0

-- A non-last lean read creates no envelope grant: the record is still there
-- for a retry, and the returned grant answers the uniform not-found on re-fetch.
if (not lean) or lastView then
  -- Create the envelope grant (§6.1). It must stay the first write.
  redis.call('HSET', KEYS[5], 'expiresAt', tostring(grantExpiryMs))
  redis.call('PEXPIRE', KEYS[5], grantExpiryMs - now)
  redis.call('SADD', gidx, 'e:' .. ARGV[5])
end

-- Create one grant per declared file (§6.1).
for i = 1, fileCount do
  local fhash = ARGV[5 + i]
  local fileId = ARGV[5 + fileCount + i]
  redis.call('HSET', KEYS[6 + i], 'fileId', fileId, 'expiresAt', tostring(grantExpiryMs))
  redis.call('PEXPIRE', KEYS[6 + i], grantExpiryMs - now)
  redis.call('SADD', gidx, 'g:' .. fhash)
end

-- Spend the view (§6.1).
if lastView then
  -- The record is over, and its envelope and share stay under the moved key for
  -- every grant still alive. The newest grant is the last to expire. The key is
  -- indexed like a grant, so every burn deletes it.
  local moved = KEYS[6]
  redis.call('RENAME', rec, moved)
  for _, field in ipairs(redis.call('HKEYS', moved)) do
    if field ~= 'env' and field ~= 'srv' then redis.call('HDEL', moved, field) end
  end
  redis.call('HSET', moved, 'expiresAt', tostring(grantExpiryMs))
  redis.call('PEXPIRE', moved, grantExpiryMs - now)
  redis.call('SADD', gidx, 'e:last')
else
  redis.call('HSET', rec, 'views', tostring(views))
end
redis.call('PEXPIRE', gidx, grantExpiryMs - now)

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

local freed = ''
if views == 0 then
  -- Last view: keep a tombstone for the grant TTL. The declared bytes go back
  -- to the account, which the caller moves (§9).
  freed = recMember
  redis.call('SET', tomb, '1')
  redis.call('PEXPIRE', tomb, grantExpiryMs - now)
end
return {recEnv, recSrv, tostring(views), tostring(grantExpiryMs), recFileOrder or '', freed}
`

// readLeanScriptSrc is the same read script with the allow-oom shebang, run
// only after the normal script was refused at its first write under maxmemory.
const readLeanScriptSrc = allowOOMShebang + readScriptSrc

const burnScriptSrc = allowOOMShebang + `
-- KEYS[1]=record KEYS[2]=receipt KEYS[3]=tombstone KEYS[4]=grantIndex
-- KEYS[5..#KEYS]=every grant key the Go side read from the index, one per member
-- ARGV: now tokenHash
-- Returns {code, freedMember}: code 1 = burned, 0 = ErrNotFound, -1 = the
-- grant index changed and the caller retries. freedMember is the account entry
-- that gives the bytes back (§9), which the caller moves with releaseStoredSrc.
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
if #members ~= #KEYS - 4 then return {'-1', ''} end
for i = 1, #members do
  if redis.call('SISMEMBER', gidx, members[i]) == 0 then return {'-1', ''} end
end

local fields = redis.call('HMGET', rec, 'state', 'rh', 'mh', 'expiresAt', 'pendingUntil', 'views', 'sm')
local hasRecord = fields[1] ~= false
local freed = ''
if hasRecord then
  local recState = fields[1]
  local expiresAt = tonumber(fields[4])
  local pendingUntil = tonumber(fields[5] or '0')
  -- Live record: not expired, not past pending TTL (§6.1).
  local live = true
  if recState == 'pending' and now >= pendingUntil then live = false end
  if now >= expiresAt then live = false end
  if not live then
    -- The record is dead: its bytes were due, so return them if the account
    -- has not reclaimed them yet (§9).
    freed = fields[7] or ''
    redis.call('DEL', rec)
    hasRecord = false
  end
end

if hasRecord then
  -- Only the manage token (mh) burns (§5): the read token (rh) is derived from
  -- the link key and the password, so accepting it would turn DELETE into an
  -- uncounted password-guess oracle.
  if fields[3] ~= tokenHash then return {'0', ''} end
  -- burnLocked (§5): delete record, grants via the index, tombstone.
  freed = fields[7] or ''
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
  return {'1', freed}
end

-- No live record: receipt branch (§3.7, §6.1). Burn with the manage token
-- deletes grants and the tombstone; a manage burn after the last read keeps
-- state = read and sets burned_at.
local rfields = redis.call('HGETALL', rcpt)
if #rfields == 0 then return {'0', freed} end
local rcptMap = {}
for i = 1, #rfields, 2 do rcptMap[rfields[i]] = rfields[i + 1] end
local rcptExpires = tonumber(rcptMap.expiresAt)
if now >= rcptExpires then return {'0', freed} end
if rcptMap.mh ~= tokenHash then return {'0', freed} end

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
return {'1', freed}
`

const envelopeLookupSrc = readOnlyShebang + `
-- KEYS[1]=envelopeGrantKey KEYS[2]=record KEYS[3]=moved record
-- ARGV: now
-- Returns {} for ErrNotFound or {envB64, srvB64}. A live grant never outlives
-- the secret, so the envelope is in the record, or in the moved record once the
-- last view was read. A grant of an earlier version carries its own copy.
local gfields = redis.call('HGETALL', KEYS[1])
if #gfields == 0 then return {} end
local gmap = {}
for i = 1, #gfields, 2 do gmap[gfields[i]] = gfields[i + 1] end
local now = tonumber(ARGV[1])
local expiresAt = tonumber(gmap.expiresAt)
if now >= expiresAt then return {} end
if gmap.env then return {gmap.env, gmap.srv} end
for i = 2, 3 do
  local f = redis.call('HMGET', KEYS[i], 'env', 'srv')
  if f[1] and f[2] then return f end
end
return {}
`

const fileGrantLookupSrc = readOnlyShebang + `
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

const statusScriptSrc = readOnlyShebang + `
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

// fullGrantsSrc takes file grants from the budget of a full server: a fixed
// number per grant lifetime. The lean reads run past maxmemory and write one key
// per file, and a secret with many views and files can be read over and over, so
// without a bound one client could grow a full server until it is killed.
const fullGrantsSrc = allowOOMShebang + `
-- KEYS[1]=grants written on a full server in this window
-- ARGV: grants budget windowMs
-- Returns 1 when they fit (and counts them), 0 when they do not.
local used = tonumber(redis.call('GET', KEYS[1]) or '0')
if used + tonumber(ARGV[1]) > tonumber(ARGV[2]) then return 0 end
redis.call('INCRBY', KEYS[1], ARGV[1])
if used == 0 then redis.call('PEXPIRE', KEYS[1], ARGV[3]) end
return 1
`

// scriptSources is the body of every script that runs, keyed by the name the
// tests use. luaScript registers each one as it wraps it, so the one-slot rule
// of §6.1 is checked on exactly what the store executes.
var scriptSources = map[string]string{}

// luaScript wraps src for valkey-go and keeps its body for the tests.
func luaScript(name, src string) *valkey.Lua {
	scriptSources[name] = src
	return valkey.NewLuaScript(src)
}

var (
	reserveScript       = luaScript("reserve", reserveScriptSrc)
	completeScript      = luaScript("complete", completeScriptSrc)
	markUploadedScript  = luaScript("markUploaded", markUploadedScriptSrc)
	readScript          = luaScript("read", readScriptSrc)
	readLeanScript      = luaScript("readLean", readLeanScriptSrc)
	burnScript          = luaScript("burn", burnScriptSrc)
	envelopeLookup      = luaScript("envelopeLookup", envelopeLookupSrc)
	fileGrantLookup     = luaScript("fileGrantLookup", fileGrantLookupSrc)
	statusScript        = luaScript("status", statusScriptSrc)
	reserveStoredScript = luaScript("reserveStored", reserveStoredSrc)
	releaseStoredScript = luaScript("releaseStored", releaseStoredSrc)
	rescoreStoredScript = luaScript("rescoreStored", rescoreStoredSrc)
	reclaimStoredScript = luaScript("reclaimStored", reclaimStoredSrc)
	fullGrantsScript    = luaScript("fullGrants", fullGrantsSrc)
)
