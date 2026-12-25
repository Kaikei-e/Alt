package main

import (
	"context"
	"maps"
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"mq-hub/config"
	"mq-hub/domain"
	"mq-hub/driver"
	"mq-hub/gateway"
	"mq-hub/usecase"
)

type fakeDLQReader struct {
	mu      sync.Mutex
	lengths map[domain.StreamKey]int64
	info    map[domain.StreamKey]domain.StreamInfo
	calls   int
}

func (f *fakeDLQReader) StreamLength(_ context.Context, stream domain.StreamKey) (int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	return f.lengths[stream], nil
}

func (f *fakeDLQReader) GetStreamInfo(_ context.Context, stream domain.StreamKey) (*domain.StreamInfo, error) {
	info := f.info[stream]
	return &info, nil
}

func (f *fakeDLQReader) callCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls
}

func (f *fakeDLQReader) setLength(stream domain.StreamKey, n int64) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.lengths[stream] = n
}

func gatherDLQGauge(t *testing.T, stream string) (float64, bool) {
	t.Helper()
	return gatherGauge(t, "mqhub_dlq_stream_length", map[string]string{"stream": stream})
}

func gatherGauge(t *testing.T, name string, labels map[string]string) (float64, bool) {
	t.Helper()
	mfs, err := prometheus.DefaultGatherer.Gather()
	require.NoError(t, err)
	for _, mf := range mfs {
		if mf.GetName() != name {
			continue
		}
		for _, m := range mf.GetMetric() {
			got := make(map[string]string)
			for _, lp := range m.GetLabel() {
				got[lp.GetName()] = lp.GetValue()
			}
			if maps.Equal(got, labels) {
				return m.GetGauge().GetValue(), true
			}
		}
	}
	return 0, false
}

func TestStartDLQObserverLoop_ExportsPendingPerConsumerGroup(t *testing.T) {
	srv := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: srv.Addr()})
	t.Cleanup(func() { require.NoError(t, rdb.Close()) })

	stream, group := domain.StreamKeyArticles.String(), domain.ConsumerGroupPreProcessor.String()
	labels := map[string]string{"stream": stream, "group": group}
	ctx := t.Context()
	for _, s := range []string{stream, domain.StreamKeyTags.String()} {
		require.NoError(t, rdb.XGroupCreateMkStream(ctx, s, group, "0").Err())
	}
	id, err := rdb.XAdd(ctx, &redis.XAddArgs{Stream: stream, Values: map[string]any{"event_id": "evt"}}).Result()
	require.NoError(t, err)
	require.NoError(t, rdb.XReadGroup(ctx, &redis.XReadGroupArgs{Group: group, Consumer: "c", Streams: []string{stream, ">"}}).Err())

	drv, err := driver.NewRedisDriver(srv.Addr())
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, drv.Close()) })

	loopCtx, stop := context.WithCancel(ctx)
	defer stop()
	startDLQObserverLoop(loopCtx, gateway.NewStreamGateway(drv), &config.Config{StreamTrimInterval: 10 * time.Millisecond})

	pending, ok := gatherGauge(t, "mqhub_consumer_group_pending", labels)
	require.True(t, ok, "an event nobody has acknowledged must be visible while it is still outside the DLQ")
	assert.InDelta(t, 1, pending, 0)

	require.NoError(t, rdb.XAck(ctx, stream, group, id).Err())
	assert.Eventually(t, func() bool {
		pending, ok := gatherGauge(t, "mqhub_consumer_group_pending", labels)
		return ok && pending == 0
	}, time.Second, 5*time.Millisecond)
}

func TestStartDLQObserverLoop_ExportsLastPublishTime(t *testing.T) {
	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	startDLQObserverLoop(ctx, &fakeDLQReader{info: map[domain.StreamKey]domain.StreamInfo{
		domain.StreamKeyArticles: {LastEntryID: "1762900000250-0"},
	}}, &config.Config{StreamTrimInterval: time.Hour})

	const name = "mqhub_stream_last_publish_timestamp_seconds"
	published, ok := gatherGauge(t, name, map[string]string{"stream": domain.StreamKeyArticles.String()})
	require.True(t, ok, "mq-hub must remember when a stream was last published to, across its own restarts")
	assert.InDelta(t, 1762900000.25, published, 0.001)

	never, ok := gatherGauge(t, name, map[string]string{"stream": domain.StreamKeyTags.String()})
	require.True(t, ok)
	assert.Zero(t, never)
}

