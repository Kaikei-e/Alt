package redis_slot_store

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func newTestStore(t *testing.T) (*Store, *miniredis.Miniredis) {
	t.Helper()

	mr := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = client.Close() })

	return New(client), mr
}

func TestStore_AcquireSlot(t *testing.T) {
	t.Run("the first caller in the interval wins", func(t *testing.T) {
		store, mr := newTestStore(t)

		acquired, retryAfter, err := store.AcquireSlot(context.Background(), "external_api:example.com", "alt-backend/1", 5*time.Second)
		require.NoError(t, err)
		assert.True(t, acquired)
		assert.Zero(t, retryAfter)

		// The owner is written for debuggability: GET on a contended key must
		// answer "which process is holding this host".
		got, err := mr.Get(KeyPrefix + "external_api:example.com")
		require.NoError(t, err)
		assert.Equal(t, "alt-backend/1", got)
	})

	t.Run("a second caller is told how long is left", func(t *testing.T) {
		store, _ := newTestStore(t)

		acquired, _, err := store.AcquireSlot(context.Background(), "external_api:example.com", "alt-harvester/1", 5*time.Second)
		require.NoError(t, err)
		require.True(t, acquired)

		acquired, retryAfter, err := store.AcquireSlot(context.Background(), "external_api:example.com", "alt-backend/1", 5*time.Second)
		require.NoError(t, err)
		assert.False(t, acquired, "the same host must not be handed to two processes inside one interval")
		assert.Greater(t, retryAfter, time.Duration(0))
		assert.LessOrEqual(t, retryAfter, 5*time.Second)
	})

	t.Run("the slot frees itself when the TTL runs out", func(t *testing.T) {
		store, mr := newTestStore(t)

		acquired, _, err := store.AcquireSlot(context.Background(), "external_api:example.com", "alt-harvester/1", 5*time.Second)
		require.NoError(t, err)
		require.True(t, acquired)

		// No explicit release exists on purpose: a process that crashes
		// mid-fetch must not hold a host forever.
		mr.FastForward(5 * time.Second)

		acquired, _, err = store.AcquireSlot(context.Background(), "external_api:example.com", "alt-backend/1", 5*time.Second)
		require.NoError(t, err)
		assert.True(t, acquired)
	})

	t.Run("different namespaces do not share a slot", func(t *testing.T) {
		store, _ := newTestStore(t)

		acquired, _, err := store.AcquireSlot(context.Background(), "external_api:cdn.example.com", "alt-backend/1", 5*time.Second)
		require.NoError(t, err)
		require.True(t, acquired)

		// The image proxy runs at 1s against the same CDN host; a 5s
		// external-api slot must not throttle it, and its 1s slot must not
		// satisfy the external-api promise.
		acquired, _, err = store.AcquireSlot(context.Background(), "image_proxy:cdn.example.com", "alt-backend/1", time.Second)
		require.NoError(t, err)
		assert.True(t, acquired)
	})

	t.Run("an unreachable server surfaces as an error, not a free slot", func(t *testing.T) {
		store, mr := newTestStore(t)
		mr.Close()

		acquired, _, err := store.AcquireSlot(context.Background(), "external_api:example.com", "alt-backend/1", 5*time.Second)
		require.Error(t, err, "a store that cannot answer must say so; the caller decides to degrade")
		assert.False(t, acquired)
	})
}

// beforePTTL runs between the SET that lost the slot and the PTTL that asks how
// long is left, which is where the key can lapse.
type beforePTTL func() error

func (beforePTTL) DialHook(next redis.DialHook) redis.DialHook { return next }

func (beforePTTL) ProcessPipelineHook(next redis.ProcessPipelineHook) redis.ProcessPipelineHook {
	return next
}

func (f beforePTTL) ProcessHook(next redis.ProcessHook) redis.ProcessHook {
	return func(ctx context.Context, cmd redis.Cmder) error {
		if cmd.Name() == "pttl" {
			if err := f(); err != nil {
				cmd.SetErr(err)
				return err
			}
		}
		return next(ctx, cmd)
	}
}

