package valkeylimit

import (
	"context"
	"fmt"
	"strconv"
	"time"

	"github.com/valkey-io/valkey-go"

	"github.com/crstian19/sealbox/internal/ratelimit"
)

// holdKey is the sorted set of live holders of one limiter key: members are
// "<holder>:<weight>" scored by the moment the hold runs out.
func holdKey(key string) string { return keyPrefix + key + ":holds" }

// holdScriptSrc takes or renews one hold. The check and the write are one
// script, so two replicas can never both take the last unit. It runs at
// maxmemory, because downloads of existing secrets take a hold too; a key
// exists only after the caller proved a token, holds at most limit members and
// lives one ttl.
const holdScriptSrc = allowOOMShebang + `
-- KEYS[1]=holders (sorted set, score = expiry in ms)
-- ARGV[1]=now ms ARGV[2]=holder ARGV[3]=weight ARGV[4]=limit ARGV[5]=ttl ms
local key = KEYS[1]
local now = tonumber(ARGV[1])
local holder = ARGV[2]
local weight = tonumber(ARGV[3])
local limit = tonumber(ARGV[4])
local ttl = tonumber(ARGV[5])

redis.call('ZREMRANGEBYSCORE', key, '-inf', now)
local others = 0
local oldest = nil
local mine = nil
local live = redis.call('ZRANGE', key, 0, -1, 'WITHSCORES')
for i = 1, #live, 2 do
  local name, units = string.match(live[i], '^(.*):(%d+)$')
  if name == holder then
    mine = live[i]
  else
    others = others + tonumber(units)
    if not oldest then oldest = tonumber(live[i + 1]) end
  end
end

if weight > limit or others > limit - weight then
  if not oldest then return {0, ttl} end
  return {0, oldest - now}
end

local member = holder .. ':' .. ARGV[3]
if mine and mine ~= member then redis.call('ZREM', key, mine) end
redis.call('ZADD', key, now + ttl, member)
local newest = redis.call('ZRANGE', key, -1, -1, 'WITHSCORES')
redis.call('PEXPIRE', key, math.max(1, tonumber(newest[2]) - now))
return {1, 0}
`

// drawScriptSrc moves one byte budget. It runs at maxmemory, because it meters
// downloads of existing secrets: one small key per live grant that is used.
const drawScriptSrc = allowOOMShebang + `
-- KEYS[1]=budget hash
-- ARGV[1]=now ms ARGV[2]=amount ARGV[3]=limit ARGV[4]=window ms
local key = KEYS[1]
local now = tonumber(ARGV[1])
local amount = tonumber(ARGV[2])
local limit = tonumber(ARGV[3])

local f = redis.call('HMGET', key, 'spent', 'r')
local spent = tonumber(f[1] or '0')
local reset = tonumber(f[2] or '0')
if now >= reset then
  -- What comes back after the window ended belongs to a budget that is gone.
  if amount <= 0 then return {1, 0} end
  spent = 0
  reset = now + tonumber(ARGV[4])
end
if amount > 0 and (amount > limit or spent > limit - amount) then
  return {0, reset - now}
end
redis.call('HSET', key, 'spent', string.format('%.0f', math.max(0, spent + amount)), 'r', string.format('%.0f', reset))
redis.call('PEXPIRE', key, math.max(1, reset - now))
return {1, 0}
`

const dropScriptSrc = allowOOMShebang + `
-- KEYS[1]=holders ARGV[1]=holder
-- Frees only the holder named: a transfer that outlived its hold must not free
-- the one that took its place.
local live = redis.call('ZRANGE', KEYS[1], 0, -1)
for i = 1, #live do
  if string.match(live[i], '^(.*):%d+$') == ARGV[1] then
    redis.call('ZREM', KEYS[1], live[i])
  end
end
return 1
`

var (
	holdScript = valkey.NewLuaScript(holdScriptSrc)
	dropScript = valkey.NewLuaScript(dropScriptSrc)
	drawScript = valkey.NewLuaScript(drawScriptSrc)
)

// Hold implements ratelimit.Limiter.
func (b *Backend) Hold(ctx context.Context, key, holder string, weight, limit int64, ttl time.Duration) (bool, time.Duration, error) {
	if weight <= 0 || limit <= 0 || ttl <= 0 {
		return false, 0, ratelimit.ErrBadLimit
	}
	if err := ctx.Err(); err != nil {
		return false, 0, err
	}
	return decision(holdScript.Exec(ctx, b.client, []string{holdKey(key)}, []string{
		b.now(),
		holder,
		strconv.FormatInt(weight, 10),
		strconv.FormatInt(limit, 10),
		strconv.FormatInt(ttlMillis(ttl), 10),
	}), "hold")
}

// Drop implements ratelimit.Limiter.
func (b *Backend) Drop(ctx context.Context, key, holder string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := dropScript.Exec(ctx, b.client, []string{holdKey(key)}, []string{holder}).Error(); err != nil {
		return fmt.Errorf("valkeylimit: drop: %w", err)
	}
	return nil
}

// Draw implements ratelimit.Limiter.
func (b *Backend) Draw(ctx context.Context, key string, amount, limit int64, window time.Duration) (bool, time.Duration, error) {
	if limit <= 0 || window <= 0 {
		return false, 0, ratelimit.ErrBadLimit
	}
	if err := ctx.Err(); err != nil {
		return false, 0, err
	}
	return decision(drawScript.Exec(ctx, b.client, []string{keyPrefix + key + ":budget"}, []string{
		b.now(),
		strconv.FormatInt(amount, 10),
		strconv.FormatInt(limit, 10),
		strconv.FormatInt(ttlMillis(window), 10),
	}), "draw")
}
