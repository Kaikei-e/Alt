package main

import (
	"context"
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"mq-hub/config"
	"mq-hub/domain"
	"mq-hub/usecase"
)

type fakeDLQReader struct {
	mu      sync.Mutex
	lengths map[domain.StreamKey]int64
	calls   int
}

func (f *fakeDLQReader) StreamLength(_ context.Context, stream domain.StreamKey) (int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	return f.lengths[stream], nil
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
	mfs, err := prometheus.DefaultGatherer.Gather()
	require.NoError(t, err)
	for _, mf := range mfs {
		if mf.GetName() != "mqhub_dlq_stream_length" {
			continue
		}
		for _, m := range mf.GetMetric() {
			for _, lp := range m.GetLabel() {
				if lp.GetName() == "stream" && lp.GetValue() == stream {
					return m.GetGauge().GetValue(), true
				}
			}
		}
	}
	return 0, false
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
