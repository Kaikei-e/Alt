package main

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"math/big"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"syscall"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/alicebob/miniredis/v2"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/types/known/timestamppb"

	"mq-hub/domain"
	mqhubv1 "mq-hub/gen/proto/services/mqhub/v1"
	"mq-hub/gen/proto/services/mqhub/v1/mqhubv1connect"
)

type testPKI struct {
	dir     string
	caCert  *x509.Certificate
	caKey   *ecdsa.PrivateKey
	caPath  string
	caPool  *x509.CertPool
	nextSer int64
}

func newTestPKI(t *testing.T) *testPKI {
	t.Helper()

	dir := t.TempDir()
	caKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)

	caTmpl := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "alt-test-ca"},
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

	caPath := filepath.Join(dir, "ca-bundle.pem")
	writeTestPEM(t, caPath, "CERTIFICATE", caDER)

	pool := x509.NewCertPool()
	pool.AddCert(caCert)

	return &testPKI{
		dir:     dir,
		caCert:  caCert,
		caKey:   caKey,
		caPath:  caPath,
		caPool:  pool,
		nextSer: 2,
	}
}

func (p *testPKI) issueLeaf(t *testing.T, cn string, dnsNames []string, ipAddrs []net.IP) (certPath, keyPath string) {
	t.Helper()

	leafKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)

	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(p.nextSer),
		Subject:      pkix.Name{CommonName: cn},
		NotBefore:    time.Now().Add(-time.Minute),
		NotAfter:     time.Now().Add(time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth, x509.ExtKeyUsageClientAuth},
		DNSNames:     dnsNames,
		IPAddresses:  ipAddrs,
	}
	p.nextSer++

	leafDER, err := x509.CreateCertificate(rand.Reader, tmpl, p.caCert, &leafKey.PublicKey, p.caKey)
	require.NoError(t, err)
	keyDER, err := x509.MarshalECPrivateKey(leafKey)
	require.NoError(t, err)

	certPath = filepath.Join(p.dir, cn+"-cert.pem")
	keyPath = filepath.Join(p.dir, cn+"-key.pem")
	writeTestPEM(t, certPath, "CERTIFICATE", leafDER)
	writeTestPEM(t, keyPath, "EC PRIVATE KEY", keyDER)
	return certPath, keyPath
}

func (p *testPKI) newMTLSHTTPClient(t *testing.T, cn string) *http.Client {
	t.Helper()
	certPath, keyPath := p.issueLeaf(t, cn, []string{cn}, nil)
	cert, err := tls.LoadX509KeyPair(certPath, keyPath)
	require.NoError(t, err)

	return &http.Client{
		Timeout: 5 * time.Second,
		Transport: &http.Transport{
			TLSClientConfig: &tls.Config{
				MinVersion:   tls.VersionTLS13,
				RootCAs:      p.caPool,
				Certificates: []tls.Certificate{cert},
			},
			ForceAttemptHTTP2: true,
		},
	}
}

func writeTestPEM(t *testing.T, path, blockType string, der []byte) {
	t.Helper()

	root, err := os.OpenRoot(filepath.Dir(path))
	require.NoError(t, err)
	defer func() { _ = root.Close() }()

	f, err := root.Create(filepath.Base(path))
	require.NoError(t, err)
	defer func() { _ = f.Close() }()

	require.NoError(t, pem.Encode(f, &pem.Block{Type: blockType, Bytes: der}))
}

func reserveLoopbackPort(t *testing.T) int {
	t.Helper()
	ln, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	require.NoError(t, err)
	tcpAddr, ok := ln.Addr().(*net.TCPAddr)
	require.True(t, ok)
	port := tcpAddr.Port
	require.NoError(t, ln.Close())
	return port
}

type runningMQHub struct {
	mr       *miniredis.Miniredis
	plainURL string
	mtlsURL  string
}

