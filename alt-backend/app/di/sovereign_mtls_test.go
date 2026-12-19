package di

import (
	"context"
	"net"
	"net/http"
	"sync/atomic"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"alt/config"
	sovereignv1 "alt/gen/proto/services/sovereign/v1"
	"alt/gen/proto/services/sovereign/v1/sovereignv1connect"
	"alt/orchestrator/port/knowledge_sovereign_port"
)

type stubSovereignMTLSHandler struct {
	sovereignv1connect.UnimplementedKnowledgeSovereignServiceHandler
}

func (s *stubSovereignMTLSHandler) ApplyProjectionMutation(
	_ context.Context,
	_ *connect.Request[sovereignv1.ApplyProjectionMutationRequest],
) (*connect.Response[sovereignv1.ApplyProjectionMutationResponse], error) {
	return connect.NewResponse(&sovereignv1.ApplyProjectionMutationResponse{Success: true}), nil
}

type recordedSovereignRequest struct {
	peerCN string
	auth   string
}

func startMockSovereignMTLSServer(
	t *testing.T,
	dir string,
	caName string,
) (srvURL string, caCertPath string, clientCAPool *sovereignTestPKI, lastReq *atomic.Value) {
	t.Helper()
	caCert, caKey, caPath, caPool := newDITestCA(t, dir, caName)
	_, _, serverCert := issueDITestCert(
		t,
		dir,
		"knowledge-sovereign",
		caCert,
		caKey,
		true,
		[]string{"knowledge-sovereign", "localhost"},
		[]net.IP{net.ParseIP("127.0.0.1")},
	)

	var recorded atomic.Value
	mux := http.NewServeMux()
	path, h := sovereignv1connect.NewKnowledgeSovereignServiceHandler(&stubSovereignMTLSHandler{})
	mux.Handle(path, h)
	mux.HandleFunc("/health", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"status":"ok","service":"knowledge-sovereign"}`))
	})

	wrapped := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/health" {
			var peerCN string
			if r.TLS != nil && len(r.TLS.PeerCertificates) > 0 {
				peerCN = r.TLS.PeerCertificates[0].Subject.CommonName
			}
			recorded.Store(recordedSovereignRequest{
				peerCN: peerCN,
				auth:   r.Header.Get("Authorization"),
			})
		}
		mux.ServeHTTP(w, r)
	})

	srv := startTestMTLSServer(t, serverCert, caPool, wrapped)
	return srv.URL, caPath, &sovereignTestPKI{caCert: caCert, caKey: caKey, caPath: caPath}, &recorded
}

type sovereignTestPKI struct {
	caCert interface{}
	caKey  interface{}
	caPath string
}

func TestNewKnowledgeModule_SovereignClient_MTLSAndBearerToken(t *testing.T) {
	dir := t.TempDir()
	caCert, caKey, caPath, caPool := newDITestCA(t, dir, "sovereign-ca")
	_, _, serverCert := issueDITestCert(
		t,
		dir,
		"knowledge-sovereign",
		caCert,
		caKey,
		true,
		[]string{"knowledge-sovereign", "localhost"},
		[]net.IP{net.ParseIP("127.0.0.1")},
	)
	clientCertPath, clientKeyPath, _ := issueDITestCert(
		t,
		dir,
		"alt-backend",
		caCert,
		caKey,
		false,
		[]string{"alt-backend"},
		nil,
	)

	var recorded atomic.Value
	mux := http.NewServeMux()
	path, h := sovereignv1connect.NewKnowledgeSovereignServiceHandler(&stubSovereignMTLSHandler{})
	mux.Handle(path, h)
	mux.HandleFunc("/health", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"status":"ok","service":"knowledge-sovereign"}`))
	})
	wrapped := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/health" {
			var peerCN string
			if r.TLS != nil && len(r.TLS.PeerCertificates) > 0 {
				peerCN = r.TLS.PeerCertificates[0].Subject.CommonName
			}
			recorded.Store(recordedSovereignRequest{
				peerCN: peerCN,
				auth:   r.Header.Get("Authorization"),
			})
		}
		mux.ServeHTTP(w, r)
	})
	srv := startTestMTLSServer(t, serverCert, caPool, wrapped)

	const backendToken = "valid-backend-token-long-enough-123456"
	const operatorToken = "valid-operator-token-long-enough-12345"

	t.Setenv("MTLS_CERT_FILE", clientCertPath)
	t.Setenv("MTLS_KEY_FILE", clientKeyPath)
	t.Setenv("MTLS_CA_FILE", caPath)
	t.Setenv("SOVEREIGN_OPERATOR_TOKEN", operatorToken)

	cfg := &config.Config{
		Sovereign: config.SovereignConfig{
			URL:        srv.URL,
			EventToken: backendToken,
		},
		ReadingQueue:       config.ReadingQueueConfig{Cap: 7, TTLHours: 48},
		ReadingConnections: config.ReadingConnectionsConfig{Mode: "disabled"},
	}

	km := newKnowledgeModule(&InfraModule{Config: cfg}, &ArticleModule{})
	require.NotNil(t, km)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	err := km.SovereignClient.ApplyProjectionMutation(ctx, knowledge_sovereign_port.ProjectionMutation{
		MutationType:   "upsert_home_item",
		EntityID:       "entity-backend",
		Payload:        []byte(`{}`),
		IdempotencyKey: "idem-backend",
	})
	require.NoError(t, err, "alt-backend SovereignClient must complete mTLS handshake against knowledge-sovereign")

	got, ok := recorded.Load().(recordedSovereignRequest)
	require.True(t, ok, "mTLS server must have received the RPC")
	assert.Equal(t, "alt-backend", got.peerCN, "SovereignClient must present alt-backend leaf cert")
	assert.Equal(t, "Bearer "+backendToken, got.auth, "Stage 2 must retain backend Bearer token")

	err = km.SovereignOperatorClient.ApplyProjectionMutation(ctx, knowledge_sovereign_port.ProjectionMutation{
		MutationType:   "upsert_home_item",
		EntityID:       "entity-operator",
		Payload:        []byte(`{}`),
		IdempotencyKey: "idem-operator",
	})
	require.NoError(t, err, "alt-backend SovereignOperatorClient must complete mTLS handshake against knowledge-sovereign")

	gotOp, ok := recorded.Load().(recordedSovereignRequest)
	require.True(t, ok)
	assert.Equal(t, "alt-backend", gotOp.peerCN, "SovereignOperatorClient must present alt-backend leaf cert")
	assert.Equal(t, "Bearer "+operatorToken, gotOp.auth, "Stage 2 must retain operator Bearer token")
}

