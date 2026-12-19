package tlsutil

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"knowledge-sovereign/internal/fsperm"
)

func writeTestPKI(t *testing.T, dir, cn string) (certPath, keyPath, caPath string) {
	t.Helper()

	caKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)
	caTmpl := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "test-ca"},
		NotBefore:             time.Now().Add(-time.Minute),
		NotAfter:              time.Now().Add(time.Hour),
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageDigitalSignature,
		BasicConstraintsValid: true,
		IsCA:                  true,
	}
	caDER, err := x509.CreateCertificate(rand.Reader, caTmpl, caTmpl, &caKey.PublicKey, caKey)
	require.NoError(t, err)

	leafKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)
	leafTmpl := &x509.Certificate{
		SerialNumber: big.NewInt(2),
		Subject:      pkix.Name{CommonName: cn},
		NotBefore:    time.Now().Add(-time.Minute),
		NotAfter:     time.Now().Add(time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth, x509.ExtKeyUsageClientAuth},
		DNSNames:     []string{cn, "localhost"},
		IPAddresses:  []net.IP{net.ParseIP("127.0.0.1")},
	}
	leafDER, err := x509.CreateCertificate(rand.Reader, leafTmpl, caTmpl, &leafKey.PublicKey, caKey)
	require.NoError(t, err)
	leafKeyDER, err := x509.MarshalECPrivateKey(leafKey)
	require.NoError(t, err)

	certPath = filepath.Join(dir, "svc-cert.pem")
	keyPath = filepath.Join(dir, "svc-key.pem")
	caPath = filepath.Join(dir, "ca-bundle.pem")

	require.NoError(t, os.WriteFile(certPath, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: leafDER}), fsperm.SecretFile))
	require.NoError(t, os.WriteFile(keyPath, pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: leafKeyDER}), fsperm.SecretFile))
	require.NoError(t, os.WriteFile(caPath, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: caDER}), fsperm.SecretFile))
	return certPath, keyPath, caPath
}

func makePeerCert(t *testing.T, cn string, sans ...string) *x509.Certificate {
	t.Helper()
	caKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)
	caTmpl := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "peer-ca"},
		NotBefore:             time.Now().Add(-time.Minute),
		NotAfter:              time.Now().Add(time.Hour),
		KeyUsage:              x509.KeyUsageCertSign,
		BasicConstraintsValid: true,
		IsCA:                  true,
	}
	_, err = x509.CreateCertificate(rand.Reader, caTmpl, caTmpl, &caKey.PublicKey, caKey)
	require.NoError(t, err)
	leafKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)
	leafTmpl := &x509.Certificate{
		SerialNumber: big.NewInt(2),
		Subject:      pkix.Name{CommonName: cn},
		NotBefore:    time.Now().Add(-time.Minute),
		NotAfter:     time.Now().Add(time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth},
		DNSNames:     sans,
	}
	leafDER, err := x509.CreateCertificate(rand.Reader, leafTmpl, caTmpl, &leafKey.PublicKey, caKey)
	require.NoError(t, err)
	parsed, err := x509.ParseCertificate(leafDER)
	require.NoError(t, err)
	return parsed
}

func TestLoadServerConfig_ReloadsOnFileChange(t *testing.T) {
	dir := t.TempDir()
	certPath, keyPath, caPath := writeTestPKI(t, dir, "knowledge-sovereign")

	cfg, err := LoadServerConfig(certPath, keyPath, caPath, WithClientAuth(tls.RequireAndVerifyClientCert))
	require.NoError(t, err)
	assert.Equal(t, uint16(tls.VersionTLS13), cfg.MinVersion)
	assert.Equal(t, tls.RequireAndVerifyClientCert, cfg.ClientAuth)

	cert1, err := cfg.GetCertificate(&tls.ClientHelloInfo{ServerName: "knowledge-sovereign"})
	require.NoError(t, err)

	time.Sleep(10 * time.Millisecond)
	_, _, _ = writeTestPKI(t, dir, "knowledge-sovereign")
	future := time.Now().Add(2 * time.Second)
	require.NoError(t, os.Chtimes(certPath, future, future))
	require.NoError(t, os.Chtimes(keyPath, future, future))

	cert2, err := cfg.GetCertificate(&tls.ClientHelloInfo{ServerName: "knowledge-sovereign"})
	require.NoError(t, err)
	assert.NotEqual(t, cert1.Certificate[0], cert2.Certificate[0])
}

func TestLoadServerConfig_ReloadFailureFallsBackToCached(t *testing.T) {
	dir := t.TempDir()
	certPath, keyPath, caPath := writeTestPKI(t, dir, "knowledge-sovereign")

	cfg, err := LoadServerConfig(certPath, keyPath, caPath)
	require.NoError(t, err)

	good, err := cfg.GetCertificate(&tls.ClientHelloInfo{ServerName: "knowledge-sovereign"})
	require.NoError(t, err)

	require.NoError(t, os.WriteFile(certPath, []byte("corrupt-pem"), fsperm.SecretFile))
	future := time.Now().Add(2 * time.Second)
	require.NoError(t, os.Chtimes(certPath, future, future))

	got, err := cfg.GetCertificate(&tls.ClientHelloInfo{ServerName: "knowledge-sovereign"})
	require.NoError(t, err)
	assert.Equal(t, good.Certificate[0], got.Certificate[0])
}

func TestLoadServerConfig_WithAllowedPeers(t *testing.T) {
	dir := t.TempDir()
	certPath, keyPath, caPath := writeTestPKI(t, dir, "knowledge-sovereign")

	cfg, err := LoadServerConfig(certPath, keyPath, caPath,
		WithClientAuth(tls.RequireAndVerifyClientCert),
		WithAllowedPeers("alt-backend", "recap-worker"),
	)
	require.NoError(t, err)
	require.NotNil(t, cfg.VerifyConnection)

	require.NoError(t, cfg.VerifyConnection(tls.ConnectionState{
		PeerCertificates: []*x509.Certificate{makePeerCert(t, "alt-backend", "alt-backend")},
	}))
	require.Error(t, cfg.VerifyConnection(tls.ConnectionState{
		PeerCertificates: []*x509.Certificate{makePeerCert(t, "unlisted-service", "alt-backend")},
	}))
	require.Error(t, cfg.VerifyConnection(tls.ConnectionState{}))
}

func TestNewMTLSHTTPServer_Timeouts(t *testing.T) {
	dir := t.TempDir()
	certPath, keyPath, caPath := writeTestPKI(t, dir, "knowledge-sovereign")

	tlsCfg, err := LoadServerConfig(certPath, keyPath, caPath)
	require.NoError(t, err)

	srv := NewMTLSHTTPServer(":9443", tlsCfg, http.NewServeMux())
	assert.Equal(t, ":9443", srv.Addr)
	assert.Equal(t, tlsCfg, srv.TLSConfig)
	assert.Equal(t, 10*time.Second, srv.ReadHeaderTimeout)
	assert.Equal(t, 30*time.Second, srv.ReadTimeout)
	assert.Equal(t, time.Duration(0), srv.WriteTimeout)
	assert.Equal(t, 60*time.Second, srv.IdleTimeout)
	assert.Equal(t, 1<<20, srv.MaxHeaderBytes)
}
