package handler

import (
	"context"
	"log/slog"
	"net/http"
	"strings"
)

const PeerIdentityHeader = "X-Alt-Peer-Identity"

type peerIdentityContextKeyType struct{}

var peerIdentityContextKey = peerIdentityContextKeyType{}

func verifiedPeerFromContext(ctx context.Context) (string, bool) {
	cn, ok := ctx.Value(peerIdentityContextKey).(string)
	if !ok || cn == "" {
		return "", false
	}
	return cn, true
}

type PeerIdentityMiddleware struct {
	allowedPeers map[string]struct{}
}

// NewPeerIdentityMiddleware enforces CNs and overwrites X-Alt-Peer-Identity to block spoofing.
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
		// Context marker lets interceptors distinguish verified :9443 peers from spoofed plaintext headers.
		ctx := context.WithValue(r.Context(), peerIdentityContextKey, cn)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}
