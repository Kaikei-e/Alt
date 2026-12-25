package config

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"knowledge-sovereign/internal/fsperm"
)

func setBaseTestEnv(t *testing.T) {
	t.Helper()
	t.Setenv("APP_ENV", "test")
	t.Setenv("DATABASE_URL", "postgres://test:test@localhost:5432/test")
	t.Setenv("ADMIN_AUTH", "disabled")
	t.Setenv("EVENT_AUTH", "disabled")
	t.Setenv("EVENT_AUTH_POLICY_FILE", "")
	t.Setenv("SOVEREIGN_AUTH_POLICY_FILE", "")
	t.Setenv("BACKEND_TOKEN_VERIFY_KEY_FILE", "")
	t.Setenv("USER_JWT_INTROSPECTION_URL", "")
}

func writeValidMTLSFixtureFiles(t *testing.T) (certPath, keyPath, caPath string) {
	t.Helper()
	dir := t.TempDir()

	caKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)
	caTmpl := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "test-root-ca"},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(24 * time.Hour),
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageCRLSign,
		BasicConstraintsValid: true,
		IsCA:                  true,
	}
	caDER, err := x509.CreateCertificate(rand.Reader, caTmpl, caTmpl, &caKey.PublicKey, caKey)
	require.NoError(t, err)
	caCert, err := x509.ParseCertificate(caDER)
	require.NoError(t, err)

	srvKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)
	srvTmpl := &x509.Certificate{
		SerialNumber: big.NewInt(2),
		Subject:      pkix.Name{CommonName: "knowledge-sovereign"},
		DNSNames:     []string{"knowledge-sovereign", "localhost"},
		IPAddresses:  []net.IP{net.ParseIP("127.0.0.1")},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(24 * time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	srvDER, err := x509.CreateCertificate(rand.Reader, srvTmpl, caCert, &srvKey.PublicKey, caKey)
	require.NoError(t, err)
	srvKeyDER, err := x509.MarshalECPrivateKey(srvKey)
	require.NoError(t, err)

	caPath = filepath.Join(dir, "ca-bundle.pem")
	certPath = filepath.Join(dir, "svc-cert.pem")
	keyPath = filepath.Join(dir, "svc-key.pem")

	require.NoError(t, os.WriteFile(caPath, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: caDER}), fsperm.SecretFile))
	require.NoError(t, os.WriteFile(certPath, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srvDER}), fsperm.SecretFile))
	require.NoError(t, os.WriteFile(keyPath, pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: srvKeyDER}), fsperm.SecretFile))
	return certPath, keyPath, caPath
}

func TestLoad_MTLSListenEnabledRequiresAllowlist(t *testing.T) {
	certPath, keyPath, caPath := writeValidMTLSFixtureFiles(t)

	cases := []struct {
		name  string
		peers string
	}{
		{name: "unset allowlist", peers: ""},
		{name: "whitespace and commas only", peers: " , , "},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			setBaseTestEnv(t)
			t.Setenv("MTLS_LISTEN", "true")
			t.Setenv("MTLS_PORT", "9443")
			t.Setenv("MTLS_CERT_FILE", certPath)
			t.Setenv("MTLS_KEY_FILE", keyPath)
			t.Setenv("MTLS_CA_FILE", caPath)
			t.Setenv("MTLS_ALLOWED_PEERS", tc.peers)

			_, err := Load()
			require.Error(t, err)
			assert.Contains(t, err.Error(), "MTLS_ALLOWED_PEERS")
		})
	}
}

func TestLoad_MTLSListenEnabledRequiresCertFiles(t *testing.T) {
	certPath, keyPath, caPath := writeValidMTLSFixtureFiles(t)
	missing := filepath.Join(t.TempDir(), "does-not-exist.pem")

	cases := []struct {
		name     string
		certFile string
		keyFile  string
		caFile   string
	}{
		{name: "missing MTLS_CERT_FILE env", certFile: "", keyFile: keyPath, caFile: caPath},
		{name: "missing MTLS_KEY_FILE env", certFile: certPath, keyFile: "", caFile: caPath},
		{name: "missing MTLS_CA_FILE env", certFile: certPath, keyFile: keyPath, caFile: ""},
		{name: "unreadable MTLS_CERT_FILE", certFile: missing, keyFile: keyPath, caFile: caPath},
		{name: "unreadable MTLS_KEY_FILE", certFile: certPath, keyFile: missing, caFile: caPath},
		{name: "unreadable MTLS_CA_FILE", certFile: certPath, keyFile: keyPath, caFile: missing},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			setBaseTestEnv(t)
			t.Setenv("MTLS_LISTEN", "true")
			t.Setenv("MTLS_PORT", "9443")
			t.Setenv("MTLS_CERT_FILE", tc.certFile)
			t.Setenv("MTLS_KEY_FILE", tc.keyFile)
			t.Setenv("MTLS_CA_FILE", tc.caFile)
			t.Setenv("MTLS_ALLOWED_PEERS", "alt-backend,alt-data-hub,alt-harvester,rag-orchestrator,recap-worker")

			_, err := Load()
			require.Error(t, err)
		})
	}
}