func startMQHubWithMTLS(t *testing.T, pki *testPKI, allowedPeers string) *runningMQHub {
	t.Helper()

	binPath := filepath.Join(t.TempDir(), "mq-hub-test")
	buildCmd := exec.CommandContext(t.Context(), "go", "build", "-o", binPath, ".") // #nosec G204 -- test builds current package binary into temp dir
	buildOut, err := buildCmd.CombinedOutput()
	require.NoError(t, err, "build mq-hub binary: %s", string(buildOut))

	mr := miniredis.RunT(t)
	plainPort := reserveLoopbackPort(t)
	mtlsPort := reserveLoopbackPort(t)
	srvCert, srvKey := pki.issueLeaf(t, "mq-hub", []string{"mq-hub", "localhost"}, []net.IP{net.ParseIP("127.0.0.1")})

	procCtx, cancelProc := context.WithCancel(t.Context())
	cmd := exec.CommandContext(procCtx, binPath) // #nosec G204 -- test runs binary built in temp dir above
	var logs bytes.Buffer
	cmd.Stdout = &logs
	cmd.Stderr = &logs
	cmd.Env = append(os.Environ(),
		"REDIS_URL=redis://"+mr.Addr(),
		"REDIS_AUTH=disabled",
		// miniredis does not implement Redis 8.2+ XADD ACKED trimming (see driver/redis_driver_test.go).
		"STREAM_MAX_LEN=0",
		"CONNECT_PORT="+strconv.Itoa(plainPort),
		"MTLS_LISTEN=true",
		"MTLS_PORT="+strconv.Itoa(mtlsPort),
		"MTLS_CERT_FILE="+srvCert,
		"MTLS_KEY_FILE="+srvKey,
		"MTLS_CA_FILE="+pki.caPath,
		"MTLS_ALLOWED_PEERS="+allowedPeers,
		"PKI_ENROLLMENT=disabled",
		"OTEL_ENABLED=false",
	)

	require.NoError(t, cmd.Start())
	doneCh := make(chan struct{})
	var exitErr error
	go func() {
		exitErr = cmd.Wait()
		close(doneCh)
	}()

	t.Cleanup(func() {
		if cmd.Process != nil {
			_ = cmd.Process.Signal(syscall.SIGTERM)
		}
		select {
		case <-doneCh:
		case <-time.After(3 * time.Second):
			cancelProc()
			<-doneCh
		}
		cancelProc()
	})

	plainURL := fmt.Sprintf("http://127.0.0.1:%d", plainPort)
	healthClient := &http.Client{Timeout: 500 * time.Millisecond}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		select {
		case <-doneCh:
			t.Fatalf("mq-hub exited before becoming healthy (err=%v)\nlogs:\n%s", exitErr, logs.String())
		default:
		}
		req, reqErr := http.NewRequestWithContext(t.Context(), http.MethodGet, plainURL+"/health", nil)
		require.NoError(t, reqErr)
		resp, err := healthClient.Do(req)
		if err == nil {
			_ = resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				return &runningMQHub{
					mr:       mr,
					plainURL: plainURL,
					mtlsURL:  fmt.Sprintf("https://127.0.0.1:%d", mtlsPort),
				}
			}
		}
		time.Sleep(25 * time.Millisecond)
	}

	t.Fatalf("mq-hub did not become healthy on %s/health\nlogs:\n%s", plainURL, logs.String())
	return nil
}

