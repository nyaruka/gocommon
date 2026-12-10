package queues

import (
	"context"
	_ "embed"
	"fmt"
	"time"

	valkey "github.com/gomodule/redigo/redis"
)

// ContactsV1 is a set of per-contact task queues. Consumers learn that a contact has tasks from nudges pushed onto a
// FairV3 queue, but a push only nudges if the contact has no nudge pending, so a burst of tasks for one contact is
// drained by the one consumer it nudged. A pending nudge is released when a pop finds the contact's queue empty, or
// after a TTL, renewed by each pop, in case its consumer never gets that far. A nudge can still be sent while another
// consumer is draining, e.g. if the TTL expires while its nudge waits in the FairV3 queue, so consumers must hold a lock
// on the contact while draining to keep its tasks in order.
//
// A queue with base key "c" and owner "owner1" will have the following keys:
//   - c:owner1:contact1 - list of tasks for contact1
//   - c:owner1:contact1:state - "nudged" while a nudge for contact1 is pending
//
// Pushes update these keys and the nudge queue's keys atomically, so they must all be in the same hash slot if Valkey is
// clustered, e.g. with base key "{foo}:c" for nudges via a FairV3 queue with base key "foo".
type ContactsV1 struct {
	keyBase  string
	nudges   *FairV3
	nudgeTTL time.Duration
}

// NewContactsV1 creates a new set of contact queues with the given key base, which nudge consumers via the given queue.
func NewContactsV1(keyBase string, nudges *FairV3, nudgeTTL time.Duration) *ContactsV1 {
	if nudgeTTL < time.Millisecond {
		panic("nudge TTL must be at least 1ms")
	}
	return &ContactsV1{keyBase: keyBase, nudges: nudges, nudgeTTL: nudgeTTL}
}

//go:embed lua/contacts1_push.lua
var luaContacts1Push string
var scriptContacts1Push = valkey.NewScript(6, luaFair3PushFn+luaContacts1Push)

// Push adds the given task to the end of the contact's queue, or the front if front is true, and pushes the given nudge
// onto the nudge queue for the owner unless the contact already has one pending. Returns whether it nudged.
func (q *ContactsV1) Push(ctx context.Context, vc valkey.Conn, owner OwnerID, contact string, task []byte, front bool, nudge []byte, nudgePriority bool) (bool, error) {
	_, nudgePayload := frameTask(nudge)
	nudgeKeys := q.nudges.queueKeys(owner)

	nudged, err := valkey.Bool(scriptContacts1Push.DoContext(ctx, vc,
		q.contactKey(owner, contact), q.stateKey(owner, contact), q.nudges.queuedKey(), q.nudges.activeKey(), nudgeKeys[0], nudgeKeys[1],
		task, front, q.nudgeTTL.Milliseconds(), owner, nudgePriority, nudgePayload,
	))
	if err != nil {
		return false, fmt.Errorf("error pushing task for contact %s/%s: %w", owner, contact, err)
	}
	return nudged, nil
}

//go:embed lua/contacts1_pop.lua
var luaContacts1Pop string
var scriptContacts1Pop = valkey.NewScript(2, luaContacts1Pop)

// Pop pops the next task off the contact's queue, renewing its pending nudge's TTL, or returns nil if it's empty, in
// which case its pending nudge is released. A consumer should keep popping until the queue is empty, or the contact's
// remaining tasks will wait for the nudge's TTL and another push.
func (q *ContactsV1) Pop(ctx context.Context, vc valkey.Conn, owner OwnerID, contact string) ([]byte, error) {
	task, err := valkey.Bytes(scriptContacts1Pop.DoContext(ctx, vc, q.contactKey(owner, contact), q.stateKey(owner, contact), q.nudgeTTL.Milliseconds()))
	if err == valkey.ErrNil {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("error popping task for contact %s/%s: %w", owner, contact, err)
	}
	return task, nil
}

// Size returns the number of tasks queued for the contact
func (q *ContactsV1) Size(ctx context.Context, vc valkey.Conn, owner OwnerID, contact string) (int, error) {
	return valkey.Int(valkey.DoContext(vc, ctx, "LLEN", q.contactKey(owner, contact)))
}

func (q *ContactsV1) contactKey(owner OwnerID, contact string) string {
	return fmt.Sprintf("%s:%s:%s", q.keyBase, owner, contact)
}

func (q *ContactsV1) stateKey(owner OwnerID, contact string) string {
	return fmt.Sprintf("%s:%s:%s:state", q.keyBase, owner, contact)
}
