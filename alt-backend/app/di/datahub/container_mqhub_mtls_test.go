package datahub

import (
	"context"
	"crypto/tls"
	"net"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"connectrpc.com/connect"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"alt/config"
	mqhubv1 "alt/gen/proto/services/mqhub/v1"
	"alt/gen/proto/services/mqhub/v1/mqhubv1connect"
	"alt/shared/driver/mqhub_connect"
	"alt/tlsutil"
)

type stubDataHubMQHubHandler struct {
	mqhubv1connect.UnimplementedMQHubServiceHandler
}

func (stubDataHubMQHubHandler) Publish(
	_ context.Context,
	_ *connect.Request[mqhubv1.PublishRequest],
) (*connect.Response[mqhubv1.PublishResponse], error) {
	return connect.NewResponse(&mqhubv1.PublishResponse{
		MessageId: "msg-datahub-mtls-1",
		Success:   true,
	}), nil
}

func TestDataHubComponents_MQHubHTTPS_UsesMTLSAndSendsBearerToken(t *testing.T) {
	t.Setenv("MTLS_CERT_FILE", "")
	t.Setenv("MTLS_KEY_FILE", "")
	t.Setenv("MTLS_CA_FILE", "")

	dir := t.TempDir()
	certPath, keyPath, caPath := writeTestPKI(t, dir, "alt-data-hub")

	tlsCfg, err := tlsutil.LoadServerConfig(certPath, keyPath, caPath, tlsutil.WithClientAuth(tls.RequireAndVerifyClientCert))
	require.NoError(t, err)

	ln, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	require.NoError(t, err)

	var mu sync.Mutex
	var gotTLSVersion uint16
	var gotPeerCN string
	var gotAuthHeader string

	_, connectHandler := mqhubv1connect.NewMQHubServiceHandler(stubDataHubMQHubHandler{})
	srv := tlsutil.NewMTLSHTTPServer(ln.Addr().String(), tlsCfg, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		if r.TLS != nil {
			gotTLSVersion = r.TLS.Version
			if len(r.TLS.PeerCertificates) > 0 {
				gotPeerCN = r.TLS.PeerCertificates[0].Subject.CommonName
			}
		}
		gotAuthHeader = r.Header.Get("Authorization")
		mu.Unlock()
		connectHandler.ServeHTTP(w, r)
	}))
	go func() { _ = srv.Serve(tls.NewListener(ln, tlsCfg)) }()
	defer func() {
		require.NoError(t, srv.Close())
	}()

	mtlsClient, err := tlsutil.NewMTLSClient(certPath, keyPath, caPath)
	require.NoError(t, err)

	cfg := &config.Config{
		AppEnv:  "production",
		AuthHub: config.AuthHubConfig{URL: "https://auth-hub:9443"},
		Auth:    config.AuthConfig{InternalAuthSecret: "internal-auth-secret"},
		MQHub: config.MQHubConfig{
			Enabled:    true,
			ConnectURL: "https://" + ln.Addr().String(),
			AuthToken:  "stage2-datahub-bearer",
		},
		Sovereign: config.SovereignConfig{URL: "http://knowledge-sovereign:9500"},
		Recap:     config.RecapConfig{DefaultPageSize: 500, MaxPageSize: 2000, MaxRangeDays: 8},
	}

	components := NewDataHubComponents(nil, cfg, mtlsClient)

	msgID, err := components.MQHubClient.PublishArticleCreated(t.Context(), mqhub_connect.ArticleCreatedPayload{
		ArticleID: "art-datahub-1",
		UserID:    "user-1",
		FeedID:    "feed-1",
		Title:     "t",
		URL:       "https://example.com/a",
	})
	require.NoError(t, err)
	assert.Equal(t, "msg-datahub-mtls-1", msgID)

	mu.Lock()
	defer mu.Unlock()
	assert.Equal(t, uint16(tls.VersionTLS13), gotTLSVersion)
	assert.Equal(t, "alt-data-hub", gotPeerCN)
	assert.Equal(t, "Bearer stage2-datahub-bearer", gotAuthHeader)
}

func TestDataHubComponents_MQHubHTTP_KeepsWorkingAndSendsBearerToken(t *testing.T) {
	t.Setenv("MTLS_CERT_FILE", "")
	t.Setenv("MTLS_KEY_FILE", "")
	t.Setenv("MTLS_CA_FILE", "")

	var gotAuthHeader string
	_, connectHandler := mqhubv1connect.NewMQHubServiceHandler(stubDataHubMQHubHandler{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuthHeader = r.Header.Get("Authorization")
		connectHandler.ServeHTTP(w, r)
	}))
	defer srv.Close()

	cfg := &config.Config{
		AppEnv:  "development",
		AuthHub: config.AuthHubConfig{URL: "https://auth-hub:9443"},
		Auth:    config.AuthConfig{InternalAuthSecret: "internal-auth-secret"},
		MQHub: config.MQHubConfig{
			Enabled:    true,
			ConnectURL: srv.URL,
			AuthToken:  "stage2-datahub-http-bearer",
		},
		Sovereign: config.SovereignConfig{URL: "http://knowledge-sovereign:9500"},
		Recap:     config.RecapConfig{DefaultPageSize: 500, MaxPageSize: 2000, MaxRangeDays: 8},
	}

	components := NewDataHubComponents(nil, cfg, &http.Client{})

	msgID, err := components.MQHubClient.PublishArticleCreated(t.Context(), mqhub_connect.ArticleCreatedPayload{
		ArticleID: "art-datahub-http-1",
		UserID:    "user-1",
		FeedID:    "feed-1",
		Title:     "t",
		URL:       "https://example.com/a",
	})
	require.NoError(t, err)
	assert.Equal(t, "msg-datahub-mtls-1", msgID)
	assert.Equal(t, "Bearer stage2-datahub-http-bearer", gotAuthHeader)
}
