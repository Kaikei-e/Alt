package di

import (
	"context"
	"crypto/tls"
	"fmt"
	"net"
	"net/http"
	"strings"
	"sync"
	"testing"

	"connectrpc.com/connect"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"alt/config"
	mqhubv1 "alt/gen/proto/services/mqhub/v1"
	"alt/gen/proto/services/mqhub/v1/mqhubv1connect"
	"alt/shared/driver/mqhub_connect"
)

type stubBackendMQHubHandler struct {
	mqhubv1connect.UnimplementedMQHubServiceHandler
}

func (stubBackendMQHubHandler) GenerateTagsForArticle(
	_ context.Context,
	req *connect.Request[mqhubv1.GenerateTagsForArticleRequest],
) (*connect.Response[mqhubv1.GenerateTagsForArticleResponse], error) {
	return connect.NewResponse(&mqhubv1.GenerateTagsForArticleResponse{
		Success:   true,
		ArticleId: req.Msg.GetArticleId(),
	}), nil
}

func TestNewInfraModule_MQHubHTTPS_UsesMTLSAndSendsBearerToken(t *testing.T) {
	dir := t.TempDir()
	caCert, caKey, caPath, caPool := newDITestCA(t, dir, "mqhub-di-ca")
	_, _, serverCert := issueDITestCert(
		t, dir, "mq-hub", caCert, caKey, true,
		[]string{"localhost"}, []net.IP{net.ParseIP("127.0.0.1")},
	)
	clientCertPath, clientKeyPath, _ := issueDITestCert(t, dir, "alt-backend", caCert, caKey, false, nil, nil)

	var mu sync.Mutex
	var gotTLSVersion uint16
	var gotPeerCN string
	var gotAuthHeader string

	_, connectHandler := mqhubv1connect.NewMQHubServiceHandler(stubBackendMQHubHandler{})
	srv := startTestMTLSServer(t, serverCert, caPool, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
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

	t.Setenv("MTLS_CERT_FILE", clientCertPath)
	t.Setenv("MTLS_KEY_FILE", clientKeyPath)
	t.Setenv("MTLS_CA_FILE", caPath)
	t.Setenv("DATA_HUB_MTLS_URL", "https://alt-data-hub:9443")
	t.Setenv("DATA_HUB_SERVER_NAME", "alt-data-hub")

	cfg := splitTestConfig()
	cfg.SearchIndexer.ConnectURL = "https://search-indexer:9443"
	cfg.MQHub = config.MQHubConfig{
		Enabled:    true,
		ConnectURL: srv.URL,
		AuthToken:  "stage2-backend-bearer",
	}

	infra, err := newInfraModule(cfg)
	require.NoError(t, err)

	resp, err := infra.MQHubClient.GenerateTagsForArticle(t.Context(), mqhub_connect.GenerateTagsRequest{
		ArticleID: "art-backend-1",
		Title:     "t",
		Content:   "c",
		FeedID:    "feed-1",
		TimeoutMs: 5000,
	})
	require.NoError(t, err)
	require.True(t, resp.Success)

	mu.Lock()
	defer mu.Unlock()
	assert.Equal(t, uint16(tls.VersionTLS13), gotTLSVersion)
	assert.Equal(t, "alt-backend", gotPeerCN)
	assert.Equal(t, "Bearer stage2-backend-bearer", gotAuthHeader)
}

func TestNewInfraModule_MQHubHTTPS_MissingCertFiles_FailsClosed(t *testing.T) {
	t.Setenv("MTLS_CERT_FILE", "/nonexistent/svc-cert.pem")
	t.Setenv("MTLS_KEY_FILE", "/nonexistent/svc-key.pem")
	t.Setenv("MTLS_CA_FILE", "/nonexistent/ca-bundle.pem")
	t.Setenv("DATA_HUB_MTLS_URL", "https://alt-data-hub:9443")
	t.Setenv("DATA_HUB_SERVER_NAME", "alt-data-hub")

	cfg := splitTestConfig()
	cfg.SearchIndexer.ConnectURL = "https://search-indexer:9443"
	cfg.MQHub = config.MQHubConfig{
		Enabled:    true,
		ConnectURL: "https://mq-hub:9443",
		AuthToken:  "stage2-backend-bearer",
	}

	var panicVal any
	var err error
	func() {
		defer func() {
			panicVal = recover()
		}()
		_, err = newInfraModule(cfg)
	}()

	var failureMsg string
	if panicVal != nil {
		failureMsg = fmt.Sprint(panicVal)
	} else if err != nil {
		failureMsg = err.Error()
	}

	require.NotEmpty(t, failureMsg, "expected newInfraModule to fail closed on https:// MQHUB_CONNECT_URL with missing cert files")
	lower := strings.ToLower(failureMsg)
	assert.True(t,
		strings.Contains(lower, "mqhub") || strings.Contains(lower, "mq-hub"),
		"expected mq-hub client construction itself to fail closed before search-indexer, got: %s",
		failureMsg,
	)
}
