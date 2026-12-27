package rate_limiter

import (
	"context"
	"errors"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const exampleURL = "https://example.com/a"

func externalAPILimiter(store SlotStore) *HostRateLimiter {
	return NewCoordinatedHostRateLimiter(fractionalInterval, 3, Coordination{
		Store: store, Namespace: NamespaceExternalAPI, Owner: "alt-backend/1",
	})
}

func TestHostRateLimiter_RefusesAtOnceWhenTheTurnCannotComeInTime(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		store := newRedisClockSlotStore()
		require.NoError(t, externalAPILimiter(store).WaitForHost(t.Context(), exampleURL))
		ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
		defer cancel()

		asked := time.Now()
		err := externalAPILimiter(store).WaitForHost(ctx, exampleURL)

		require.ErrorIs(t, err, context.DeadlineExceeded)
		assert.Less(t, time.Since(asked), 50*time.Millisecond, "7.5 s were left and the caller had 2")
	})
}

func TestHostRateLimiter_StillWaitsForATurnThatComesInTime(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		store := newRedisClockSlotStore()
		require.NoError(t, externalAPILimiter(store).WaitForHost(t.Context(), exampleURL))
		time.Sleep(fractionalInterval - time.Second)
		ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
		defer cancel()

		require.NoError(t, externalAPILimiter(store).WaitForHost(ctx, exampleURL))
	})
}

// Redis being away must not turn one request per interval into a burst.
func TestHostRateLimiter_KeepsTheIntervalWithoutTheStore(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		store := newFakeSlotStore()
		store.setErr(errors.New("i/o timeout"))
		limiter := externalAPILimiter(store)

		var mu sync.Mutex
		var turns []time.Time
		var wg sync.WaitGroup
		for range 4 {
			wg.Go(func() {
				if err := limiter.WaitForHost(t.Context(), exampleURL); err != nil {
					t.Error(err)
				}
				mu.Lock()
				turns = append(turns, time.Now())
				mu.Unlock()
			})
		}
		wg.Wait()

		for i := 1; i < len(turns); i++ {
			assert.GreaterOrEqual(t, turns[i].Sub(turns[i-1]), fractionalInterval, "turn %d", i)
		}
	})
}

func TestHostRateLimiter_RemembersTheTurnsTheStoreToldItAbout(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		store := newFakeSlotStore()
		taken, _, err := store.AcquireSlot(t.Context(), NamespaceExternalAPI+":example.com", "alt-harvester/1", 6*time.Second)
		require.NoError(t, err)
		require.True(t, taken)
		limiter := externalAPILimiter(store)

		held := time.Now()
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		require.Error(t, limiter.WaitForHost(ctx, exampleURL))
		store.setErr(errors.New("i/o timeout"))
		require.NoError(t, limiter.WaitForHost(t.Context(), exampleURL))

		assert.GreaterOrEqual(t, time.Since(held), 6*time.Second, "another process holds the host until then")
	})
}

// The store comes back knowing nothing of the turns taken while it was away.
func TestHostRateLimiter_KeepsTheIntervalWhenTheStoreComesBack(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		store := newFakeSlotStore()
		store.setErr(errors.New("i/o timeout"))
		limiter := externalAPILimiter(store)
		require.NoError(t, limiter.WaitForHost(t.Context(), exampleURL))
		taken := time.Now()
		time.Sleep(time.Second)
		store.setErr(nil)

		require.NoError(t, limiter.WaitForHost(t.Context(), exampleURL))
		assert.GreaterOrEqual(t, time.Since(taken), fractionalInterval)
	})
}

type slowSlotStore struct{ delay time.Duration }

func (s slowSlotStore) AcquireSlot(ctx context.Context, _, _ string, _ time.Duration) (bool, time.Duration, error) {
	select {
	case <-time.After(s.delay):
		return false, 0, errors.New("i/o timeout")
	case <-ctx.Done():
		return false, 0, ctx.Err()
	}
}

func TestHostRateLimiter_SaysTheStoreIsSlowWhenTheCallerRunsOutOfTime(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		limiter := externalAPILimiter(slowSlotStore{delay: time.Minute})
		logs := captureLogs(limiter)

		cancelled, cancel := context.WithCancel(t.Context())
		cancel()
		require.ErrorIs(t, limiter.waitForSlot(cancelled, "example.com"), context.Canceled)
		assert.NotContains(t, logs.String(), "degraded_to_local", "a reader who left says nothing about the store")

		ctx, stop := context.WithTimeout(t.Context(), 2*time.Second)
		defer stop()
		require.ErrorIs(t, limiter.WaitForHost(ctx, exampleURL), context.DeadlineExceeded)
		assert.Contains(t, logs.String(), "degraded_to_local")
	})
}

func TestHostRateLimiter_RecoveringFrom429DoesNotRefillTheBurst(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		limiter := NewHostRateLimiter(fractionalInterval, 3)
		for range 3 {
			require.NoError(t, limiter.WaitForHost(t.Context(), exampleURL))
		}
		limiter.RecordRateLimitHit("example.com", 0)
		limiter.RecordSuccess("example.com")

		asked := time.Now()
		require.NoError(t, limiter.WaitForHost(t.Context(), exampleURL))
		assert.InDelta(t, fractionalInterval.Seconds(), time.Since(asked).Seconds(), 0.1,
			"the burst was spent before the 429")
	})
}