func TestNewKnowledgeModule_SovereignClient_WrongCARejected(t *testing.T) {
	dir := t.TempDir()
	srvURL, _, _, _ := startMockSovereignMTLSServer(t, dir, "server-ca")

	otherDir := t.TempDir()
	otherCA, otherKey, otherCAPath, _ := newDITestCA(t, otherDir, "other-ca")
	clientCertPath, clientKeyPath, _ := issueDITestCert(
		t,
		otherDir,
		"alt-backend",
		otherCA,
		otherKey,
		false,
		[]string{"alt-backend"},
		nil,
	)

	t.Setenv("MTLS_CERT_FILE", clientCertPath)
	t.Setenv("MTLS_KEY_FILE", clientKeyPath)
	t.Setenv("MTLS_CA_FILE", otherCAPath)
	t.Setenv("SOVEREIGN_OPERATOR_TOKEN", "valid-operator-token-long-enough-12345")

	cfg := &config.Config{
		Sovereign: config.SovereignConfig{
			URL:        srvURL,
			EventToken: "valid-backend-token-long-enough-123456",
		},
		ReadingQueue:       config.ReadingQueueConfig{Cap: 7, TTLHours: 48},
		ReadingConnections: config.ReadingConnectionsConfig{Mode: "disabled"},
	}

	km := newKnowledgeModule(&InfraModule{Config: cfg}, &ArticleModule{})
	err := km.SovereignClient.ApplyProjectionMutation(context.Background(), knowledge_sovereign_port.ProjectionMutation{
		MutationType: "upsert_home_item",
		EntityID:     "entity-wrong-ca",
		Payload:      []byte(`{}`),
	})
	require.Error(t, err, "server cert signed by untrusted CA must be rejected")
}

