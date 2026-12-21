package config

import (
	"strings"
	"testing"
)

func TestRecapWorkerURL_DefaultIsHTTPS9443(t *testing.T) {
	clearTestEnv()
	t.Setenv("IMAGE_PROXY_SECRET", "test-image-proxy-secret")
	t.Setenv("RECAP_WORKER_URL", "")
	defer clearTestEnv()

	cfg, err := NewConfig()
	if err != nil {
		t.Fatalf("NewConfig() unexpected error: %v", err)
	}
	const want = "https://recap-worker:9443"
	if cfg.Recap.WorkerURL != want {
		t.Fatalf("Recap.WorkerURL = %q, want %q", cfg.Recap.WorkerURL, want)
	}
}

func TestRecapWorkerURL_RejectsPlaintextHTTP(t *testing.T) {
	clearTestEnv()
	t.Setenv("IMAGE_PROXY_SECRET", "test-image-proxy-secret")
	t.Setenv("RECAP_WORKER_URL", "http://recap-worker:9005")
	defer clearTestEnv()

	_, err := NewConfig()
	if err == nil {
		t.Fatal("NewConfig() accepted plaintext RECAP_WORKER_URL=http://recap-worker:9005, want error")
	}
	if !strings.Contains(strings.ToLower(err.Error()), "https") {
		t.Fatalf("NewConfig() error = %q, want it to mention https", err.Error())
	}
}

func TestRecapWorkerURL_AcceptsHTTPS(t *testing.T) {
	clearTestEnv()
	t.Setenv("IMAGE_PROXY_SECRET", "test-image-proxy-secret")
	t.Setenv("RECAP_WORKER_URL", "https://recap-worker.internal:9443")
	defer clearTestEnv()

	cfg, err := NewConfig()
	if err != nil {
		t.Fatalf("NewConfig() unexpected error for valid https RECAP_WORKER_URL: %v", err)
	}
	if cfg.Recap.WorkerURL != "https://recap-worker.internal:9443" {
		t.Fatalf("Recap.WorkerURL = %q, want %q", cfg.Recap.WorkerURL, "https://recap-worker.internal:9443")
	}
}
