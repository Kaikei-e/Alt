package logger

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"

	"go.opentelemetry.io/otel"
	sdklog "go.opentelemetry.io/otel/sdk/log"
)

type memoryLogExporter struct {
	mu      sync.Mutex
	records []sdklog.Record
}

func (e *memoryLogExporter) Export(_ context.Context, records []sdklog.Record) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, r := range records {
		e.records = append(e.records, r.Clone())
	}
	return nil
}

func (e *memoryLogExporter) Shutdown(context.Context) error   { return nil }
func (e *memoryLogExporter) ForceFlush(context.Context) error { return nil }

func (e *memoryLogExporter) bodies() []string {
	e.mu.Lock()
	defer e.mu.Unlock()
	out := make([]string, 0, len(e.records))
	for _, r := range e.records {
		out = append(out, r.Body().AsString())
	}
	return out
}

func captureStdout(t *testing.T, fn func()) string {
	t.Helper()
	orig := os.Stdout
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatalf("os.Pipe: %v", err)
	}
	os.Stdout = w
	var buf bytes.Buffer
	done := make(chan struct{})
	go func() {
		_, _ = io.Copy(&buf, r)
		close(done)
	}()
	defer func() {
		os.Stdout = orig
		_ = w.Close()
		<-done
		_ = r.Close()
	}()
	fn()
	_ = w.Close()
	<-done
	return buf.String()
}

func installMemoryLoggerProvider(t *testing.T) *memoryLogExporter {
	t.Helper()
	orig := otel.GetLoggerProvider()
	exp := &memoryLogExporter{}
	lp := sdklog.NewLoggerProvider(sdklog.WithProcessor(sdklog.NewSimpleProcessor(exp)))
	otel.SetLoggerProvider(lp)
	t.Cleanup(func() {
		_ = lp.Shutdown(context.Background())
		otel.SetLoggerProvider(orig)
	})
	return exp
}

func TestMultiHandler_Enabled(t *testing.T) {
	h := NewMultiHandlerStdoutOnly(slog.LevelInfo)

	if !h.Enabled(context.Background(), slog.LevelInfo) {
		t.Error("Expected INFO level to be enabled")
	}

	if h.Enabled(context.Background(), slog.LevelDebug) {
		t.Error("Expected DEBUG level to be disabled")
	}
}

func TestMultiHandler_WithAttrs(t *testing.T) {
	h := NewMultiHandlerStdoutOnly(slog.LevelInfo)
	attrs := []slog.Attr{slog.String("key", "value")}

	newHandler := h.WithAttrs(attrs)

	// Verify it returns a new handler (not the same instance)
	if newHandler == h {
		t.Error("WithAttrs should return a new handler instance")
	}

	// Verify it's still a MultiHandler
	if _, ok := newHandler.(*MultiHandler); !ok {
		t.Error("WithAttrs should return a MultiHandler")
	}
}

func TestMultiHandler_WithGroup(t *testing.T) {
	h := NewMultiHandlerStdoutOnly(slog.LevelInfo)

	newHandler := h.WithGroup("testgroup")

	if newHandler == h {
		t.Error("WithGroup should return a new handler instance")
	}

	if _, ok := newHandler.(*MultiHandler); !ok {
		t.Error("WithGroup should return a MultiHandler")
	}
}

func TestNewMultiHandler_WithOTel(t *testing.T) {
	// Test that NewMultiHandler creates a handler with 2 handlers (stdout + otelslog)
	h := NewMultiHandler(slog.LevelInfo)

	if len(h.handlers) != 2 {
		t.Errorf("Expected 2 handlers, got %d", len(h.handlers))
	}

	// Test that it's enabled for INFO level
	if !h.Enabled(context.Background(), slog.LevelInfo) {
		t.Error("Expected INFO level to be enabled")
	}
}

func TestMultiHandler_LevelFiltering(t *testing.T) {
	exp := installMemoryLoggerProvider(t)
	var h *MultiHandler
	out := captureStdout(t, func() {
		h = NewMultiHandler(slog.LevelInfo)
		if h.Enabled(context.Background(), slog.LevelDebug) {
			t.Error("expected DEBUG to be disabled at level INFO")
		}
		if !h.Enabled(context.Background(), slog.LevelInfo) {
			t.Error("expected INFO to be enabled at level INFO")
		}
		log := slog.New(h)
		log.Debug("debug-msg")
		log.Info("info-msg")
	})

	if strings.Contains(out, "debug-msg") {
		t.Errorf("DEBUG reached stdout: %s", out)
	}
	if !strings.Contains(out, "info-msg") {
		t.Errorf("INFO did not reach stdout: %s", out)
	}
	bodies := exp.bodies()
	if slices.Contains(bodies, "debug-msg") {
		t.Errorf("DEBUG reached OTel exporter: %v", bodies)
	}
	if !slices.Contains(bodies, "info-msg") {
		t.Errorf("INFO did not reach OTel exporter: %v", bodies)
	}
}
