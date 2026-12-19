package driver

import (
	"context"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type streamLengthReader interface {
	StreamLength(ctx context.Context, stream string) (int64, error)
}

func TestRedisDriver_StreamLength(t *testing.T) {
	newDriver := func(t *testing.T) (*RedisDriver, streamLengthReader) {
		t.Helper()
		mr := NewMiniredis(t)
		t.Cleanup(mr.Close)
		d, err := NewRedisDriver(mr.Addr())
		require.NoError(t, err)
		t.Cleanup(func() { _ = d.Close() })
		reader, ok := any(d).(streamLengthReader)
		require.True(t, ok, "RedisDriver must implement StreamLength(ctx, stream) (int64, error) using XINFO STREAM (ADR-001087)")
		return d, reader
	}

	t.Run("returns exact entry count for existing DLQ stream", func(t *testing.T) {
		d, reader := newDriver(t)
		ctx := context.Background()
		const dlq = "alt:events:articles:dlq"

		for range 3 {
			err := d.client.XAdd(ctx, &redis.XAddArgs{
				Stream: dlq,
				Values: map[string]any{"event_id": "evt-1", "dlq_reason": "max_deliveries_exceeded"},
			}).Err()
			require.NoError(t, err)
		}

		length, err := reader.StreamLength(ctx, dlq)
		require.NoError(t, err)
		assert.Equal(t, int64(3), length)
	})

	// An empty DLQ key does not exist in Redis until the first poison message is
	// XADDed; XINFO STREAM reports "ERR no such key" in that healthy state, which
	// must resolve to 0 rather than a scrape error.
	t.Run("returns zero without error when stream key does not exist yet", func(t *testing.T) {
		_, reader := newDriver(t)

		length, err := reader.StreamLength(context.Background(), "alt:events:tags:dlq")
		require.NoError(t, err)
		assert.Equal(t, int64(0), length)
	})

	t.Run("rejects malformed stream key", func(t *testing.T) {
		_, reader := newDriver(t)

		_, err := reader.StreamLength(context.Background(), "alt:events:articles:dlq evil")
		require.ErrorIs(t, err, ErrInvalidStreamKey)
	})

	// Real Redis connectivity failures must propagate so the observer preserves
	// prior state and increments error metrics instead of reporting a fake 0.
	t.Run("propagates error when Redis is unreachable", func(t *testing.T) {
		mr := NewMiniredis(t)
		d, err := NewRedisDriver(mr.Addr())
		require.NoError(t, err)
		t.Cleanup(func() { _ = d.Close() })
		reader, ok := any(d).(streamLengthReader)
		require.True(t, ok, "RedisDriver must implement StreamLength(ctx, stream) (int64, error) (ADR-001087)")
		mr.Close()

		ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
		defer cancel()

		_, err = reader.StreamLength(ctx, "alt:events:articles:dlq")
		require.Error(t, err)
	})
}
