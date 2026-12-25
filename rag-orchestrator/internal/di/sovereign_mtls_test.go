package di

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"log/slog"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"rag-orchestrator/internal/infra/config"
	"rag-orchestrator/internal/usecase"
)

func writeRagSovereignTestPEM(t *testing.T, path, blockType string, der []byte) {
	t.Helper()
	root, err := os.OpenRoot(filepath.Dir(path))
	require.NoError(t, err)
	defer func() { _ = root.Close() }()
	f, err := root.Create(filepath.Base(path))
	require.NoError(t, err)
	defer func() { _ = f.Close() }()
	require.NoError(t, pem.Encode(f, &pem.Block{Type: blockType, Bytes: der}))
}

func newRagSovereignTestCA(t *testing.T, dir, cn string) (*x509.Certificate, *ecdsa.PrivateKey, string, *x509.CertPool) {
	t.Helper()
	caKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)
	caTmpl := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: cn},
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

	caPath := filepath.Join(dir, cn+"-ca.pem")
	writeRagSovereignTestPEM(t, caPath, "CERTIFICATE", caDER)

	pool := x509.NewCertPool()
	pool.AddCert(caCert)
	return caCert, caKey, caPath, pool
}

func issueRagSovereignTestCert(
	t *testing.T,
	dir, cn string,
	caCert *x509.Certificate,
	caKey *ecdsa.PrivateKey,
	isServer bool,
	dnsNames []string,
	ips []net.IP,
) (certPath, keyPath string, tlsCert tls.Certificate) {
	t.Helper()
	leafKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)

	extUsages := []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}
	if isServer {
		extUsages = append(extUsages, x509.ExtKeyUsageServerAuth)
	}
	leafTmpl := &x509.Certificate{
		SerialNumber: big.NewInt(time.Now().UnixNano()),
		Subject:      pkix.Name{CommonName: cn},
		NotBefore:    time.Now().Add(-time.Minute),
		NotAfter:     time.Now().Add(time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment,
		ExtKeyUsage:  extUsages,
		DNSNames:     dnsNames,
		IPAddresses:  ips,
	}
	leafDER, err := x509.CreateCertificate(rand.Reader, leafTmpl, caCert, &leafKey.PublicKey, caKey)
	require.NoError(t, err)

	certPath = filepath.Join(dir, cn+"-cert.pem")
	keyPath = filepath.Join(dir, cn+"-key.pem")
	writeRagSovereignTestPEM(t, certPath, "CERTIFICATE", leafDER)

	leafKeyDER, err := x509.MarshalECPrivateKey(leafKey)
	require.NoError(t, err)
	writeRagSovereignTestPEM(t, keyPath, "EC PRIVATE KEY", leafKeyDER)

	parsedLeaf, err := x509.ParseCertificate(leafDER)
	require.NoError(t, err)
	return certPath, keyPath, tls.Certificate{
		Certificate: [][]byte{leafDER},
		PrivateKey:  leafKey,
		Leaf:        parsedLeaf,
	}
}

func setBaseRagConfigEnv(t *testing.T, certPath, keyPath, caPath string) {
	t.Helper()
	t.Setenv("DB_PASSWORD", "test-password")
	t.Setenv("PEER_IDENTITY_MODE", "disabled")
	t.Setenv("RAG_API_AUTH", "disabled")
	t.Setenv("INFERENCE_AUTH", "disabled")
	t.Setenv("RERANK_ENABLED", "false")
	t.Setenv("LLM_NUM_CTX", "12288")
	t.Setenv("DATAHUB_MTLS_URL", "https://alt-data-hub:9443")
	t.Setenv("SEARCH_INDEXER_URL", "https://search-indexer:9443")
	t.Setenv("MTLS_CERT_FILE", certPath)
	t.Setenv("MTLS_KEY_FILE", keyPath)
	t.Setenv("MTLS_CA_FILE", caPath)
}

type recordedRagSovereignReq struct {
	peerCN string
	auth   string
}