func TestMTLSListener_ServesConnectHandlers(t *testing.T) {
	pki := newTestPKI(t)
	hub := startMQHubWithMTLS(t, pki, "alt-backend,alt-data-hub")

	t.Run("alt-data-hub publishes ArticleCreated over mTLS without Bearer token", func(t *testing.T) {
		client := mqhubv1connect.NewMQHubServiceClient(pki.newMTLSHTTPClient(t, "alt-data-hub"), hub.mtlsURL)
		resp, err := client.Publish(t.Context(), connect.NewRequest(&mqhubv1.PublishRequest{
			Stream: string(domain.StreamKeyArticles),
			Event: &mqhubv1.Event{
				EventId:   "evt-mtls-1",
				EventType: "ArticleCreated",
				Source:    "alt-data-hub",
				CreatedAt: timestamppb.New(time.Now()),
				Payload:   []byte(`{"article_id":"art-1"}`),
			},
		}))
		require.NoError(t, err, "mTLS listener must serve Publish to allow-listed alt-data-hub without Bearer token")
		assert.True(t, resp.Msg.GetSuccess())
		assert.NotEmpty(t, resp.Msg.GetMessageId())

		entries, err := hub.mr.Stream(string(domain.StreamKeyArticles))
		require.NoError(t, err)
		assert.Len(t, entries, 1)
	})

	t.Run("alt-backend calls HealthCheck and GenerateTagsForArticle over mTLS without Bearer token", func(t *testing.T) {
		client := mqhubv1connect.NewMQHubServiceClient(pki.newMTLSHTTPClient(t, "alt-backend"), hub.mtlsURL)

		healthResp, err := client.HealthCheck(t.Context(), connect.NewRequest(&mqhubv1.HealthCheckRequest{}))
		require.NoError(t, err, "mTLS listener must serve HealthCheck to allow-listed alt-backend")
		assert.True(t, healthResp.Msg.GetHealthy())

		replyDone := make(chan struct{})
		go func() {
			defer close(replyDone)
			deadline := time.Now().Add(3 * time.Second)
			for time.Now().Before(deadline) {
				entries, sErr := hub.mr.Stream(string(domain.StreamKeyTags))
				if sErr == nil && len(entries) > 0 {
					vals := entries[0].Values
					var meta map[string]string
					for i := 0; i+1 < len(vals); i += 2 {
						if vals[i] == "metadata" {
							_ = json.Unmarshal([]byte(vals[i+1]), &meta)
						}
					}
					if replyTo := meta["reply_to"]; replyTo != "" {
						replyMeta, _ := json.Marshal(map[string]string{
							"correlation_id": meta["correlation_id"],
						})
						payload := `{"success":true,"article_id":"art-1","inference_ms":10.5,"tags":[{"id":"t1","name":"go","confidence":0.95}]}`
						_, _ = hub.mr.XAdd(replyTo, "*", []string{
							"event_id", "reply-1",
							"event_type", string(domain.EventTypeTagGenerationCompleted),
							"source", "tag-generator",
							"created_at", time.Now().Format(time.RFC3339Nano),
							"payload", payload,
							"metadata", string(replyMeta),
						})
						return
					}
				}
				time.Sleep(15 * time.Millisecond)
			}
		}()

		tagResp, err := client.GenerateTagsForArticle(t.Context(), connect.NewRequest(&mqhubv1.GenerateTagsForArticleRequest{
			ArticleId: "art-1",
			Title:     "Test Article",
			Content:   "Body",
			FeedId:    "feed-1",
			TimeoutMs: 3000,
		}))
		<-replyDone
		require.NoError(t, err, "mTLS listener must serve GenerateTagsForArticle to allow-listed alt-backend")
		assert.True(t, tagResp.Msg.GetSuccess())
		require.Len(t, tagResp.Msg.GetTags(), 1)
		assert.Equal(t, "go", tagResp.Msg.GetTags()[0].GetName())
	})

	t.Run("allow-listed peer cannot invoke procedure outside its scope", func(t *testing.T) {
		beforeEntries, _ := hub.mr.Stream(string(domain.StreamKeyArticles))
		client := mqhubv1connect.NewMQHubServiceClient(pki.newMTLSHTTPClient(t, "alt-backend"), hub.mtlsURL)
		_, err := client.Publish(t.Context(), connect.NewRequest(&mqhubv1.PublishRequest{
			Stream: string(domain.StreamKeyArticles),
			Event: &mqhubv1.Event{
				EventId:   "evt-out-of-scope",
				EventType: "ArticleCreated",
				Source:    "alt-backend",
				CreatedAt: timestamppb.New(time.Now()),
				Payload:   []byte(`{"article_id":"art-2"}`),
			},
		}))
		require.Error(t, err, "alt-backend is only allowed GenerateTagsForArticle and HealthCheck")
		assert.Equal(t, connect.CodePermissionDenied, connect.CodeOf(err), "out-of-scope procedure must be rejected with HTTP 403 / PermissionDenied, not transport failure")
		afterEntries, _ := hub.mr.Stream(string(domain.StreamKeyArticles))
		assert.Len(t, afterEntries, len(beforeEntries))
	})
}

