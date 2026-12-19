package main

import (
	"context"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"errors"
	"math/big"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/types/known/timestamppb"

	"knowledge-sovereign/config"
	sovereignv1 "knowledge-sovereign/gen/proto/services/sovereign/v1"
	"knowledge-sovereign/gen/proto/services/sovereign/v1/sovereignv1connect"
	"knowledge-sovereign/handler"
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

func (mtlsTestSovereignHandler) AppendKnowledgeEvent(
	_ context.Context,
	_ *connect.Request[sovereignv1.AppendKnowledgeEventRequest],
) (*connect.Response[sovereignv1.AppendKnowledgeEventResponse], error) {
	return connect.NewResponse(&sovereignv1.AppendKnowledgeEventResponse{EventSeq: 1}), nil
}

func (mtlsTestSovereignHandler) GetTrailFootprints(
	_ context.Context,
	_ *connect.Request[sovereignv1.GetTrailFootprintsRequest],
) (*connect.Response[sovereignv1.GetTrailFootprintsResponse], error) {
	return connect.NewResponse(&sovereignv1.GetTrailFootprintsResponse{}), nil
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

// Retries only ECONNREFUSED so bind races never mask TLS or peer-rejection failures.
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

	// Reach the listener first so ECONNREFUSED cannot pass as a peer rejection.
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

func writeStage3aPolicyWithTestTokens(t *testing.T, recapToken string) string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", "config", "event-auth-policy.json"))
	require.NoError(t, err)

	var doc map[string]any
	require.NoError(t, json.Unmarshal(raw, &doc))
	services := doc["services"].([]any)
	for _, entry := range services {
		svc := entry.(map[string]any)
		delete(svc, "token_file")
		if svc["name"] == "recap-worker" {
			svc["token"] = recapToken
		}
	}

	out, err := json.Marshal(doc)
	require.NoError(t, err)
	policyPath := filepath.Join(t.TempDir(), "policy.json")
	require.NoError(t, os.WriteFile(policyPath, out, fsperm.SecretFile))
	return policyPath
}

func writeTestEd25519VerifyKeyFile(t *testing.T) string {
	t.Helper()
	pubKey, _, err := ed25519.GenerateKey(rand.Reader)
	require.NoError(t, err)
	spki, err := x509.MarshalPKIXPublicKey(pubKey)
	require.NoError(t, err)
	pemBytes := pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: spki})
	keyPath := filepath.Join(t.TempDir(), "jwt-pub.pem")
	require.NoError(t, os.WriteFile(keyPath, pemBytes, fsperm.SecretFile))
	return keyPath
}

