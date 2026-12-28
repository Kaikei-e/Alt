package config

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"log/slog"
	"net/netip"
	"os"
	"path/filepath"
	"testing"
	"time"

	"auth-hub/internal/fsperm"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func generateTestEd25519Key(t *testing.T) ed25519.PrivateKey {
	t.Helper()
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	require.NoError(t, err)
	return priv
}

func writeEd25519SigningKeyFile(t *testing.T) (string, ed25519.PrivateKey) {
	t.Helper()
	priv := generateTestEd25519Key(t)
	der, err := x509.MarshalPKCS8PrivateKey(priv)
	require.NoError(t, err)
	pemBytes := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})
	keyPath := filepath.Join(t.TempDir(), "signing-key.pem")
	require.NoError(t, os.WriteFile(keyPath, pemBytes, fsperm.SecretFile))
	return keyPath, priv
}

func mustTrustedCIDRs(t *testing.T, cidrs ...string) []netip.Prefix {
	t.Helper()
	out := make([]netip.Prefix, 0, len(cidrs))
	for _, s := range cidrs {
		p, err := netip.ParsePrefix(s)
		require.NoError(t, err)
		out = append(out, p.Masked())
	}
	return out
}

func TestLoad(t *testing.T) {
	keyFile, _ := writeEd25519SigningKeyFile(t)
	t.Setenv("TRUSTED_PROXY_CIDRS", "172.18.0.0/16")

	tests := []struct {
		name        string
		setupEnv    func(t *testing.T)
		expected    *Config
		wantErr     bool
		errContains string
	}{
		{
			name: "default configuration when no env vars set (missing CSRF_SECRET)",
			setupEnv: func(t *testing.T) {
				require.NoError(t, os.Unsetenv("KRATOS_URL"))
				require.NoError(t, os.Unsetenv("PORT"))
				require.NoError(t, os.Unsetenv("CACHE_TTL"))
				require.NoError(t, os.Unsetenv("CSRF_SECRET"))
				require.NoError(t, os.Unsetenv("BACKEND_TOKEN_SIGNING_KEY_FILE"))
				require.NoError(t, os.Unsetenv("INTERNAL_AUTH_SECRET"))
			},
			expected:    nil,
			wantErr:     true,
			errContains: "CSRF_SECRET is required",
		},
		{
			name: "custom configuration from environment variables",
			setupEnv: func(t *testing.T) {
				t.Setenv("KRATOS_URL", "http://custom-kratos:4444")
				t.Setenv("PORT", "9999")
				t.Setenv("CACHE_TTL", "30s")
				t.Setenv("CSRF_SECRET", "this-is-a-valid-csrf-secret-that-is-at-least-32-chars")
				t.Setenv("BACKEND_TOKEN_SIGNING_KEY_FILE", keyFile)
				t.Setenv("INTERNAL_AUTH_SECRET", "this-is-a-distinct-internal-auth-secret-32-chars")
			},
			expected: &Config{
				KratosURL:  "http://custom-kratos:4444",
				Port:       "9999",
				CacheTTL:   30 * time.Second,
				CSRFSecret: "this-is-a-valid-csrf-secret-that-is-at-least-32-chars",
			},
			wantErr: false,
		},
		{
			name: "invalid cache TTL format returns error",
			setupEnv: func(t *testing.T) {
				t.Setenv("CACHE_TTL", "invalid")
			},
			expected:    nil,
			wantErr:     true,
			errContains: "invalid CACHE_TTL",
		},
		{
			name: "partial configuration with defaults",
			setupEnv: func(t *testing.T) {
				t.Setenv("KRATOS_URL", "http://localhost:4433")
				t.Setenv("CSRF_SECRET", "this-is-a-valid-csrf-secret-that-is-at-least-32-chars")
				t.Setenv("BACKEND_TOKEN_SIGNING_KEY_FILE", keyFile)
				t.Setenv("INTERNAL_AUTH_SECRET", "this-is-a-distinct-internal-auth-secret-32-chars")
				require.NoError(t, os.Unsetenv("PORT"))
				require.NoError(t, os.Unsetenv("CACHE_TTL"))
			},
			expected: &Config{
				KratosURL:  "http://localhost:4433",
				Port:       "8888",
				CacheTTL:   60 * time.Second,
				CSRFSecret: "this-is-a-valid-csrf-secret-that-is-at-least-32-chars",
			},
			wantErr: false,
		},
		{
			name: "INTROSPECT_RATE_LIMIT=NaN is rejected",
			setupEnv: func(t *testing.T) {
				t.Setenv("CSRF_SECRET", "this-is-a-valid-csrf-secret-that-is-at-least-32-chars")
				t.Setenv("BACKEND_TOKEN_SIGNING_KEY_FILE", keyFile)
				t.Setenv("INTERNAL_AUTH_SECRET", "this-is-a-distinct-internal-auth-secret-32-chars")
				t.Setenv("INTROSPECT_RATE_LIMIT", "NaN")
			},
			expected:    nil,
			wantErr:     true,
			errContains: "must be a finite positive number",
		},
		{
			name: "INTROSPECT_RATE_LIMIT=+Inf is rejected",
			setupEnv: func(t *testing.T) {
				t.Setenv("CSRF_SECRET", "this-is-a-valid-csrf-secret-that-is-at-least-32-chars")
				t.Setenv("BACKEND_TOKEN_SIGNING_KEY_FILE", keyFile)
				t.Setenv("INTERNAL_AUTH_SECRET", "this-is-a-distinct-internal-auth-secret-32-chars")
				t.Setenv("INTROSPECT_RATE_LIMIT", "+Inf")
			},
			expected:    nil,
			wantErr:     true,
			errContains: "must be a finite positive number",
		},
		{
			name: "INTROSPECT_RATE_LIMIT=-Inf is rejected",
			setupEnv: func(t *testing.T) {
				t.Setenv("CSRF_SECRET", "this-is-a-valid-csrf-secret-that-is-at-least-32-chars")
				t.Setenv("BACKEND_TOKEN_SIGNING_KEY_FILE", keyFile)
				t.Setenv("INTERNAL_AUTH_SECRET", "this-is-a-distinct-internal-auth-secret-32-chars")
				t.Setenv("INTROSPECT_RATE_LIMIT", "-Inf")
			},
			expected:    nil,
			wantErr:     true,
			errContains: "must be a finite positive number",
		},
		{
			name: "INTROSPECT_RATE_LIMIT=20.0 is accepted",
			setupEnv: func(t *testing.T) {
				t.Setenv("CSRF_SECRET", "this-is-a-valid-csrf-secret-that-is-at-least-32-chars")
				t.Setenv("BACKEND_TOKEN_SIGNING_KEY_FILE", keyFile)
				t.Setenv("INTERNAL_AUTH_SECRET", "this-is-a-distinct-internal-auth-secret-32-chars")
				t.Setenv("INTROSPECT_RATE_LIMIT", "20.0")
			},
			expected: &Config{
				KratosURL:           "http://kratos:4433",
				Port:                "8888",
				CacheTTL:            60 * time.Second,
				CSRFSecret:          "this-is-a-valid-csrf-secret-that-is-at-least-32-chars",
				IntrospectRateLimit: 20.0,
			},
			wantErr: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tt.setupEnv(t)

			got, err := Load()

			if tt.wantErr {
				require.Error(t, err)
				if tt.errContains != "" {
					assert.Contains(t, err.Error(), tt.errContains)
				}
				return
			}

			require.NoError(t, err)
			assert.NotNil(t, got)
			assert.Equal(t, tt.expected.KratosURL, got.KratosURL)
			assert.Equal(t, tt.expected.Port, got.Port)
			assert.Equal(t, tt.expected.CacheTTL, got.CacheTTL)
		})
	}
}

