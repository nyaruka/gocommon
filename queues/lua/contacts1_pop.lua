local contactKey = KEYS[1]
local stateKey = KEYS[2]

local task = redis.call("LPOP", contactKey)
if task then
    return task
end

-- queue is drained so release its nudge, so that the next push nudges again
if redis.call("GET", stateKey) == "nudged" then
    redis.call("DEL", stateKey)
end

return false
