package config

import (
	"testing"
	"time"
)

func setRequiredEnv(t *testing.T) {
	t.Helper()
	t.Setenv("CERT_SUBJECT", "test-subject")
}

func TestLoad_ProxyResponseHeaderTimeoutDefault(t *testing.T) {
	setRequiredEnv(t)

	c, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if c.ProxyResponseHeaderTimeout != 15*time.Second {
		t.Fatalf("ProxyResponseHeaderTimeout=%v want 15s", c.ProxyResponseHeaderTimeout)
	}
}

// Services whose upstream legitimately thinks for minutes (LLM inference)
// need the wait raised past the default without loosening it fleet-wide.
func TestLoad_ProxyResponseHeaderTimeoutOverride(t *testing.T) {
	setRequiredEnv(t)
	t.Setenv("PROXY_RESPONSE_HEADER_TIMEOUT", "960s")

	c, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if c.ProxyResponseHeaderTimeout != 960*time.Second {
		t.Fatalf("ProxyResponseHeaderTimeout=%v want 960s", c.ProxyResponseHeaderTimeout)
	}
}

func TestLoad_ProxyResponseHeaderTimeoutRejectsGarbage(t *testing.T) {
	setRequiredEnv(t)
	t.Setenv("PROXY_RESPONSE_HEADER_TIMEOUT", "soon")

	if _, err := Load(); err == nil {
		t.Fatal("expected an unparseable PROXY_RESPONSE_HEADER_TIMEOUT to fail startup, got nil error")
	}
}

func TestLoad_RejectsFlagPrefixInSubjectOrSANs(t *testing.T) {
	t.Run("subject_starts_with_dash", func(t *testing.T) {
		t.Setenv("CERT_SUBJECT", "--bad-flag")
		if _, err := Load(); err == nil {
			t.Fatal("expected CERT_SUBJECT starting with '-' to fail validation")
		}
	})
	t.Run("san_starts_with_dash", func(t *testing.T) {
		t.Setenv("CERT_SUBJECT", "alt-backend")
		t.Setenv("CERT_SANS", "alt-backend,--bad-san")
		if _, err := Load(); err == nil {
			t.Fatal("expected CERT_SANS entry starting with '-' to fail validation")
		}
	})
}

func TestLoad_ProxyVerifyClientDefaultsOn(t *testing.T) {
	setRequiredEnv(t)

	c, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if !c.ProxyVerifyClient {
		t.Fatal("ProxyVerifyClient=false, want true when PROXY_VERIFY_CLIENT is unset (fail-closed default)")
	}
}

func TestLoad_ProxyVerifyClientExplicitAndRejectsInvalid(t *testing.T) {
	t.Run("explicit_off", func(t *testing.T) {
		setRequiredEnv(t)
		t.Setenv("PROXY_VERIFY_CLIENT", "off")
		c, err := Load()
		if err != nil {
			t.Fatal(err)
		}
		if c.ProxyVerifyClient {
			t.Fatal("ProxyVerifyClient=true, want false when PROXY_VERIFY_CLIENT=off")
		}
	})
	t.Run("explicit_on", func(t *testing.T) {
		setRequiredEnv(t)
		t.Setenv("PROXY_VERIFY_CLIENT", "on")
		c, err := Load()
		if err != nil {
			t.Fatal(err)
		}
		if !c.ProxyVerifyClient {
			t.Fatal("ProxyVerifyClient=false, want true when PROXY_VERIFY_CLIENT=on")
		}
	})
	t.Run("invalid_value", func(t *testing.T) {
		setRequiredEnv(t)
		t.Setenv("PROXY_VERIFY_CLIENT", "maybe")
		if _, err := Load(); err == nil {
			t.Fatal("expected invalid PROXY_VERIFY_CLIENT value to fail startup, got nil error")
		}
	})
}