func TestLoad_BackendTokenSigningKeyFile(t *testing.T) {
	setBaseEnv := func(t *testing.T) {
		t.Helper()
		t.Setenv("CSRF_SECRET", "this-is-a-valid-csrf-secret-that-is-at-least-32-chars")
		t.Setenv("INTERNAL_AUTH_SECRET", "this-is-a-distinct-internal-auth-secret-32-chars")
		t.Setenv("TRUSTED_PROXY_CIDRS", "172.18.0.0/16")
	}

	t.Run("loads valid PKCS8 Ed25519 private key", func(t *testing.T) {
		setBaseEnv(t)
		keyFile, priv := writeEd25519SigningKeyFile(t)
		t.Setenv("BACKEND_TOKEN_SIGNING_KEY_FILE", keyFile)

		cfg, err := Load()
		require.NoError(t, err)
		assert.True(t, priv.Equal(cfg.BackendTokenSigningKey))
	})

	t.Run("fails when BACKEND_TOKEN_SIGNING_KEY_FILE is unset", func(t *testing.T) {
		setBaseEnv(t)
		t.Setenv("BACKEND_TOKEN_SIGNING_KEY_FILE", "")
		require.NoError(t, os.Unsetenv("BACKEND_TOKEN_SIGNING_KEY_FILE"))

		_, err := Load()
		require.Error(t, err)
		assert.Contains(t, err.Error(), "BACKEND_TOKEN_SIGNING_KEY_FILE")
	})

	t.Run("ignores legacy BACKEND_TOKEN_SECRET and BACKEND_TOKEN_SECRET_FILE", func(t *testing.T) {
		setBaseEnv(t)
		t.Setenv("BACKEND_TOKEN_SIGNING_KEY_FILE", "")
		require.NoError(t, os.Unsetenv("BACKEND_TOKEN_SIGNING_KEY_FILE"))
		legacyFile := filepath.Join(t.TempDir(), "legacy.txt")
		require.NoError(t, os.WriteFile(legacyFile, []byte("this-is-a-valid-backend-token-secret-32-chars-long"), fsperm.SecretFile))
		t.Setenv("BACKEND_TOKEN_SECRET", "this-is-a-valid-backend-token-secret-32-chars-long")
		t.Setenv("BACKEND_TOKEN_SECRET_FILE", legacyFile)

		_, err := Load()
		require.Error(t, err)
		assert.Contains(t, err.Error(), "BACKEND_TOKEN_SIGNING_KEY_FILE")
	})

	t.Run("fails when key file does not exist", func(t *testing.T) {
		setBaseEnv(t)
		t.Setenv("BACKEND_TOKEN_SIGNING_KEY_FILE", filepath.Join(t.TempDir(), "missing.pem"))

		_, err := Load()
		require.Error(t, err)
		assert.Contains(t, err.Error(), "BACKEND_TOKEN_SIGNING_KEY_FILE")
	})

	t.Run("fails when key file is not PEM", func(t *testing.T) {
		setBaseEnv(t)
		badFile := filepath.Join(t.TempDir(), "bad.pem")
		require.NoError(t, os.WriteFile(badFile, []byte("not-a-pem-file"), fsperm.SecretFile))
		t.Setenv("BACKEND_TOKEN_SIGNING_KEY_FILE", badFile)

		_, err := Load()
		require.Error(t, err)
		assert.Contains(t, err.Error(), "BACKEND_TOKEN_SIGNING_KEY_FILE")
	})

	t.Run("fails when key file is an Ed25519 public key instead of private key", func(t *testing.T) {
		setBaseEnv(t)
		pub, _, err := ed25519.GenerateKey(rand.Reader)
		require.NoError(t, err)
		spki, err := x509.MarshalPKIXPublicKey(pub)
		require.NoError(t, err)
		pubFile := filepath.Join(t.TempDir(), "pub.pem")
		require.NoError(t, os.WriteFile(pubFile, pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: spki}), fsperm.SecretFile))
		t.Setenv("BACKEND_TOKEN_SIGNING_KEY_FILE", pubFile)

		_, err = Load()
		require.Error(t, err)
		assert.Contains(t, err.Error(), "BACKEND_TOKEN_SIGNING_KEY_FILE")
	})

	t.Run("fails when PKCS8 private key is ECDSA instead of Ed25519", func(t *testing.T) {
		setBaseEnv(t)
		ecKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		require.NoError(t, err)
		der, err := x509.MarshalPKCS8PrivateKey(ecKey)
		require.NoError(t, err)
		ecFile := filepath.Join(t.TempDir(), "ec.pem")
		require.NoError(t, os.WriteFile(ecFile, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}), fsperm.SecretFile))
		t.Setenv("BACKEND_TOKEN_SIGNING_KEY_FILE", ecFile)

		_, err = Load()
		require.Error(t, err)
		assert.Contains(t, err.Error(), "BACKEND_TOKEN_SIGNING_KEY_FILE")
	})

	t.Run("fails when PEM contains a trailing second block", func(t *testing.T) {
		setBaseEnv(t)
		der1, err := x509.MarshalPKCS8PrivateKey(generateTestEd25519Key(t))
		require.NoError(t, err)
		der2, err := x509.MarshalPKCS8PrivateKey(generateTestEd25519Key(t))
		require.NoError(t, err)
		twoBlocks := append(
			pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der1}),
			pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der2})...,
		)
		keyPath := filepath.Join(t.TempDir(), "two-blocks.pem")
		require.NoError(t, os.WriteFile(keyPath, twoBlocks, fsperm.SecretFile))
		t.Setenv("BACKEND_TOKEN_SIGNING_KEY_FILE", keyPath)

		_, err = Load()
		require.Error(t, err)
		assert.Contains(t, err.Error(), "BACKEND_TOKEN_SIGNING_KEY_FILE")
	})

	t.Run("fails when PEM block type is ENCRYPTED PRIVATE KEY", func(t *testing.T) {
		setBaseEnv(t)
		der, err := x509.MarshalPKCS8PrivateKey(generateTestEd25519Key(t))
		require.NoError(t, err)
		encFile := filepath.Join(t.TempDir(), "encrypted.pem")
		require.NoError(t, os.WriteFile(encFile, pem.EncodeToMemory(&pem.Block{Type: "ENCRYPTED PRIVATE KEY", Bytes: der}), fsperm.SecretFile))
		t.Setenv("BACKEND_TOKEN_SIGNING_KEY_FILE", encFile)

		_, err = Load()
		require.Error(t, err)
		assert.Contains(t, err.Error(), "BACKEND_TOKEN_SIGNING_KEY_FILE")
	})

	t.Run("fails when PKCS8 private key is RSA instead of Ed25519", func(t *testing.T) {
		setBaseEnv(t)
		rsaKey, err := rsa.GenerateKey(rand.Reader, 2048)
		require.NoError(t, err)
		der, err := x509.MarshalPKCS8PrivateKey(rsaKey)
		require.NoError(t, err)
		rsaFile := filepath.Join(t.TempDir(), "rsa.pem")
		require.NoError(t, os.WriteFile(rsaFile, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}), fsperm.SecretFile))
		t.Setenv("BACKEND_TOKEN_SIGNING_KEY_FILE", rsaFile)

		_, err = Load()
		require.Error(t, err)
		assert.Contains(t, err.Error(), "BACKEND_TOKEN_SIGNING_KEY_FILE")
	})

	t.Run("fails when key file has junk bytes before PEM block", func(t *testing.T) {
		der, err := x509.MarshalPKCS8PrivateKey(generateTestEd25519Key(t))
		require.NoError(t, err)
		validPEM := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})

		for _, prefix := range []string{"junk-before-pem\n", "-----BEGIN malformed\n"} {
			setBaseEnv(t)
			junkFile := filepath.Join(t.TempDir(), "junk-prefix.pem")
			require.NoError(t, os.WriteFile(junkFile, append([]byte(prefix), validPEM...), fsperm.SecretFile))
			t.Setenv("BACKEND_TOKEN_SIGNING_KEY_FILE", junkFile)

			_, err = Load()
			require.Error(t, err, "prefix %q", prefix)
			assert.Contains(t, err.Error(), "BACKEND_TOKEN_SIGNING_KEY_FILE")
		}
	})
}