func TestMTLSListener_Stage3aPeerCNAuthAndPlaintextSpoofIgnored(t *testing.T) {
	const (
		allowedPeers = "alt-backend,alt-data-hub,alt-harvester,rag-orchestrator,recap-worker"
		recapToken   = "stage3a-recap-fallback-token-24chars"
	)

	pki := newMTLSTestPKI(t)
	policyPath := writeStage3aPolicyWithTestTokens(t, recapToken)
	verifyKeyPath := writeTestEd25519VerifyKeyFile(t)

	plainPort := reserveFreePort(t)
	metricsPort := reserveFreePort(t)
	mtlsPort := reserveFreePort(t)

	t.Setenv("APP_ENV", "test")
	t.Setenv("DATABASE_URL", "postgres://test:test@localhost:5432/test")
	t.Setenv("LISTEN_ADDR", "127.0.0.1:"+plainPort)
	t.Setenv("METRICS_ADDR", "127.0.0.1:"+metricsPort)
	t.Setenv("ADMIN_AUTH", "disabled")
	t.Setenv("EVENT_AUTH", "")
	t.Setenv("EVENT_TOKEN", "")
	t.Setenv("EVENT_TOKEN_FILE", "")
	t.Setenv("EVENT_AUTH_POLICY_FILE", policyPath)
	t.Setenv("SOVEREIGN_AUTH_POLICY_FILE", "")
	t.Setenv("BACKEND_TOKEN_VERIFY_KEY_FILE", verifyKeyPath)
	t.Setenv("USER_JWT_INTROSPECTION_URL", "")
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

	backendCert := pki.issueClientTLS(t, "alt-backend")
	backendNoBearer := newTestConnectClient(t, "https://127.0.0.1:"+mtlsPort, pki.caPEM, &backendCert, "")

	resp, err := callGetActiveVersionWithBindRetry(t.Context(), backendNoBearer, 300*time.Millisecond)
	require.NoError(t, err)
	assert.Equal(t, int32(1), resp.Msg.GetVersion().GetVersion())

	_, err = backendNoBearer.AppendKnowledgeEvent(t.Context(), connect.NewRequest(&sovereignv1.AppendKnowledgeEventRequest{
		Event: &sovereignv1.KnowledgeEvent{
			EventId:    uuid.NewString(),
			TenantId:   uuid.NewString(),
			UserId:     uuid.NewString(),
			EventType:  "ArticleUrlBackfilled",
			DedupeKey:  "ArticleUrlBackfilled:" + uuid.NewString(),
			Payload:    []byte("{}"),
			OccurredAt: timestamppb.New(time.Now()),
		},
	}))
	require.NoError(t, err)

	_, err = backendNoBearer.GetTrailFootprints(t.Context(), connect.NewRequest(&sovereignv1.GetTrailFootprintsRequest{
		UserId: uuid.NewString(),
	}))
	require.Error(t, err)
	assert.Equal(t, connect.CodeUnauthenticated, connect.CodeOf(err))

	backendWithRecapBearer := newTestConnectClient(t, "https://127.0.0.1:"+mtlsPort, pki.caPEM, &backendCert, recapToken)
	_, err = backendWithRecapBearer.AppendKnowledgeEvent(t.Context(), connect.NewRequest(&sovereignv1.AppendKnowledgeEventRequest{
		Event: &sovereignv1.KnowledgeEvent{
			EventId:    uuid.NewString(),
			TenantId:   uuid.NewString(),
			UserId:     uuid.NewString(),
			EventType:  "recap.topic_snapshotted.v1",
			DedupeKey:  "recap.topic_snapshotted.v1:" + uuid.NewString(),
			Payload:    []byte("{}"),
			OccurredAt: timestamppb.New(time.Now()),
		},
	}))
	require.Error(t, err)
	assert.Equal(t, connect.CodePermissionDenied, connect.CodeOf(err))

	harvesterCert := pki.issueClientTLS(t, "alt-harvester")
	harvesterClient := newTestConnectClient(t, "https://127.0.0.1:"+mtlsPort, pki.caPEM, &harvesterCert, "")
	_, err = harvesterClient.AppendKnowledgeEvent(t.Context(), connect.NewRequest(&sovereignv1.AppendKnowledgeEventRequest{
		Event: &sovereignv1.KnowledgeEvent{
			EventId:    uuid.NewString(),
			TenantId:   uuid.NewString(),
			UserId:     uuid.NewString(),
			EventType:  "ArticleCreated",
			DedupeKey:  "ArticleCreated:" + uuid.NewString(),
			Payload:    []byte("{}"),
			OccurredAt: timestamppb.New(time.Now()),
		},
	}))
	require.NoError(t, err)

	plainNoBearer := newTestConnectClient(t, "http://127.0.0.1:"+plainPort, nil, nil, "")
	spoofReq := connect.NewRequest(&sovereignv1.GetActiveProjectionVersionRequest{})
	spoofReq.Header().Set(handler.PeerIdentityHeader, "alt-backend")
	_, err = plainNoBearer.GetActiveProjectionVersion(t.Context(), spoofReq)
	require.Error(t, err)
	assert.Equal(t, connect.CodeUnauthenticated, connect.CodeOf(err))

	plainRecapBearer := newTestConnectClient(t, "http://127.0.0.1:"+plainPort, nil, nil, recapToken)
	_, err = plainRecapBearer.AppendKnowledgeEvent(t.Context(), connect.NewRequest(&sovereignv1.AppendKnowledgeEventRequest{
		Event: &sovereignv1.KnowledgeEvent{
			EventId:    uuid.NewString(),
			TenantId:   uuid.NewString(),
			UserId:     uuid.NewString(),
			EventType:  "recap.topic_snapshotted.v1",
			DedupeKey:  "recap.topic_snapshotted.v1:" + uuid.NewString(),
			Payload:    []byte("{}"),
			OccurredAt: timestamppb.New(time.Now()),
		},
	}))
	require.NoError(t, err)
}

