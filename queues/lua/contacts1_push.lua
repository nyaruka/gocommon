local contactKey = KEYS[1]
local stateKey = KEYS[2]
local queuedKey = KEYS[3]
local queue0Key = KEYS[5]
local queue1Key = KEYS[6]
local task = ARGV[1]
local front = ARGV[2] == "1"
local nudgeTTL = ARGV[3]
local owner = ARGV[4]
local priority = tonumber(ARGV[5])
local nudge = ARGV[6]

if front then
    redis.call("LPUSH", contactKey, task)
else
    redis.call("RPUSH", contactKey, task)
end

-- only nudge if the contact has no state, i.e. no nudge is already pending
if redis.call("SET", stateKey, "nudged", "NX", "PX", nudgeTTL) then
    fair3Push(queuedKey, queue0Key, queue1Key, owner, priority, nudge)
    return 1
end

return 0