func TestLoad_TrustedProxyCIDRs(t *testing.T) {
	keyFile, _ := writeEd25519SigningKeyFile(t)
	setBaseEnv := func(t *testing.T) {
		t.Helper()
		t.Setenv("CSRF_SECRET", "this-is-a-valid-csrf-secret-that-is-at-least-32-chars")
		t.Setenv("BACKEND_TOKEN_SIGNING_KEY_FILE", keyFile)
		t.Setenv("INTERNAL_AUTH_SECRET", "this-is-a-distinct-internal-auth-secret-32-chars")
	}

	t.Run("parses comma-separated CIDRs", func(t *testing.T) {
		setBaseEnv(t)
		t.Setenv("TRUSTED_PROXY_CIDRS", "172.18.0.0/16, 10.10.0.5/32, fd00::/8")

		cfg, err := Load()
		require.NoError(t, err)
		assert.False(t, cfg.TrustedProxiesDisabled)
		assert.Equal(t, mustTrustedCIDRs(t, "172.18.0.0/16", "10.10.0.5/32", "fd00::/8"), cfg.TrustedProxyCIDRs)
	})

	t.Run("accepts explicit none value case-insensitively", func(t *testing.T) {
		for _, val := range []string{"none", "NONE", "  None  "} {
			setBaseEnv(t)
			t.Setenv("TRUSTED_PROXY_CIDRS", val)

			cfg, err := Load()
			require.NoError(t, err, "value %q", val)
			assert.True(t, cfg.TrustedProxiesDisabled, "value %q", val)
			assert.Empty(t, cfg.TrustedProxyCIDRs, "value %q", val)
		}
	})

	t.Run("fails when none is combined with CIDRs", func(t *testing.T) {
		for _, val := range []string{"none,10.0.0.0/8", "10.0.0.0/8,none", "NONE, 172.18.0.0/16"} {
			setBaseEnv(t)
			t.Setenv("TRUSTED_PROXY_CIDRS", val)

			_, err := Load()
			require.Error(t, err, "value %q", val)
			assert.Contains(t, err.Error(), "TRUSTED_PROXY_CIDRS")
		}
	})

	t.Run("fails when TRUSTED_PROXY_CIDRS is unset", func(t *testing.T) {
		setBaseEnv(t)
		t.Setenv("TRUSTED_PROXY_CIDRS", "")
		require.NoError(t, os.Unsetenv("TRUSTED_PROXY_CIDRS"))

		_, err := Load()
		require.Error(t, err)
		assert.Contains(t, err.Error(), "TRUSTED_PROXY_CIDRS")
	})

	t.Run("fails when TRUSTED_PROXY_CIDRS is whitespace", func(t *testing.T) {
		setBaseEnv(t)
		t.Setenv("TRUSTED_PROXY_CIDRS", "   ")

		_, err := Load()
		require.Error(t, err)
		assert.Contains(t, err.Error(), "TRUSTED_PROXY_CIDRS")
	})

	t.Run("fails when TRUSTED_PROXY_CIDRS contains unparsable CIDR", func(t *testing.T) {
		setBaseEnv(t)
		t.Setenv("TRUSTED_PROXY_CIDRS", "172.18.0.0/16,not-a-cidr")

		_, err := Load()
		require.Error(t, err)
		assert.Contains(t, err.Error(), "TRUSTED_PROXY_CIDRS")
	})

	t.Run("fails when TRUSTED_PROXY_CIDRS contains bare IP without prefix length", func(t *testing.T) {
		setBaseEnv(t)
		t.Setenv("TRUSTED_PROXY_CIDRS", "172.18.0.5")

		_, err := Load()
		require.Error(t, err)
		assert.Contains(t, err.Error(), "TRUSTED_PROXY_CIDRS")
	})

	t.Run("fails when TRUSTED_PROXY_CIDRS has empty comma segment", func(t *testing.T) {
		setBaseEnv(t)
		t.Setenv("TRUSTED_PROXY_CIDRS", "172.18.0.0/16,")

		_, err := Load()
		require.Error(t, err)
		assert.Contains(t, err.Error(), "TRUSTED_PROXY_CIDRS")
	})

	t.Run("fails when TRUSTED_PROXY_CIDRS contains IPv4-mapped IPv6 prefix", func(t *testing.T) {
		setBaseEnv(t)
		t.Setenv("TRUSTED_PROXY_CIDRS", "::ffff:172.18.0.0/112")

		_, err := Load()
		require.Error(t, err)
		assert.Contains(t, err.Error(), "TRUSTED_PROXY_CIDRS")
		assert.Contains(t, err.Error(), "IPv4")
	})
}

func TestLoad_KratosAdminURL_Default(t *testing.T) {
	keyFile, _ := writeEd25519SigningKeyFile(t)
	t.Setenv("TRUSTED_PROXY_CIDRS", "172.18.0.0/16")
	require.NoError(t, os.Unsetenv("KRATOS_ADMIN_URL"))
	t.Setenv("CSRF_SECRET", "this-is-a-valid-csrf-secret-that-is-at-least-32-chars")
	t.Setenv("BACKEND_TOKEN_SIGNING_KEY_FILE", keyFile)
	t.Setenv("INTERNAL_AUTH_SECRET", "this-is-a-distinct-internal-auth-secret-32-chars")

	cfg, err := Load()
	require.NoError(t, err)
	assert.Equal(t, "http://kratos-admin:4434", cfg.KratosAdminURL)
}

func TestLoad_KratosAdminURL_EnvOverride(t *testing.T) {
	keyFile, _ := writeEd25519SigningKeyFile(t)
	t.Setenv("TRUSTED_PROXY_CIDRS", "172.18.0.0/16")
	t.Setenv("KRATOS_ADMIN_URL", "http://custom-kratos-admin:4434")
	t.Setenv("CSRF_SECRET", "this-is-a-valid-csrf-secret-that-is-at-least-32-chars")
	t.Setenv("BACKEND_TOKEN_SIGNING_KEY_FILE", keyFile)
	t.Setenv("INTERNAL_AUTH_SECRET", "this-is-a-distinct-internal-auth-secret-32-chars")

	cfg, err := Load()
	require.NoError(t, err)
	assert.Equal(t, "http://custom-kratos-admin:4434", cfg.KratosAdminURL)
}

func TestLoad_ValidateRateLimit_Default(t *testing.T) {
	keyFile, _ := writeEd25519SigningKeyFile(t)
	t.Setenv("TRUSTED_PROXY_CIDRS", "172.18.0.0/16")
	t.Setenv("CSRF_SECRET", "this-is-a-valid-csrf-secret-that-is-at-least-32-chars")
	t.Setenv("BACKEND_TOKEN_SIGNING_KEY_FILE", keyFile)
	t.Setenv("INTERNAL_AUTH_SECRET", "this-is-a-distinct-internal-auth-secret-32-chars")
	require.NoError(t, os.Unsetenv("VALIDATE_RATE_LIMIT"))

	cfg, err := Load()
	require.NoError(t, err)
	assert.InDelta(t, 100.0/60.0, cfg.ValidateRateLimit, 0.001)
}

func TestLoad_ValidateRateLimit_EnvOverride(t *testing.T) {
	keyFile, _ := writeEd25519SigningKeyFile(t)
	t.Setenv("TRUSTED_PROXY_CIDRS", "172.18.0.0/16")
	t.Setenv("CSRF_SECRET", "this-is-a-valid-csrf-secret-that-is-at-least-32-chars")
	t.Setenv("BACKEND_TOKEN_SIGNING_KEY_FILE", keyFile)
	t.Setenv("INTERNAL_AUTH_SECRET", "this-is-a-distinct-internal-auth-secret-32-chars")
	t.Setenv("VALIDATE_RATE_LIMIT", "50.0")

	cfg, err := Load()
	require.NoError(t, err)
	assert.InDelta(t, 50.0, cfg.ValidateRateLimit, 0.001)
}

func TestLoad_ValidateRateLimit_Invalid(t *testing.T) {
	keyFile, _ := writeEd25519SigningKeyFile(t)
	t.Setenv("TRUSTED_PROXY_CIDRS", "172.18.0.0/16")
	t.Setenv("CSRF_SECRET", "this-is-a-valid-csrf-secret-that-is-at-least-32-chars")
	t.Setenv("BACKEND_TOKEN_SIGNING_KEY_FILE", keyFile)
	t.Setenv("INTERNAL_AUTH_SECRET", "this-is-a-distinct-internal-auth-secret-32-chars")
	t.Setenv("VALIDATE_RATE_LIMIT", "not-a-number")

	_, err := Load()
	require.Error(t, err)
	assert.Contains(t, err.Error(), "invalid VALIDATE_RATE_LIMIT")
}

