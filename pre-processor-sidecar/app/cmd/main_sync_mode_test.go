package main

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"pre-processor-sidecar/config"
)

func TestRunDisabledMode_LogsOnceAndStaysIdleUntilCancel(t *testing.T) {
	var buf bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&buf, &slog.HandlerOptions{Level: slog.LevelInfo}))
	cfg := &config.Config{
		ServiceName:   "pre-processor-sidecar",
		InoreaderSync: config.SyncDisabled,
	}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- runDisabledMode(ctx, cfg, logger)
	}()

	// Must remain idle (not exit prematurely) while context is active.
	select {
	case err := <-done:
		t.Fatalf("runDisabledMode exited prematurely before cancellation: %v", err)
	case <-time.After(50 * time.Millisecond):
	}

	cancel()

	select {
	case err := <-done:
		require.NoError(t, err)
	case <-time.After(time.Second):
		t.Fatal("runDisabledMode did not exit after context cancellation")
	}

	lines := strings.Split(strings.TrimSpace(buf.String()), "\n")
	require.Len(t, lines, 1, "expected exactly one startup log line, got: %s", buf.String())

	var entry map[string]any
	require.NoError(t, json.Unmarshal([]byte(lines[0]), &entry))
	assert.Equal(t, "inoreader_sync_disabled", entry["msg"])
	assert.Equal(t, "WARN", entry["level"])
}

func TestRunScheduleMode_PanicsWhenNotEnabled(t *testing.T) {
	logger := slog.New(slog.DiscardHandler)
	for _, mode := range []config.SyncMode{"", config.SyncDisabled} {
		t.Run(string(mode), func(t *testing.T) {
			cfg := &config.Config{InoreaderSync: mode}
			assert.Panics(t, func() {
				_ = runScheduleMode(context.Background(), cfg, logger, nil, nil, nil)
			})
		})
	}
}
