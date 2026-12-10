package queues_test

import (
	"fmt"
	"maps"
	"math/rand/v2"
	"slices"
	"strconv"
	"sync"
	"testing"
	"time"

	valkey "github.com/gomodule/redigo/redis"
	"github.com/nyaruka/gocommon/queues"
	"github.com/nyaruka/gocommon/uuids"
	"github.com/nyaruka/vkutil/assertvk"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestFairV3(t *testing.T) {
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

	q := queues.NewFairV3("test", 3, time.Minute)

	assertQueued := func(expected map[queues.OwnerID]int) {
		actualStrings, err := valkey.StringMap(vc.Do("ZRANGE", "{test}:queued", 0, -1, "WITHSCORES"))
		require.NoError(t, err)

		actual := make(map[queues.OwnerID]int, len(actualStrings))
		for k, v := range actualStrings {
			actual[queues.OwnerID(k)], err = strconv.Atoi(v)
			require.NoError(t, err)
		}

		assert.Equal(t, expected, actual)

		// checked the .Queued method as well
		actualOwners, err := q.Queued(ctx, vc)
		assert.NoError(t, err)
		assert.ElementsMatch(t, slices.Collect(maps.Keys(expected)), actualOwners)
	}

	assertActive := func(expected map[queues.OwnerID]int) {
		actualStrings, err := valkey.StringMap(vc.Do("ZRANGE", "{test}:active", 0, -1, "WITHSCORES"))
		require.NoError(t, err)

		actual := make(map[queues.OwnerID]int, len(actualStrings))
		for k, v := range actualStrings {
			actual[queues.OwnerID(k)], err = strconv.Atoi(v)
			require.NoError(t, err)
		}

		assert.Equal(t, expected, actual)
	}

	assertLeases := func(expected map[queues.TaskID]queues.OwnerID) {
		actual, err := valkey.StringMap(vc.Do("HGETALL", "{test}:leases"))
		require.NoError(t, err)

		expectedStrs := make(map[string]string, len(expected))
		for id, owner := range expected {
			expectedStrs[string(id)] = string(owner)
		}
		assert.Equal(t, expectedStrs, actual)

		// and every lease has an expiry
		assertvk.ZCard(t, vc, "{test}:expires", len(expected))
	}

	assertTasks := func(owner queues.OwnerID, expected0, expected1 []string) {
		actual0, err := valkey.Strings(vc.Do("LRANGE", "{test}:o:"+owner+"/0", 0, -1))
		require.NoError(t, err)
		actual1, err := valkey.Strings(vc.Do("LRANGE", "{test}:o:"+owner+"/1", 0, -1))
		require.NoError(t, err)

		assert.Equal(t, expected0, actual0, "priority 0 tasks mismatch")
		assert.Equal(t, expected1, actual1, "priority 1 tasks mismatch")

		// checked .Size() method as well
		size, err := q.Size(ctx, vc, owner)
		assert.NoError(t, err)
		assert.Equal(t, len(expected0)+len(expected1), size)
	}

	assertDump := func(expected string) {
		dump, err := q.Dump(ctx, vc)
		require.NoError(t, err)
		assert.JSONEq(t, expected, string(dump), "dumped queue state does not match expected")
	}

	assertQueued(map[queues.OwnerID]int{})
	assertActive(map[queues.OwnerID]int{})
	assertTasks("owner1", []string{}, []string{})
	assertTasks("owner2", []string{}, []string{})
	assertDump(`{"queued": {}, "active": {}, "paused": {}, "leased": {}}`)

	task1UUID := assertPushV3(t, q, vc, "owner1", false, []byte(`task1`))
	task2UUID := assertPushV3(t, q, vc, "owner1", true, []byte(`task2`))
	task3UUID := assertPushV3(t, q, vc, "owner2", false, []byte(`task3`))
	task4UUID := assertPushV3(t, q, vc, "owner1", false, []byte(`task4`))
	task5UUID := assertPushV3(t, q, vc, "owner2", true, []byte(`task5`))

	// nobody processing any tasks so no workers assigned in active set
	assertQueued(map[queues.OwnerID]int{"owner1": 3, "owner2": 2})
	assertActive(map[queues.OwnerID]int{})
	assertTasks("owner1", []string{"01980000-0000-7000-8000-000000000001|task1", "01980000-0000-7000-8000-000000000004|task4"}, []string{"01980000-0000-7000-8000-000000000002|task2"})
	assertTasks("owner2", []string{"01980000-0000-7000-8000-000000000003|task3"}, []string{"01980000-0000-7000-8000-000000000005|task5"})

	assertPopV3(t, q, vc, task2UUID, "owner1", "task2") // because it's highest priority for owner 1
	assertQueued(map[queues.OwnerID]int{"owner1": 2, "owner2": 2})
	assertActive(map[queues.OwnerID]int{"owner1": 1})

	assertPopV3(t, q, vc, task5UUID, "owner2", "task5") // because it's highest priority for owner 2
	assertQueued(map[queues.OwnerID]int{"owner1": 2, "owner2": 1})
	assertActive(map[queues.OwnerID]int{"owner1": 1, "owner2": 1})

	assertPopV3(t, q, vc, task1UUID, "owner1", "task1")
	assertQueued(map[queues.OwnerID]int{"owner1": 1, "owner2": 1})
	assertActive(map[queues.OwnerID]int{"owner1": 2, "owner2": 1})
	assertTasks("owner1", []string{"01980000-0000-7000-8000-000000000004|task4"}, []string{})
	assertTasks("owner2", []string{"01980000-0000-7000-8000-000000000003|task3"}, []string{})
	assertLeases(map[queues.TaskID]queues.OwnerID{task2UUID: "owner1", task5UUID: "owner2", task1UUID: "owner1"})
	assertDump(`{"queued": {"owner1": 1, "owner2": 1}, "active": {"owner1": 2, "owner2": 1}, "paused": {}, "leased": {"owner1": 2, "owner2": 1}}`)

	// mark task2 and task1 (owner1) as complete
	assertDoneV3(t, q, vc, task2UUID, true)
	assertDoneV3(t, q, vc, task1UUID, true)
	assertLeases(map[queues.TaskID]queues.OwnerID{task5UUID: "owner2"})

	assertQueued(map[queues.OwnerID]int{"owner1": 1, "owner2": 1})
	assertActive(map[queues.OwnerID]int{"owner2": 1})

	assertPopV3(t, q, vc, task4UUID, "owner1", "task4")
	assertPopV3(t, q, vc, task3UUID, "owner2", "task3")
	assertTasks("owner1", []string{}, []string{})
	assertTasks("owner2", []string{}, []string{})

	assertQueued(map[queues.OwnerID]int{})
	assertActive(map[queues.OwnerID]int{"owner1": 1, "owner2": 2})

	assertPopV3(t, q, vc, "", "", "") // no more tasks
	assertTasks("owner1", []string{}, []string{})
	assertTasks("owner2", []string{}, []string{})

	assertQueued(map[queues.OwnerID]int{})
	assertActive(map[queues.OwnerID]int{"owner1": 1, "owner2": 2})

	// mark remaining tasks as complete
	assertDoneV3(t, q, vc, task4UUID, true)
	assertDoneV3(t, q, vc, task3UUID, true)
	assertDoneV3(t, q, vc, task5UUID, true)
	assertLeases(map[queues.TaskID]queues.OwnerID{})

	assertQueued(map[queues.OwnerID]int{})
	assertActive(map[queues.OwnerID]int{})

	task6UUID := assertPushV3(t, q, vc, "owner1", false, []byte(`task6`))
	task7UUID := assertPushV3(t, q, vc, "owner1", false, []byte(`task7`))
	task8UUID := assertPushV3(t, q, vc, "owner2", false, []byte(`task8`))
	task9UUID := assertPushV3(t, q, vc, "owner2", false, []byte(`task9`))

	assertPopV3(t, q, vc, task6UUID, "owner1", "task6")

	q.Pause(ctx, vc, "owner1")
	q.Pause(ctx, vc, "owner1") // no-op if already paused

	assertQueued(map[queues.OwnerID]int{"owner1": 1, "owner2": 2})
	assertActive(map[queues.OwnerID]int{"owner1": 1})
	assertDump(`{"queued": {"owner1": 1, "owner2": 2}, "active": {"owner1": 1}, "paused": {"owner1": 1}, "leased": {"owner1": 1}}`)

	paused, err := q.Paused(ctx, vc)
	assert.NoError(t, err)
	assert.ElementsMatch(t, []queues.OwnerID{"owner1"}, paused)

	assertPopV3(t, q, vc, task8UUID, "owner2", "task8")
	assertPopV3(t, q, vc, task9UUID, "owner2", "task9")
	assertPopV3(t, q, vc, "", "", "") // no more tasks

	q.Resume(ctx, vc, "owner1")
	q.Resume(ctx, vc, "owner1") // no-op if already active

	assertQueued(map[queues.OwnerID]int{"owner1": 1})
	assertActive(map[queues.OwnerID]int{"owner1": 1, "owner2": 2})

	paused, err = q.Paused(ctx, vc)
	assert.NoError(t, err)
	assert.ElementsMatch(t, []string{}, paused)

	assertPopV3(t, q, vc, task7UUID, "owner1", "task7")

	assertDoneV3(t, q, vc, task6UUID, true)
	assertDoneV3(t, q, vc, task7UUID, true)
	assertDoneV3(t, q, vc, task8UUID, true)
	assertDoneV3(t, q, vc, task9UUID, true)

	assertQueued(map[queues.OwnerID]int{})
	assertActive(map[queues.OwnerID]int{})

	// if we somehow get into a state where an owner is in the queued set but doesn't have queued tasks, pop will retry
	assertPushV3(t, q, vc, "owner1", false, []byte("task10"))
	task11UUID := assertPushV3(t, q, vc, "owner2", false, []byte("task11"))

	assertQueued(map[queues.OwnerID]int{"owner1": 1, "owner2": 1})
	assertActive(map[queues.OwnerID]int{})

	assertvk.LLen(t, vc, "{test}:o:owner1/0", 1)
	_, err = vc.Do("DEL", "{test}:o:owner1/0") // task10 gone
	assert.NoError(t, err)

	assertPopV3(t, q, vc, task11UUID, "owner2", "task11")
	assertPopV3(t, q, vc, "", "", "")

	assertQueued(map[queues.OwnerID]int{})
	assertActive(map[queues.OwnerID]int{"owner2": 1})

	// marking a task done more than once is a no-op
	assertDoneV3(t, q, vc, task11UUID, true)
	assertDoneV3(t, q, vc, task11UUID, false)

	assertActive(map[queues.OwnerID]int{})
	assertLeases(map[queues.TaskID]queues.OwnerID{})
}

func TestFairV3TaskPayloads(t *testing.T) {
	vp := assertvk.ClaimDB(t).Pool()
	vc := vp.Get()
	defer vc.Close()

	q := queues.NewFairV3("test", 2, time.Minute)

	task1UUID := assertPushV3(t, q, vc, "owner1", true, []byte(`{"foo": "|"}`))
	task2UUID := assertPushV3(t, q, vc, "owner1", true, []byte(`task2`))

	assertPopV3(t, q, vc, task1UUID, "owner1", `{"foo": "|"}`)
	assertPopV3(t, q, vc, task2UUID, "owner1", "task2")
}

func TestFairV3InvalidPayloads(t *testing.T) {
	ctx := t.Context()
	vc := assertvk.ClaimDB(t).Pool().Get()
	defer vc.Close()

	q := queues.NewFairV3("test", 2, time.Minute)

	// payloads which can't have been pushed by us, i.e. missing an ID or with an invalid ID
	for _, payload := range []string{`garbage`, `123|{}`} {
		_, err := vc.Do("RPUSH", "{test}:o:owner1/0", payload)
		require.NoError(t, err)
		_, err = vc.Do("ZADD", "{test}:queued", 1, "owner1")
		require.NoError(t, err)

		_, _, _, _, err = q.Pop(ctx, vc)
		assert.Error(t, err)

		// and they don't hold slots
		assertvk.ZGetAll(t, vc, "{test}:active", map[string]float64{})
		assertvk.HLen(t, vc, "{test}:leases", 0)
		assertvk.ZCard(t, vc, "{test}:expires", 0)
	}
}

func TestFairV3MaxActivePerOwner(t *testing.T) {
	vp := assertvk.ClaimDB(t).Pool()
	vc := vp.Get()
	defer vc.Close()

	q := queues.NewFairV3("test", 2, time.Minute)

	task1UUID := assertPushV3(t, q, vc, "owner1", false, []byte(`task1`))
	task2UUID := assertPushV3(t, q, vc, "owner1", true, []byte(`task2`))
	task3UUID := assertPushV3(t, q, vc, "owner1", false, []byte(`task3`))

	assertPopV3(t, q, vc, task2UUID, "owner1", "task2")
	assertPopV3(t, q, vc, task1UUID, "owner1", "task1")
	assertPopV3(t, q, vc, "", "", "") // owner1 has reached max active tasks

	assertDoneV3(t, q, vc, task2UUID, true)

	assertPopV3(t, q, vc, task3UUID, "owner1", "task3") // now we can pop task3
}

func TestFairV3LeaseExpiry(t *testing.T) {
	ctx := t.Context()
	vp := assertvk.ClaimDB(t).Pool()
	vc := vp.Get()
	defer vc.Close()

	q := queues.NewFairV3("test", 1, 200*time.Millisecond)

	task1UUID := assertPushV3(t, q, vc, "owner1", false, []byte(`task1`))
	task2UUID := assertPushV3(t, q, vc, "owner1", false, []byte(`task2`))
	task3UUID := assertPushV3(t, q, vc, "owner1", false, []byte(`task3`))

	assertPopV3(t, q, vc, task1UUID, "owner1", "task1")
	assertPopV3(t, q, vc, "", "", "") // owner1 has reached max active tasks

	// consumer of task1 dies without marking it done.. once its lease expires, a pop releases its slot
	time.Sleep(250 * time.Millisecond)

	id, owner, task, expired, err := q.Pop(ctx, vc)
	require.NoError(t, err)
	assert.Equal(t, task2UUID, id)
	assert.Equal(t, queues.OwnerID("owner1"), owner)
	assert.Equal(t, "task2", string(task))
	assert.Equal(t, []queues.ExpiredLease{{ID: task1UUID, Owner: "owner1"}}, expired)

	assertvk.ZGetAll(t, vc, "{test}:active", map[string]float64{"owner1": 1})
	assertvk.HGetAll(t, vc, "{test}:leases", map[string]string{string(task2UUID): "owner1"})

	// the consumer of task1 was actually just slow.. marking it done now is a no-op
	assertDoneV3(t, q, vc, task1UUID, false)
	assertvk.ZGetAll(t, vc, "{test}:active", map[string]float64{"owner1": 1})

	// a lease expiring doesn't require there to be a task to pop
	assertDoneV3(t, q, vc, task2UUID, true)
	assertPopV3(t, q, vc, task3UUID, "owner1", "task3")
	time.Sleep(250 * time.Millisecond)

	id, _, _, expired, err = q.Pop(ctx, vc)
	require.NoError(t, err)
	assert.Equal(t, queues.TaskID(""), id)
	assert.Equal(t, []queues.ExpiredLease{{ID: task3UUID, Owner: "owner1"}}, expired)

	assertvk.ZGetAll(t, vc, "{test}:active", map[string]float64{})
	assertvk.HLen(t, vc, "{test}:leases", 0)
	assertvk.ZCard(t, vc, "{test}:expires", 0)
}

func TestFairV3LeaseExtension(t *testing.T) {
	ctx := t.Context()
	vc := assertvk.ClaimDB(t).Pool().Get()
	defer vc.Close()

	q := queues.NewFairV3("test", 1, 200*time.Millisecond)

	task1UUID := assertPushV3(t, q, vc, "owner1", false, []byte(`task1`))
	task2UUID := assertPushV3(t, q, vc, "owner1", false, []byte(`task2`))

	assertPopV3(t, q, vc, task1UUID, "owner1", "task1")

	// consumer keeps extending task1's lease beyond its original expiry, so it keeps its slot
	for range 3 {
		time.Sleep(100 * time.Millisecond)
		assertExtendV3(t, q, vc, task1UUID, true)
		assertPopV3(t, q, vc, "", "", "")
	}

	assertDoneV3(t, q, vc, task1UUID, true)
	assertExtendV3(t, q, vc, task1UUID, false) // can't extend a task that's done

	// consumer of task2 stops extending its lease, so once it expires its slot is released and it can't be extended
	assertPopV3(t, q, vc, task2UUID, "owner1", "task2")
	time.Sleep(250 * time.Millisecond)

	id, _, _, expired, err := q.Pop(ctx, vc)
	require.NoError(t, err)
	assert.Equal(t, queues.TaskID(""), id)
	assert.Equal(t, []queues.ExpiredLease{{ID: task2UUID, Owner: "owner1"}}, expired)

	assertExtendV3(t, q, vc, task2UUID, false)
	assertvk.HLen(t, vc, "{test}:leases", 0)
	assertvk.ZCard(t, vc, "{test}:expires", 0)
}

func TestFairV3Reconcile(t *testing.T) {
	ctx := t.Context()
	vc := assertvk.ClaimDB(t).Pool().Get()
	defer vc.Close()

	q := queues.NewFairV3("test", 5, time.Minute)

	assertPushV3(t, q, vc, "owner1", false, []byte(`task1`))
	assertPushV3(t, q, vc, "owner1", false, []byte(`task2`))
	assertPushV3(t, q, vc, "owner2", false, []byte(`task3`))
	for range 3 {
		_, _, _, _, err := q.Pop(ctx, vc)
		require.NoError(t, err)
	}

	// nothing to correct
	changes, err := q.Reconcile(ctx, vc)
	require.NoError(t, err)
	assert.Equal(t, []queues.ActiveChange{}, changes)

	// simulate drift: slots held without leases for owner1 and owner3, and owner2's count lost
	_, err = vc.Do("ZINCRBY", "{test}:active", 3, "owner1")
	require.NoError(t, err)
	_, err = vc.Do("ZADD", "{test}:active", 2, "owner3")
	require.NoError(t, err)
	_, err = vc.Do("ZREM", "{test}:active", "owner2")
	require.NoError(t, err)

	changes, err = q.Reconcile(ctx, vc)
	require.NoError(t, err)
	assert.ElementsMatch(t, []queues.ActiveChange{
		{Owner: "owner1", Old: 5, New: 2},
		{Owner: "owner3", Old: 2, New: 0},
		{Owner: "owner2", Old: 0, New: 1},
	}, changes)

	assertvk.ZGetAll(t, vc, "{test}:active", map[string]float64{"owner1": 2, "owner2": 1})

	changes, err = q.Reconcile(ctx, vc)
	require.NoError(t, err)
	assert.Equal(t, []queues.ActiveChange{}, changes)
}

func TestFairV3Concurrency(t *testing.T) {
	ctx := t.Context()
	vp := assertvk.ClaimDB(t).Pool()
	vc := vp.Get()
	defer vc.Close()

	q := queues.NewFairV3("test", 5, time.Minute) // one owner can only occupy 5 of the 10 consumers at a time

	type ownerAndTask struct {
		owner queues.OwnerID
		task  string
	}

	numTasks := 10000
	pushedTasks := make([]*ownerAndTask, 0, numTasks)
	poppedTasks := make([]*ownerAndTask, 0, numTasks)

	var wg sync.WaitGroup
	var mutex sync.Mutex

	recordTaskPushed := func(owner queues.OwnerID, task string) {
		mutex.Lock()
		defer mutex.Unlock()

		pushedTasks = append(pushedTasks, &ownerAndTask{owner: owner, task: task})
	}

	recordTaskProcessed := func(owner queues.OwnerID, task string) {
		mutex.Lock()
		defer mutex.Unlock()

		poppedTasks = append(poppedTasks, &ownerAndTask{owner: owner, task: task})
	}

	// Start 5 producers to push tasks each concurrently
	for i := range 5 {
		wg.Add(1)
		go func() {
			defer wg.Done()

			vc := vp.Get()
			defer vc.Close()

			for range numTasks / 5 {
				owner := queues.OwnerID(fmt.Sprintf("owner%d", rand.IntN(5)+1)) // five possible owners (1...5)
				task := []byte(string(uuids.NewV7()))
				_, err := q.Push(ctx, vc, owner, false, task)
				assert.NoError(t, err, "Producer %d failed to push task for owner %s", i, owner)

				recordTaskPushed(owner, string(task))

				time.Sleep(time.Duration(rand.IntN(5)) * time.Millisecond)
			}
		}()
	}

	// Start 10 consumers to pop tasks concurrently
	for i := range 10 {
		wg.Add(1)
		go func() {
			defer wg.Done()

			vc := vp.Get()
			defer vc.Close()

			for {
				id, owner, task, _, err := q.Pop(ctx, vc)
				assert.NoError(t, err, "Consumer %d failed to pop task", i)

				if id != "" {
					time.Sleep(time.Duration(rand.IntN(5)) * time.Millisecond)

					released, err := q.Done(ctx, vc, id)
					assert.NoError(t, err, "Consumer %d failed to mark task done", i)
					assert.True(t, released, "Consumer %d found task %s already released", i, id)

					recordTaskProcessed(owner, string(task))
				}
				// Check if all tasks have been processed
				mutex.Lock()
				allDone := len(poppedTasks) >= numTasks
				mutex.Unlock()

				if allDone {
					return
				} else {
					time.Sleep(time.Millisecond)
				}
			}
		}()
	}

	wg.Wait() // Wait for all producers and consumers to complete

	// can't guarantee order of processed tasks, but we can check that all expected tasks were processed
	assert.ElementsMatch(t, pushedTasks, poppedTasks)

	assertvk.ZGetAll(t, vc, "{test}:queued", map[string]float64{})
	assertvk.ZGetAll(t, vc, "{test}:active", map[string]float64{})
	assertvk.HLen(t, vc, "{test}:leases", 0)
	assertvk.ZCard(t, vc, "{test}:expires", 0)

	for i := range 5 {
		assertvk.LGetAll(t, vc, fmt.Sprintf("{test}:o:owner%d/0", i+1), []string{})
		assertvk.LGetAll(t, vc, fmt.Sprintf("{test}:o:owner%d/1", i+1), []string{})
	}
}

func TestFairV3ConcurrencyWithDeaths(t *testing.T) {
	ctx := t.Context()
	vp := assertvk.ClaimDB(t).Pool()
	vc := vp.Get()
	defer vc.Close()

	// short lease (real time) so slots of tasks abandoned by dead consumers are released quickly
	q := queues.NewFairV3("test", 3, 300*time.Millisecond)

	numTasks := 300
	for range numTasks {
		owner := queues.OwnerID(fmt.Sprintf("owner%d", rand.IntN(3)+1))
		_, err := q.Push(ctx, vc, owner, false, []byte(string(uuids.NewV7())))
		require.NoError(t, err)
	}

	var wg sync.WaitGroup
	var mutex sync.Mutex
	popped, abandoned := 0, 0

	// start 10 consumers which "die" on ~20% of tasks, i.e. never mark them done
	for i := range 10 {
		wg.Go(func() {
			vc := vp.Get()
			defer vc.Close()

			for {
				id, _, _, _, err := q.Pop(ctx, vc)
				assert.NoError(t, err, "Consumer %d failed to pop task", i)

				mutex.Lock()
				if id != "" {
					popped++
				}
				allPopped := popped >= numTasks
				mutex.Unlock()

				if id != "" {
					if rand.IntN(5) == 0 {
						mutex.Lock()
						abandoned++
						mutex.Unlock()
					} else {
						_, err := q.Done(ctx, vc, id)
						assert.NoError(t, err, "Consumer %d failed to mark task done", i)
					}
				}

				if allPopped {
					return
				}
				time.Sleep(time.Millisecond)
			}
		})
	}

	wg.Wait()

	assert.Equal(t, numTasks, popped)
	assert.Greater(t, abandoned, 0)

	// once remaining leases expire, the next pop releases every slot still held by abandoned tasks
	time.Sleep(350 * time.Millisecond)

	for range numTasks / queues.ReapLimit {
		id, _, _, _, err := q.Pop(ctx, vc)
		require.NoError(t, err)
		assert.Equal(t, queues.TaskID(""), id)
	}

	assertvk.ZGetAll(t, vc, "{test}:queued", map[string]float64{})
	assertvk.ZGetAll(t, vc, "{test}:active", map[string]float64{})
	assertvk.HLen(t, vc, "{test}:leases", 0)
	assertvk.ZCard(t, vc, "{test}:expires", 0)
}

// assertPush is a helper function that asserts the result of a Push operation
func assertPushV3(t *testing.T, q *queues.FairV3, vc valkey.Conn, owner queues.OwnerID, priority bool, task []byte) queues.TaskID {
	ctx := t.Context()

	id, err := q.Push(ctx, vc, owner, priority, task)
	assert.NoError(t, err)
	return id
}

// assertPop is a helper function that asserts the result of a pop operation
func assertPopV3(t *testing.T, q *queues.FairV3, vc valkey.Conn, expectedID queues.TaskID, expectedOwner queues.OwnerID, expectedTask string) {
	id, owner, task, _, err := q.Pop(t.Context(), vc)
	require.NoError(t, err)
	if expectedTask != "" {
		assert.Equal(t, expectedID, id)
		assert.Equal(t, expectedOwner, owner)
		assert.Equal(t, expectedTask, string(task))
	} else {
		assert.Equal(t, queues.TaskID(""), id)
		assert.Nil(t, task)
	}
}

// assertDone is a helper function that asserts the result of a done operation
func assertDoneV3(t *testing.T, q *queues.FairV3, vc valkey.Conn, id queues.TaskID, expectedReleased bool) {
	released, err := q.Done(t.Context(), vc, id)
	require.NoError(t, err)
	assert.Equal(t, expectedReleased, released, "released mismatch for task %s", id)
}

// assertExtend is a helper function that asserts the result of an extend operation
func assertExtendV3(t *testing.T, q *queues.FairV3, vc valkey.Conn, id queues.TaskID, expectedExtended bool) {
	extended, err := q.Extend(t.Context(), vc, id)
	require.NoError(t, err)
	assert.Equal(t, expectedExtended, extended, "extended mismatch for task %s", id)
}
