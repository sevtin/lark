-- KEYS: shared state, refill lock. ARGV: count, prefetch threshold, optional floor.
-- Result: status (0=allocated, 1=refill), previous seq, last seq, prefetch.
local key = KEYS[1]
local n = tonumber(ARGV[1])
local threshold = tonumber(ARGV[2])
-- Check the executing server, never an ID cached by the Go process.
local run_id = string.match(redis.call('INFO', 'server'), 'run_id:([0-9a-f]+)')
if not run_id then return redis.error_reply('Redis run_id unavailable') end
local state = redis.call('HMGET', key, 'server_id', 'curr', 'last', 'next_start', 'next_end')
if state[1] ~= run_id and redis.call('EXISTS', key) == 1 then
    -- Includes legacy state and snapshots restored by a new Redis process.
    redis.call('DEL', key, KEYS[2])
    return {1, 0, 0, 0}
end
local curr = tonumber(state[2])
if not curr then return {1, 0, 0, 0} end
-- Status queries validate identity without rewriting healthy counters/AOF.
if n == 0 then return {0, curr, curr, 0} end
local last = tonumber(state[3])
local standby = state[4]
local switched = false
local floor = tonumber(ARGV[3]) or 0
if floor > curr then
    -- Only skip numbers already durably reserved. A floor beyond both cached
    -- segments is carried to the next MySQL reservation, never invented in Redis.
    curr = math.min(floor, last)
    if curr == last and standby then
        local next_start = tonumber(standby)
        local next_end = tonumber(state[5])
        if floor >= next_start then
            curr = math.min(floor, next_end)
            last = next_end
            redis.call('HDEL', key, 'next_start', 'next_end')
            standby = false
        end
    end
    redis.call('HSET', key, 'curr', string.format('%.0f', curr),
        'last', string.format('%.0f', last))
end

if curr + n > last then
    local next_start = tonumber(standby)
    local next_end = tonumber(state[5])
    if not next_start then
        if last == 9007199254740991 then return {2, 0, 0, 0} end
        return {1, 0, 0, 0}
    end
    if next_start == last + 1 then
        -- Adjacent blocks: keep the unused tail, even for a crossing batch.
        last = next_end
    else
        -- A failed refill may have burned a MySQL block. Never reissue it.
        curr = next_start - 1
        last = next_end
    end
    if curr + n > last then
        if last == 9007199254740991 then return {2, 0, 0, 0} end
        return {1, 0, 0, 0}
    end
    redis.call('HDEL', key, 'next_start', 'next_end')
    standby = false
    switched = true
end

local base = curr
curr = curr + n
-- Format explicitly: Lua tostring may use scientific notation for large seqs.
if switched then
    redis.call('HSET', key, 'curr', string.format('%.0f', curr),
        'last', string.format('%.0f', last))
else
    redis.call('HSET', key, 'curr', string.format('%.0f', curr))
end
local prefetch = 0
if last < 9007199254740991 and last - curr <= threshold and not standby then
    prefetch = 1
end
return {0, base, curr, prefetch}