func TestLoad_CSRFRateLimit_Default(t *testing.T) {
	keyFile, _ := writeEd25519SigningKeyFile(t)
	t.Setenv("TRUSTED_PROXY_CIDRS", "172.18.0.0/16")
	t.Setenv("CSRF_SECRET", "this-is-a-valid-csrf-secret-that-is-at-least-32-chars")
	t.Setenv("BACKEND_TOKEN_SIGNING_KEY_FILE", keyFile)
	t.Setenv("INTERNAL_AUTH_SECRET", "this-is-a-distinct-internal-auth-secret-32-chars")
	require.NoError(t, os.Unsetenv("CSRF_RATE_LIMIT"))

	cfg, err := Load()
	require.NoError(t, err)
	assert.InDelta(t, 100.0, cfg.CSRFRateLimit, 0.001)
}

func TestLoad_CSRFRateLimit_EnvOverride(t *testing.T) {
	keyFile, _ := writeEd25519SigningKeyFile(t)
	t.Setenv("TRUSTED_PROXY_CIDRS", "172.18.0.0/16")
	t.Setenv("CSRF_SECRET", "this-is-a-valid-csrf-secret-that-is-at-least-32-chars")
	t.Setenv("BACKEND_TOKEN_SIGNING_KEY_FILE", keyFile)
	t.Setenv("INTERNAL_AUTH_SECRET", "this-is-a-distinct-internal-auth-secret-32-chars")
	t.Setenv("CSRF_RATE_LIMIT", "50.0")

	cfg, err := Load()
	require.NoError(t, err)
	assert.InDelta(t, 50.0, cfg.CSRFRateLimit, 0.001)
}

func TestLoad_CSRFRateLimit_Invalid(t *testing.T) {
	keyFile, _ := writeEd25519SigningKeyFile(t)
	t.Setenv("TRUSTED_PROXY_CIDRS", "172.18.0.0/16")
	t.Setenv("CSRF_SECRET", "this-is-a-valid-csrf-secret-that-is-at-least-32-chars")
	t.Setenv("BACKEND_TOKEN_SIGNING_KEY_FILE", keyFile)
	t.Setenv("INTERNAL_AUTH_SECRET", "this-is-a-distinct-internal-auth-secret-32-chars")
	t.Setenv("CSRF_RATE_LIMIT", "not-a-number")

	_, err := Load()
	require.Error(t, err)
	assert.Contains(t, err.Error(), "invalid CSRF_RATE_LIMIT")
}