func TestLoad_Stage3cMTLSAlwaysRequiredNoOptOut(t *testing.T) {
	certPath, keyPath, caPath := writeValidMTLSFixtureFiles(t)
	const peers = "alt-backend,alt-data-hub,alt-harvester,rag-orchestrator,recap-worker"

	t.Run("MTLS_LISTEN=false is rejected even with valid certs and allowlist", func(t *testing.T) {
		setBaseTestEnv(t)
		t.Setenv("MTLS_LISTEN", "false")
		t.Setenv("MTLS_PORT", "9443")
		t.Setenv("MTLS_CERT_FILE", certPath)
		t.Setenv("MTLS_KEY_FILE", keyPath)
		t.Setenv("MTLS_CA_FILE", caPath)
		t.Setenv("MTLS_ALLOWED_PEERS", peers)

		_, err := Load()
		require.Error(t, err)
	})

	t.Run("MTLS_LISTEN=false without certs or allowlist is rejected", func(t *testing.T) {
		setBaseTestEnv(t)
		t.Setenv("MTLS_LISTEN", "false")
		t.Setenv("MTLS_CERT_FILE", "")
		t.Setenv("MTLS_KEY_FILE", "")
		t.Setenv("MTLS_CA_FILE", "")
		t.Setenv("MTLS_ALLOWED_PEERS", "")

		_, err := Load()
		require.Error(t, err)
	})

	t.Run("MTLS_LISTEN unset succeeds on default :9443 when certs and allowlist are valid", func(t *testing.T) {
		setBaseTestEnv(t)
		t.Setenv("MTLS_LISTEN", "")
		t.Setenv("MTLS_PORT", "")
		t.Setenv("MTLS_CERT_FILE", certPath)
		t.Setenv("MTLS_KEY_FILE", keyPath)
		t.Setenv("MTLS_CA_FILE", caPath)
		t.Setenv("MTLS_ALLOWED_PEERS", peers)

		cfg, err := Load()
		require.NoError(t, err)
		assert.Equal(t, ":9443", cfg.MTLSAddr)
		assert.NotNil(t, cfg.MTLSConfig)
		assert.ElementsMatch(t, []string{"alt-backend", "alt-data-hub", "alt-harvester", "rag-orchestrator", "recap-worker"}, cfg.MTLSAllowedPeers)
	})

	t.Run("MTLS_LISTEN unset fails fast when MTLS_ALLOWED_PEERS is missing", func(t *testing.T) {
		setBaseTestEnv(t)
		t.Setenv("MTLS_LISTEN", "")
		t.Setenv("MTLS_PORT", "9443")
		t.Setenv("MTLS_CERT_FILE", certPath)
		t.Setenv("MTLS_KEY_FILE", keyPath)
		t.Setenv("MTLS_CA_FILE", caPath)
		t.Setenv("MTLS_ALLOWED_PEERS", "")

		_, err := Load()
		require.Error(t, err)
		assert.Contains(t, err.Error(), "MTLS_ALLOWED_PEERS")
	})

	t.Run("MTLS_LISTEN unset fails fast when cert files are missing", func(t *testing.T) {
		setBaseTestEnv(t)
		t.Setenv("MTLS_LISTEN", "")
		t.Setenv("MTLS_PORT", "9443")
		t.Setenv("MTLS_CERT_FILE", "")
		t.Setenv("MTLS_KEY_FILE", keyPath)
		t.Setenv("MTLS_CA_FILE", caPath)
		t.Setenv("MTLS_ALLOWED_PEERS", peers)

		_, err := Load()
		require.Error(t, err)
		assert.Contains(t, err.Error(), "MTLS_CERT_FILE")
	})
}
