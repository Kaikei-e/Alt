package server

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/binary"
	"encoding/pem"
	"errors"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"alt-butterfly-facade/internal/fsperm"
	"alt-butterfly-facade/internal/tlsutil"
)

type testAcolytePKI struct {
	caKey      *ecdsa.PrivateKey
	caTemplate *x509.Certificate
	caPEM      []byte
	caPool     *x509.CertPool
	serverCert tls.Certificate
}

func newTestAcolytePKI(t *testing.T) *testAcolytePKI {
	t.Helper()

	caKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)

	now := time.Now()
	caTemplate := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "Acolyte Test CA"},
		NotBefore:             now.Add(-1 * time.Hour),
		NotAfter:              now.Add(24 * time.Hour),
		IsCA:                  true,
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageCRLSign,
		BasicConstraintsValid: true,
	}
	caDER, err := x509.CreateCertificate(rand.Reader, caTemplate, caTemplate, &caKey.PublicKey, caKey)
	require.NoError(t, err)
	caPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: caDER})

	caPool := x509.NewCertPool()
	require.True(t, caPool.AppendCertsFromPEM(caPEM))

	serverKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)
	serverTemplate := &x509.Certificate{
		SerialNumber: big.NewInt(2),
		Subject:      pkix.Name{CommonName: "acolyte-orchestrator"},
		NotBefore:    now.Add(-1 * time.Hour),
		NotAfter:     now.Add(24 * time.Hour),
		IPAddresses:  []net.IP{net.ParseIP("127.0.0.1")},
		DNSNames:     []string{"localhost", "acolyte-orchestrator"},
		KeyUsage:     x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	serverDER, err := x509.CreateCertificate(rand.Reader, serverTemplate, caTemplate, &serverKey.PublicKey, caKey)
	require.NoError(t, err)
	serverCertPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: serverDER})
	serverKeyDER, err := x509.MarshalECPrivateKey(serverKey)
	require.NoError(t, err)
	serverKeyPEM := pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: serverKeyDER})
	serverCert, err := tls.X509KeyPair(serverCertPEM, serverKeyPEM)
	require.NoError(t, err)

	return &testAcolytePKI{
		caKey:      caKey,
		caTemplate: caTemplate,
		caPEM:      caPEM,
		caPool:     caPool,
		serverCert: serverCert,
	}
}

func (p *testAcolytePKI) issueClientCert(t *testing.T, cn string, serial int64) (certPEM, keyPEM []byte) {
	t.Helper()

	clientKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)

	now := time.Now()
	clientTemplate := &x509.Certificate{
		SerialNumber: big.NewInt(serial),
		Subject:      pkix.Name{CommonName: cn},
		NotBefore:    now.Add(-1 * time.Hour),
		NotAfter:     now.Add(24 * time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth},
	}
	clientDER, err := x509.CreateCertificate(rand.Reader, clientTemplate, p.caTemplate, &clientKey.PublicKey, p.caKey)
	require.NoError(t, err)

	certPEM = pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: clientDER})
	keyDER, err := x509.MarshalECPrivateKey(clientKey)
	require.NoError(t, err)
	keyPEM = pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER})
	return certPEM, keyPEM
}

// startHTTP1MTLSUpstream mirrors acolyte-orchestrator's uvicorn h11 :9443 listener
// (TLS 1.3 + mandatory client cert + HTTP/1.1 only) so an HTTP/2-only client transport
// is caught immediately.
func startHTTP1MTLSUpstream(t *testing.T, pki *testAcolytePKI, h http.Handler) *httptest.Server {
	t.Helper()

	srv := httptest.NewUnstartedServer(h)
	srv.TLS = &tls.Config{
		MinVersion:   tls.VersionTLS13,
		Certificates: []tls.Certificate{pki.serverCert},
		ClientAuth:   tls.RequireAndVerifyClientCert,
		ClientCAs:    pki.caPool,
		NextProtos:   []string{"http/1.1"},
	}
	srv.StartTLS()
	t.Cleanup(srv.Close)
	return srv
}