func TestNewKnowledgeModule_SovereignClient_FailFastOnMissingCerts(t *testing.T) {
	cases := []struct {
		name     string
		certFile string
		keyFile  string
		caFile   string
	}{
		{
			name:     "unset MTLS_* env vars",
			certFile: "",
			keyFile:  "",
			caFile:   "",
		},
		{
			name:     "nonexistent MTLS_* files",
			certFile: "/nonexistent/svc-cert.pem",
			keyFile:  "/nonexistent/svc-key.pem",
			caFile:   "/nonexistent/ca-bundle.pem",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("MTLS_CERT_FILE", tc.certFile)
			t.Setenv("MTLS_KEY_FILE", tc.keyFile)
			t.Setenv("MTLS_CA_FILE", tc.caFile)
			t.Setenv("SOVEREIGN_OPERATOR_TOKEN", "valid-operator-token-long-enough-12345")

			cfg := &config.Config{
				Sovereign: config.SovereignConfig{
					URL:        "https://127.0.0.1:1",
					EventToken: "valid-backend-token-long-enough-123456",
				},
				ReadingQueue:       config.ReadingQueueConfig{Cap: 7, TTLHours: 48},
				ReadingConnections: config.ReadingConnectionsConfig{Mode: "disabled"},
			}

			assert.Panics(t, func() {
				newKnowledgeModule(&InfraModule{Config: cfg}, &ArticleModule{})
			}, "https SOVEREIGN_URL with missing cert files must fail fast at startup")
		})
	}
}

func TestNewHarvesterComponents_SovereignClient_MTLSAndBearerToken(t *testing.T) {
	dir := t.TempDir()
	caCert, caKey, caPath, caPool := newDITestCA(t, dir, "harvester-sovereign-ca")
	_, _, serverCert := issueDITestCert(
		t,
		dir,
		"knowledge-sovereign",
		caCert,
		caKey,
		true,
		[]string{"knowledge-sovereign", "localhost"},
		[]net.IP{net.ParseIP("127.0.0.1")},
	)
	clientCertPath, clientKeyPath, _ := issueDITestCert(
		t,
		dir,
		"alt-harvester",
		caCert,
		caKey,
		false,
		[]string{"alt-harvester"},
		nil,
	)

	var recorded atomic.Value
	mux := http.NewServeMux()
	path, h := sovereignv1connect.NewKnowledgeSovereignServiceHandler(&stubSovereignMTLSHandler{})
	mux.Handle(path, h)
	mux.HandleFunc("/health", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"status":"ok","service":"knowledge-sovereign"}`))
	})
	wrapped := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/health" {
			var peerCN string
			if r.TLS != nil && len(r.TLS.PeerCertificates) > 0 {
				peerCN = r.TLS.PeerCertificates[0].Subject.CommonName
			}
			recorded.Store(recordedSovereignRequest{
				peerCN: peerCN,
				auth:   r.Header.Get("Authorization"),
			})
		}
		mux.ServeHTTP(w, r)
	})
	srv := startTestMTLSServer(t, serverCert, caPool, wrapped)

	const harvesterToken = "valid-harvester-token-long-enough-12345"

	t.Setenv("DATA_HUB_MTLS_URL", "https://alt-data-hub:9443")
	t.Setenv("DATA_HUB_SERVER_NAME", "alt-data-hub")
	t.Setenv("MTLS_CERT_FILE", clientCertPath)
	t.Setenv("MTLS_KEY_FILE", clientKeyPath)
	t.Setenv("MTLS_CA_FILE", caPath)

	cfg := splitTestConfig()
	cfg.ImageProxy.Enabled = false
	cfg.Rag.OrchestratorURL = "http://rag-orchestrator:9010"
	cfg.Sovereign.URL = srv.URL
	cfg.Sovereign.EventToken = harvesterToken

	container := NewHarvesterComponents(cfg)
	require.NotNil(t, container)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	err := container.SovereignClient.ApplyProjectionMutation(ctx, knowledge_sovereign_port.ProjectionMutation{
		MutationType:   "upsert_home_item",
		EntityID:       "entity-harvester",
		Payload:        []byte(`{}`),
		IdempotencyKey: "idem-harvester",
	})
	require.NoError(t, err, "alt-harvester SovereignClient must complete mTLS handshake against knowledge-sovereign")

	got, ok := recorded.Load().(recordedSovereignRequest)
	require.True(t, ok, "mTLS server must have received the RPC")
	assert.Equal(t, "alt-harvester", got.peerCN, "SovereignClient must present alt-harvester leaf cert")
	assert.Equal(t, "Bearer "+harvesterToken, got.auth, "Stage 2 must retain harvester Bearer token")
}
