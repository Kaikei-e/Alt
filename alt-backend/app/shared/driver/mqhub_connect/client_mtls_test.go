package mqhub_connect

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
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	mqhubv1 "alt/gen/proto/services/mqhub/v1"
	"alt/gen/proto/services/mqhub/v1/mqhubv1connect"
)

type stubMQHubMTLSHandler struct {
	mqhubv1connect.UnimplementedMQHubServiceHandler
}

func (stubMQHubMTLSHandler) Publish(
	_ context.Context,
	_ *connect.Request[mqhubv1.PublishRequest],
) (*connect.Response[mqhubv1.PublishResponse], error) {
	return connect.NewResponse(&mqhubv1.PublishResponse{
		MessageId: "msg-mtls-1",
		Success:   true,
	}), nil
}

func (stubMQHubMTLSHandler) GenerateTagsForArticle(
	_ context.Context,
	req *connect.Request[mqhubv1.GenerateTagsForArticleRequest],
) (*connect.Response[mqhubv1.GenerateTagsForArticleResponse], error) {
	return connect.NewResponse(&mqhubv1.GenerateTagsForArticleResponse{
		Success:   true,
		ArticleId: req.Msg.GetArticleId(),
	}), nil
}

func writeTestPEMFile(t *testing.T, root *os.Root, name, blockType string, der []byte) {
	t.Helper()
	f, err := root.Create(name)
	require.NoError(t, err)
	defer func() {
		require.NoError(t, f.Close())
	}()
	require.NoError(t, pem.Encode(f, &pem.Block{Type: blockType, Bytes: der}))
}

func newTestMTLSFixture(t *testing.T, clientCN string) (serverCert tls.Certificate, caPool *x509.CertPool, clientCertPath, clientKeyPath, caPath string) {
	t.Helper()
	dir := t.TempDir()
	root, err := os.OpenRoot(dir)
	require.NoError(t, err)
	defer func() {
		require.NoError(t, root.Close())
	}()

	caKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)
	caTmpl := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "mqhub-test-ca"},
		NotBefore:             time.Now().Add(-time.Minute),
		NotAfter:              time.Now().Add(time.Hour),
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageDigitalSignature,
		BasicConstraintsValid: true,
		IsCA:                  true,
	}
	caDER, err := x509.CreateCertificate(rand.Reader, caTmpl, caTmpl, &caKey.PublicKey, caKey)
	require.NoError(t, err)
	caCert, err := x509.ParseCertificate(caDER)
	require.NoError(t, err)

	caName := "ca.pem"
	caPath = filepath.Join(dir, caName)
	writeTestPEMFile(t, root, caName, "CERTIFICATE", caDER)
	caPool = x509.NewCertPool()
	caPool.AddCert(caCert)

	issue := func(name string, serial int64, isServer bool) (string, string, tls.Certificate) {
		leafKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		require.NoError(t, err)
		extUsages := []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}
		var dnsNames []string
		var ips []net.IP
		if isServer {
			extUsages = append(extUsages, x509.ExtKeyUsageServerAuth)
			dnsNames = []string{"localhost"}
			ips = []net.IP{net.ParseIP("127.0.0.1")}
		}
		leafTmpl := &x509.Certificate{
			SerialNumber: big.NewInt(serial),
			Subject:      pkix.Name{CommonName: name},
			NotBefore:    time.Now().Add(-time.Minute),
			NotAfter:     time.Now().Add(time.Hour),
			KeyUsage:     x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment,
			ExtKeyUsage:  extUsages,
			DNSNames:     dnsNames,
			IPAddresses:  ips,
		}
		leafDER, err := x509.CreateCertificate(rand.Reader, leafTmpl, caCert, &leafKey.PublicKey, caKey)
		require.NoError(t, err)
		certName := name + "-cert.pem"
		keyName := name + "-key.pem"
		certPath := filepath.Join(dir, certName)
		keyPath := filepath.Join(dir, keyName)
		writeTestPEMFile(t, root, certName, "CERTIFICATE", leafDER)
		keyDER, err := x509.MarshalECPrivateKey(leafKey)
		require.NoError(t, err)
		writeTestPEMFile(t, root, keyName, "EC PRIVATE KEY", keyDER)
		parsed, err := x509.ParseCertificate(leafDER)
		require.NoError(t, err)
		return certPath, keyPath, tls.Certificate{
			Certificate: [][]byte{leafDER},
			PrivateKey:  leafKey,
			Leaf:        parsed,
		}
	}

	_, _, serverCert = issue("mq-hub", 2, true)
	clientCertPath, clientKeyPath, _ = issue(clientCN, 3, false)
	return serverCert, caPool, clientCertPath, clientKeyPath, caPath
}

