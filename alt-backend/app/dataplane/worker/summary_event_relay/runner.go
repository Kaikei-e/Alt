// Package summary_event_relay runs the summary event relay for as long as alt-data-hub lives.
package summary_event_relay

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"alt/dataplane/usecase/relay_summary_events_usecase"
)

const (
	interval   = 5 * time.Second
	runTimeout = 30 * time.Second
)

// Relay sends one batch of owed summary events.
type Relay interface {
	RelayOnce(ctx context.Context) (relay_summary_events_usecase.Result, error)
}

// Runner repeats the relay until it is stopped.
type Runner struct {
	relay  Relay
	log    *slog.Logger
	cancel context.CancelFunc
	done   sync.WaitGroup
}

// NewRunner returns a Runner that has not started yet.
func NewRunner(relay Relay, log *slog.Logger) *Runner {
	if relay == nil {
		panic("summary_event_relay: Relay is required — wire it at the composition root")
	}
	return &Runner{relay: relay, log: log}
}

// Start begins relaying in the background, the first run at once.
func (r *Runner) Start(ctx context.Context) {
	ctx, r.cancel = context.WithCancel(ctx)
	r.log.InfoContext(ctx, "datahub.summary_event_relay_enabled", "interval", interval.String())
	r.done.Go(func() {
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			r.run(ctx)
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
		}
	})
}

// Stop ends the loop and waits for the run in progress to give up.
func (r *Runner) Stop() {
	r.cancel()
	r.done.Wait()
}

func (r *Runner) run(ctx context.Context) {
	runCtx, cancel := context.WithTimeout(ctx, runTimeout)
	defer cancel()

	result, err := r.relay.RelayOnce(runCtx)
	switch {
	case ctx.Err() != nil:
		// Shutdown cut the run short; whatever it had not settled is still owed.
	case err != nil:
		r.log.ErrorContext(ctx, "summary events not delivered; retrying",
			"error", err, "failed", result.Failed, "settled", result.Settled, "retry_in", interval.String())
	case result.Settled > 0:
		r.log.InfoContext(ctx, "summary events settled", "settled", result.Settled)
	}
}