func TestNewApplicationComponents_SovereignEmitter_MTLSAndBearerToken(t *testing.T) {
	dir := t.TempDir()
	caCert, caKey, caPath, caPool := newRagSovereignTestCA(t, dir, "rag-sovereign-ca")
	_, _, serverCert := issueRagSovereignTestCert(
		t,
		dir,
		"knowledge-sovereign",
		caCert,
		caKey,
		true,
		[]string{"knowledge-sovereign", "localhost"},
		[]net.IP{net.ParseIP("127.0.0.1")},
	)
	clientCertPath, clientKeyPath, _ := issueRagSovereignTestCert(
		t,
		dir,
		"rag-orchestrator",
		caCert,
		caKey,
		false,
		[]string{"rag-orchestrator"},
		nil,
	)

	var recorded atomic.Value
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var peerCN string
		if r.TLS != nil && len(r.TLS.PeerCertificates) > 0 {
			peerCN = r.TLS.PeerCertificates[0].Subject.CommonName
		}
		recorded.Store(recordedRagSovereignReq{
			peerCN: peerCN,
			auth:   r.Header.Get("Authorization"),
		})
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"eventSeq": "1"}`))
	}))
	srv.TLS = &tls.Config{
		Certificates: []tls.Certificate{serverCert},
		ClientAuth:   tls.RequireAndVerifyClientCert,
		ClientCAs:    caPool,
		MinVersion:   tls.VersionTLS13,
	}
	srv.StartTLS()
	t.Cleanup(srv.Close)

	const ragToken = "valid-rag-sovereign-token-long-enough-1234"
	setBaseRagConfigEnv(t, clientCertPath, clientKeyPath, caPath)
	// Keep MTLS_ENFORCE unset to verify https:// does not rely on the pooled toggle.
	t.Setenv("MTLS_ENFORCE", "")
	t.Setenv("RAG_ORCHESTRATOR_KNOWLEDGE_EVENT_EMIT", "true")
	t.Setenv("RAG_ORCHESTRATOR_KNOWLEDGE_SOVEREIGN_URL", srv.URL)
	t.Setenv("SOVEREIGN_EVENT_TOKEN", ragToken)
	t.Setenv("SOVEREIGN_EVENT_TOKEN_FILE", "")
	t.Setenv("SOVEREIGN_EVENT_AUTH", "")

	cfg := config.Load()
	app := NewApplicationComponents(cfg, nil, slog.New(slog.DiscardHandler))
	require.NotNil(t, app)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	err := app.EventEmitter.EmitAugurConversationLinked(ctx, usecase.AugurConversationLinkedInput{
		UserID:         uuid.New(),
		TenantID:       uuid.New(),
		ConversationID: uuid.New(),
		EntryKey:       "entry:mtls-stage2",
		LensModeID:     "default",
		LinkedAt:       time.Now().UnixMilli(),
	})
	require.NoError(t, err, "rag-orchestrator sovereign emitter must complete mTLS handshake against knowledge-sovereign")

	got, ok := recorded.Load().(recordedRagSovereignReq)
	require.True(t, ok, "mTLS server must have received AppendKnowledgeEvent")
	assert.Equal(t, "rag-orchestrator", got.peerCN, "sovereign emitter must present rag-orchestrator leaf cert")
	assert.Equal(t, "Bearer "+ragToken, got.auth, "Stage 2 must retain sovereign Bearer token")
}

func TestNewApplicationComponents_SovereignEmitter_WrongCARejected(t *testing.T) {
	srvDir := t.TempDir()
	srvCA, srvCAKey, _, srvCAPool := newRagSovereignTestCA(t, srvDir, "untrusted-srv-ca")
	_, _, serverCert := issueRagSovereignTestCert(
		t,
		srvDir,
		"knowledge-sovereign",
		srvCA,
		srvCAKey,
		true,
		[]string{"knowledge-sovereign", "localhost"},
		[]net.IP{net.ParseIP("127.0.0.1")},
	)

	cliDir := t.TempDir()
	cliCA, cliCAKey, cliCAPath, _ := newRagSovereignTestCA(t, cliDir, "client-ca")
	clientCertPath, clientKeyPath, _ := issueRagSovereignTestCert(
		t,
		cliDir,
		"rag-orchestrator",
		cliCA,
		cliCAKey,
		false,
		[]string{"rag-orchestrator"},
		nil,
	)

	var handlerHit atomic.Bool
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		handlerHit.Store(true)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"eventSeq": "1"}`))
	}))
	srv.TLS = &tls.Config{
		Certificates: []tls.Certificate{serverCert},
		ClientAuth:   tls.RequireAndVerifyClientCert,
		ClientCAs:    srvCAPool,
		MinVersion:   tls.VersionTLS13,
	}
	srv.StartTLS()
	t.Cleanup(srv.Close)

	setBaseRagConfigEnv(t, clientCertPath, clientKeyPath, cliCAPath)
	t.Setenv("MTLS_ENFORCE", "")
	t.Setenv("RAG_ORCHESTRATOR_KNOWLEDGE_EVENT_EMIT", "true")
	t.Setenv("RAG_ORCHESTRATOR_KNOWLEDGE_SOVEREIGN_URL", srv.URL)
	t.Setenv("SOVEREIGN_EVENT_TOKEN", "valid-rag-sovereign-token-long-enough-1234")
	t.Setenv("SOVEREIGN_EVENT_TOKEN_FILE", "")
	t.Setenv("SOVEREIGN_EVENT_AUTH", "")

	cfg := config.Load()
	app := NewApplicationComponents(cfg, nil, slog.New(slog.DiscardHandler))

	err := app.EventEmitter.EmitAugurConversationLinked(context.Background(), usecase.AugurConversationLinkedInput{
		UserID:         uuid.New(),
		TenantID:       uuid.New(),
		ConversationID: uuid.New(),
		EntryKey:       "entry:wrong-ca",
		LensModeID:     "default",
		LinkedAt:       time.Now().UnixMilli(),
	})
	require.Error(t, err, "server cert signed by untrusted CA must be rejected")
	assert.False(t, handlerHit.Load(), "untrusted server must never receive the RPC")
}