func TestConfig_Validate(t *testing.T) {
	validKey := generateTestEd25519Key(t)
	trustedCIDRs := mustTrustedCIDRs(t, "172.18.0.0/16")

	tests := []struct {
		name        string
		config      *Config
		wantErr     bool
		errContains string
	}{
		{
			name: "valid configuration",
			config: &Config{
				KratosURL:              "http://kratos:4433",
				KratosAdminURL:         "http://kratos-admin:4434",
				Port:                   "8888",
				CacheTTL:               60 * time.Second,
				BackendTokenIssuer:     "auth-hub",
				BackendTokenAudience:   "alt-backend",
				BackendTokenTTL:        5 * time.Minute,
				CSRFSecret:             "this-is-a-valid-csrf-secret-that-is-at-least-32-chars",
				BackendTokenSigningKey: validKey,
				InternalAuthSecret:     "this-is-a-distinct-internal-auth-secret-32-chars",
				TrustedProxyCIDRs:      trustedCIDRs,
			},
			wantErr: false,
		},
		{
			name: "missing Kratos URL",
			config: &Config{
				KratosURL:              "",
				KratosAdminURL:         "http://kratos-admin:4434",
				Port:                   "8888",
				CacheTTL:               60 * time.Second,
				BackendTokenIssuer:     "auth-hub",
				BackendTokenAudience:   "alt-backend",
				BackendTokenTTL:        5 * time.Minute,
				CSRFSecret:             "this-is-a-valid-csrf-secret-that-is-at-least-32-chars",
				BackendTokenSigningKey: validKey,
				InternalAuthSecret:     "this-is-a-distinct-internal-auth-secret-32-chars",
				TrustedProxyCIDRs:      trustedCIDRs,
			},
			wantErr:     true,
			errContains: "KRATOS_URL",
		},
		{
			name: "whitespace Kratos URL",
			config: &Config{
				KratosURL:              "   ",
				KratosAdminURL:         "http://kratos-admin:4434",
				Port:                   "8888",
				CacheTTL:               60 * time.Second,
				BackendTokenIssuer:     "auth-hub",
				BackendTokenAudience:   "alt-backend",
				BackendTokenTTL:        5 * time.Minute,
				CSRFSecret:             "this-is-a-valid-csrf-secret-that-is-at-least-32-chars",
				BackendTokenSigningKey: validKey,
				InternalAuthSecret:     "this-is-a-distinct-internal-auth-secret-32-chars",
				TrustedProxyCIDRs:      trustedCIDRs,
			},
			wantErr:     true,
			errContains: "KRATOS_URL",
		},
		{
			name: "missing Kratos Admin URL",
			config: &Config{
				KratosURL:              "http://kratos:4433",
				KratosAdminURL:         "",
				Port:                   "8888",
				CacheTTL:               60 * time.Second,
				BackendTokenIssuer:     "auth-hub",
				BackendTokenAudience:   "alt-backend",
				BackendTokenTTL:        5 * time.Minute,
				CSRFSecret:             "this-is-a-valid-csrf-secret-that-is-at-least-32-chars",
				BackendTokenSigningKey: validKey,
				InternalAuthSecret:     "this-is-a-distinct-internal-auth-secret-32-chars",
				TrustedProxyCIDRs:      trustedCIDRs,
			},
			wantErr:     true,
			errContains: "KRATOS_ADMIN_URL",
		},
		{
			name: "whitespace Kratos Admin URL",
			config: &Config{
				KratosURL:              "http://kratos:4433",
				KratosAdminURL:         "   ",
				Port:                   "8888",
				CacheTTL:               60 * time.Second,
				BackendTokenIssuer:     "auth-hub",
				BackendTokenAudience:   "alt-backend",
				BackendTokenTTL:        5 * time.Minute,
				CSRFSecret:             "this-is-a-valid-csrf-secret-that-is-at-least-32-chars",
				BackendTokenSigningKey: validKey,
				InternalAuthSecret:     "this-is-a-distinct-internal-auth-secret-32-chars",
				TrustedProxyCIDRs:      trustedCIDRs,
			},
			wantErr:     true,
			errContains: "KRATOS_ADMIN_URL",
		},
		{
			name: "missing port",
			config: &Config{
				KratosURL:              "http://kratos:4433",
				KratosAdminURL:         "http://kratos-admin:4434",
				Port:                   "",
				CacheTTL:               60 * time.Second,
				BackendTokenIssuer:     "auth-hub",
				BackendTokenAudience:   "alt-backend",
				BackendTokenTTL:        5 * time.Minute,
				CSRFSecret:             "this-is-a-valid-csrf-secret-that-is-at-least-32-chars",
				BackendTokenSigningKey: validKey,
				InternalAuthSecret:     "this-is-a-distinct-internal-auth-secret-32-chars",
				TrustedProxyCIDRs:      trustedCIDRs,
			},
			wantErr:     true,
			errContains: "PORT",
		},
		{
			name: "whitespace port",
			config: &Config{
				KratosURL:              "http://kratos:4433",
				KratosAdminURL:         "http://kratos-admin:4434",
				Port:                   "   ",
				CacheTTL:               60 * time.Second,
				BackendTokenIssuer:     "auth-hub",
				BackendTokenAudience:   "alt-backend",
				BackendTokenTTL:        5 * time.Minute,
				CSRFSecret:             "this-is-a-valid-csrf-secret-that-is-at-least-32-chars",
				BackendTokenSigningKey: validKey,
				InternalAuthSecret:     "this-is-a-distinct-internal-auth-secret-32-chars",
				TrustedProxyCIDRs:      trustedCIDRs,
			},
			wantErr:     true,
			errContains: "PORT",
		},
		{
			name: "missing backend token issuer",
			config: &Config{
				KratosURL:              "http://kratos:4433",
				KratosAdminURL:         "http://kratos-admin:4434",
				Port:                   "8888",
				CacheTTL:               60 * time.Second,
				BackendTokenIssuer:     "",
				BackendTokenAudience:   "alt-backend",
				BackendTokenTTL:        5 * time.Minute,
				CSRFSecret:             "this-is-a-valid-csrf-secret-that-is-at-least-32-chars",
				BackendTokenSigningKey: validKey,
				InternalAuthSecret:     "this-is-a-distinct-internal-auth-secret-32-chars",
				TrustedProxyCIDRs:      trustedCIDRs,
			},
			wantErr:     true,
			errContains: "BACKEND_TOKEN_ISSUER",
		},
		{
			name: "whitespace backend token issuer",
			config: &Config{
				KratosURL:              "http://kratos:4433",
				KratosAdminURL:         "http://kratos-admin:4434",
				Port:                   "8888",
				CacheTTL:               60 * time.Second,
				BackendTokenIssuer:     "   ",
				BackendTokenAudience:   "alt-backend",
				BackendTokenTTL:        5 * time.Minute,
				CSRFSecret:             "this-is-a-valid-csrf-secret-that-is-at-least-32-chars",
				BackendTokenSigningKey: validKey,
				InternalAuthSecret:     "this-is-a-distinct-internal-auth-secret-32-chars",
				TrustedProxyCIDRs:      trustedCIDRs,
			},
			wantErr:     true,
			errContains: "BACKEND_TOKEN_ISSUER",
		},
		{
			name: "missing backend token audience",
			config: &Config{
				KratosURL:              "http://kratos:4433",
				KratosAdminURL:         "http://kratos-admin:4434",
				Port:                   "8888",
				CacheTTL:               60 * time.Second,
				BackendTokenIssuer:     "auth-hub",
				BackendTokenAudience:   "",
				BackendTokenTTL:        5 * time.Minute,
				CSRFSecret:             "this-is-a-valid-csrf-secret-that-is-at-least-32-chars",
				BackendTokenSigningKey: validKey,
				InternalAuthSecret:     "this-is-a-distinct-internal-auth-secret-32-chars",
				TrustedProxyCIDRs:      trustedCIDRs,
			},
			wantErr:     true,
			errContains: "BACKEND_TOKEN_AUDIENCE",
		},
		{
			name: "whitespace backend token audience",
			config: &Config{
				KratosURL:              "http://kratos:4433",
				KratosAdminURL:         "http://kratos-admin:4434",
				Port:                   "8888",
				CacheTTL:               60 * time.Second,
				BackendTokenIssuer:     "auth-hub",
				BackendTokenAudience:   "   ",
				BackendTokenTTL:        5 * time.Minute,
				CSRFSecret:             "this-is-a-valid-csrf-secret-that-is-at-least-32-chars",
				BackendTokenSigningKey: validKey,
				InternalAuthSecret:     "this-is-a-distinct-internal-auth-secret-32-chars",
				TrustedProxyCIDRs:      trustedCIDRs,
			},
			wantErr:     true,
			errContains: "BACKEND_TOKEN_AUDIENCE",
		},
		{
			name: "invalid cache TTL (zero)",
			config: &Config{
				KratosURL:              "http://kratos:4433",
				KratosAdminURL:         "http://kratos-admin:4434",
				Port:                   "8888",
				CacheTTL:               0,
				BackendTokenIssuer:     "auth-hub",
				BackendTokenAudience:   "alt-backend",
				BackendTokenTTL:        5 * time.Minute,
				CSRFSecret:             "this-is-a-valid-csrf-secret-that-is-at-least-32-chars",
				BackendTokenSigningKey: validKey,
				InternalAuthSecret:     "this-is-a-distinct-internal-auth-secret-32-chars",
				TrustedProxyCIDRs:      trustedCIDRs,
			},
			wantErr:     true,
			errContains: "CACHE_TTL",
		},
		{
			name: "invalid cache TTL (negative)",
			config: &Config{
				KratosURL:              "http://kratos:4433",
				KratosAdminURL:         "http://kratos-admin:4434",
				Port:                   "8888",
				CacheTTL:               -1 * time.Minute,
				BackendTokenIssuer:     "auth-hub",
				BackendTokenAudience:   "alt-backend",
				BackendTokenTTL:        5 * time.Minute,
				CSRFSecret:             "this-is-a-valid-csrf-secret-that-is-at-least-32-chars",
				BackendTokenSigningKey: validKey,
				InternalAuthSecret:     "this-is-a-distinct-internal-auth-secret-32-chars",
				TrustedProxyCIDRs:      trustedCIDRs,
			},
			wantErr:     true,
			errContains: "CACHE_TTL",
		},
		{
			name: "missing CSRF secret",
			config: &Config{
				KratosURL:              "http://kratos:4433",
				KratosAdminURL:         "http://kratos-admin:4434",
				Port:                   "8888",
				CacheTTL:               60 * time.Second,
				BackendTokenIssuer:     "auth-hub",
				BackendTokenAudience:   "alt-backend",
				BackendTokenTTL:        5 * time.Minute,
				CSRFSecret:             "",
				BackendTokenSigningKey: validKey,
				InternalAuthSecret:     "this-is-a-distinct-internal-auth-secret-32-chars",
				TrustedProxyCIDRs:      trustedCIDRs,
			},
			wantErr:     true,
			errContains: "CSRF_SECRET",
		},
		{
			name: "CSRF secret too short",
			config: &Config{
				KratosURL:              "http://kratos:4433",
				KratosAdminURL:         "http://kratos-admin:4434",
				Port:                   "8888",
				CacheTTL:               60 * time.Second,
				BackendTokenIssuer:     "auth-hub",
				BackendTokenAudience:   "alt-backend",
				BackendTokenTTL:        5 * time.Minute,
				CSRFSecret:             "short-secret",
				BackendTokenSigningKey: validKey,
				InternalAuthSecret:     "this-is-a-distinct-internal-auth-secret-32-chars",
				TrustedProxyCIDRs:      trustedCIDRs,
			},
			wantErr:     true,
			errContains: "CSRF_SECRET must be at least 32 characters",
		},
		{
			name: "valid CSRF secret",
			config: &Config{
				KratosURL:              "http://kratos:4433",
				KratosAdminURL:         "http://kratos-admin:4434",
				Port:                   "8888",
				CacheTTL:               60 * time.Second,
				BackendTokenIssuer:     "auth-hub",
				BackendTokenAudience:   "alt-backend",
				BackendTokenTTL:        5 * time.Minute,
				CSRFSecret:             "this-is-a-valid-csrf-secret-that-is-at-least-32-chars",
				BackendTokenSigningKey: validKey,
				InternalAuthSecret:     "this-is-a-distinct-internal-auth-secret-32-chars",
				TrustedProxyCIDRs:      trustedCIDRs,
			},
			wantErr: false,
		},
		{
			name: "missing backend token signing key",
			config: &Config{
				KratosURL:              "http://kratos:4433",
				KratosAdminURL:         "http://kratos-admin:4434",
				Port:                   "8888",
				CacheTTL:               60 * time.Second,
				BackendTokenIssuer:     "auth-hub",
				BackendTokenAudience:   "alt-backend",
				BackendTokenTTL:        5 * time.Minute,
				CSRFSecret:             "this-is-a-valid-csrf-secret-that-is-at-least-32-chars",
				BackendTokenSigningKey: nil,
				InternalAuthSecret:     "this-is-a-distinct-internal-auth-secret-32-chars",
				TrustedProxyCIDRs:      trustedCIDRs,
			},
			wantErr:     true,
			errContains: "BACKEND_TOKEN_SIGNING_KEY_FILE",
		},
		{
			name: "invalid backend token signing key length",
			config: &Config{
				KratosURL:              "http://kratos:4433",
				KratosAdminURL:         "http://kratos-admin:4434",
				Port:                   "8888",
				CacheTTL:               60 * time.Second,
				BackendTokenIssuer:     "auth-hub",
				BackendTokenAudience:   "alt-backend",
				BackendTokenTTL:        5 * time.Minute,
				CSRFSecret:             "this-is-a-valid-csrf-secret-that-is-at-least-32-chars",
				BackendTokenSigningKey: ed25519.PrivateKey("short"),
				InternalAuthSecret:     "this-is-a-distinct-internal-auth-secret-32-chars",
				TrustedProxyCIDRs:      trustedCIDRs,
			},
			wantErr:     true,
			errContains: "BACKEND_TOKEN_SIGNING_KEY_FILE",
		},
		{
			name: "missing trusted proxy CIDRs",
			config: &Config{
				KratosURL:              "http://kratos:4433",
				KratosAdminURL:         "http://kratos-admin:4434",
				Port:                   "8888",
				CacheTTL:               60 * time.Second,
				BackendTokenIssuer:     "auth-hub",
				BackendTokenAudience:   "alt-backend",
				BackendTokenTTL:        5 * time.Minute,
				CSRFSecret:             "this-is-a-valid-csrf-secret-that-is-at-least-32-chars",
				BackendTokenSigningKey: validKey,
				InternalAuthSecret:     "this-is-a-distinct-internal-auth-secret-32-chars",
				TrustedProxyCIDRs:      nil,
			},
			wantErr:     true,
			errContains: "TRUSTED_PROXY_CIDRS",
		},
		{
			name: "valid configuration with trusted proxies explicitly disabled",
			config: &Config{
				KratosURL:              "http://kratos:4433",
				KratosAdminURL:         "http://kratos-admin:4434",
				Port:                   "8888",
				CacheTTL:               60 * time.Second,
				BackendTokenIssuer:     "auth-hub",
				BackendTokenAudience:   "alt-backend",
				BackendTokenTTL:        5 * time.Minute,
				CSRFSecret:             "this-is-a-valid-csrf-secret-that-is-at-least-32-chars",
				BackendTokenSigningKey: validKey,
				InternalAuthSecret:     "this-is-a-distinct-internal-auth-secret-32-chars",
				TrustedProxiesDisabled: true,
			},
			wantErr: false,
		},
		{
			name: "invalid configuration combining disabled trusted proxies with CIDRs",
			config: &Config{
				KratosURL:              "http://kratos:4433",
				KratosAdminURL:         "http://kratos-admin:4434",
				Port:                   "8888",
				CacheTTL:               60 * time.Second,
				BackendTokenIssuer:     "auth-hub",
				BackendTokenAudience:   "alt-backend",
				BackendTokenTTL:        5 * time.Minute,
				CSRFSecret:             "this-is-a-valid-csrf-secret-that-is-at-least-32-chars",
				BackendTokenSigningKey: validKey,
				InternalAuthSecret:     "this-is-a-distinct-internal-auth-secret-32-chars",
				TrustedProxyCIDRs:      trustedCIDRs,
				TrustedProxiesDisabled: true,
			},
			wantErr:     true,
			errContains: "TRUSTED_PROXY_CIDRS",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.config.Validate()

			if tt.wantErr {
				require.Error(t, err)
				if tt.errContains != "" {
					assert.Contains(t, err.Error(), tt.errContains)
				}
			} else {
				require.NoError(t, err)
			}
		})
	}
}

