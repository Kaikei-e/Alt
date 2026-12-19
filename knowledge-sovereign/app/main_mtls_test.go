package main

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"math/big"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"knowledge-sovereign/config"
	sovereignv1 "knowledge-sovereign/gen/proto/services/sovereign/v1"
	"knowledge-sovereign/gen/proto/services/sovereign/v1/sovereignv1connect"
	"knowledge-sovereign/internal/fsperm"
)

type mtlsTestSovereignHandler struct {
	sovereignv1connect.UnimplementedKnowledgeSovereignServiceHandler
}

func (mtlsTestSovereignHandler) GetActiveProjectionVersion(
	_ context.Context,
	_ *connect.Request[sovereignv1.GetActiveProjectionVersionRequest],
) (*connect.Response[sovereignv1.GetActiveProjectionVersionResponse], error) {
	return connect.NewResponse(&sovereignv1.GetActiveProjectionVersionResponse{
		Version: &sovereignv1.ProjectionVersion{
			Version: 1,
			Status:  "active",
		},
	}), nil
}

type mtlsTestPKI struct {
	caPEM          []byte
	caPath         string
	serverCertPath string
	serverKeyPath  string
	caCert         *x509.Certificate
	caKey          *ecdsa.PrivateKey
	serial         int64
}

func newMTLSTestPKI(t *testing.T) *mtlsTestPKI {
	t.Helper()
	dir := t.TempDir()

	caKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)
	caTmpl := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "test-alt-ca"},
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
	caPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: caDER})

	p := &mtlsTestPKI{
		caPEM:  caPEM,
		caPath: filepath.Join(dir, "ca-bundle.pem"),
		caCert: caCert,
		caKey:  caKey,
		serial: 2,
	}
	require.NoError(t, os.WriteFile(p.caPath, caPEM, fsperm.SecretFile))

	srvCertPEM, srvKeyPEM := p.issueCert(t, "knowledge-sovereign", []string{"knowledge-sovereign", "localhost"}, []net.IP{net.ParseIP("127.0.0.1")}, x509.ExtKeyUsageServerAuth)
	p.serverCertPath = filepath.Join(dir, "svc-cert.pem")
	p.serverKeyPath = filepath.Join(dir, "svc-key.pem")
	require.NoError(t, os.WriteFile(p.serverCertPath, srvCertPEM, fsperm.SecretFile))
	require.NoError(t, os.WriteFile(p.serverKeyPath, srvKeyPEM, fsperm.SecretFile))
	return p
}

func (p *mtlsTestPKI) issueCert(t *testing.T, cn string, dnsNames []string, ips []net.IP, eku x509.ExtKeyUsage) (certPEM, keyPEM []byte) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)
	serial := p.serial
	p.serial++
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(serial),
		Subject:      pkix.Name{CommonName: cn},
		DNSNames:     dnsNames,
		IPAddresses:  ips,
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(24 * time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{eku},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, p.caCert, &key.PublicKey, p.caKey)
	require.NoError(t, err)
	keyDER, err := x509.MarshalECPrivateKey(key)
	require.NoError(t, err)
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}),
		pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER})
}

func (p *mtlsTestPKI) issueClientTLS(t *testing.T, cn string) tls.Certificate {
	t.Helper()
	certPEM, keyPEM := p.issueCert(t, cn, []string{cn}, nil, x509.ExtKeyUsageClientAuth)
	cert, err := tls.X509KeyPair(certPEM, keyPEM)
	require.NoError(t, err)
	return cert
}

func reserveFreePort(t *testing.T) string {
	t.Helper()
	var lc net.ListenConfig
	ln, err := lc.Listen(t.Context(), "tcp", "127.0.0.1:0")
	require.NoError(t, err)
	_, port, err := net.SplitHostPort(ln.Addr().String())
	require.NoError(t, err)
	require.NoError(t, ln.Close())
	return port
}

func newTestConnectClient(t *testing.T, baseURL string, caPEM []byte, clientCert *tls.Certificate, bearerToken string) sovereignv1connect.KnowledgeSovereignServiceClient {
	t.Helper()
	var httpClient *http.Client
	if caPEM != nil {
		pool := x509.NewCertPool()
		require.True(t, pool.AppendCertsFromPEM(caPEM))
		tlsCfg := &tls.Config{
			MinVersion: tls.VersionTLS13,
			RootCAs:    pool,
			ServerName: "knowledge-sovereign",
		}
		if clientCert != nil {
			tlsCfg.Certificates = []tls.Certificate{*clientCert}
		}
		httpClient = &http.Client{
			Timeout: 2 * time.Second,
			Transport: &http.Transport{
				TLSClientConfig:   tlsCfg,
				ForceAttemptHTTP2: true,
			},
		}
	} else {
		httpClient = &http.Client{Timeout: 2 * time.Second}
	}

	var opts []connect.ClientOption
	if bearerToken != "" {
		opts = append(opts, connect.WithInterceptors(connect.UnaryInterceptorFunc(func(next connect.UnaryFunc) connect.UnaryFunc {
			return func(ctx context.Context, req connect.AnyRequest) (connect.AnyResponse, error) {
				req.Header().Set("Authorization", "Bearer "+bearerToken)
				return next(ctx, req)
			}
		})))
	}
	return sovereignv1connect.NewKnowledgeSovereignServiceClient(httpClient, baseURL, opts...)
}

