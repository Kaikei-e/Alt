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

		require.True(t, TryAcquireLock(article), "first request")
		time.Sleep(processingLockTimeout + time.Second)
		require.True(t, TryAcquireLock(article), "the first request's lock is stale by now")

		ReleaseLock(article) // the first request ends at last
		assert.False(t, TryAcquireLock(article), "the second request is still summarizing this article")

		ReleaseLock(article) // the second request ends
		assert.True(t, TryAcquireLock(article), "nobody holds the lock any more")
		ReleaseLock(article)
	})
}
