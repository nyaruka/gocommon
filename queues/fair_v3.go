package queues

import (
	"bytes"
	"context"
	_ "embed"
	"fmt"
	"time"

	valkey "github.com/gomodule/redigo/redis"
)

// FairV3 implements a fair queue where tasks are distributed evenly across owners, each of which can only have a
// limited number of active tasks at a time. A popped task holds one of its owner's active slots under a lease until the
// consumer marks it done, extending the lease for as long as it's working on it. If the consumer dies without marking
// it done, the lease expires and the slot is released by a later pop, so owners can't be starved of slots by tasks
// which will never complete. The task itself is lost.
//
// Consumers which pop without leases and mark tasks done by owner, i.e. FairV2 from earlier versions of this package,
// may share the same queue, so owners' active counts may include slots held without leases. Reconcile corrects these
// once no such consumers remain.
//
// A queue with base key "foo" and owners "owner1" and "owner2" will have the following keys:
//   - {foo}:queued - set of owners scored by number of queued tasks
//   - {foo}:active - set of owners scored by number of active tasks
//   - {foo}:paused - set of paused owners
//   - {foo}:leases - hash of leased task IDs to their owners
//   - {foo}:expires - set of leased task IDs scored by lease expiry time (millis)
//   - {foo}:temp - used internally
//   - {foo}:o:owner1/0 - e.g. list of tasks for owner1 with priority 0 (low)
//   - {foo}:o:owner1/1 - e.g. list of tasks for owner1 with priority 1 (high)
//   - {foo}:o:owner2/0 - e.g. list of tasks for owner2 with priority 0 (low)
//   - {foo}:o:owner2/1 - e.g. list of tasks for owner2 with priority 1 (high)
//
// Note: it would be nice if owner queues could use distict hash tags and so live on different nodes in a cluster, but
// our push and pop scripts require atomic changes to the queued/active sets and the task lists.
type FairV3 struct {
	keyBase           string
	maxActivePerOwner int           // max number of active tasks per owner
	lease             time.Duration // how long a popped task holds its owner's slot unless marked done
}

// NewFairV3 creates a new fair queue with the given key base.
func NewFairV3(keyBase string, maxActivePerOwner int, lease time.Duration) *FairV3 {
	return &FairV3{keyBase: keyBase, maxActivePerOwner: maxActivePerOwner, lease: lease}
}

// ExpiredLease is a task whose lease expired and had its owner's slot released
type ExpiredLease struct {
	ID    TaskID
	Owner OwnerID
}

// ActiveChange is a correction made by Reconcile to an owner's active count
type ActiveChange struct {
	Owner    OwnerID
	Old, New int
}

//go:embed lua/fair3_push_fn.lua
var luaFair3PushFn string

//go:embed lua/fair3_push.lua
var luaFair3Push string
var scriptFair3Push = valkey.NewScript(4, luaFair3PushFn+luaFair3Push)

// Push adds the passed in task to our queue for execution
func (q *FairV3) Push(ctx context.Context, vc valkey.Conn, owner OwnerID, priority bool, task []byte) (TaskID, error) {
	id, payload := frameTask(task)
	queueKeys := q.queueKeys(owner)

	_, err := scriptFair3Push.DoContext(ctx, vc, q.queuedKey(), q.activeKey(), queueKeys[0], queueKeys[1], owner, priority, payload)
	if err != nil {
		return "", fmt.Errorf("error pushing task for owner %s: %w", owner, err)
	}
	return id, nil
}

// frameTask assigns a new ID to the given task and prepends it
func frameTask(task []byte) (TaskID, []byte) {
	id := newTaskID()

	var payload bytes.Buffer
	payload.WriteString(string(id))
	payload.WriteByte('|')
	payload.Write(task)

	return id, payload.Bytes()
}

//go:embed lua/fair3_pop.lua
var luaFair3Pop string
var scriptFair3Pop = valkey.NewScript(6, luaFair3Pop)

// max number of expired leases released by each pop
const reapLimit = 100

