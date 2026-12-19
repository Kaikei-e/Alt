package logger

import (
	"log/slog"
	"testing"
)

func TestParseLevel(t *testing.T) {
	tests := []struct {
		input    string
		expected slog.Level
	}{
		{"debug", slog.LevelDebug},
		{"DEBUG", slog.LevelDebug},
		{"info", slog.LevelInfo},
		{"INFO", slog.LevelInfo},
		{"warn", slog.LevelWarn},
		{"warning", slog.LevelWarn},
		{"error", slog.LevelError},
		{"unknown", slog.LevelInfo},
		{"", slog.LevelInfo},
	}

	for _, tt := range tests {
		t.Run(tt.input, func(t *testing.T) {
			got := parseLevel(tt.input)
			if got != tt.expected {
				t.Errorf("parseLevel(%q) = %v, want %v", tt.input, got, tt.expected)
			}
		})
	}
}

func TestInit(t *testing.T) {
	logger := Init()
	if logger == nil {
		t.Error("Init() should return a non-nil logger")
	}
	if Logger == nil {
		t.Error("Logger global should be initialized")
	}
	if GlobalContext == nil {
		t.Error("GlobalContext global should be initialized")
	}
}

func TestInitWithOTel(t *testing.T) {
	t.Run("stdout only", func(t *testing.T) {
		l := InitWithOTel(false)
		if l == nil {
			t.Fatal("InitWithOTel(false) returned nil")
		}
		mh, ok := l.Handler().(*MultiHandler)
		if !ok {
			t.Fatalf("expected *MultiHandler, got %T", l.Handler())
		}
		if len(mh.handlers) != 1 {
			t.Errorf("expected 1 handler when OTel disabled, got %d", len(mh.handlers))
		}
	})

	t.Run("with otel bridge", func(t *testing.T) {
		l := InitWithOTel(true)
		if l == nil {
			t.Fatal("InitWithOTel(true) returned nil")
		}
		mh, ok := l.Handler().(*MultiHandler)
		if !ok {
			t.Fatalf("expected *MultiHandler, got %T", l.Handler())
		}
		if len(mh.handlers) != 2 {
			t.Errorf("expected 2 handlers when OTel enabled, got %d", len(mh.handlers))
		}
	})
}
