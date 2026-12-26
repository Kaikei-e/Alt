package redis_slot_store

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestStore_Hold(t *testing.T) {
	store, mr := newTestStore(t)
	ctx := t.Context()

	remaining, err := store.HoldRemaining(ctx, "image_warm:a")
	require.NoError(t, err)
	assert.Zero(t, remaining, "nothing holds it yet")

	require.NoError(t, store.SetHold(ctx, "image_warm:a", "alt-harvester/1", 6*time.Hour))
	remaining, err = store.HoldRemaining(ctx, "image_warm:a")
	require.NoError(t, err)
	assert.Equal(t, 6*time.Hour, remaining)

	owner, err := mr.Get(KeyPrefix + "image_warm:a")
	require.NoError(t, err, "the key must stay inside the pattern the limiter's Redis user may touch")
	assert.Equal(t, "alt-harvester/1", owner)

	require.NoError(t, store.SetHold(ctx, "image_warm:a", "alt-harvester/2", 24*time.Hour))
	remaining, err = store.HoldRemaining(ctx, "image_warm:a")
	require.NoError(t, err)
	assert.Equal(t, 24*time.Hour, remaining, "the latest answer decides")

	mr.FastForward(24 * time.Hour)
	remaining, err = store.HoldRemaining(ctx, "image_warm:a")
	require.NoError(t, err)
	assert.Zero(t, remaining)
}

func TestStore_HoldReportsAnUnreachableStore(t *testing.T) {
	store, mr := newTestStore(t)
	mr.Close()

	require.Error(t, store.SetHold(t.Context(), "image_warm:a", "alt-harvester/1", time.Hour))
	_, err := store.HoldRemaining(t.Context(), "image_warm:a")
	require.Error(t, err)
}