// Zero tells the caller the slot is free or about to be, so it may ask again
// at once. That is only true when Redis said so. A key that never expires and a
// PTTL that failed are "unknown", which is negative.
func TestStore_AcquireSlot_TellsAFreedSlotFromAnUnknownRemainder(t *testing.T) {
	const slot = "image_proxy:cdn.example.com"

	tests := []struct {
		name       string
		held       func(t *testing.T, mr *miniredis.Miniredis)
		beforePTTL func(mr *miniredis.Miniredis) error
		assertHint func(t *testing.T, retryAfter time.Duration)
	}{
		{
			name:       "less than a millisecond left",
			held:       func(_ *testing.T, mr *miniredis.Miniredis) { mr.SetTTL(KeyPrefix+slot, 500*time.Microsecond) },
			assertHint: func(t *testing.T, retryAfter time.Duration) { assert.Zero(t, retryAfter) },
		},
		{
			name: "the key lapsed between the SET and the PTTL",
			held: func(_ *testing.T, mr *miniredis.Miniredis) { mr.SetTTL(KeyPrefix+slot, time.Second) },
			beforePTTL: func(mr *miniredis.Miniredis) error {
				mr.Del(KeyPrefix + slot)
				return nil
			},
			assertHint: func(t *testing.T, retryAfter time.Duration) { assert.Zero(t, retryAfter) },
		},
		{
			name:       "the key has no expiry",
			held:       func(*testing.T, *miniredis.Miniredis) {},
			assertHint: func(t *testing.T, retryAfter time.Duration) { assert.Negative(t, retryAfter) },
		},
		{
			name:       "the PTTL failed",
			held:       func(_ *testing.T, mr *miniredis.Miniredis) { mr.SetTTL(KeyPrefix+slot, time.Second) },
			beforePTTL: func(*miniredis.Miniredis) error { return errors.New("i/o timeout") },
			assertHint: func(t *testing.T, retryAfter time.Duration) { assert.Negative(t, retryAfter) },
		},
		{
			name: "longer than the interval we asked for",
			held: func(_ *testing.T, mr *miniredis.Miniredis) { mr.SetTTL(KeyPrefix+slot, 30*time.Second) },
			assertHint: func(t *testing.T, retryAfter time.Duration) {
				assert.Equal(t, 30*time.Second, retryAfter)
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mr := miniredis.RunT(t)
			client := redis.NewClient(&redis.Options{Addr: mr.Addr()})
			t.Cleanup(func() { _ = client.Close() })
			if tt.beforePTTL != nil {
				client.AddHook(beforePTTL(func() error { return tt.beforePTTL(mr) }))
			}
			require.NoError(t, mr.Set(KeyPrefix+slot, "alt-harvester/1"))
			tt.held(t, mr)

			acquired, retryAfter, err := New(client).AcquireSlot(context.Background(), slot, "alt-backend/1", time.Second)

			require.NoError(t, err)
			assert.False(t, acquired)
			tt.assertHint(t, retryAfter)
		})
	}
}

func TestNewFromURL(t *testing.T) {
	tests := []struct {
		name    string
		rawURL  string
		wantErr bool
	}{
		{name: "redis url", rawURL: "redis://redis-streams:6379/3"},
		{name: "empty url is a caller bug, not a silent local mode", rawURL: "", wantErr: true},
		{name: "garbage url fails at startup", rawURL: "://nope", wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			store, err := NewFromURL(tt.rawURL, "")
			if tt.wantErr {
				require.Error(t, err)
				assert.Nil(t, store)
				return
			}
			require.NoError(t, err)
			require.NotNil(t, store)
			t.Cleanup(func() { _ = store.Close() })
		})
	}
}

func TestNewFromURL_Password(t *testing.T) {
	t.Run("sets password on client options", func(t *testing.T) {
		store, err := NewFromURL("redis://localhost:6379/3", "my-secret-pass")
		require.NoError(t, err)
		require.NotNil(t, store)
		t.Cleanup(func() { _ = store.Close() })

		client, ok := store.client.(*redis.Client)
		require.True(t, ok)
		assert.Equal(t, "my-secret-pass", client.Options().Password)
	})
}
