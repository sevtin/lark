-- KEYS: state, lock. ARGV: random token, lock TTL (ms), count, threshold, force.
-- All result fields are strings for straightforward Go decoding.
-- Result: {'0'}=busy/unneeded, {'1', server ID, epoch}=owned and needs refill.
local run_id = string.match(redis.call('INFO', 'server'), 'run_id:([0-9a-f]+)')
if not run_id then return redis.error_reply('Redis run_id unavailable') end
if redis.call('EXISTS', KEYS[1]) == 1 and redis.call('HGET', KEYS[1], 'server_id') ~= run_id then
    redis.call('DEL', KEYS[1], KEYS[2])
end
local lock = redis.call('GET', KEYS[2])
if lock and string.sub(lock, -40) ~= run_id then
    redis.call('DEL', KEYS[2])
end
-- Decide from the same atomic snapshot used to acquire the refill lock.
local epoch = redis.call('HGET', KEYS[1], 'epoch') or ''
if redis.call('HGET', KEYS[1], 'next_start') then return {'0'} end
if epoch ~= '' and ARGV[5] ~= '1' then
    local remaining = tonumber(redis.call('HGET', KEYS[1], 'last'))
        - tonumber(redis.call('HGET', KEYS[1], 'curr'))
    if remaining > tonumber(ARGV[4]) and remaining >= tonumber(ARGV[3]) then
        return {'0'}
    end
end
if not redis.call('SET', KEYS[2], ARGV[1] .. ':' .. run_id, 'NX', 'PX', ARGV[2]) then
    return {'0'}
end
return {'1', run_id, epoch}
