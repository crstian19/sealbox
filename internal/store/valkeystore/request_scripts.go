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

const readResponseScriptSrc = `
-- KEYS[1]=request record
-- ARGV: nowMs readHashHex
-- Returns {} for ErrNotFound or {envelopeB64}.
local rec = KEYS[1]
local now = tonumber(ARGV[1])

local f = redis.call('HMGET', rec, 'state', 'rh', 'expiresAt', 'env')
if f[1] == false then return {} end
if now >= tonumber(f[3] or '0') then return {} end
if f[1] ~= 'answered' then return {} end
if f[2] ~= ARGV[2] then return {} end

-- One view: return the envelope and delete the record in the same step, so
-- two concurrent readers cannot both win (§4.3).
redis.call('DEL', rec)
return {f[4]}
`

var (
	reserveRequestScript  = valkey.NewLuaScript(reserveRequestScriptSrc)
	completeRequestScript = valkey.NewLuaScript(completeRequestScriptSrc)
	respondRequestScript  = valkey.NewLuaScript(respondRequestScriptSrc)
	readResponseScript    = valkey.NewLuaScript(readResponseScriptSrc)
)