func TestConfig_BoundedSessionCacheAndJWT(t *testing.T) {
	keyFile, validKey := writeEd25519SigningKeyFile(t)
	trustedCIDRs := mustTrustedCIDRs(t, "172.18.0.0/16")
	t.Setenv("TRUSTED_PROXY_CIDRS", "172.18.0.0/16")

	t.Run("Load caps CACHE_TTL to 60s", func(t *testing.T) {
		var buf bytes.Buffer
		prev := slog.Default()
		slog.SetDefault(slog.New(slog.NewJSONHandler(&buf, nil)))
		t.Cleanup(func() { slog.SetDefault(prev) })

		t.Setenv("CSRF_SECRET", "this-is-a-valid-csrf-secret-that-is-at-least-32-chars")
		t.Setenv("BACKEND_TOKEN_SIGNING_KEY_FILE", keyFile)
		t.Setenv("INTERNAL_AUTH_SECRET", "this-is-a-distinct-internal-auth-secret-32-chars")
		t.Setenv("CACHE_TTL", "5m")

		cfg, err := Load()
		require.NoError(t, err)
		assert.Equal(t, 60*time.Second, cfg.CacheTTL, "CACHE_TTL must be capped to <= 60s")
		logOut := buf.String()
		assert.Contains(t, logOut, "max_cache_ttl")
		assert.Contains(t, logOut, "1m0s")
		assert.NotContains(t, logOut, "jwt_issuer_ttl")
	})

	t.Run("default CacheTTL is 60s", func(t *testing.T) {
		t.Setenv("CSRF_SECRET", "this-is-a-valid-csrf-secret-that-is-at-least-32-chars")
		t.Setenv("BACKEND_TOKEN_SIGNING_KEY_FILE", keyFile)
		t.Setenv("INTERNAL_AUTH_SECRET", "this-is-a-distinct-internal-auth-secret-32-chars")
		require.NoError(t, os.Unsetenv("CACHE_TTL"))

		cfg, err := Load()
		require.NoError(t, err)
		assert.Equal(t, 60*time.Second, cfg.CacheTTL, "Default CacheTTL must be 60s")
	})

	t.Run("Load caps BACKEND_TOKEN_TTL to 5m", func(t *testing.T) {
		var buf bytes.Buffer
		prev := slog.Default()
		slog.SetDefault(slog.New(slog.NewJSONHandler(&buf, nil)))
		t.Cleanup(func() { slog.SetDefault(prev) })

		t.Setenv("CSRF_SECRET", "this-is-a-valid-csrf-secret-that-is-at-least-32-chars")
		t.Setenv("BACKEND_TOKEN_SIGNING_KEY_FILE", keyFile)
		t.Setenv("INTERNAL_AUTH_SECRET", "this-is-a-distinct-internal-auth-secret-32-chars")
		t.Setenv("BACKEND_TOKEN_TTL", "30m")

		cfg, err := Load()
		require.NoError(t, err)
		assert.Equal(t, 5*time.Minute, cfg.BackendTokenTTL, "BACKEND_TOKEN_TTL must be capped to <= 5m")
		logOut := buf.String()
		assert.Contains(t, logOut, "max_backend_token_ttl")
		assert.Contains(t, logOut, "5m0s")
	})

	t.Run("default BackendTokenTTL is 5m", func(t *testing.T) {
		t.Setenv("CSRF_SECRET", "this-is-a-valid-csrf-secret-that-is-at-least-32-chars")
		t.Setenv("BACKEND_TOKEN_SIGNING_KEY_FILE", keyFile)
		t.Setenv("INTERNAL_AUTH_SECRET", "this-is-a-distinct-internal-auth-secret-32-chars")
		require.NoError(t, os.Unsetenv("BACKEND_TOKEN_TTL"))
		require.NoError(t, os.Unsetenv("JWT_ISSUER_TTL"))

		cfg, err := Load()
		require.NoError(t, err)
		assert.Equal(t, 5*time.Minute, cfg.BackendTokenTTL, "Default BackendTokenTTL must be 5m")
	})

	t.Run("Load clamps CacheTTL when JWT_ISSUER_TTL is smaller than CACHE_TTL", func(t *testing.T) {
		t.Setenv("CSRF_SECRET", "this-is-a-valid-csrf-secret-that-is-at-least-32-chars")
		t.Setenv("BACKEND_TOKEN_SIGNING_KEY_FILE", keyFile)
		t.Setenv("INTERNAL_AUTH_SECRET", "this-is-a-distinct-internal-auth-secret-32-chars")
		t.Setenv("CACHE_TTL", "60s")
		require.NoError(t, os.Unsetenv("BACKEND_TOKEN_TTL"))
		t.Setenv("JWT_ISSUER_TTL", "15s")

		cfg, err := Load()
		require.NoError(t, err)
		assert.Equal(t, 15*time.Second, cfg.BackendTokenTTL)
		assert.Equal(t, 15*time.Second, cfg.CacheTTL, "CacheTTL must be clamped to jwt_issuer_ttl when jwt_issuer_ttl < cache_ttl")
	})

	t.Run("Validate enforces bounds and positive values", func(t *testing.T) {
		baseCfg := func() *Config {
			return &Config{
				KratosURL:              "http://kratos:4433",
				KratosAdminURL:         "http://kratos-admin:4434",
				Port:                   "8888",
				CacheTTL:               60 * time.Second,
				BackendTokenIssuer:     "auth-hub",
				BackendTokenAudience:   "alt-backend",
				BackendTokenTTL:        5 * time.Minute,
				CSRFSecret:             "this-is-a-valid-csrf-secret-that-is-at-least-32-chars",
				BackendTokenSigningKey: validKey,
				InternalAuthSecret:     "this-is-a-distinct-internal-auth-secret-32-chars",
				TrustedProxyCIDRs:      trustedCIDRs,
			}
		}

		require.NoError(t, baseCfg().Validate())

		c := baseCfg()
		c.CacheTTL = 61 * time.Second
		err := c.Validate()
		require.Error(t, err)
		assert.Contains(t, err.Error(), "CACHE_TTL cannot exceed 60s")

		c = baseCfg()
		c.BackendTokenTTL = 0
		err = c.Validate()
		require.Error(t, err)
		assert.Contains(t, err.Error(), "BACKEND_TOKEN_TTL must be positive")

		c = baseCfg()
		c.BackendTokenTTL = 6 * time.Minute
		err = c.Validate()
		require.Error(t, err)
		assert.Contains(t, err.Error(), "BACKEND_TOKEN_TTL cannot exceed 5m")

		c = baseCfg()
		c.IntrospectRateLimit = -1
		err = c.Validate()
		require.Error(t, err)
		assert.Contains(t, err.Error(), "INTROSPECT_RATE_LIMIT cannot be negative")

		c = baseCfg()
		c.IntrospectBurst = -1
		err = c.Validate()
		require.Error(t, err)
		assert.Contains(t, err.Error(), "INTROSPECT_BURST cannot be negative")
	})

	t.Run("introspect rate limit env parsing", func(t *testing.T) {
		t.Setenv("CSRF_SECRET", "this-is-a-valid-csrf-secret-that-is-at-least-32-chars")
		t.Setenv("BACKEND_TOKEN_SIGNING_KEY_FILE", keyFile)
		t.Setenv("INTERNAL_AUTH_SECRET", "this-is-a-distinct-internal-auth-secret-32-chars")
		t.Setenv("INTROSPECT_RATE_LIMIT", "25.5")
		t.Setenv("INTROSPECT_BURST", "150")

		cfg, err := Load()
		require.NoError(t, err)
		assert.InDelta(t, 25.5, cfg.IntrospectRateLimit, 0.001)
		assert.Equal(t, 150, cfg.IntrospectBurst)
	})
}

