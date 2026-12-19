package main

import (
	"net/http"
	"testing"
	"time"

	"mq-hub/usecase"
)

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
