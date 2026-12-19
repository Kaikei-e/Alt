package handler

import (
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestNewPeerIdentityMiddleware_PanicsOnEmptyAllowlist(t *testing.T) {
	assert.Panics(t, func() {
		NewPeerIdentityMiddleware(nil)
	})
	assert.Panics(t, func() {
		NewPeerIdentityMiddleware([]string{"", "   "})
	})
}

func TestPeerIdentityMiddleware_Require(t *testing.T) {
	mw := NewPeerIdentityMiddleware([]string{"alt-backend", "recap-worker"})

	var gotPeerHeader string
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPeerHeader = r.Header.Get(PeerIdentityHeader)
		w.WriteHeader(http.StatusOK)
	})
	h := mw.Require(next)

	t.Run("missing TLS returns 401 and strips spoofed header", func(t *testing.T) {
		gotPeerHeader = ""
		req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/rpc", nil)
		req.Header.Set(PeerIdentityHeader, "alt-backend")
		rec := httptest.NewRecorder()

		h.ServeHTTP(rec, req)
		assert.Equal(t, http.StatusUnauthorized, rec.Code)
		assert.Empty(t, gotPeerHeader)
		assert.Empty(t, req.Header.Get(PeerIdentityHeader))
	})

	t.Run("disallowed CN returns 403 and strips spoofed header", func(t *testing.T) {
		gotPeerHeader = ""
		req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/rpc", nil)
		req.Header.Set(PeerIdentityHeader, "alt-backend")
		req.TLS = &tls.ConnectionState{
			PeerCertificates: []*x509.Certificate{
				{Subject: pkix.Name{CommonName: "unlisted-service"}},
			},
		}
		rec := httptest.NewRecorder()

		h.ServeHTTP(rec, req)
		assert.Equal(t, http.StatusForbidden, rec.Code)
		assert.Empty(t, gotPeerHeader)
		assert.Empty(t, req.Header.Get(PeerIdentityHeader))
	})

	t.Run("allowed CN overwrites header and calls next", func(t *testing.T) {
		gotPeerHeader = ""
		req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/rpc", nil)
		req.Header.Set(PeerIdentityHeader, "spoofed-caller")
		req.TLS = &tls.ConnectionState{
			PeerCertificates: []*x509.Certificate{
				{Subject: pkix.Name{CommonName: "alt-backend"}},
			},
		}
		rec := httptest.NewRecorder()

		h.ServeHTTP(rec, req)
		assert.Equal(t, http.StatusOK, rec.Code)
		assert.Equal(t, "alt-backend", gotPeerHeader)
	})
}