func atomicReplaceFile(t *testing.T, dest string, content []byte, modTime time.Time) {
	t.Helper()
	tmp := dest + ".tmp"
	require.NoError(t, os.WriteFile(tmp, content, fsperm.SecretFile))
	require.NoError(t, os.Rename(tmp, dest))
	require.NoError(t, os.Chtimes(dest, modTime, modTime))
}

func TestAcolyteProxy_HTTPSWithoutTransport_PanicsFailFast(t *testing.T) {
	cfg := Config{
		BackendURL:        "http://127.0.0.1:1",
		AcolyteConnectURL: "https://acolyte-orchestrator:9443",
		TokenVerifyKey:    testPublicKey,
		Issuer:            "auth-hub",
		Audience:          "alt-backend",
		RequestTimeout:    30 * time.Second,
		StreamingTimeout:  5 * time.Minute,
	}

	assert.Panics(t, func() {
		// Backend connectTransport is nil (MTLS_ENFORCE=false); silently falling
		// back to plaintext http.DefaultTransport violates Rule 8.
		NewServerWithTransports(cfg, nil, nil, nil)
	})
}

func TestAcolyteProxy_UnaryRPC_OverMTLS_WhenBackendMTLSDisabled(t *testing.T) {
	pki := newTestAcolytePKI(t)
	clientCertPEM, clientKeyPEM := pki.issueClientCert(t, "alt-butterfly-facade", 101)

	tmpDir := t.TempDir()
	caFile := filepath.Join(tmpDir, "ca-bundle.pem")
	certFile := filepath.Join(tmpDir, "svc-cert.pem")
	keyFile := filepath.Join(tmpDir, "svc-key.pem")
	require.NoError(t, os.WriteFile(caFile, pki.caPEM, fsperm.SecretFile))
	require.NoError(t, os.WriteFile(certFile, clientCertPEM, fsperm.SecretFile))
	require.NoError(t, os.WriteFile(keyFile, clientKeyPEM, fsperm.SecretFile))

	t.Setenv("MTLS_ENFORCE", "false")
	t.Setenv("MTLS_CERT_FILE", certFile)
	t.Setenv("MTLS_KEY_FILE", keyFile)
	t.Setenv("MTLS_CA_FILE", caFile)

	upstreamCalled := false
	upstream := startHTTP1MTLSUpstream(t, pki, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		upstreamCalled = true
		if assert.NotNil(t, r.TLS) && assert.NotEmpty(t, r.TLS.PeerCertificates) {
			assert.Equal(t, uint16(tls.VersionTLS13), r.TLS.Version)
			assert.Equal(t, "alt-butterfly-facade", r.TLS.PeerCertificates[0].Subject.CommonName)
		}
		assert.Equal(t, "/alt.acolyte.v1.AcolyteService/HealthCheck", r.URL.Path)
		assert.NotEmpty(t, r.Header.Get("X-Alt-Backend-Token"))

		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"status":"ok"}`))
	}))

	acolyteTransport, err := tlsutil.NewMTLSHTTP1Transport(certFile, keyFile, caFile)
	require.NoError(t, err)

	cfg := Config{
		BackendURL:        "http://127.0.0.1:1",
		AcolyteConnectURL: upstream.URL,
		AcolyteTransport:  acolyteTransport,
		TokenVerifyKey:    testPublicKey,
		Issuer:            "auth-hub",
		Audience:          "alt-backend",
		RequestTimeout:    30 * time.Second,
		StreamingTimeout:  5 * time.Minute,
	}

	// Backend connectTransport is nil to mirror MTLS_ENFORCE=false for alt-backend.
	bffSrv := httptest.NewServer(NewServerWithTransports(cfg, nil, nil, nil))
	defer bffSrv.Close()

	req, err := http.NewRequestWithContext(
		t.Context(),
		http.MethodPost,
		bffSrv.URL+"/alt.acolyte.v1.AcolyteService/HealthCheck",
		strings.NewReader(`{}`),
	)
	require.NoError(t, err)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Alt-Backend-Token", createValidToken(t, testPrivateKey))

	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	defer func() { _ = resp.Body.Close() }()

	require.Equal(t, http.StatusOK, resp.StatusCode)
	assert.True(t, upstreamCalled, "acolyte mTLS upstream must be reached even when backend MTLS_ENFORCE=false")
	body, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	assert.JSONEq(t, `{"status":"ok"}`, string(body))
}

func TestAcolyteProxy_StreamRunProgress_OverMTLS_FlushesIncrementally(t *testing.T) {
	pki := newTestAcolytePKI(t)
	clientCertPEM, clientKeyPEM := pki.issueClientCert(t, "alt-butterfly-facade", 201)

	tmpDir := t.TempDir()
	caFile := filepath.Join(tmpDir, "ca-bundle.pem")
	certFile := filepath.Join(tmpDir, "svc-cert.pem")
	keyFile := filepath.Join(tmpDir, "svc-key.pem")
	require.NoError(t, os.WriteFile(caFile, pki.caPEM, fsperm.SecretFile))
	require.NoError(t, os.WriteFile(certFile, clientCertPEM, fsperm.SecretFile))
	require.NoError(t, os.WriteFile(keyFile, clientKeyPEM, fsperm.SecretFile))

	t.Setenv("MTLS_ENFORCE", "false")
	t.Setenv("MTLS_CERT_FILE", certFile)
	t.Setenv("MTLS_KEY_FILE", keyFile)
	t.Setenv("MTLS_CA_FILE", caFile)

	frame1Payload := []byte(`{"step":{"node":"planner","status":"running"}}`)
	frame2Payload := []byte(`{}`)
	frame1 := createConnectEnvelope(0x00, frame1Payload)
	frame2 := createConnectEnvelope(0x02, frame2Payload)
	expectedBytes := append(append([]byte{}, frame1...), frame2...)

	upstreamDone := make(chan struct{})
	handlerErrs := make(chan error, 4)

	upstream := startHTTP1MTLSUpstream(t, pki, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !assert.NotNil(t, r.TLS) || !assert.NotEmpty(t, r.TLS.PeerCertificates) {
			handlerErrs <- errors.New("missing client certificate")
			return
		}
		assert.Equal(t, "alt-butterfly-facade", r.TLS.PeerCertificates[0].Subject.CommonName)
		assert.Equal(t, "/alt.acolyte.v1.AcolyteService/StreamRunProgress", r.URL.Path)

		w.Header().Set("Content-Type", "application/connect+json")
		w.WriteHeader(http.StatusOK)

		flusher, ok := w.(http.Flusher)
		if !ok {
			handlerErrs <- errors.New("upstream writer does not implement http.Flusher")
			return
		}

		if _, err := w.Write(frame1); err != nil {
			handlerErrs <- err
			return
		}
		flusher.Flush()

		select {
		case <-time.After(150 * time.Millisecond):
		case <-r.Context().Done():
			return
		}

		if _, err := w.Write(frame2); err != nil {
			handlerErrs <- err
			return
		}
		flusher.Flush()
		close(upstreamDone)
	}))

	acolyteTransport, err := tlsutil.NewMTLSHTTP1Transport(certFile, keyFile, caFile)
	require.NoError(t, err)

	cfg := Config{
		BackendURL:        "http://127.0.0.1:1",
		AcolyteConnectURL: upstream.URL,
		AcolyteTransport:  acolyteTransport,
		TokenVerifyKey:    testPublicKey,
		Issuer:            "auth-hub",
		Audience:          "alt-backend",
		RequestTimeout:    50 * time.Millisecond,
		StreamingTimeout:  5 * time.Minute,
	}

	bffSrv := httptest.NewServer(NewServerWithTransports(cfg, nil, nil, nil))
	defer bffSrv.Close()

	req, err := http.NewRequestWithContext(
		t.Context(),
		http.MethodPost,
		bffSrv.URL+"/alt.acolyte.v1.AcolyteService/StreamRunProgress",
		strings.NewReader(`{"run_id":"00000000-0000-0000-0000-000000000001"}`),
	)
	require.NoError(t, err)
	req.Header.Set("Content-Type", "application/connect+json")
	req.Header.Set("X-Alt-Backend-Token", createValidToken(t, testPrivateKey))

	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	defer func() { _ = resp.Body.Close() }()

	require.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Contains(t, resp.Header.Get("Content-Type"), "application/connect+json")

	f1Header := make([]byte, 5)
	_, err = io.ReadFull(resp.Body, f1Header)
	require.NoError(t, err)
	assert.Equal(t, byte(0x00), f1Header[0])
	f1Body := make([]byte, binary.BigEndian.Uint32(f1Header[1:5]))
	_, err = io.ReadFull(resp.Body, f1Body)
	require.NoError(t, err)
	assert.Equal(t, frame1Payload, f1Body)

	select {
	case <-upstreamDone:
		t.Fatal("frame 1 arrived only after upstream finished (stream was buffered, not flushed)")
	default:
	}

	rest, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	received := append(append(f1Header, f1Body...), rest...)
	assert.Equal(t, expectedBytes, received)

	close(handlerErrs)
	for err := range handlerErrs {
		require.NoError(t, err)
	}
}

func TestAcolyteProxy_MTLSClientCertRotation_FollowedWithoutRestart(t *testing.T) {
	pki := newTestAcolytePKI(t)
	cert1PEM, key1PEM := pki.issueClientCert(t, "alt-butterfly-facade", 301)
	cert2PEM, key2PEM := pki.issueClientCert(t, "alt-butterfly-facade", 302)

	tmpDir := t.TempDir()
	caFile := filepath.Join(tmpDir, "ca-bundle.pem")
	certFile := filepath.Join(tmpDir, "svc-cert.pem")
	keyFile := filepath.Join(tmpDir, "svc-key.pem")
	require.NoError(t, os.WriteFile(caFile, pki.caPEM, fsperm.SecretFile))
	require.NoError(t, os.WriteFile(certFile, cert1PEM, fsperm.SecretFile))
	require.NoError(t, os.WriteFile(keyFile, key1PEM, fsperm.SecretFile))

	t.Setenv("MTLS_ENFORCE", "false")
	t.Setenv("MTLS_CERT_FILE", certFile)
	t.Setenv("MTLS_KEY_FILE", keyFile)
	t.Setenv("MTLS_CA_FILE", caFile)

	var (
		mu      sync.Mutex
		serials []int64
	)
	upstream := startHTTP1MTLSUpstream(t, pki, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if assert.NotNil(t, r.TLS) && assert.NotEmpty(t, r.TLS.PeerCertificates) {
			mu.Lock()
			serials = append(serials, r.TLS.PeerCertificates[0].SerialNumber.Int64())
			mu.Unlock()
		}
		// Force a fresh TLS handshake on the next call to exercise GetClientCertificate reload.
		w.Header().Set("Connection", "close")
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"status":"ok"}`))
	}))

	acolyteTransport, err := tlsutil.NewMTLSHTTP1Transport(certFile, keyFile, caFile)
	require.NoError(t, err)

	cfg := Config{
		BackendURL:        "http://127.0.0.1:1",
		AcolyteConnectURL: upstream.URL,
		AcolyteTransport:  acolyteTransport,
		TokenVerifyKey:    testPublicKey,
		Issuer:            "auth-hub",
		Audience:          "alt-backend",
		RequestTimeout:    30 * time.Second,
		StreamingTimeout:  5 * time.Minute,
	}

	bffSrv := httptest.NewServer(NewServerWithTransports(cfg, nil, nil, nil))
	defer bffSrv.Close()

	doCall := func() *http.Response {
		req, err := http.NewRequestWithContext(
			t.Context(),
			http.MethodPost,
			bffSrv.URL+"/alt.acolyte.v1.AcolyteService/HealthCheck",
			strings.NewReader(`{}`),
		)
		require.NoError(t, err)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Alt-Backend-Token", createValidToken(t, testPrivateKey))
		resp, err := http.DefaultClient.Do(req)
		require.NoError(t, err)
		return resp
	}

	resp1 := doCall()
	defer func() { _ = resp1.Body.Close() }()
	require.Equal(t, http.StatusOK, resp1.StatusCode)

	future := time.Now().Add(2 * time.Second)
	atomicReplaceFile(t, certFile, cert2PEM, future)
	atomicReplaceFile(t, keyFile, key2PEM, future)

	resp2 := doCall()
	defer func() { _ = resp2.Body.Close() }()
	require.Equal(t, http.StatusOK, resp2.StatusCode)

	mu.Lock()
	defer mu.Unlock()
	assert.Equal(t, []int64{301, 302}, serials, "rotated client leaf must be presented on the next handshake without restart")
}