func writeStage3cPolicyWithoutTokens(t *testing.T) string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", "config", "event-auth-policy.json"))
	require.NoError(t, err)

	var doc map[string]any
	require.NoError(t, json.Unmarshal(raw, &doc))
	for _, entry := range doc["services"].([]any) {
		svc := entry.(map[string]any)
		delete(svc, "token_file")
		delete(svc, "token")
	}

	out, err := json.Marshal(doc)
	require.NoError(t, err)
	policyPath := filepath.Join(t.TempDir(), "policy-stage3c.json")
	require.NoError(t, os.WriteFile(policyPath, out, fsperm.SecretFile))
	return policyPath
}

func doHTTPWithBindRetry(t *testing.T, client *http.Client, makeReq func() *http.Request) *http.Response {
	t.Helper()
	deadline := time.Now().Add(300 * time.Millisecond)
	for {
		resp, err := client.Do(makeReq())
		if err == nil {
			return resp
		}
		if !errors.Is(err, syscall.ECONNREFUSED) || time.Now().After(deadline) {
			require.NoError(t, err)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestStage3c_PlaintextListenerHealthOnlyAndReturns404ForConnectRPC(t *testing.T) {
	const allowedPeers = "alt-backend,alt-data-hub,alt-harvester,rag-orchestrator,recap-worker"

	pki := newMTLSTestPKI(t)
	policyPath := writeStage3cPolicyWithoutTokens(t)
	verifyKeyPath := writeTestEd25519VerifyKeyFile(t)

	plainPort := reserveFreePort(t)
	metricsPort := reserveFreePort(t)
	mtlsPort := reserveFreePort(t)

	t.Setenv("APP_ENV", "test")
	t.Setenv("DATABASE_URL", "postgres://test:test@localhost:5432/test")
	t.Setenv("LISTEN_ADDR", "127.0.0.1:"+plainPort)
	t.Setenv("METRICS_ADDR", "127.0.0.1:"+metricsPort)
	t.Setenv("ADMIN_AUTH", "disabled")
	t.Setenv("EVENT_AUTH", "")
	t.Setenv("EVENT_TOKEN", "")
	t.Setenv("EVENT_TOKEN_FILE", "")
	t.Setenv("EVENT_AUTH_POLICY_FILE", policyPath)
	t.Setenv("SOVEREIGN_AUTH_POLICY_FILE", "")
	t.Setenv("BACKEND_TOKEN_VERIFY_KEY_FILE", verifyKeyPath)
	t.Setenv("USER_JWT_INTROSPECTION_URL", "")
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

	httpClient := &http.Client{Timeout: 2 * time.Second}

	healthResp := doHTTPWithBindRetry(t, httpClient, func() *http.Request {
		req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "http://127.0.0.1:"+plainPort+"/health", nil)
		require.NoError(t, err)
		return req
	})
	_ = healthResp.Body.Close()
	assert.Equal(t, http.StatusOK, healthResp.StatusCode)

	metricsOnPlainResp := doHTTPWithBindRetry(t, httpClient, func() *http.Request {
		req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "http://127.0.0.1:"+plainPort+"/metrics", nil)
		require.NoError(t, err)
		return req
	})
	_ = metricsOnPlainResp.Body.Close()
	assert.Equal(t, http.StatusNotFound, metricsOnPlainResp.StatusCode)

	for _, rpcPath := range []string{
		"/services.sovereign.v1.KnowledgeSovereignService/GetActiveProjectionVersion",
		"/services.sovereign.v1.KnowledgeSovereignService/AppendKnowledgeEvent",
		"/services.sovereign.v1.KnowledgeSovereignService/GetTrailFootprints",
	} {
		rpcResp := doHTTPWithBindRetry(t, httpClient, func() *http.Request {
			req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, "http://127.0.0.1:"+plainPort+rpcPath, strings.NewReader("{}"))
			require.NoError(t, err)
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set(handler.PeerIdentityHeader, "alt-backend")
			return req
		})
		_ = rpcResp.Body.Close()
		assert.Equal(t, http.StatusNotFound, rpcResp.StatusCode, "plaintext :9500 must return 404 for %s", rpcPath)
	}

	backendCert := pki.issueClientTLS(t, "alt-backend")
	mtlsClient := newTestConnectClient(t, "https://127.0.0.1:"+mtlsPort, pki.caPEM, &backendCert, "")
	resp, err := callGetActiveVersionWithBindRetry(t.Context(), mtlsClient, 300*time.Millisecond)
	require.NoError(t, err)
	assert.Equal(t, int32(1), resp.Msg.GetVersion().GetVersion())
}