func TestNewApplicationComponents_SovereignEmitter_FailFastOnMissingCerts(t *testing.T) {
	// Valid certs populate cfg.Search and cfg.DataHub before clearing MTLS_* for sovereign.
	validDir := t.TempDir()
	caCert, caKey, validCAPath, _ := newRagSovereignTestCA(t, validDir, "valid-peer-ca")
	validCertPath, validKeyPath, _ := issueRagSovereignTestCert(
		t,
		validDir,
		"rag-orchestrator",
		caCert,
		caKey,
		false,
		[]string{"rag-orchestrator"},
		nil,
	)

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
			setBaseRagConfigEnv(t, validCertPath, validKeyPath, validCAPath)
			cfg := config.Load()

			t.Setenv("MTLS_ENFORCE", "")
			t.Setenv("MTLS_CERT_FILE", tc.certFile)
			t.Setenv("MTLS_KEY_FILE", tc.keyFile)
			t.Setenv("MTLS_CA_FILE", tc.caFile)
			t.Setenv("RAG_ORCHESTRATOR_KNOWLEDGE_EVENT_EMIT", "true")
			t.Setenv("RAG_ORCHESTRATOR_KNOWLEDGE_SOVEREIGN_URL", "https://127.0.0.1:1")
			t.Setenv("SOVEREIGN_EVENT_TOKEN", "valid-rag-sovereign-token-long-enough-1234")
			t.Setenv("SOVEREIGN_EVENT_TOKEN_FILE", "")
			t.Setenv("SOVEREIGN_EVENT_AUTH", "")

			assert.Panics(t, func() {
				NewApplicationComponents(cfg, nil, slog.New(slog.DiscardHandler))
			}, "https RAG_ORCHESTRATOR_KNOWLEDGE_SOVEREIGN_URL with missing certs must fail fast")
		})
	}
}
