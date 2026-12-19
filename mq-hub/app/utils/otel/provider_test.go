package otel

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"mq-hub/internal/fsperm"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/log"
	sdklog "go.opentelemetry.io/otel/sdk/log"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	plogs "go.opentelemetry.io/proto/otlp/collector/logs/v1"
	ptrace "go.opentelemetry.io/proto/otlp/collector/trace/v1"
	"google.golang.org/protobuf/proto"
)

func TestProvider_InitAndExport(t *testing.T) {
	originalTracer := otel.GetTracerProvider()
	originalLogger := otel.GetLoggerProvider()
	defer func() {
		otel.SetTracerProvider(originalTracer)
		otel.SetLoggerProvider(originalLogger)
	}()

	var traceReqCount, logReqCount int32
	var traceAuth, logAuth string
	var mu sync.Mutex
	var lastTraceBody, lastLogBody []byte

	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		mu.Lock()
		defer mu.Unlock()

		switch r.URL.Path {
		case "/v1/traces":
			atomic.AddInt32(&traceReqCount, 1)
			traceAuth = r.Header.Get("Authorization")
			lastTraceBody = body
		case "/v1/logs":
			atomic.AddInt32(&logReqCount, 1)
			logAuth = r.Header.Get("Authorization")
			lastLogBody = body
		default:
			t.Errorf("Unexpected path: %s", r.URL.Path)
		}

		if r.Header.Get("Content-Type") != "application/x-protobuf" {
			t.Errorf("Expected protobuf content type, got %s", r.Header.Get("Content-Type"))
		}

		w.WriteHeader(http.StatusOK)
	}))
	defer ts.Close()

	tokenContent := "valid-mqhub-token-123="
	tokenPath := filepath.Join(t.TempDir(), "rask_ingest_token")
	require.NoError(t, os.WriteFile(tokenPath, []byte(tokenContent+"\n"), fsperm.SecretFile))

	t.Setenv("OTEL_ENABLED", "true")
	t.Setenv("OTEL_SERVICE_NAME", "mq-hub")
	t.Setenv("OTEL_EXPORTER_OTLP_ENDPOINT", ts.URL)
	t.Setenv("RASK_INGEST_TOKEN", "")
	t.Setenv("RASK_INGEST_TOKEN_FILE", tokenPath)

	cfg, err := ConfigFromEnv()
	require.NoError(t, err)

	ctx := context.Background()
	shutdown, err := InitProvider(ctx, cfg)
	require.NoError(t, err)
	defer func() {
		ctxShut, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = shutdown(ctxShut)
	}()

	tracer := otel.Tracer("mq-hub-test")
	_, span := tracer.Start(ctx, "mq-hub-test-span")
	span.End()

	otelLogger := otel.GetLoggerProvider().Logger("mq-hub-test")
	var rec log.Record
	rec.SetSeverityText("INFO")
	otelLogger.Emit(ctx, rec)

	ctxFlush, flushCancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer flushCancel()

	tp, ok := otel.GetTracerProvider().(*sdktrace.TracerProvider)
	require.True(t, ok, "TracerProvider should be *sdktrace.TracerProvider")
	require.NoError(t, tp.ForceFlush(ctxFlush))

	lp, ok := otel.GetLoggerProvider().(*sdklog.LoggerProvider)
	require.True(t, ok, "LoggerProvider should be *sdklog.LoggerProvider")
	require.NoError(t, lp.ForceFlush(ctxFlush))

	mu.Lock()
	defer mu.Unlock()

	assert.Positive(t, atomic.LoadInt32(&traceReqCount), "expected trace export requests")
	assert.Positive(t, atomic.LoadInt32(&logReqCount), "expected log export requests")
	assert.Equal(t, "Bearer "+tokenContent, traceAuth)
	assert.Equal(t, "Bearer "+tokenContent, logAuth)

	var traceReq ptrace.ExportTraceServiceRequest
	require.NoError(t, proto.Unmarshal(lastTraceBody, &traceReq))
	require.NotEmpty(t, traceReq.GetResourceSpans())
	require.NotEmpty(t, traceReq.GetResourceSpans()[0].GetScopeSpans())
	require.NotEmpty(t, traceReq.GetResourceSpans()[0].GetScopeSpans()[0].GetSpans())

	var logReq plogs.ExportLogsServiceRequest
	require.NoError(t, proto.Unmarshal(lastLogBody, &logReq))
	require.NotEmpty(t, logReq.GetResourceLogs())
	require.NotEmpty(t, logReq.GetResourceLogs()[0].GetScopeLogs())
	require.NotEmpty(t, logReq.GetResourceLogs()[0].GetScopeLogs()[0].GetLogRecords())
}

func TestProvider_RedirectRefused(t *testing.T) {
	originalTracer := otel.GetTracerProvider()
	originalLogger := otel.GetLoggerProvider()
	defer func() {
		otel.SetTracerProvider(originalTracer)
		otel.SetLoggerProvider(originalLogger)
	}()

	var destHits int32
	dest := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		atomic.AddInt32(&destHits, 1)
		w.WriteHeader(http.StatusOK)
	}))
	defer dest.Close()

	var originHits int32
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&originHits, 1)
		http.Redirect(w, r, dest.URL+"/v1/traces", http.StatusTemporaryRedirect)
	}))
	defer origin.Close()

	ctx := context.Background()
	shutdown, err := InitProvider(ctx, Config{
		ServiceName:  "mq-hub",
		OTLPEndpoint: origin.URL,
		Enabled:      true,
		IngestToken:  "valid-mqhub-token-123=",
	})
	require.NoError(t, err)
	defer func() {
		ctxShut, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = shutdown(ctxShut)
	}()

	_, span := otel.Tracer("mq-hub-test").Start(ctx, "redirect-span")
	span.End()

	ctxFlush, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	tp, ok := otel.GetTracerProvider().(*sdktrace.TracerProvider)
	require.True(t, ok)
	require.Error(t, tp.ForceFlush(ctxFlush), "redirect must be refused")
	assert.Positive(t, atomic.LoadInt32(&originHits))
	assert.Equal(t, int32(0), atomic.LoadInt32(&destHits), "redirect target must receive zero requests")
}

func TestProvider_InvalidTokenDoesNotLeakSecret(t *testing.T) {
	badToken := "bad token with spaces !@#"
	_, err := InitProvider(context.Background(), Config{
		ServiceName:  "mq-hub",
		OTLPEndpoint: "http://rask-log-aggregator:4318",
		Enabled:      true,
		IngestToken:  badToken,
	})
	require.Error(t, err)
	assert.NotContains(t, err.Error(), badToken)
}

func TestProvider_DisabledReturnsNoop(t *testing.T) {
	t.Setenv("OTEL_ENABLED", "false")
	t.Setenv("RASK_INGEST_TOKEN", "")
	t.Setenv("RASK_INGEST_TOKEN_FILE", filepath.Join(t.TempDir(), "nonexistent"))

	cfg, err := ConfigFromEnv()
	require.NoError(t, err)
	assert.False(t, cfg.Enabled)

	shutdown, err := InitProvider(context.Background(), cfg)
	require.NoError(t, err)
	require.NoError(t, shutdown(context.Background()))
}