func startMTLSTestServers(t *testing.T, pki *mtlsTestPKI, allowedPeers, eventToken string) (plainPort, mtlsPort string) {
	t.Helper()
	plainPort = reserveFreePort(t)
	metricsPort := reserveFreePort(t)
	mtlsPort = reserveFreePort(t)

	t.Setenv("APP_ENV", "test")
	t.Setenv("DATABASE_URL", "postgres://test:test@localhost:5432/test")
	t.Setenv("LISTEN_ADDR", "127.0.0.1:"+plainPort)
	t.Setenv("METRICS_ADDR", "127.0.0.1:"+metricsPort)
	t.Setenv("ADMIN_AUTH", "disabled")
	t.Setenv("EVENT_AUTH", "")
	t.Setenv("EVENT_TOKEN", eventToken)
	t.Setenv("EVENT_TOKEN_FILE", "")
	t.Setenv("EVENT_AUTH_POLICY_FILE", "")
	t.Setenv("SOVEREIGN_AUTH_POLICY_FILE", "")
	t.Setenv("MTLS_LISTEN", "true")
	t.Setenv("MTLS_PORT", mtlsPort)
	t.Setenv("MTLS_CERT_FILE", pki.serverCertPath)
	t.Setenv("MTLS_KEY_FILE", pki.serverKeyPath)
	t.Setenv("MTLS_CA_FILE", pki.caPath)
	t.Setenv("MTLS_ALLOWED_PEERS", allowedPeers)

	cfg, err := config.Load()
	require.NoError(t, err)

	servers := startServers(cfg, nil, mtlsTestSovereignHandler{})
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		servers.shutdown(ctx)
	})
	return plainPort, mtlsPort
}

// Retry briefly only on ECONNREFUSED so the test waits for listener goroutines
// to bind without masking TLS handshake or peer-rejection failures.
func callGetActiveVersionWithBindRetry(
	ctx context.Context,
	cli sovereignv1connect.KnowledgeSovereignServiceClient,
	maxWait time.Duration,
) (*connect.Response[sovereignv1.GetActiveProjectionVersionResponse], error) {
	deadline := time.Now().Add(maxWait)
	for {
		resp, err := cli.GetActiveProjectionVersion(ctx, connect.NewRequest(&sovereignv1.GetActiveProjectionVersionRequest{}))
		if err == nil || !errors.Is(err, syscall.ECONNREFUSED) || time.Now().After(deadline) {
			return resp, err
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestMTLSListener_ServesConnectHandlers(t *testing.T) {
	const (
		allowedPeers = "alt-backend,alt-data-hub,alt-harvester,rag-orchestrator,recap-worker"
		eventToken   = "stage1-mtls-test-event-token-24chars"
	)

	pki := newMTLSTestPKI(t)
	plainPort, mtlsPort := startMTLSTestServers(t, pki, allowedPeers, eventToken)

	allowedCert := pki.issueClientTLS(t, "alt-backend")
	mtlsClient := newTestConnectClient(t, "https://127.0.0.1:"+mtlsPort, pki.caPEM, &allowedCert, eventToken)

	resp, err := callGetActiveVersionWithBindRetry(t.Context(), mtlsClient, 300*time.Millisecond)
	require.NoError(t, err, "mTLS listener on :%s must serve KnowledgeSovereignService Connect handlers", mtlsPort)
	assert.Equal(t, int32(1), resp.Msg.GetVersion().GetVersion())
	assert.Equal(t, "active", resp.Msg.GetVersion().GetStatus())

	plainClient := newTestConnectClient(t, "http://127.0.0.1:"+plainPort, nil, nil, eventToken)
	plainResp, err := callGetActiveVersionWithBindRetry(t.Context(), plainClient, 300*time.Millisecond)
	require.NoError(t, err, "Stage 1 must keep plaintext Connect-RPC listener serving during dual-stack")
	assert.Equal(t, int32(1), plainResp.Msg.GetVersion().GetVersion())
}

func TestMTLSListener_RejectsDisallowedClientCertCN(t *testing.T) {
	const (
		allowedPeers = "alt-backend,alt-data-hub,alt-harvester,rag-orchestrator,recap-worker"
		eventToken   = "stage1-mtls-test-event-token-24chars"
	)

	pki := newMTLSTestPKI(t)
	_, mtlsPort := startMTLSTestServers(t, pki, allowedPeers, eventToken)

	// Confirm the mTLS listener is reachable first so ECONNREFUSED cannot
	// masquerade as a peer-rejection pass.
	allowedCert := pki.issueClientTLS(t, "alt-backend")
	allowedClient := newTestConnectClient(t, "https://127.0.0.1:"+mtlsPort, pki.caPEM, &allowedCert, eventToken)
	_, err := callGetActiveVersionWithBindRetry(t.Context(), allowedClient, 300*time.Millisecond)
	require.NoError(t, err, "precondition: mTLS listener must accept an allow-listed peer")

	disallowedCert := pki.issueClientTLS(t, "unlisted-service")
	disallowedClient := newTestConnectClient(t, "https://127.0.0.1:"+mtlsPort, pki.caPEM, &disallowedCert, eventToken)
	_, err = disallowedClient.GetActiveProjectionVersion(t.Context(), connect.NewRequest(&sovereignv1.GetActiveProjectionVersionRequest{}))
	require.Error(t, err, "client cert signed by the same CA with a CN outside MTLS_ALLOWED_PEERS must be rejected")
	require.NotErrorIs(t, err, syscall.ECONNREFUSED, "rejection must come from mTLS/allowlist, not connection refused")

	noCertClient := newTestConnectClient(t, "https://127.0.0.1:"+mtlsPort, pki.caPEM, nil, eventToken)
	_, err = noCertClient.GetActiveProjectionVersion(t.Context(), connect.NewRequest(&sovereignv1.GetActiveProjectionVersionRequest{}))
	require.Error(t, err, "client presenting no certificate must be rejected (RequireAndVerifyClientCert)")
	require.NotErrorIs(t, err, syscall.ECONNREFUSED, "rejection must come from mTLS client-cert verification, not connection refused")
}
