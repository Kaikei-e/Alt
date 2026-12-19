// Package logger provides structured logging for mq-hub service with ADR 98/99 compliance.
package logger

import (
	"log/slog"
	"os"
	"strings"
)

// Logger is the global logger instance
var Logger *slog.Logger

// GlobalContext is the global ContextLogger instance for ADR 98/99 business context support
var GlobalContext *ContextLogger

// Init initializes a JSON logger with trace context support (stdout only).
func Init() *slog.Logger {
	return InitWithOTel(false)
}

// InitWithOTel initializes a JSON logger with trace context support and optional OTel log bridging.
func InitWithOTel(enableOTel bool) *slog.Logger {
	level := parseLevel(os.Getenv("LOG_LEVEL"))

	var handler slog.Handler
	if enableOTel {
		serviceName := os.Getenv("OTEL_SERVICE_NAME")
		handler = NewMultiHandler(level, serviceName)
	} else {
		handler = NewMultiHandlerStdoutOnly(level)
	}

	Logger = slog.New(handler)
	slog.SetDefault(Logger)

	GlobalContext = NewContextLogger(Logger)

	Logger.Info("Logger initialized", "level", level.String(), "otel_bridge", enableOTel)

	return Logger
}

func parseLevel(level string) slog.Level {
	switch strings.ToLower(level) {
	case "debug":
		return slog.LevelDebug
	case "warn", "warning":
		return slog.LevelWarn
	case "error":
		return slog.LevelError
	default:
		return slog.LevelInfo
	}
}
