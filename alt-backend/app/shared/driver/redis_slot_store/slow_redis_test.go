package redis_slot_store

import (
	"net"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The reader's whole budget for a host's turn is two seconds.
func TestStore_AcquireSlot_GivesUpQuicklyOnASilentRedis(t *testing.T) {
	var lc net.ListenConfig
	silent, err := lc.Listen(t.Context(), "tcp", "127.0.0.1:0")
	require.NoError(t, err)
	t.Cleanup(func() { _ = silent.Close() })
	store, err := NewFromURL("redis://"+silent.Addr().String(), "")
	require.NoError(t, err)
	t.Cleanup(func() { _ = store.Close() })

	asked := time.Now()
	_, _, err = store.AcquireSlot(t.Context(), "external_api:example.com", "alt-backend/1", 7500*time.Millisecond)

	require.Error(t, err)
	assert.Less(t, time.Since(asked), 700*time.Millisecond)
}
