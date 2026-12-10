package queues_test

import (
	"fmt"
	"testing"
	"time"

	valkey "github.com/gomodule/redigo/redis"
	"github.com/nyaruka/gocommon/queues"
	"github.com/nyaruka/vkutil/assertvk"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestContactsV1(t *testing.T) {
	ctx := t.Context()
	vp := assertvk.ClaimDB(t).Pool()
	vc := vp.Get()
	defer vc.Close()

	numIDs := 0
	queues.SetNewTaskID(func() queues.TaskID {
		numIDs++
		return queues.TaskID(fmt.Sprintf("01980000-0000-7000-8000-%012d", numIDs))
	})
	defer queues.SetNewTaskID(nil)

	nudges := queues.NewFairV3("test", 3, time.Minute)
	q := queues.NewContactsV1("c", nudges, time.Minute)

	push := func(owner queues.OwnerID, contact, task string, front bool, expectNudged bool) {
		nudged, err := q.Push(ctx, vc, owner, contact, []byte(task), front, []byte("nudge:"+contact), true)
		require.NoError(t, err)
		assert.Equal(t, expectNudged, nudged, "nudged mismatch pushing %s", task)
	}
	pop := func(owner queues.OwnerID, contact, expected string) {
		task, err := q.Pop(ctx, vc, owner, contact)
		require.NoError(t, err)
		if expected == "" {
			assert.Nil(t, task)
		} else {
			assert.Equal(t, expected, string(task))
		}
	}
	assertNudges := func(owner queues.OwnerID, expected ...string) {
		actual, err := valkey.Strings(vc.Do("LRANGE", "{test}:o:"+owner+"/1", 0, -1))
		require.NoError(t, err)
		if expected == nil {
			expected = []string{}
		}
		assert.Equal(t, expected, actual)
	}

	// first push for a contact nudges, later ones don't while that nudge is pending
	push("1", "100", "task1", false, true)
	push("1", "100", "task2", false, false)
	push("1", "100", "task3", true, false)
	push("1", "200", "task4", false, true)
	push("2", "100", "task5", false, true)

	assertNudges("1", "01980000-0000-7000-8000-000000000001|nudge:100", "01980000-0000-7000-8000-000000000004|nudge:200")
	assertNudges("2", "01980000-0000-7000-8000-000000000005|nudge:100")
	assertvk.LGetAll(t, vc, "c:1:100", []string{"task3", "task1", "task2"})
	assertvk.Get(t, vc, "c:1:100:state", "nudged")

	size, err := q.Size(ctx, vc, "1", "100")
	assert.NoError(t, err)
	assert.Equal(t, 3, size)

	// nudges are regular tasks on the nudge queue
	id, owner, nudge, _, err := nudges.Pop(ctx, vc)
	require.NoError(t, err)
	assert.Equal(t, queues.TaskID("01980000-0000-7000-8000-000000000001"), id)
	assert.Equal(t, queues.OwnerID("1"), owner)
	assert.Equal(t, "nudge:100", string(nudge))

	pop("1", "100", "task3")
	pop("1", "100", "task1")

	// a push while the queue is being drained is picked up by the same drain without another nudge
	push("1", "100", "task6", false, false)

	pop("1", "100", "task2")
	pop("1", "100", "task6")
	assertvk.Get(t, vc, "c:1:100:state", "nudged")

	// popping the empty queue releases its nudge
	pop("1", "100", "")
	assertvk.NotExists(t, vc, "c:1:100:state")
	pop("1", "100", "")

	// so the next push nudges again
	push("1", "100", "task7", false, true)
	assertNudges("1", "01980000-0000-7000-8000-000000000004|nudge:200", "01980000-0000-7000-8000-000000000007|nudge:100")

	// a nudge which is never drained expires, so pushes nudge again
	ttl, err := valkey.Int(vc.Do("PTTL", "c:1:200:state"))
	require.NoError(t, err)
	assert.Greater(t, ttl, 59000)
	assert.LessOrEqual(t, ttl, 60000)
	_, err = vc.Do("DEL", "c:1:200:state")
	require.NoError(t, err)
	push("1", "200", "task8", false, true)
	assertvk.LGetAll(t, vc, "c:1:200", []string{"task4", "task8"})

	// pop doesn't release state other than a nudge
	_, err = vc.Do("SET", "c:2:300:state", "other")
	require.NoError(t, err)
	pop("2", "300", "")
	assertvk.Get(t, vc, "c:2:300:state", "other")
	push("2", "300", "task9", false, false)
}
