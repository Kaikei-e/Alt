package infrastructure

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"os"
	"path/filepath"
	"testing"
	"time"

	"pki-agent/internal/fsperm"
)

func makeTestLeaf(t *testing.T, cn string, dnsNames []string) (*x509.Certificate, []byte, []byte) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: cn},
		DNSNames:              dnsNames,
		NotBefore:             time.Now().Add(-time.Minute),
		NotAfter:              time.Now().Add(time.Hour),
		KeyUsage:              x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth, x509.ExtKeyUsageClientAuth},
		IsCA:                  true,
		BasicConstraintsValid: true,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	leaf, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	keyDER, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER})
	return leaf, certPEM, keyPEM
}

func TestLoadServerConfig_VerifyConnection_SingleIdentityAndRejectsLocalhost(t *testing.T) {
	dir := t.TempDir()
	_, serverCertPEM, serverKeyPEM := makeTestLeaf(t, "test-server", []string{"test-server"})
	certPath := filepath.Join(dir, "svc-cert.pem")
	keyPath := filepath.Join(dir, "svc-key.pem")
	caPath := filepath.Join(dir, "ca-bundle.pem")
	if err := os.WriteFile(certPath, serverCertPEM, fsperm.ReadOnlySecretFile); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(keyPath, serverKeyPEM, fsperm.ReadOnlySecretFile); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(caPath, serverCertPEM, fsperm.ReadOnlySecretFile); err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		name         string
		allowedPeers []string
		cn           string
		dnsNames     []string
		wantErr      bool
	}{
		{
			name:         "rejects_localhost_san_when_localhost_allowlisted",
			allowedPeers: []string{"localhost"},
			cn:           "rogue-svc",
			dnsNames:     []string{"rogue-svc", "localhost"},
			wantErr:      true,
		},
		{
			name:         "rejects_localhost_cn_when_localhost_allowlisted",
			allowedPeers: []string{"localhost"},
			cn:           "localhost",
			dnsNames:     []string{"localhost"},
			wantErr:      true,
		},
		{
			name:         "rejects_secondary_san_match",
			allowedPeers: []string{"alt-backend"},
			cn:           "rogue-svc",
			dnsNames:     []string{"rogue-svc", "alt-backend"},
			wantErr:      true,
		},
		{
			name:         "rejects_localhost_first_san_even_when_secondary_allowed",
			allowedPeers: []string{"alt-backend"},
			cn:           "",
			dnsNames:     []string{"localhost", "alt-backend"},
			wantErr:      true,
		},
		{
			name:         "accepts_matching_cn_with_localhost_san",
			allowedPeers: []string{"alt-backend"},
			cn:           "alt-backend",
			dnsNames:     []string{"alt-backend", "localhost"},
			wantErr:      false,
		},
		{
			name:         "accepts_first_san_when_cn_empty",
			allowedPeers: []string{"alt-backend"},
			cn:           "",
			dnsNames:     []string{"alt-backend", "localhost"},
			wantErr:      false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg, err := LoadServerConfig(
				certPath,
				keyPath,
				caPath,
				WithClientAuth(tls.RequireAndVerifyClientCert),
				WithAllowedPeers(tc.allowedPeers...),
			)
			if err != nil {
				t.Fatal(err)
			}
			if cfg.VerifyConnection == nil {
				t.Fatal("expected VerifyConnection to be configured")
			}
			leaf, _, _ := makeTestLeaf(t, tc.cn, tc.dnsNames)
			err = cfg.VerifyConnection(tls.ConnectionState{PeerCertificates: []*x509.Certificate{leaf}})
			if tc.wantErr && err == nil {
				t.Fatalf("VerifyConnection accepted CN=%q DNSNames=%v for allowlist=%v, want rejection", tc.cn, tc.dnsNames, tc.allowedPeers)
			}
			if !tc.wantErr && err != nil {
				t.Fatalf("VerifyConnection rejected CN=%q DNSNames=%v for allowlist=%v: %v", tc.cn, tc.dnsNames, tc.allowedPeers, err)
			}
		})
	}
}
