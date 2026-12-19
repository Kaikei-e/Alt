package bootstrap

import (
	"context"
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
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"search-indexer/internal/fsperm"
)

func writeRecapMTLSTestPKI(t *testing.T) (certPath, keyPath, caPath string, serverCert tls.Certificate, caPool *x509.CertPool) {
	t.Helper()

	caKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	caTmpl := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "test-recap-ca"},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(time.Hour),
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageCRLSign,
		BasicConstraintsValid: true,
		IsCA:                  true,
	}
	caDER, err := x509.CreateCertificate(rand.Reader, caTmpl, caTmpl, &caKey.PublicKey, caKey)
	if err != nil {
		t.Fatal(err)
	}
	caCert, err := x509.ParseCertificate(caDER)
	if err != nil {
		t.Fatal(err)
	}

	makeLeaf := func(serial int64, cn string, usage x509.ExtKeyUsage, ips []net.IP, dns []string) ([]byte, []byte) {
		leafKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		if err != nil {
			t.Fatal(err)
		}
		leafTmpl := &x509.Certificate{
			SerialNumber: big.NewInt(serial),
			Subject:      pkix.Name{CommonName: cn},
			NotBefore:    time.Now().Add(-time.Hour),
			NotAfter:     time.Now().Add(time.Hour),
			KeyUsage:     x509.KeyUsageDigitalSignature,
			ExtKeyUsage:  []x509.ExtKeyUsage{usage},
			IPAddresses:  ips,
			DNSNames:     dns,
		}
		leafDER, err := x509.CreateCertificate(rand.Reader, leafTmpl, caCert, &leafKey.PublicKey, caKey)
		if err != nil {
			t.Fatal(err)
		}
		leafKeyDER, err := x509.MarshalECPrivateKey(leafKey)
		if err != nil {
			t.Fatal(err)
		}
		return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: leafDER}),
			pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: leafKeyDER})
	}

	srvCertPEM, srvKeyPEM := makeLeaf(2, "recap-worker", x509.ExtKeyUsageServerAuth, []net.IP{net.ParseIP("127.0.0.1")}, []string{"localhost", "recap-worker"})
	serverCert, err = tls.X509KeyPair(srvCertPEM, srvKeyPEM)
	if err != nil {
		t.Fatal(err)
	}

	cliCertPEM, cliKeyPEM := makeLeaf(3, "search-indexer", x509.ExtKeyUsageClientAuth, nil, []string{"search-indexer"})
	caPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: caDER})

	dir := t.TempDir()
	certPath = filepath.Join(dir, "svc-cert.pem")
	keyPath = filepath.Join(dir, "svc-key.pem")
	caPath = filepath.Join(dir, "ca-bundle.pem")
	if err := os.WriteFile(certPath, cliCertPEM, fsperm.SecretFile); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(keyPath, cliKeyPEM, fsperm.SecretFile); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(caPath, caPEM, fsperm.SecretFile); err != nil {
		t.Fatal(err)
	}

	caPool = x509.NewCertPool()
	if !caPool.AppendCertsFromPEM(caPEM) {
		t.Fatal("failed to append test CA certificate")
	}
	return certPath, keyPath, caPath, serverCert, caPool
}

func TestRun_RecapWorkerClientPresentsMTLSCertificate(t *testing.T) {
	certPath, keyPath, caPath, serverCert, caPool := writeRecapMTLSTestPKI(t)

	seenCN := make(chan string, 1)
	recapSrv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/recaps/genres/indexable" {
			http.NotFound(w, r)
			return
		}
		if r.TLS != nil && len(r.TLS.PeerCertificates) > 0 {
			select {
			case seenCN <- r.TLS.PeerCertificates[0].Subject.CommonName:
			default:
			}
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"results":[],"has_more":false}`))
	}))
	recapSrv.TLS = &tls.Config{
		MinVersion:   tls.VersionTLS13,
		Certificates: []tls.Certificate{serverCert},
		ClientCAs:    caPool,
		ClientAuth:   tls.RequireAndVerifyClientCert,
	}
	recapSrv.StartTLS()
	t.Cleanup(recapSrv.Close)

	meiliSrv := newFakeMeilisearchForRecapWiring(t, false, nil, nil)
	setRecapBootstrapEnv(t, meiliSrv.URL, recapSrv.URL)
	t.Setenv("BACKEND_API_MTLS_URL", recapSrv.URL)
	t.Setenv("MTLS_ENFORCE", "true")
	t.Setenv("MTLS_CERT_FILE", certPath)
	t.Setenv("MTLS_KEY_FILE", keyPath)
	t.Setenv("MTLS_CA_FILE", caPath)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	runErr := make(chan error, 1)
	go func() {
		runErr <- Run(ctx)
	}()

	select {
	case cn := <-seenCN:
		cancel()
		if err := <-runErr; err != nil {
			t.Fatalf("Run() = %v, want nil", err)
		}
		if cn != "search-indexer" {
			t.Fatalf("recap-worker saw client CN %q, want %q", cn, "search-indexer")
		}
	case err := <-runErr:
		t.Fatalf("Run() exited early with %v before recap-worker mTLS request arrived", err)
	case <-time.After(1500 * time.Millisecond):
		cancel()
		<-runErr
		t.Fatal("recap-worker mTLS server never received a request presenting client cert CN=search-indexer")
	}
}
