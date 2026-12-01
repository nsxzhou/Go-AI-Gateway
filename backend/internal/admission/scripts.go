package admission

import "github.com/redis/go-redis/v9"

const (
	// MaxSweepPerReserve bounds expired Reservation cleanup inside a single Lua invocation
	// so Redis never approaches lua-time-limit (5s).
	MaxSweepPerReserve = 32
)

// reserveLua performs atomic server-time lookup, bounded expired Reservation cleanup (<=32),
// lazy quota initialization / total_cap sync, integer-remainder TPM & RPM token bucket refill,
// and quota/rate-limit deduction in a single Redis round-trip.
//
// KEYS[1] = gw:quota:{tenant_id}
// KEYS[2] = gw:tpm:{tenant_id}
// KEYS[3] = gw:leases:exp:{tenant_id}
// KEYS[4] = gw:lease:{tenant_id}:{lease_id}
// KEYS[5] = gw:vkey_rl:{tenant_id}:{vkey_id}
//
// ARGV[1] = lease_id (UUID)
// ARGV[2] = reserved_tokens (int >= 0)
// ARGV[3] = lease_ttl_ms (int > 0)
// ARGV[4] = lease_pexpire_ms (int > 0)
// ARGV[5] = total_cap (-1 for unlimited, >= 0 for finite)
// ARGV[6] = snapshot_used (>= 0)
// ARGV[7] = tpm_limit (0 for unlimited, > 0 for cap)
// ARGV[8] = rpm_limit (0 for unlimited, > 0 for cap)
// ARGV[9] = lease_key_prefix ("gw:lease:{tenant_id}:")
const reserveLua = `
local quotaKey = KEYS[1]
local tpmKey   = KEYS[2]
local expKey   = KEYS[3]
local leaseKey = KEYS[4]
local vkeyKey  = KEYS[5]

local lease_id         = ARGV[1]
local reserved         = tonumber(ARGV[2])
local lease_ttl_ms     = tonumber(ARGV[3])
local lease_pexpire_ms = tonumber(ARGV[4])
local arg_total_cap    = tonumber(ARGV[5])
local arg_snap_used    = tonumber(ARGV[6])
local tpm_limit        = tonumber(ARGV[7])
local rpm_limit        = tonumber(ARGV[8])
local lease_prefix     = ARGV[9]

local t = redis.call('TIME')
local now_ms = tonumber(t[1]) * 1000 + math.floor(tonumber(t[2]) / 1000)

-- 1. Bounded sweep of expired Reservations (LIMIT 0 32).
-- ZSET member format is "<lease_id>:<reserved_tokens>" so refunds stay lossless even if leaseKey TTL fired.
local expired = redis.call('ZRANGEBYSCORE', expKey, '-inf', now_ms, 'LIMIT', 0, 32)
local swept_count = #expired
local swept_tokens = 0
if swept_count > 0 then
    for i = 1, swept_count do
        local member = expired[i]
        local sep = string.find(member, ':', 1, true)
        if sep ~= nil then
            local exp_lid = string.sub(member, 1, sep - 1)
            local exp_tok = tonumber(string.sub(member, sep + 1)) or 0
            swept_tokens = swept_tokens + exp_tok
            redis.call('DEL', lease_prefix .. exp_lid)
        end
        redis.call('ZREM', expKey, member)
    end
end

-- 2. Lazy-init or sync gw:quota:{tenant_id} only on key absence or total_cap change.
local quota_exists = redis.call('EXISTS', quotaKey) == 1
local total_cap = arg_total_cap
local remaining = 0
local active_reserved = 0
local quota_dirty = false

if not quota_exists then
    if total_cap >= 0 then
        remaining = math.max(0, total_cap - arg_snap_used)
    end
    quota_dirty = true
else
    local qv = redis.call('HMGET', quotaKey, 'remaining', 'total_cap', 'active_reserved')
    remaining = tonumber(qv[1]) or 0
    local stored_cap = tonumber(qv[2])
    if stored_cap == nil then
        stored_cap = -1
    end
    active_reserved = tonumber(qv[3]) or 0

    if swept_tokens > 0 then
        active_reserved = math.max(0, active_reserved - swept_tokens)
        if stored_cap >= 0 then
            remaining = math.min(stored_cap, math.max(0, remaining + swept_tokens))
        end
        quota_dirty = true
    end

    if stored_cap ~= arg_total_cap then
        if arg_total_cap < 0 then
            total_cap = -1
            remaining = 0
        elseif stored_cap < 0 then
            total_cap = arg_total_cap
            remaining = math.max(0, arg_total_cap - arg_snap_used - active_reserved)
        else
            total_cap = arg_total_cap
            remaining = math.max(0, remaining + (arg_total_cap - stored_cap))
        end
        quota_dirty = true
    else
        total_cap = stored_cap
    end
end

if quota_dirty then
    redis.call('HSET', quotaKey, 'remaining', remaining, 'total_cap', total_cap, 'active_reserved', active_reserved)
end

-- 3. Pure-integer token bucket refill helper with remainder accumulation (zero drift, <= 2^53 safe).
local function refill_bucket(key, limit)
    if limit <= 0 then
        return 0, 0, 0, false
    end
    local vals = redis.call('HMGET', key, 'tokens', 'last_refill_ms', 'rem')
    local tokens = tonumber(vals[1])
    local last_ms = tonumber(vals[2])
    local rem = tonumber(vals[3]) or 0
    if tokens == nil or last_ms == nil then
        return limit, now_ms, 0, true
    end
    if now_ms <= last_ms then
        if tokens > limit then
            tokens = limit
            return tokens, last_ms, rem, true
        end
        return tokens, last_ms, rem, false
    end
    local elapsed = now_ms - last_ms
    if elapsed > 60000 then
        elapsed = 60000
    end
    local num = elapsed * limit + rem
    local added = math.floor(num / 60000)
    local new_rem = num % 60000
    local new_tokens = tokens + added
    if new_tokens >= limit then
        new_tokens = limit
        new_rem = 0
    end
    return new_tokens, now_ms, new_rem, true
end

local tpm_tokens, tpm_ms, tpm_rem, tpm_dirty = refill_bucket(tpmKey, tpm_limit)
local rpm_tokens, rpm_ms, rpm_rem, rpm_dirty = refill_bucket(vkeyKey, rpm_limit)

-- 4. Atomic admission checks before mutating balances.
if total_cap >= 0 and remaining < reserved then
    if tpm_dirty then
        redis.call('HSET', tpmKey, 'tokens', tpm_tokens, 'last_refill_ms', tpm_ms, 'rem', tpm_rem)
    end
    local retry_after = 60
    local earliest = redis.call('ZRANGE', expKey, 0, 0, 'WITHSCORES')
    if #earliest >= 2 then
        local exp_ms = tonumber(earliest[2])
        local diff_sec = math.ceil((exp_ms - now_ms) / 1000)
        local max_sec = math.max(1, math.ceil(lease_ttl_ms / 1000))
        if diff_sec < 1 then
            diff_sec = 1
        elseif diff_sec > max_sec then
            diff_sec = max_sec
        end
        retry_after = diff_sec
    end
    return {0, 'quota_exceeded', retry_after, swept_count}
end

if tpm_limit > 0 and tpm_tokens < reserved then
    if tpm_dirty then
        redis.call('HSET', tpmKey, 'tokens', tpm_tokens, 'last_refill_ms', tpm_ms, 'rem', tpm_rem)
    end
    local deficit = reserved - tpm_tokens
    local retry_after = math.ceil((deficit * 60) / tpm_limit)
    if retry_after < 1 then
        retry_after = 1
    end
    return {0, 'rate_limit_exceeded_tpm', retry_after, swept_count}
end

if rpm_limit > 0 and rpm_tokens < 1 then
    if tpm_dirty then
        redis.call('HSET', tpmKey, 'tokens', tpm_tokens, 'last_refill_ms', tpm_ms, 'rem', tpm_rem)
    end
    if rpm_dirty then
        redis.call('HSET', vkeyKey, 'tokens', rpm_tokens, 'last_refill_ms', rpm_ms, 'rem', rpm_rem)
    end
    local retry_after = math.ceil(60 / rpm_limit)
    if retry_after < 1 then
        retry_after = 1
    end
    return {0, 'rate_limit_exceeded_rpm', retry_after, swept_count}
end

-- 5. All checks passed: deduct quota, TPM, RPM and persist Reservation lease.
local track_lease = (total_cap >= 0 or tpm_limit > 0) and 1 or 0
if track_lease == 1 then
    if total_cap >= 0 then
        remaining = remaining - reserved
    end
    active_reserved = active_reserved + reserved
    redis.call('HSET', quotaKey, 'remaining', remaining, 'total_cap', total_cap, 'active_reserved', active_reserved)

    local exp_at_ms = now_ms + lease_ttl_ms
    redis.call('HSET', leaseKey, 'reserved_tokens', reserved, 'expire_at_ms', exp_at_ms)
    redis.call('PEXPIRE', leaseKey, lease_pexpire_ms)
    redis.call('ZADD', expKey, exp_at_ms, lease_id .. ':' .. tostring(reserved))
end

if tpm_limit > 0 then
    tpm_tokens = tpm_tokens - reserved
    redis.call('HSET', tpmKey, 'tokens', tpm_tokens, 'last_refill_ms', tpm_ms, 'rem', tpm_rem)
end

if rpm_limit > 0 then
    rpm_tokens = rpm_tokens - 1
    redis.call('HSET', vkeyKey, 'tokens', rpm_tokens, 'last_refill_ms', rpm_ms, 'rem', rpm_rem)
end

return {1, 'allowed', track_lease, swept_count}
`