// Pop pops the next task off our queue, returning an empty ID if there are no tasks available. It also returns any
// expired leases it released.
func (q *FairV3) Pop(ctx context.Context, vc valkey.Conn) (TaskID, OwnerID, []byte, []ExpiredLease, error) {
	var expired []ExpiredLease

	for {
		vals, err := valkey.Values(scriptFair3Pop.DoContext(ctx, vc,
			q.queuedKey(), q.activeKey(), q.pausedKey(), q.tempKey(), q.leasesKey(), q.expiresKey(),
			q.keyBase, q.maxActivePerOwner, q.lease.Milliseconds(), reapLimit,
		))
		if err != nil {
			return "", "", nil, expired, fmt.Errorf("error popping task: %w", err)
		}

		var status, id, owner string
		var task []byte
		var reapedVals []any
		if _, err := valkey.Scan(vals, &status, &id, &owner, &task, &reapedVals); err != nil {
			return "", "", nil, expired, fmt.Errorf("error reading popped task: %w", err)
		}
		reaped, err := valkey.Strings(reapedVals, nil)
		if err != nil {
			return "", "", nil, expired, fmt.Errorf("error reading expired leases: %w", err)
		}

		for i := 0; i < len(reaped); i += 2 {
			expired = append(expired, ExpiredLease{ID: TaskID(reaped[i]), Owner: OwnerID(reaped[i+1])})
		}

		switch status {
		case "task":
			if !idRegex.MatchString(id) {
				q.Done(ctx, vc, TaskID(id)) // release its slot now rather than when its lease expires
				return "", "", nil, expired, fmt.Errorf("invalid task ID for owner %s: %s", owner, id)
			}
			return TaskID(id), OwnerID(owner), task, expired, nil
		case "none":
			return "", "", nil, expired, nil
		case "invalid":
			return "", "", nil, expired, fmt.Errorf("invalid task payload for owner %s: %s", owner, task)
		}

		// selected owner turned out to have no queued tasks, so go back around again
	}
}

//go:embed lua/fair3_done.lua
var luaFair3Done string
var scriptFair3Done = valkey.NewScript(3, luaFair3Done)

// Done marks the given task as complete, releasing its owner's slot. Returns false if the task's lease had already
// expired, in which case its slot was already released.
func (q *FairV3) Done(ctx context.Context, vc valkey.Conn, id TaskID) (bool, error) {
	released, err := valkey.Bool(scriptFair3Done.DoContext(ctx, vc, q.activeKey(), q.leasesKey(), q.expiresKey(), string(id)))
	if err != nil {
		return false, fmt.Errorf("error marking task %s done: %w", id, err)
	}
	return released, nil
}

// Lease returns how long a popped task holds its owner's slot unless extended or marked done
func (q *FairV3) Lease() time.Duration {
	return q.lease
}

//go:embed lua/fair3_extend.lua
var luaFair3Extend string
var scriptFair3Extend = valkey.NewScript(2, luaFair3Extend)

// Extend renews the given task's lease so that a consumer can keep its owner's slot for as long as it's working on it.
// Returns false if the task's lease had already expired, in which case its slot was already released.
func (q *FairV3) Extend(ctx context.Context, vc valkey.Conn, id TaskID) (bool, error) {
	extended, err := valkey.Bool(scriptFair3Extend.DoContext(ctx, vc, q.leasesKey(), q.expiresKey(), string(id), q.lease.Milliseconds()))
	if err != nil {
		return false, fmt.Errorf("error extending lease of task %s: %w", id, err)
	}
	return extended, nil
}

//go:embed lua/fair3_reconcile.lua
var luaFair3Reconcile string
var scriptFair3Reconcile = valkey.NewScript(2, luaFair3Reconcile)

// Reconcile sets owners' active counts to their numbers of leased tasks, correcting any slots held without leases. It
// must not be used while consumers which pop without leases share the queue, as it would release the slots of tasks
// they're processing.
func (q *FairV3) Reconcile(ctx context.Context, vc valkey.Conn) ([]ActiveChange, error) {
	vals, err := valkey.Values(scriptFair3Reconcile.DoContext(ctx, vc, q.activeKey(), q.leasesKey()))
	if err != nil {
		return nil, fmt.Errorf("error reconciling active counts: %w", err)
	}

	changes := make([]ActiveChange, 0, len(vals)/3)
	for len(vals) > 0 {
		var c ActiveChange
		if vals, err = valkey.Scan(vals, &c.Owner, &c.Old, &c.New); err != nil {
			return nil, fmt.Errorf("error reading active count changes: %w", err)
		}
		changes = append(changes, c)
	}
	return changes, nil
}

