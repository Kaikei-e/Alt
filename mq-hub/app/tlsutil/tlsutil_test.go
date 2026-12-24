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

	"mq-hub/internal/fsperm"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func generateTestPKI(t *testing.T) (caPath string, caCert *x509.Certificate, caKey *ecdsa.PrivateKey, dir string) {
	t.Helper()
	dir = t.TempDir()

	var err error
	caKey, err = ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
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
	caCert, err = x509.ParseCertificate(caDER)
	require.NoError(t, err)

	caPath = filepath.Join(dir, "ca.pem")
	require.NoError(t, os.WriteFile(caPath, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: caDER}), fsperm.GeneratedFile))
	return caPath, caCert, caKey, dir
}

func issueTestLeaf(t *testing.T, dir string, caCert *x509.Certificate, caKey *ecdsa.PrivateKey, serial int64, cn string, dnsNames []string) (certPath, keyPath string, leaf *x509.Certificate) {
	t.Helper()

	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)

	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(serial),
		Subject:      pkix.Name{CommonName: cn},
		NotBefore:    time.Now().Add(-time.Minute),
		NotAfter:     time.Now().Add(time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth, x509.ExtKeyUsageClientAuth},
		DNSNames:     dnsNames,
		IPAddresses:  []net.IP{net.ParseIP("127.0.0.1")},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, caCert, &key.PublicKey, caKey)
	require.NoError(t, err)
	leaf, err = x509.ParseCertificate(der)
	require.NoError(t, err)
	keyDER, err := x509.MarshalECPrivateKey(key)
	require.NoError(t, err)

	certPath = filepath.Join(dir, cn+"-cert.pem")
	keyPath = filepath.Join(dir, cn+"-key.pem")
	require.NoError(t, os.WriteFile(certPath, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), fsperm.GeneratedFile))
	require.NoError(t, os.WriteFile(keyPath, pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER}), fsperm.SecretFile))
	return certPath, keyPath, leaf
}

func TestLoadServerConfig_DefaultsToTLS13AndRequireAndVerify(t *testing.T) {
	caPath, caCert, caKey, dir := generateTestPKI(t)
	certPath, keyPath, _ := issueTestLeaf(t, dir, caCert, caKey, 2, "mq-hub", []string{"mq-hub", "localhost"})

	cfg, err := LoadServerConfig(certPath, keyPath, caPath, WithAllowedPeers("alt-backend", "alt-data-hub"))
	require.NoError(t, err)
	assert.Equal(t, uint16(tls.VersionTLS13), cfg.MinVersion)
	assert.Equal(t, tls.RequireAndVerifyClientCert, cfg.ClientAuth)
	assert.NotNil(t, cfg.GetCertificate)
	assert.NotNil(t, cfg.VerifyConnection)
}

func TestLoadServerConfig_VerifyConnectionChecksVerifiedCN(t *testing.T) {
	caPath, caCert, caKey, dir := generateTestPKI(t)
	certPath, keyPath, _ := issueTestLeaf(t, dir, caCert, caKey, 2, "mq-hub", []string{"mq-hub"})
	_, _, allowedLeaf := issueTestLeaf(t, dir, caCert, caKey, 3, "alt-data-hub", []string{"alt-data-hub"})
	_, _, rogueLeaf := issueTestLeaf(t, dir, caCert, caKey, 4, "recap-worker", []string{"recap-worker", "alt-data-hub"})

	cfg, err := LoadServerConfig(certPath, keyPath, caPath, WithAllowedPeers("alt-backend", "alt-data-hub"))
	require.NoError(t, err)

	require.NoError(t, cfg.VerifyConnection(tls.ConnectionState{
		VerifiedChains: [][]*x509.Certificate{{allowedLeaf, caCert}},
	}))

	err = cfg.VerifyConnection(tls.ConnectionState{
		VerifiedChains: [][]*x509.Certificate{{rogueLeaf, caCert}},
	})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "recap-worker")

	err = cfg.VerifyConnection(tls.ConnectionState{})
	require.Error(t, err)
}

func TestLoadServerConfig_HotReloadsOnMtimeAdvance(t *testing.T) {
	caPath, caCert, caKey, dir := generateTestPKI(t)
	certPath, keyPath, firstLeaf := issueTestLeaf(t, dir, caCert, caKey, 10, "mq-hub", []string{"mq-hub"})

	cfg, err := LoadServerConfig(certPath, keyPath, caPath)
	require.NoError(t, err)

	got1, err := cfg.GetCertificate(&tls.ClientHelloInfo{ServerName: "mq-hub"})
	require.NoError(t, err)
	parsed1, err := x509.ParseCertificate(got1.Certificate[0])
	require.NoError(t, err)
	assert.Equal(t, firstLeaf.SerialNumber, parsed1.SerialNumber)

	// Rotate to a new keypair with a strictly newer mtime.
	_, _, secondLeaf := issueTestLeaf(t, dir, caCert, caKey, 11, "mq-hub", []string{"mq-hub"})
	future := time.Now().Add(2 * time.Second)
	require.NoError(t, os.Chtimes(certPath, future, future))
	require.NoError(t, os.Chtimes(keyPath, future, future))

	got2, err := cfg.GetCertificate(&tls.ClientHelloInfo{ServerName: "mq-hub"})
	require.NoError(t, err)
	parsed2, err := x509.ParseCertificate(got2.Certificate[0])
	require.NoError(t, err)
	assert.Equal(t, secondLeaf.SerialNumber, parsed2.SerialNumber)
}

func TestNewMTLSHTTPServer_SetsSlowlorisTimeouts(t *testing.T) {
	srv := NewMTLSHTTPServer(":9443", nil, http.NewServeMux())

	assert.Greater(t, srv.ReadTimeout, time.Duration(0))
	assert.Greater(t, srv.WriteTimeout, time.Duration(0))
	assert.Positive(t, srv.MaxHeaderBytes)
	assert.Greater(t, srv.ReadHeaderTimeout, time.Duration(0))
	assert.Greater(t, srv.IdleTimeout, time.Duration(0))
	assert.GreaterOrEqual(t, srv.ReadTimeout, srv.ReadHeaderTimeout)
}
