-- KEYS: state, refill lock (same Redis Cluster hash slot).
-- ARGV: lock value (token:server ID), expected epoch, start, end, server ID.
-- A late publisher cannot overwrite another refill or a recreated state.
local run_id = string.match(redis.call('INFO', 'server'), 'run_id:([0-9a-f]+)')
if not run_id then return redis.error_reply('Redis run_id unavailable') end
-- Reject pre-restart publishers even when their locks were persisted.
if run_id ~= ARGV[5] or redis.call('GET', KEYS[2]) ~= ARGV[1] then return 0 end
local epoch = redis.call('HGET', KEYS[1], 'epoch') or ''
if epoch ~= ARGV[2] then return 0 end
if epoch ~= '' and redis.call('HGET', KEYS[1], 'server_id') ~= run_id then return 0 end
if epoch == '' then
    redis.call('HSET', KEYS[1], 'epoch', ARGV[1], 'server_id', run_id,
        'curr', string.format('%.0f', tonumber(ARGV[3]) - 1), 'last', ARGV[4])
elseif not redis.call('HGET', KEYS[1], 'next_start') then
    if tonumber(ARGV[3]) <= tonumber(redis.call('HGET', KEYS[1], 'last')) then
        return redis.error_reply('overlapping segment')
    end
    redis.call('HSET', KEYS[1], 'next_start', ARGV[3], 'next_end', ARGV[4])
else
    return 0
end
redis.call('DEL', KEYS[2])
return 1
