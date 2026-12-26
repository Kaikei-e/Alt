package summary_event_relay

import (
	"context"
	"errors"
	"log/slog"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"alt/dataplane/usecase/relay_summary_events_usecase"

	"github.com/stretchr/testify/assert"
)

type countingRelay struct {
	runs atomic.Int32
	run  func(ctx context.Context) error
}

func (c *countingRelay) RelayOnce(ctx context.Context) (relay_summary_events_usecase.Result, error) {
	c.runs.Add(1)
	if c.run == nil {
		return relay_summary_events_usecase.Result{}, nil
	}
	return relay_summary_events_usecase.Result{}, c.run(ctx)
}

func TestRunner_RelaysAtStartAndThenEveryInterval(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		relay := &countingRelay{run: func(context.Context) error { return errors.New("sovereign away") }}
		runner := NewRunner(relay, slog.New(slog.DiscardHandler))

		runner.Start(t.Context())
		synctest.Wait()
		assert.EqualValues(t, 1, relay.runs.Load(), "what a crash left behind must not wait for the first tick")

		time.Sleep(3*interval + time.Millisecond)
		synctest.Wait()
		assert.EqualValues(t, 4, relay.runs.Load(), "a failed run must not end the loop")

		runner.Stop()
		time.Sleep(3 * interval)
		assert.EqualValues(t, 4, relay.runs.Load())
	})
}

func TestRunner_GivesUpOnAHangingRunAndStopsPromptly(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		relay := &countingRelay{run: func(ctx context.Context) error {
			<-ctx.Done()
			return ctx.Err()
		}}
		runner := NewRunner(relay, slog.New(slog.DiscardHandler))

		runner.Start(t.Context())
		time.Sleep(runTimeout + interval + time.Millisecond)
		synctest.Wait()
		assert.EqualValues(t, 2, relay.runs.Load(), "a sovereign that accepts and never answers must not stop the relay")

		started := time.Now()
		runner.Stop()
		assert.Zero(t, time.Since(started), "shutdown must not wait for the timeout")
	})
}

func TestNewRunner_PanicsWithoutARelay(t *testing.T) {
	assert.Panics(t, func() { NewRunner(nil, slog.New(slog.DiscardHandler)) })
}
