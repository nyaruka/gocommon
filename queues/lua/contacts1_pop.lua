local contactKey = KEYS[1]
local stateKey = KEYS[2]
local nudgeTTL = ARGV[1]

local task = redis.call("LPOP", contactKey)
local nudged = redis.call("GET", stateKey) == "nudged"

if task then
    -- the drain is still going, so keep its nudge pending
    if nudged then
        redis.call("PEXPIRE", stateKey, nudgeTTL)
    end
    return task
end

-- queue is drained so release its nudge, so that the next push nudges again
if nudged then
    redis.call("DEL", stateKey)
end

return false