func TestNewClient_HTTPS_UsesMTLSAndSendsBearerToken(t *testing.T) {
	serverCert, caPool, clientCertPath, clientKeyPath, caPath := newTestMTLSFixture(t, "alt-backend")

	var mu sync.Mutex
	var gotTLSVersion uint16
	var gotPeerCN string
	var gotAuthHeaders []string

	_, connectHandler := mqhubv1connect.NewMQHubServiceHandler(stubMQHubMTLSHandler{})
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		if r.TLS != nil {
			gotTLSVersion = r.TLS.Version
			if len(r.TLS.PeerCertificates) > 0 {
				gotPeerCN = r.TLS.PeerCertificates[0].Subject.CommonName
			}
		}
		gotAuthHeaders = append(gotAuthHeaders, r.Header.Get("Authorization"))
		mu.Unlock()
		connectHandler.ServeHTTP(w, r)
	}))
	srv.EnableHTTP2 = true
	srv.TLS = &tls.Config{
		Certificates: []tls.Certificate{serverCert},
		ClientAuth:   tls.RequireAndVerifyClientCert,
		ClientCAs:    caPool,
		MinVersion:   tls.VersionTLS13,
	}
	srv.StartTLS()
	defer srv.Close()

	t.Setenv("MTLS_CERT_FILE", clientCertPath)
	t.Setenv("MTLS_KEY_FILE", clientKeyPath)
	t.Setenv("MTLS_CA_FILE", caPath)

	client := NewClient(srv.URL, true, "stage2-mqhub-bearer")

	tagResp, err := client.GenerateTagsForArticle(context.Background(), GenerateTagsRequest{
		ArticleID: "art-1",
		Title:     "t",
		Content:   "c",
		FeedID:    "feed-1",
		TimeoutMs: 5000,
	})
	require.NoError(t, err)
	require.True(t, tagResp.Success)

	msgID, err := client.PublishArticleCreated(context.Background(), ArticleCreatedPayload{
		ArticleID: "art-1",
		UserID:    "user-1",
		FeedID:    "feed-1",
		Title:     "t",
		URL:       "https://example.com/a",
	})
	require.NoError(t, err)
	assert.Equal(t, "msg-mtls-1", msgID)

	mu.Lock()
	defer mu.Unlock()
	assert.Equal(t, uint16(tls.VersionTLS13), gotTLSVersion)
	assert.Equal(t, "alt-backend", gotPeerCN)
	assert.Equal(t, []string{"Bearer stage2-mqhub-bearer", "Bearer stage2-mqhub-bearer"}, gotAuthHeaders)
}

func TestNewClient_HTTPS_MissingCertFiles_FailsClosed(t *testing.T) {
	t.Run("unset_mtls_env", func(t *testing.T) {
		t.Setenv("MTLS_CERT_FILE", "")
		t.Setenv("MTLS_KEY_FILE", "")
		t.Setenv("MTLS_CA_FILE", "")

		defer func() {
			r := recover()
			require.NotNil(t, r, "expected NewClient with https:// URL and unset MTLS_* env to fail closed (panic)")
		}()

		_ = NewClient("https://mq-hub:9443", true, "stage2-mqhub-bearer")
	})

	t.Run("nonexistent_cert_files", func(t *testing.T) {
		t.Setenv("MTLS_CERT_FILE", "/nonexistent/svc-cert.pem")
		t.Setenv("MTLS_KEY_FILE", "/nonexistent/svc-key.pem")
		t.Setenv("MTLS_CA_FILE", "/nonexistent/ca-bundle.pem")

		defer func() {
			r := recover()
			require.NotNil(t, r, "expected NewClient with https:// URL and missing cert files to fail closed (panic)")
		}()

		_ = NewClient("https://mq-hub:9443", true, "stage2-mqhub-bearer")
	})
}

func TestNewClient_HTTP_KeepsWorkingWithoutMTLSAndSendsBearerToken(t *testing.T) {
	t.Setenv("MTLS_CERT_FILE", "")
	t.Setenv("MTLS_KEY_FILE", "")
	t.Setenv("MTLS_CA_FILE", "")

	var gotAuthHeader string
	_, connectHandler := mqhubv1connect.NewMQHubServiceHandler(stubMQHubMTLSHandler{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuthHeader = r.Header.Get("Authorization")
		connectHandler.ServeHTTP(w, r)
	}))
	defer srv.Close()

	client := NewClient(srv.URL, true, "stage2-plaintext-bearer")
	msgID, err := client.PublishArticleCreated(context.Background(), ArticleCreatedPayload{
		ArticleID: "art-1",
		UserID:    "user-1",
		FeedID:    "feed-1",
		Title:     "t",
		URL:       "https://example.com/a",
	})
	require.NoError(t, err)
	assert.Equal(t, "msg-mtls-1", msgID)
	assert.Equal(t, "Bearer stage2-plaintext-bearer", gotAuthHeader)
}
