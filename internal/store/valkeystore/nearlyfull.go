package valkeystore

// nearlyFullHelperSrc defines nearlyFull(percent), which every script that adds
// a record or an envelope asks before its first write. New content stops at 80%
// of maxmemory, and what was already accepted, a reservation whose files may be
// uploaded by now, can still finish up to 90%. The rest stays free for limiter
// counters and grants, so reads keep their normal path however many secrets are
// created.
//
// It measures the memory in use instead of adding up envelopes: a short secret
// takes several times its envelope in keys and fields, so a count of envelope
// bytes would let short ones fill the server. It reads the node that runs the
// script, which on a cluster is the one that will hold the record. There is no
// threshold on a server without maxmemory, on one whose ACL blocks INFO, and on
// one that evicts (SEALBOX_VALKEY_ALLOW_EVICTION), which sits near its maxmemory
// and makes room by itself.
const nearlyFullHelperSrc = `
local function nearlyFull(percent)
  local info = redis.pcall('INFO', 'memory')
  if type(info) ~= 'string' then return false end
  if not string.find(info, 'maxmemory_policy:noeviction', 1, true) then return false end
  local used = tonumber(string.match(info, 'used_memory:(%d+)'))
  local max = tonumber(string.match(info, '\nmaxmemory:(%d+)'))
  return used ~= nil and max ~= nil and max > 0 and used * 100 > max * percent
end
`

// scriptNearlyFull is what those scripts return when they refuse. It maps to
// store.ErrFull, the uniform 503 a full server gives: it says nothing about the
// client, so it is not the 429 of a quota. A script that takes a token checks it
// first, so the answer confirms no id.
const scriptNearlyFull int64 = -4