// commitLua settles an active Reservation against actual_total_tokens.
// Positive delta (reserved > actual) refunds both gw:quota and gw:tpm (capped at tpm_limit).
// Negative delta (actual > reserved) deducts excess down to floor 0.
// Already swept or missing leases return {0, "expired_or_missing"} idempotently.
//
// KEYS[1] = gw:quota:{tenant_id}
// KEYS[2] = gw:tpm:{tenant_id}
// KEYS[3] = gw:leases:exp:{tenant_id}
// KEYS[4] = gw:lease:{tenant_id}:{lease_id}
//
// ARGV[1] = lease_id
// ARGV[2] = actual_total_tokens (>= 0)
// ARGV[3] = tpm_limit (0 for unlimited, > 0 for cap)
const commitLua = `
local quotaKey = KEYS[1]
local tpmKey   = KEYS[2]
local expKey   = KEYS[3]
local leaseKey = KEYS[4]

local lease_id = ARGV[1]
local actual   = tonumber(ARGV[2])
local tpm_limit = tonumber(ARGV[3]) or 0

local reserved = tonumber(redis.call('HGET', leaseKey, 'reserved_tokens'))
if reserved == nil then
    return {0, 'expired_or_missing'}
end

redis.call('DEL', leaseKey)
redis.call('ZREM', expKey, lease_id .. ':' .. tostring(reserved))

local delta = reserved - actual

if redis.call('EXISTS', quotaKey) == 1 then
    local qv = redis.call('HMGET', quotaKey, 'remaining', 'total_cap', 'active_reserved')
    local remaining = tonumber(qv[1]) or 0
    local total_cap = tonumber(qv[2])
    if total_cap == nil then
        total_cap = -1
    end
    local active_reserved = math.max(0, (tonumber(qv[3]) or 0) - reserved)
    if total_cap >= 0 then
        remaining = math.min(total_cap, math.max(0, remaining + delta))
    end
    redis.call('HSET', quotaKey, 'remaining', remaining, 'total_cap', total_cap, 'active_reserved', active_reserved)
end

if tpm_limit > 0 and redis.call('EXISTS', tpmKey) == 1 then
    local cur_tpm = tonumber(redis.call('HGET', tpmKey, 'tokens'))
    if cur_tpm ~= nil then
        local next_tpm = cur_tpm + delta
        if next_tpm < 0 then
            next_tpm = 0
        elseif next_tpm > tpm_limit then
            next_tpm = tpm_limit
        end
        redis.call('HSET', tpmKey, 'tokens', next_tpm)
    end
end

return {1, 'committed'}
`

var (
	reserveScript = redis.NewScript(reserveLua)
	commitScript  = redis.NewScript(commitLua)
)
