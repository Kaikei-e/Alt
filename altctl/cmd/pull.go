package cmd

import (
	"context"
	"time"

	"github.com/alt-project/altctl/internal/compose"
	"github.com/alt-project/altctl/internal/output"
)

// Backoff waits between docker compose pull attempts (3 attempts total: 10s then 30s).
var pullRetryDelays = []time.Duration{
	10 * time.Second,
	30 * time.Second,
}

// Package-level wait seam so pull retry tests run without real sleeps.
var pullWaitFunc = waitWithContext

func waitWithContext(ctx context.Context, d time.Duration) error {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

func pullImagesWithRetry(ctx context.Context, printer *output.Printer, client *compose.Client, opts compose.PullOptions) error {
	maxAttempts := len(pullRetryDelays) + 1
	var lastErr error
	for attempt := 1; attempt <= maxAttempts; attempt++ {
		err := client.Pull(ctx, opts)
		if err == nil {
			return nil
		}
		lastErr = err
		if attempt == maxAttempts || ctx.Err() != nil {
			return lastErr
		}
		delay := pullRetryDelays[attempt-1]
		printer.Warning("Image pull attempt %d/%d failed: %v (retrying in %s)", attempt, maxAttempts, err, delay)
		if waitErr := pullWaitFunc(ctx, delay); waitErr != nil {
			return waitErr
		}
	}
	return lastErr
}
