package summarize

import (
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestProcessingLock_LateFinisherKeepsItsSuccessorsLock(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const article = "art-slow"

		releaseFirst, ok := TryAcquireLock(article)
		require.True(t, ok, "first request")
		time.Sleep(processingLockTimeout + time.Second)
		releaseSecond, ok := TryAcquireLock(article)
		require.True(t, ok, "the first request's lock is stale by now")

		releaseFirst()
		_, ok = TryAcquireLock(article)
		assert.False(t, ok, "the second request is still summarizing this article")

		releaseSecond()
		releaseThird, ok := TryAcquireLock(article)
		require.True(t, ok, "nobody holds the lock any more")
		releaseThird()
	})
}
