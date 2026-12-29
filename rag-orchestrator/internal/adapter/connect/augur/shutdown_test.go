package augur_test

import (
	"context"
	"testing"
	"testing/synctest"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestShutdown_LetsAnAbandonedAnswerThatIsNearlyReadyFinish(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		gate := make(chan struct{})
		handler, store := newChatHandler(twoPartAnswer(gate))
		call := startChat(t, handler, uuid.New())
		call.leave()
		time.AfterFunc(2*time.Second, func() { close(gate) })
		ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
		defer cancel()
		start := time.Now()

		require.NoError(t, handler.Shutdown(ctx))

		assert.Equal(t, 2*time.Second, time.Since(start))
		require.Len(t, store.answers(), 1)
		assert.Equal(t, "first half, second half", store.answers()[0].Content)
		assert.Nil(t, store.answers()[0].Fallback)
	})
}

func TestShutdown_StopsAnAbandonedAnswerAndSavesWhatItHas(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		handler, store := newChatHandler(twoPartAnswer(nil))
		call := startChat(t, handler, uuid.New())
		call.leave()
		ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
		defer cancel()
		start := time.Now()

		require.NoError(t, handler.Shutdown(ctx))

		assert.Less(t, time.Since(start), 10*time.Second, "the process is killed 10 s after the stop signal")
		requireInterrupted(t, store, "first half, ")

		late := startChat(t, handler, uuid.New())
		<-late.finished
		assert.Contains(t, late.rec.Body.String(), `"unavailable"`)
		assert.Len(t, store.answers(), 1, "no answer may start once the server is stopping")
	})
}