func marshalTestEd25519PEM(t *testing.T) ([]byte, ed25519.PrivateKey) {
	t.Helper()
	priv := generateTestEd25519Key(t)
	der, err := x509.MarshalPKCS8PrivateKey(priv)
	require.NoError(t, err)
	return pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}), priv
}

func TestLoad_ConfigFileSafety(t *testing.T) {
	t.Run("reads absolute secret and key files preserving trailing-newline trimming", func(t *testing.T) {
		dir := t.TempDir()
		root, err := os.OpenRoot(dir)
		require.NoError(t, err)
		t.Cleanup(func() { _ = root.Close() })

		keyBytes, priv := marshalTestEd25519PEM(t)
		require.NoError(t, root.WriteFile("backend_token_signing_key", append(keyBytes, '\n'), 0o600))
		keyWithNewline := filepath.Join(dir, "backend_token_signing_key")

		csrfVal := "this-is-a-valid-csrf-secret-that-is-at-least-32-chars"
		require.NoError(t, root.WriteFile("csrf_secret", []byte(csrfVal+"\n"), 0o600))
		csrfFile := filepath.Join(dir, "csrf_secret")

		internalVal := "this-is-a-distinct-internal-auth-secret-32-chars"
		require.NoError(t, root.WriteFile("auth_hub_internal_secret", []byte(internalVal+"\n"), 0o600))
		internalFile := filepath.Join(dir, "auth_hub_internal_secret")

		require.NoError(t, os.Unsetenv("CSRF_SECRET"))
		require.NoError(t, os.Unsetenv("INTERNAL_AUTH_SECRET"))
		t.Setenv("CSRF_SECRET_FILE", csrfFile)
		t.Setenv("INTERNAL_AUTH_SECRET_FILE", internalFile)
		t.Setenv("BACKEND_TOKEN_SIGNING_KEY_FILE", keyWithNewline)
		t.Setenv("TRUSTED_PROXY_CIDRS", "172.18.0.0/16")

		cfg, err := Load()
		require.NoError(t, err)
		assert.Equal(t, csrfVal, cfg.CSRFSecret)
		assert.Equal(t, internalVal, cfg.InternalAuthSecret)
		assert.True(t, priv.Equal(cfg.BackendTokenSigningKey))
	})

	t.Run("rejects path containing dotdot without leaking file content", func(t *testing.T) {
		baseDir := t.TempDir()
		baseRoot, err := os.OpenRoot(baseDir)
		require.NoError(t, err)
		t.Cleanup(func() { _ = baseRoot.Close() })

		subDir := filepath.Join(baseDir, "sub")
		require.NoError(t, os.MkdirAll(subDir, fsperm.SecretDir))

		keyBytes, _ := marshalTestEd25519PEM(t)
		require.NoError(t, baseRoot.WriteFile("outside-key.pem", keyBytes, 0o600))

		validKeyFile, _ := writeEd25519SigningKeyFile(t)
		dotdotKey := subDir + string(filepath.Separator) + ".." + string(filepath.Separator) + "outside-key.pem"

		t.Setenv("CSRF_SECRET", "this-is-a-valid-csrf-secret-that-is-at-least-32-chars")
		t.Setenv("INTERNAL_AUTH_SECRET", "this-is-a-distinct-internal-auth-secret-32-chars")
		t.Setenv("TRUSTED_PROXY_CIDRS", "172.18.0.0/16")
		t.Setenv("BACKEND_TOKEN_SIGNING_KEY_FILE", dotdotKey)

		_, err = Load()
		require.Error(t, err)
		assert.Contains(t, err.Error(), "BACKEND_TOKEN_SIGNING_KEY_FILE")
		assert.NotContains(t, err.Error(), "BEGIN PRIVATE KEY")

		secretContent := "unique-csrf-secret-content-must-not-appear-in-error-12345"
		require.NoError(t, baseRoot.WriteFile("outside-csrf.txt", []byte(secretContent+"\n"), 0o600))

		dotdotCSRF := subDir + string(filepath.Separator) + ".." + string(filepath.Separator) + "outside-csrf.txt"
		require.NoError(t, os.Unsetenv("CSRF_SECRET"))
		t.Setenv("CSRF_SECRET_FILE", dotdotCSRF)
		t.Setenv("BACKEND_TOKEN_SIGNING_KEY_FILE", validKeyFile)

		_, err = Load()
		require.Error(t, err)
		assert.Contains(t, err.Error(), "CSRF_SECRET")
		assert.NotContains(t, err.Error(), secretContent)
	})

	t.Run("rejects symlink pointing outside secret directory", func(t *testing.T) {
		outsideDir := t.TempDir()
		outsideRoot, err := os.OpenRoot(outsideDir)
		require.NoError(t, err)
		t.Cleanup(func() { _ = outsideRoot.Close() })

		secretsDir := t.TempDir()

		keyBytes, _ := marshalTestEd25519PEM(t)
		require.NoError(t, outsideRoot.WriteFile("outside-key.pem", keyBytes, 0o600))
		outsideKey := filepath.Join(outsideDir, "outside-key.pem")

		keyLink := filepath.Join(secretsDir, "backend_token_signing_key")
		require.NoError(t, os.Symlink(outsideKey, keyLink))

		t.Setenv("CSRF_SECRET", "this-is-a-valid-csrf-secret-that-is-at-least-32-chars")
		t.Setenv("INTERNAL_AUTH_SECRET", "this-is-a-distinct-internal-auth-secret-32-chars")
		t.Setenv("TRUSTED_PROXY_CIDRS", "172.18.0.0/16")
		t.Setenv("BACKEND_TOKEN_SIGNING_KEY_FILE", keyLink)

		_, err = Load()
		require.Error(t, err)
		assert.Contains(t, err.Error(), "BACKEND_TOKEN_SIGNING_KEY_FILE")
		assert.NotContains(t, err.Error(), "BEGIN PRIVATE KEY")

		secretContent := "outside-symlink-csrf-secret-value-at-least-32-chars"
		require.NoError(t, outsideRoot.WriteFile("outside-csrf.txt", []byte(secretContent+"\n"), 0o600))
		outsideCSRF := filepath.Join(outsideDir, "outside-csrf.txt")

		csrfLink := filepath.Join(secretsDir, "csrf_secret")
		require.NoError(t, os.Symlink(outsideCSRF, csrfLink))

		_, err = readConfigFile(csrfLink)
		require.Error(t, err)

		validKeyFile, _ := writeEd25519SigningKeyFile(t)
		require.NoError(t, os.Unsetenv("CSRF_SECRET"))
		t.Setenv("CSRF_SECRET_FILE", csrfLink)
		t.Setenv("BACKEND_TOKEN_SIGNING_KEY_FILE", validKeyFile)

		_, err = Load()
		require.Error(t, err)
		assert.Contains(t, err.Error(), "CSRF_SECRET")
		assert.NotContains(t, err.Error(), secretContent)
	})
}

