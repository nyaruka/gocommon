local queuedKey = KEYS[1]
local queue0Key = KEYS[3]
local queue1Key = KEYS[4]
local owner = ARGV[1]
local priority = tonumber(ARGV[2])
local task = ARGV[3]

fair3Push(queuedKey, queue0Key, queue1Key, owner, priority, task)
