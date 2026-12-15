package valkeylimit

import "github.com/valkey-io/valkey-go"

// Every operation is one Lua script, so a counter is never read in Go and
// written back: checking a limit and taking from it are one step, whatever the
// number of replicas.
//
// Script protocol: {1, 0} when the call is counted or allowed, {0, retryMs}
// when it is over the limit and nothing was counted. Where a script needs the
// time it is ARGV[1], epoch milliseconds from the injected clock: the scripts
// never read the server clock for logic. TTLs are relative (PEXPIRE), so a
// clock in the past cannot delete a key. No script builds key names in Lua:
// every key comes through KEYS. Byte amounts stay below 2^53, so Lua doubles
// hold them exactly.

// allowOOMShebang lets a script run while Valkey is at maxmemory with
// noeviction. Only the scripts of read-side buckets carry it: a full store
// must still count reads, failed attempts and meta/status requests, while the
// create-side counters keep refusing writes with the uniform 503. Growth under
// this flag has no limit but the container's, so every script that carries it
// must free memory or be bounded by its caller. Valkey and
// Redis OSS have parsed script flags since 7.0.
const allowOOMShebang = "#!lua flags=allow-oom\n"

// readOnlyShebang is for the script that never writes: no-writes also keeps it
// running after a failed background save (MISCONF), which allow-oom alone does
// not.
const readOnlyShebang = "#!lua flags=no-writes,allow-oom\n"

const windowScriptSrc = `
-- KEYS[1]=window hash
-- ARGV[1]=now ms ARGV[2]=window ms ARGV[3]=mode (allow|hit|spend)
--      ARGV[4]=limit ARGV[5]=amount (bytes, spend only)
-- Allow, Hit and Spend share one hash and one window, like MemLimiter.
local key = KEYS[1]
local now = tonumber(ARGV[1])
local windowMs = tonumber(ARGV[2])
local mode = ARGV[3]
local limit = tonumber(ARGV[4])
local amount = tonumber(ARGV[5])

local f = redis.call('HMGET', key, 'n', 'r', 'spent')
local n = tonumber(f[1] or '0')
local reset = tonumber(f[2] or '0')
local spent = tonumber(f[3] or '0')

-- A window that has run out starts again on this call. The key expires at the
-- same instant, so the reset and the TTL always agree.
local fresh = false
if now >= reset then
  n = 0
  spent = 0
  reset = now + windowMs
  fresh = true
end

local ttl = reset - now
if ttl < 1 then ttl = 1 end

if mode == 'allow' then
  if n >= limit then return {0, ttl} end
  n = n + 1
elseif mode == 'hit' then
  n = n + 1
else
  -- A refused spend costs nothing: the budget only moves when it fits. It
  -- still starts the window it was refused in, like MemLimiter, so the reset
  -- does not move to the first spend that fits.
  if amount > limit or spent > limit - amount then
    if fresh then
      redis.call('HSET', key, 'n', tostring(n), 'r', tostring(reset), 'spent', tostring(spent))
      redis.call('PEXPIRE', key, ttl)
    end
    return {0, ttl}
  end
  spent = spent + amount
end

redis.call('HSET', key, 'n', tostring(n), 'r', tostring(reset), 'spent', tostring(spent))
redis.call('PEXPIRE', key, ttl)
return {1, 0}
`

// readWindowScriptSrc is the window script of read-side buckets, allowed to run
// at maxmemory. It can create a key there, so Backend.readWindow only runs it
// inside a fixed budget.
const readWindowScriptSrc = allowOOMShebang + windowScriptSrc

// knownWindowScriptSrc counts at maxmemory only on a key that already exists,
// so it never grows the keyspace. It answers {-1, 0} for an unknown key.
const knownWindowScriptSrc = allowOOMShebang + `
if redis.call('EXISTS', KEYS[1]) == 0 then return {-1, 0} end
` + windowScriptSrc

const peekScriptSrc = readOnlyShebang + `
-- KEYS[1]=window hash
-- ARGV[1]=now ms ARGV[2]=limit
-- Never writes and never counts: an unknown, expired or under-limit key is
-- allowed. Failed reads peek the per-(id, IP) counter before the store call
-- and hit both counters only when the read fails; the per-id ceiling is
-- peeked after the hit (§9).
local f = redis.call('HMGET', KEYS[1], 'n', 'r')
if not f[1] then return {1, 0} end
local reset = tonumber(f[2] or '0')
if tonumber(ARGV[1]) >= reset then return {1, 0} end
if tonumber(f[1]) < tonumber(ARGV[2]) then return {1, 0} end
return {0, reset - tonumber(ARGV[1])}
`

const acquireScriptSrc = `
-- KEYS[1]=slot set (sorted set, score = slot expiry in ms)
-- ARGV[1]=now ms ARGV[2]=limit ARGV[3]=ttl ms ARGV[4]=unique slot member
-- A slot counts while its expiry is in the future, like MemLimiter; the
-- retry-after is the oldest live slot, the first one that frees up.
local key = KEYS[1]
local now = tonumber(ARGV[1])
local limit = tonumber(ARGV[2])
local ttl = tonumber(ARGV[3])

redis.call('ZREMRANGEBYSCORE', key, '-inf', now)
if redis.call('ZCARD', key) >= limit then
  local oldest = redis.call('ZRANGE', key, 0, 0, 'WITHSCORES')
  return {0, tonumber(oldest[2]) - now}
end

redis.call('ZADD', key, now + ttl, ARGV[4])

-- Live as long as the slot that expires last, then disappear: an idle key
-- costs nothing and a flood of distinct keys cannot fill Valkey.
local newest = redis.call('ZRANGE', key, -1, -1, 'WITHSCORES')
local expire = tonumber(newest[2]) - now
if expire < 1 then expire = 1 end
redis.call('PEXPIRE', key, expire)
return {1, 0}
`

const releaseScriptSrc = allowOOMShebang + `
-- KEYS[1]=slot set
-- Frees the oldest slot, live or not, like MemLimiter. An unknown key is a
-- no-op, so a release after an expiry cannot fail.
local oldest = redis.call('ZRANGE', KEYS[1], 0, 0)
if #oldest == 0 then return 0 end
redis.call('ZREM', KEYS[1], oldest[1])
return 1
`

var (
	// windowScript counts one call or spends bytes; it is refused under OOM.
	windowScript = valkey.NewLuaScript(windowScriptSrc)
	// readWindowScript and knownWindowScript are the same window for read-side
	// buckets on a full server (Backend.readWindow).
	readWindowScript  = valkey.NewLuaScript(readWindowScriptSrc)
	knownWindowScript = valkey.NewLuaScript(knownWindowScriptSrc)
	// peekScript only reads the window. It still runs as a script, so a Peek
	// never sees a half-applied check. It is used only on the read path.
	peekScript    = valkey.NewLuaScript(peekScriptSrc)
	acquireScript = valkey.NewLuaScript(acquireScriptSrc)
	releaseScript = valkey.NewLuaScript(releaseScriptSrc)
)
