package logger

import (
	"context"
	"log/slog"
	"os"

	"go.opentelemetry.io/contrib/bridges/otelslog"
	"go.opentelemetry.io/otel"
)

// MultiHandler fans out slog records to multiple handlers (stdout JSON + OTel).
type MultiHandler struct {
	handlers []slog.Handler
}

// levelFilterHandler bounds otelslog, which forwards every record without a level option.
type levelFilterHandler struct {
	inner slog.Handler
	level slog.Leveler
}

func (h *levelFilterHandler) Enabled(ctx context.Context, level slog.Level) bool {
	if level < h.level.Level() {
		return false
	}
	return h.inner.Enabled(ctx, level)
}

func (h *levelFilterHandler) Handle(ctx context.Context, r slog.Record) error {
	if r.Level < h.level.Level() {
		return nil
	}
	return h.inner.Handle(ctx, r)
}

func (h *levelFilterHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	return &levelFilterHandler{inner: h.inner.WithAttrs(attrs), level: h.level}
}

func (h *levelFilterHandler) WithGroup(name string) slog.Handler {
	if name == "" {
		return h
	}
	return &levelFilterHandler{inner: h.inner.WithGroup(name), level: h.level}
}

// NewMultiHandler fans out trace-annotated JSON to stdout and the global OTel LoggerProvider.
func NewMultiHandler(level slog.Leveler, serviceName string) *MultiHandler {
	jsonHandler := slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{
		Level:     level,
		AddSource: false,
	})

	if serviceName == "" {
		serviceName = "mq-hub"
	}

	otelHandler := &levelFilterHandler{
		inner: otelslog.NewHandler(
			serviceName,
			otelslog.WithLoggerProvider(otel.GetLoggerProvider()),
		),
		level: level,
	}

	return &MultiHandler{
		handlers: []slog.Handler{
			NewTraceContextHandler(jsonHandler),
			otelHandler,
		},
	}
}

// NewMultiHandlerStdoutOnly creates a handler that writes trace-annotated JSON to stdout only.
func NewMultiHandlerStdoutOnly(level slog.Level) *MultiHandler {
	jsonHandler := slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{
		Level:     level,
		AddSource: false,
	})

	return &MultiHandler{
		handlers: []slog.Handler{
			NewTraceContextHandler(jsonHandler),
		},
	}
}

// Enabled returns true if any underlying handler accepts the given level.
func (h *MultiHandler) Enabled(ctx context.Context, level slog.Level) bool {
	for _, handler := range h.handlers {
		if handler.Enabled(ctx, level) {
			return true
		}
	}
	return false
}

// Handle dispatches the log record to every enabled underlying handler.
func (h *MultiHandler) Handle(ctx context.Context, r slog.Record) error {
	for _, handler := range h.handlers {
		if handler.Enabled(ctx, r.Level) {
			_ = handler.Handle(ctx, r)
		}
	}
	return nil
}

// WithAttrs returns a MultiHandler with attrs attached to all underlying handlers.
func (h *MultiHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	newHandlers := make([]slog.Handler, len(h.handlers))
	for i, handler := range h.handlers {
		newHandlers[i] = handler.WithAttrs(attrs)
	}
	return &MultiHandler{handlers: newHandlers}
}

// WithGroup returns a MultiHandler with group name applied to all underlying handlers.
func (h *MultiHandler) WithGroup(name string) slog.Handler {
	newHandlers := make([]slog.Handler, len(h.handlers))
	for i, handler := range h.handlers {
		newHandlers[i] = handler.WithGroup(name)
	}
	return &MultiHandler{handlers: newHandlers}
}
