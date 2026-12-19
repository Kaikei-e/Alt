package datahub

import (
	"context"
	"crypto/tls"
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
	"alt/tlsutil"
)

type stubDataHubSovereignHandler struct {
	sovereignv1connect.UnimplementedKnowledgeSovereignServiceHandler
}

func (s *stubDataHubSovereignHandler) ApplyProjectionMutation(
	_ context.Context,
	_ *connect.Request[sovereignv1.ApplyProjectionMutationRequest],
) (*connect.Response[sovereignv1.ApplyProjectionMutationResponse], error) {
	return connect.NewResponse(&sovereignv1.ApplyProjectionMutationResponse{Success: true}), nil
}

type recordedDataHubSovereignReq struct {
	peerCN string
	auth   string
}

func TestNewDataHubComponents_SovereignClient_MTLSAndBearerToken(t *testing.T) {
	dir := t.TempDir()
	certPath, keyPath, caPath := writeTestPKI(t, dir, "alt-data-hub")

	tlsCfg, err := tlsutil.LoadServerConfig(
		certPath,
		keyPath,
		caPath,
		tlsutil.WithClientAuth(tls.RequireAndVerifyClientCert),
	)
	require.NoError(t, err)

	ln, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	require.NoError(t, err)

	var recorded atomic.Value
	mux := http.NewServeMux()
	path, h := sovereignv1connect.NewKnowledgeSovereignServiceHandler(&stubDataHubSovereignHandler{})
	mux.Handle(path, h)
	mux.HandleFunc("/health", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"status":"ok","service":"knowledge-sovereign"}`))
	})

	srv := tlsutil.NewMTLSHTTPServer(ln.Addr().String(), tlsCfg, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/health" {
			var peerCN string
			if r.TLS != nil && len(r.TLS.PeerCertificates) > 0 {
				peerCN = r.TLS.PeerCertificates[0].Subject.CommonName
			}
			recorded.Store(recordedDataHubSovereignReq{
				peerCN: peerCN,
				auth:   r.Header.Get("Authorization"),
			})
		}
		mux.ServeHTTP(w, r)
	}))
	go func() { _ = srv.Serve(tls.NewListener(ln, tlsCfg)) }()
	t.Cleanup(func() { _ = srv.Close() })

	mtlsClient, err := tlsutil.NewMTLSClient(certPath, keyPath, caPath)
	require.NoError(t, err)

	const datahubToken = "valid-datahub-token-long-enough-123456"
	cfg := &config.Config{
		AppEnv:  "development",
		AuthHub: config.AuthHubConfig{URL: "https://auth-hub:9443"},
		Auth:    config.AuthConfig{InternalAuthSecret: "internal-secret"},
		MQHub:   config.MQHubConfig{Enabled: true, ConnectURL: "http://mq-hub:9500"},
		Sovereign: config.SovereignConfig{
			URL:        "https://" + ln.Addr().String(),
			EventToken: datahubToken,
		},
		Recap: config.RecapConfig{DefaultPageSize: 500, MaxPageSize: 2000, MaxRangeDays: 8},
	}

	components := NewDataHubComponents(nil, cfg, mtlsClient)
	require.NotNil(t, components)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	err = components.SovereignClient.ApplyProjectionMutation(ctx, knowledge_sovereign_port.ProjectionMutation{
		MutationType:   "upsert_home_item",
		EntityID:       "entity-datahub",
		Payload:        []byte(`{}`),
		IdempotencyKey: "idem-datahub",
	})
	require.NoError(t, err, "alt-data-hub SovereignClient must complete mTLS handshake against knowledge-sovereign")

	got, ok := recorded.Load().(recordedDataHubSovereignReq)
	require.True(t, ok, "mTLS server must have received the RPC")
	assert.Equal(t, "alt-data-hub", got.peerCN, "SovereignClient must present alt-data-hub leaf cert")
	assert.Equal(t, "Bearer "+datahubToken, got.auth, "Stage 2 must retain datahub Bearer token")
}

func TestNewDataHubComponents_SovereignClient_FailFastWhenHTTPSWithoutMTLSClient(t *testing.T) {
	t.Setenv("MTLS_CERT_FILE", "")
	t.Setenv("MTLS_KEY_FILE", "")
	t.Setenv("MTLS_CA_FILE", "")

	cfg := &config.Config{
		AppEnv:  "development",
		AuthHub: config.AuthHubConfig{URL: "https://auth-hub:9443"},
		Auth:    config.AuthConfig{InternalAuthSecret: "internal-secret"},
		MQHub:   config.MQHubConfig{Enabled: true, ConnectURL: "http://mq-hub:9500"},
		Sovereign: config.SovereignConfig{
			URL:        "https://127.0.0.1:1",
			EventToken: "valid-datahub-token-long-enough-123456",
		},
		Recap: config.RecapConfig{DefaultPageSize: 500, MaxPageSize: 2000, MaxRangeDays: 8},
	}

	// Bare non-nil client bypasses NewKratosClient's nil guard so sovereign wiring panics.
	assert.Panics(t, func() {
		NewDataHubComponents(nil, cfg, &http.Client{})
	}, "https SOVEREIGN_URL without mTLS transport must fail fast at startup")
}
