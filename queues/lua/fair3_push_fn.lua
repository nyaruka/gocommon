-- Pushes a task, already framed with its ID, onto an owner's queue. Shared with scripts which push onto these queues
-- as part of doing something else, so that they can do it atomically.
local function fair3Push(queuedKey, queue0Key, queue1Key, owner, priority, task)
    -- we could just increment queued count but counting the queue sizes makes it self-correcting
    local queuedCount = 0
    if priority == 0 then
        queuedCount = redis.call("RPUSH", queue0Key, task) + redis.call("LLEN", queue1Key)
    else
        queuedCount = redis.call("RPUSH", queue1Key, task) + redis.call("LLEN", queue0Key)
    end

    redis.call("ZADD", queuedKey, queuedCount, owner)
end
