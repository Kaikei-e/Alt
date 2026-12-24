package middleware

import (
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
)

func reqWithVerifiedCN(t *testing.T, path, cn string) *http.Request {
	t.Helper()
	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, path, nil)
	leaf := &x509.Certificate{Subject: pkix.Name{CommonName: cn}}
	req.TLS = &tls.ConnectionState{
		VerifiedChains: [][]*x509.Certificate{{leaf}},
	}
	return req
}

func TestRequirePeerIdentity_PanicsOnEmptyAllowlist(t *testing.T) {
	assert.Panics(t, func() {
		RequirePeerIdentity(nil, http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	})
	assert.Panics(t, func() {
		RequirePeerIdentity([]string{"", "   "}, http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	})
}

func TestRequirePeerIdentity_PanicsWithoutVerifiedCert(t *testing.T) {
	h := RequirePeerIdentity([]string{"alt-backend"}, http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	rec := httptest.NewRecorder()
	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/services.mqhub.v1.MQHubService/HealthCheck", nil)

	assert.Panics(t, func() {
		h.ServeHTTP(rec, req)
	})
}

func TestRequirePeerIdentity_OverwritesSpoofedHeaderAndEnforcesAllowlist(t *testing.T) {
	var seenHeader string
	h := RequirePeerIdentity([]string{"alt-backend", "alt-data-hub"}, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seenHeader = r.Header.Get(verifiedPeerIdentityHeader)
		w.WriteHeader(http.StatusOK)
	}))

	t.Run("allowed peer overwrites spoofed header with verified CN", func(t *testing.T) {
		seenHeader = ""
		req := reqWithVerifiedCN(t, "/services.mqhub.v1.MQHubService/HealthCheck", "alt-backend")
		req.Header.Set(verifiedPeerIdentityHeader, "alt-data-hub")
		rec := httptest.NewRecorder()

		h.ServeHTTP(rec, req)
		assert.Equal(t, http.StatusOK, rec.Code)
		assert.Equal(t, "alt-backend", seenHeader)
	})

	t.Run("unlisted peer is rejected even with spoofed header", func(t *testing.T) {
		seenHeader = ""
		req := reqWithVerifiedCN(t, "/services.mqhub.v1.MQHubService/Publish", "recap-worker")
		req.Header.Set(verifiedPeerIdentityHeader, "alt-data-hub")
		rec := httptest.NewRecorder()

		h.ServeHTTP(rec, req)
		assert.Equal(t, http.StatusForbidden, rec.Code)
		assert.Empty(t, seenHeader)
		assert.Empty(t, req.Header.Get(verifiedPeerIdentityHeader))
	})
}