// Pause marks the given owner as paused, disabling processing of their tasks
func (q *FairV3) Pause(ctx context.Context, vc valkey.Conn, owner OwnerID) error {
	_, err := valkey.DoContext(vc, ctx, "SADD", q.pausedKey(), owner)
	return err
}

// Resume unmarks the given owner as paused, re-enabling processing of their tasks
func (q *FairV3) Resume(ctx context.Context, vc valkey.Conn, owner OwnerID) error {
	_, err := valkey.DoContext(vc, ctx, "SREM", q.pausedKey(), owner)
	return err
}

// Paused returns the list of owners marked as paused
func (q *FairV3) Paused(ctx context.Context, vc valkey.Conn) ([]OwnerID, error) {
	strs, err := valkey.Strings(valkey.DoContext(vc, ctx, "SMEMBERS", q.pausedKey()))
	if err != nil {
		return nil, err
	}

	owners := make([]OwnerID, len(strs))
	for i, str := range strs {
		owners[i] = OwnerID(str)
	}

	return owners, nil
}

// Queued returns the list of owners with queued tasks
func (q *FairV3) Queued(ctx context.Context, vc valkey.Conn) ([]OwnerID, error) {
	strs, err := valkey.Strings(valkey.DoContext(vc, ctx, "ZRANGE", q.queuedKey(), 0, -1))
	if err != nil {
		return nil, err
	}

	owners := make([]OwnerID, len(strs))
	for i, str := range strs {
		owners[i] = OwnerID(str)
	}

	return owners, nil
}

// Size returns the number of queued tasks for the given owner
func (q *FairV3) Size(ctx context.Context, vc valkey.Conn, owner OwnerID) (int, error) {
	queueKeys := q.queueKeys(owner)

	vc.Send("MULTI")
	vc.Send("LLEN", queueKeys[0])
	vc.Send("LLEN", queueKeys[1])
	counts, err := valkey.Ints(valkey.DoContext(vc, ctx, "EXEC"))
	if err != nil {
		return 0, err
	}

	return counts[0] + counts[1], nil
}

//go:embed lua/fair3_dump.lua
var luaFair3Dump string
var scriptFair3Dump = valkey.NewScript(4, luaFair3Dump)

// Dump returns the queue's owner sets and leased task counts as JSON
func (q *FairV3) Dump(ctx context.Context, vc valkey.Conn) ([]byte, error) {
	dump, err := valkey.Bytes(scriptFair3Dump.DoContext(ctx, vc, q.queuedKey(), q.activeKey(), q.pausedKey(), q.leasesKey()))
	if err != nil {
		return nil, fmt.Errorf("error dumping queue state: %w", err)
	}

	return dump, nil
}

func (q *FairV3) queuedKey() string {
	return fmt.Sprintf("{%s}:queued", q.keyBase)
}

func (q *FairV3) activeKey() string {
	return fmt.Sprintf("{%s}:active", q.keyBase)
}

func (q *FairV3) pausedKey() string {
	return fmt.Sprintf("{%s}:paused", q.keyBase)
}

func (q *FairV3) leasesKey() string {
	return fmt.Sprintf("{%s}:leases", q.keyBase)
}

func (q *FairV3) expiresKey() string {
	return fmt.Sprintf("{%s}:expires", q.keyBase)
}

func (q *FairV3) tempKey() string {
	return fmt.Sprintf("{%s}:temp", q.keyBase)
}

func (q *FairV3) queueKeys(owner OwnerID) [2]string {
	return [2]string{
		fmt.Sprintf("{%s}:o:%s/0", q.keyBase, owner),
		fmt.Sprintf("{%s}:o:%s/1", q.keyBase, owner),
	}
}