func TestLoad_EnvFileFailFast(t *testing.T) {
	keyFile, _ := writeEd25519SigningKeyFile(t)
	setValidBaseEnv := func(t *testing.T) {
		t.Helper()
		t.Setenv("KRATOS_URL_FILE", "")
		t.Setenv("KRATOS_ADMIN_URL_FILE", "")
		t.Setenv("PORT_FILE", "")
		t.Setenv("CSRF_SECRET_FILE", "")
		t.Setenv("BACKEND_TOKEN_ISSUER_FILE", "")
		t.Setenv("BACKEND_TOKEN_AUDIENCE_FILE", "")
		t.Setenv("INTERNAL_AUTH_SECRET_FILE", "")
		t.Setenv("CSRF_SECRET", "this-is-a-valid-csrf-secret-that-is-at-least-32-chars")
		t.Setenv("BACKEND_TOKEN_SIGNING_KEY_FILE", keyFile)
		t.Setenv("INTERNAL_AUTH_SECRET", "this-is-a-distinct-internal-auth-secret-32-chars")
		t.Setenv("TRUSTED_PROXY_CIDRS", "172.18.0.0/16")
	}

	t.Run("valid KRATOS_URL_FILE trims trailing newline and overrides default", func(t *testing.T) {
		setValidBaseEnv(t)
		dir := t.TempDir()
		kratosFile := filepath.Join(dir, "kratos_url")
		require.NoError(t, os.WriteFile(kratosFile, []byte("http://override-kratos:4433\n"), fsperm.SecretFile))
		t.Setenv("KRATOS_URL", "http://env-kratos:4433")
		t.Setenv("KRATOS_URL_FILE", kratosFile)

		cfg, err := Load()
		require.NoError(t, err)
		assert.Equal(t, "http://override-kratos:4433", cfg.KratosURL)
	})

	t.Run("KRATOS_URL_FILE fails fast on missing, dotdot, outside symlink, and whitespace path", func(t *testing.T) {
		baseDir := t.TempDir()
		subDir := filepath.Join(baseDir, "sub")
		require.NoError(t, os.MkdirAll(subDir, fsperm.SecretDir))
		outsideFile := filepath.Join(baseDir, "outside-kratos-url.txt")
		require.NoError(t, os.WriteFile(outsideFile, []byte("http://escaped:4433\n"), fsperm.SecretFile))

		linkDir := t.TempDir()
		outsideLink := filepath.Join(linkDir, "kratos_url_link")
		require.NoError(t, os.Symlink(outsideFile, outsideLink))

		cases := []struct {
			name string
			path string
		}{
			{name: "missing file", path: filepath.Join(t.TempDir(), "does-not-exist")},
			{name: "dotdot path", path: subDir + string(filepath.Separator) + ".." + string(filepath.Separator) + "outside-kratos-url.txt"},
			{name: "outside symlink", path: outsideLink},
			{name: "whitespace-only path", path: "   "},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				setValidBaseEnv(t)
				t.Setenv("KRATOS_URL_FILE", tc.path)

				cfg, err := Load()
				require.Error(t, err)
				assert.Nil(t, cfg)
				assert.Contains(t, err.Error(), "KRATOS_URL_FILE")
			})
		}
	})

	t.Run("CSRF_SECRET_FILE fails fast even when CSRF_SECRET is set without leaking secrets", func(t *testing.T) {
		baseDir := t.TempDir()
		subDir := filepath.Join(baseDir, "sub")
		require.NoError(t, os.MkdirAll(subDir, fsperm.SecretDir))

		leakedOutsideSecret := "outside-secret-must-never-appear-in-error-output-98765"
		outsideFile := filepath.Join(baseDir, "outside-csrf.txt")
		require.NoError(t, os.WriteFile(outsideFile, []byte(leakedOutsideSecret+"\n"), fsperm.SecretFile))

		linkDir := t.TempDir()
		outsideLink := filepath.Join(linkDir, "csrf_link")
		require.NoError(t, os.Symlink(outsideFile, outsideLink))

		fallbackEnvSecret := "env-fallback-csrf-secret-must-never-be-used-or-leaked"

		cases := []struct {
			name string
			path string
		}{
			{name: "missing file", path: filepath.Join(t.TempDir(), "missing-csrf")},
			{name: "dotdot path", path: subDir + string(filepath.Separator) + ".." + string(filepath.Separator) + "outside-csrf.txt"},
			{name: "escaping symlink", path: outsideLink},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				setValidBaseEnv(t)
				t.Setenv("CSRF_SECRET", fallbackEnvSecret)
				t.Setenv("CSRF_SECRET_FILE", tc.path)

				cfg, err := Load()
				require.Error(t, err)
				assert.Nil(t, cfg)
				assert.Contains(t, err.Error(), "CSRF_SECRET_FILE")
				assert.NotContains(t, err.Error(), leakedOutsideSecret)
				assert.NotContains(t, err.Error(), fallbackEnvSecret)
			})
		}
	})

	t.Run("all other _FILE keys fail fast on unreadable file", func(t *testing.T) {
		keys := []string{
			"KRATOS_ADMIN_URL",
			"PORT",
			"BACKEND_TOKEN_ISSUER",
			"BACKEND_TOKEN_AUDIENCE",
			"INTERNAL_AUTH_SECRET",
		}

		for _, key := range keys {
			t.Run(key+"_FILE", func(t *testing.T) {
				setValidBaseEnv(t)
				t.Setenv(key+"_FILE", filepath.Join(t.TempDir(), "missing-"+key))

				cfg, err := Load()
				require.Error(t, err)
				assert.Nil(t, cfg)
				assert.Contains(t, err.Error(), key+"_FILE")
			})
		}
	})

	t.Run("empty or whitespace-only _FILE fails fast for all keys", func(t *testing.T) {
		keys := []string{
			"BACKEND_TOKEN_ISSUER",
			"BACKEND_TOKEN_AUDIENCE",
			"KRATOS_ADMIN_URL",
			"KRATOS_URL",
			"PORT",
			"CSRF_SECRET",
			"INTERNAL_AUTH_SECRET",
		}
		payloads := []struct {
			name    string
			content []byte
		}{
			{name: "0-byte file", content: []byte("")},
			{name: "whitespace-only file", content: []byte("  \n")},
		}

		for _, key := range keys {
			for _, payload := range payloads {
				t.Run(key+"_FILE/"+payload.name, func(t *testing.T) {
					setValidBaseEnv(t)
					p := filepath.Join(t.TempDir(), key)
					require.NoError(t, os.WriteFile(p, payload.content, fsperm.SecretFile))
					t.Setenv(key+"_FILE", p)

					cfg, err := Load()
					require.Error(t, err)
					assert.Nil(t, cfg)
					assert.Contains(t, err.Error(), key+"_FILE")
				})
			}
		}
	})

	t.Run("whitespace-only raw env vars fail Load", func(t *testing.T) {
		cases := []struct {
			key   string
			value string
		}{
			{key: "KRATOS_URL", value: "   "},
			{key: "PORT", value: "   "},
			{key: "KRATOS_ADMIN_URL", value: "   "},
			{key: "BACKEND_TOKEN_ISSUER", value: "   "},
			{key: "BACKEND_TOKEN_AUDIENCE", value: "   "},
			{key: "CSRF_SECRET", value: "                                "},
			{key: "INTERNAL_AUTH_SECRET", value: "                                "},
		}

		for _, tc := range cases {
			t.Run(tc.key, func(t *testing.T) {
				setValidBaseEnv(t)
				t.Setenv(tc.key, tc.value)

				cfg, err := Load()
				require.Error(t, err)
				assert.Nil(t, cfg)
				assert.Contains(t, err.Error(), tc.key)
			})
		}
	})
}
