package middleware

import (
	"log/slog"
	"net/http"
	"strings"
)

const verifiedPeerIdentityHeader = "X-Alt-Peer-Identity"

// RequirePeerIdentity enforces a fail-closed peer CN allow-list per request on
// the mTLS listener so authorization does not rely solely on handshake-time
// VerifyConnection, and replaces any caller-supplied X-Alt-Peer-Identity header
// with the verified client certificate CommonName.
func RequirePeerIdentity(allowedPeers []string, next http.Handler) http.Handler {
	allowed := make(map[string]struct{}, len(allowedPeers))
	for _, p := range allowedPeers {
		if s := strings.TrimSpace(p); s != "" {
			allowed[s] = struct{}{}
		}
	}
	if len(allowed) == 0 {
		panic("RequirePeerIdentity: peer allowlist is empty — refusing to accept every certificate issued by the shared CA")
	}

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.Header.Del(verifiedPeerIdentityHeader)

		if r.TLS == nil || len(r.TLS.VerifiedChains) == 0 || len(r.TLS.VerifiedChains[0]) == 0 {
			slog.ErrorContext(r.Context(), "mqhub.peer_unverified",
				"path", r.URL.Path,
				"tls", r.TLS != nil,
			)
			panic("RequirePeerIdentity: request arrived without a verified client certificate — the mTLS listener is miswired")
		}

		peer := r.TLS.VerifiedChains[0][0].Subject.CommonName
		if _, ok := allowed[peer]; !ok {
			slog.WarnContext(r.Context(), "mqhub.peer_rejected",
				"peer", peer,
				"path", r.URL.Path,
			)
			http.Error(w, "forbidden: peer identity not allowed", http.StatusForbidden)
			return
		}

		r.Header.Set(verifiedPeerIdentityHeader, peer)
		next.ServeHTTP(w, r)
	})
}