func TestStartDLQObserverLoop_SeedsSynchronouslyAndPollsWhenTrimDisabled(t *testing.T) {
	reader := &fakeDLQReader{
		lengths: map[domain.StreamKey]int64{
			domain.StreamKeyArticlesDLQ: 0,
			domain.StreamKeyTagsDLQ:     0,
		},
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	cfg := &config.Config{
		StreamHardMaxLen:   0,
		StreamTrimInterval: 15 * time.Millisecond,
	}

	startDLQObserverLoop(ctx, reader, cfg)

	// Synchronous seed must already have queried every DLQ stream before returning.
	assert.GreaterOrEqual(t, reader.callCount(), len(domain.DLQStreamKeys()))
	articlesVal, articlesOK := gatherDLQGauge(t, domain.StreamKeyArticlesDLQ.String())
	require.True(t, articlesOK)
	assert.Zero(t, articlesVal)
	tagsVal, tagsOK := gatherDLQGauge(t, domain.StreamKeyTagsDLQ.String())
	require.True(t, tagsOK)
	assert.Zero(t, tagsVal)

	reader.setLength(domain.StreamKeyTagsDLQ, 3)

	require.Eventually(t, func() bool {
		v, ok := gatherDLQGauge(t, domain.StreamKeyTagsDLQ.String())
		return ok && v == 3
	}, time.Second, 5*time.Millisecond)
}

func TestNewHTTPServer_WriteTimeoutExceedsMaxTagGenerationWait(t *testing.T) {
	mux := http.NewServeMux()
	srv := newHTTPServer(":9100", mux)

	if srv.Addr != ":9100" {
		t.Errorf("Addr = %q, want %q", srv.Addr, ":9100")
	}
	if srv.Handler != mux {
		t.Error("Handler does not match provided mux")
	}

	maxTagWait := time.Duration(usecase.MaxTagGenerationTimeoutMs) * time.Millisecond
	minWriteTimeout := maxTagWait + 5*time.Second
	if srv.WriteTimeout < minWriteTimeout {
		t.Fatalf("WriteTimeout = %v, want >= %v (MaxTagGenerationTimeoutMs + cleanup margin)", srv.WriteTimeout, minWriteTimeout)
	}

	if srv.ReadHeaderTimeout <= 0 || srv.ReadHeaderTimeout > 10*time.Second {
		t.Errorf("ReadHeaderTimeout = %v, want in (0s, 10s]", srv.ReadHeaderTimeout)
	}
	if srv.ReadTimeout <= 0 || srv.ReadTimeout > 30*time.Second {
		t.Errorf("ReadTimeout = %v, want in (0s, 30s]", srv.ReadTimeout)
	}
	if srv.IdleTimeout <= 0 {
		t.Errorf("IdleTimeout = %v, want > 0", srv.IdleTimeout)
	}
	if srv.MaxHeaderBytes != 1<<20 {
		t.Errorf("MaxHeaderBytes = %d, want %d", srv.MaxHeaderBytes, 1<<20)
	}
}

func TestNewMTLSHTTPServer_WriteTimeoutExceedsMaxTagGenerationWait(t *testing.T) {
	mux := http.NewServeMux()
	srv := newMTLSHTTPServer(":9443", nil, mux)

	maxTagWait := time.Duration(usecase.MaxTagGenerationTimeoutMs) * time.Millisecond
	minWriteTimeout := maxTagWait + 5*time.Second
	if srv.WriteTimeout < minWriteTimeout {
		t.Fatalf("WriteTimeout = %v, want >= %v", srv.WriteTimeout, minWriteTimeout)
	}
	if srv.IdleTimeout <= 0 || srv.IdleTimeout > 60*time.Second {
		t.Errorf("IdleTimeout = %v, want in (0s, 60s]", srv.IdleTimeout)
	}
}
