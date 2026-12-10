package queues_test

import (
	"testing"
	"time"

	"github.com/nyaruka/gocommon/queues"
	"github.com/nyaruka/vkutil/assertvk"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// FairV2 and FairV3 push tasks the same way, so pushes from either must produce the same state, and tasks pushed by
// either must be poppable by FairV3.
func TestFairV2V3Compatibility(t *testing.T) {
	ctx := t.Context()
	vc := assertvk.ClaimDB(t).Pool().Get()
	defer vc.Close()

	v3 := queues.NewFairV3("test", 10, time.Minute)
	v2 := queues.NewFairV2("test", 10)

	pushV2 := func(owner queues.OwnerID, priority bool, task string) queues.TaskID {
		id, err := v2.Push(ctx, vc, owner, priority, []byte(task))
		require.NoError(t, err)
		return id
	}

	id1 := pushV2("1", false, `{"a":1}`)
	id2 := assertPushV3(t, v3, vc, "1", false, []byte(`{"b":2}`))
	id3 := pushV2("1", true, `{"c":3}`)
	id4 := assertPushV3(t, v3, vc, "1", true, []byte(`{"d":4}`))
	id5 := pushV2("2", false, `{"e":"|"}`)

	assertvk.ZGetAll(t, vc, "{test}:queued", map[string]float64{"1": 4, "2": 1})
	assertvk.LGetAll(t, vc, "{test}:o:1/0", []string{string(id1) + `|{"a":1}`, string(id2) + `|{"b":2}`})
	assertvk.LGetAll(t, vc, "{test}:o:1/1", []string{string(id3) + `|{"c":3}`, string(id4) + `|{"d":4}`})
	assertvk.LGetAll(t, vc, "{test}:o:2/0", []string{string(id5) + `|{"e":"|"}`})

	// V2 pushes respect V3 pauses
	require.NoError(t, v3.Pause(ctx, vc, "2"))
	pushV2("2", false, `{"f":6}`)
	assertvk.ZGetAll(t, vc, "{test}:queued", map[string]float64{"1": 4, "2": 2})

	assertPopV3(t, v3, vc, id3, "1", `{"c":3}`)
	assertPopV3(t, v3, vc, id4, "1", `{"d":4}`)
	assertPopV3(t, v3, vc, id1, "1", `{"a":1}`)
	assertPopV3(t, v3, vc, id2, "1", `{"b":2}`)
	assertPopV3(t, v3, vc, "", "", "") // owner 2 is paused

	require.NoError(t, v3.Resume(ctx, vc, "2"))

	assertPopV3(t, v3, vc, id5, "2", `{"e":"|"}`)

	assertvk.ZGetAll(t, vc, "{test}:active", map[string]float64{"1": 4, "2": 1})
	assertvk.HLen(t, vc, "{test}:leases", 5)

	size, err := v3.Size(ctx, vc, "2")
	assert.NoError(t, err)
	assert.Equal(t, 1, size)
}
