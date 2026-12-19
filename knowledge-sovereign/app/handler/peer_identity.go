package handler

import (
	"log/slog"
	"net/http"
	"strings"
)

const PeerIdentityHeader = "X-Alt-Peer-Identity"

type PeerIdentityMiddleware struct {
	allowedPeers map[string]struct{}
}

// NewPeerIdentityMiddleware enforces an in-process CN allowlist per request in
// addition to the TLS handshake check, and overwrites X-Alt-Peer-Identity from
// the verified leaf certificate to block spoofed client headers.
func NewPeerIdentityMiddleware(allowedPeers []string) *PeerIdentityMiddleware {
	allowed := make(map[string]struct{}, len(allowedPeers))
	for _, p := range allowedPeers {
		if s := strings.TrimSpace(p); s != "" {
			allowed[s] = struct{}{}
		}
	}
	if len(allowed) == 0 {
		panic("handler: NewPeerIdentityMiddleware requires a non-empty peer allowlist")
	}
	return &PeerIdentityMiddleware{allowedPeers: allowed}
}

func (m *PeerIdentityMiddleware) Require(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.Header.Del(PeerIdentityHeader)
		if r.TLS == nil || len(r.TLS.PeerCertificates) == 0 {
			slog.WarnContext(r.Context(), "peer_identity: missing mTLS client cert",
				"path", r.URL.Path,
			)
			http.Error(w, http.StatusText(http.StatusUnauthorized), http.StatusUnauthorized)
			return
		}

		cn := r.TLS.PeerCertificates[0].Subject.CommonName
		if _, ok := m.allowedPeers[cn]; !ok {
			slog.WarnContext(r.Context(), "peer_identity: caller not in allowlist",
				"peer", cn,
				"path", r.URL.Path,
			)
			http.Error(w, http.StatusText(http.StatusForbidden), http.StatusForbidden)
			return
		}

		r.Header.Set(PeerIdentityHeader, cn)
		next.ServeHTTP(w, r)
	})
}