func TestMTLSListener_RejectsUnlistedPeerCN(t *testing.T) {
	pki := newTestPKI(t)
	hub := startMQHubWithMTLS(t, pki, "alt-backend,alt-data-hub")

	allowedClient := mqhubv1connect.NewMQHubServiceClient(pki.newMTLSHTTPClient(t, "alt-data-hub"), hub.mtlsURL)
	_, err := allowedClient.HealthCheck(t.Context(), connect.NewRequest(&mqhubv1.HealthCheckRequest{}))
	require.NoError(t, err, "mTLS listener must be reachable by an allow-listed peer before testing rejections")

	t.Run("CA-signed client cert whose CN is not on allow-list is rejected", func(t *testing.T) {
		rogueClient := mqhubv1connect.NewMQHubServiceClient(pki.newMTLSHTTPClient(t, "recap-worker"), hub.mtlsURL)
		req := connect.NewRequest(&mqhubv1.PublishRequest{
			Stream: string(domain.StreamKeyArticles),
			Event: &mqhubv1.Event{
				EventId:   "evt-unlisted",
				EventType: "ArticleCreated",
				Source:    "recap-worker",
				CreatedAt: timestamppb.New(time.Now()),
				Payload:   []byte(`{"article_id":"art-99"}`),
			},
		})
		req.Header().Set("X-Alt-Peer-Identity", "alt-data-hub")

		_, err := rogueClient.Publish(t.Context(), req)
		require.Error(t, err, "peer CN not on MTLS_ALLOWED_PEERS must be rejected even with a spoofed header")
		assert.False(t, hub.mr.Exists(string(domain.StreamKeyArticles)))
	})

	t.Run("client without certificate is rejected at TLS handshake", func(t *testing.T) {
		bareClient := &http.Client{
			Timeout: 5 * time.Second,
			Transport: &http.Transport{
				TLSClientConfig: &tls.Config{
					RootCAs:    pki.caPool,
					MinVersion: tls.VersionTLS13,
				},
			},
		}
		client := mqhubv1connect.NewMQHubServiceClient(bareClient, hub.mtlsURL)
		_, err := client.Publish(t.Context(), connect.NewRequest(&mqhubv1.PublishRequest{
			Stream: string(domain.StreamKeyArticles),
			Event: &mqhubv1.Event{
				EventId:   "evt-nocert",
				EventType: "ArticleCreated",
				Source:    "anonymous",
				CreatedAt: timestamppb.New(time.Now()),
			},
		}))
		require.Error(t, err, "mTLS listener must require and verify a client certificate")
		assert.False(t, hub.mr.Exists(string(domain.StreamKeyArticles)))
	})
}

func TestPlaintextListener_ExposesOnlyHealthAndMetrics(t *testing.T) {
	pki := newTestPKI(t)
	hub := startMQHubWithMTLS(t, pki, "alt-backend,alt-data-hub")
	client := &http.Client{Timeout: 5 * time.Second}

	for _, path := range []string{"/health", "/metrics"} {
		t.Run("allows "+path, func(t *testing.T) {
			req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, hub.plainURL+path, nil)
			require.NoError(t, err)
			resp, err := client.Do(req)
			require.NoError(t, err)
			defer func() { _ = resp.Body.Close() }()
			assert.Equal(t, http.StatusOK, resp.StatusCode)
		})
	}

	for _, proc := range []string{
		mqhubv1connect.MQHubServiceHealthCheckProcedure,
		mqhubv1connect.MQHubServicePublishProcedure,
	} {
		t.Run("rejects Connect-RPC "+proc, func(t *testing.T) {
			req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, hub.plainURL+proc, bytes.NewBufferString("{}"))
			require.NoError(t, err)
			req.Header.Set("Content-Type", "application/json")
			resp, err := client.Do(req)
			require.NoError(t, err)
			defer func() { _ = resp.Body.Close() }()
			assert.Equal(t, http.StatusNotFound, resp.StatusCode)
		})
	}
}
