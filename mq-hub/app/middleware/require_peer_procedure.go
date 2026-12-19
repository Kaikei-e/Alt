package middleware

import (
	"log/slog"
	"net/http"
	"strings"
)

const mqHubServicePrefix = "/services.mqhub.v1.MQHubService/"

var defaultPeerProcedures = map[string]map[string]struct{}{
	"alt-backend": {
		"GenerateTagsForArticle": {},
		"HealthCheck":            {},
	},
	"alt-data-hub": {
		"Publish":      {},
		"PublishBatch": {},
		"HealthCheck":  {},
	},
}

// RequirePeerProcedure enforces least-privilege Connect-RPC procedure access
// per verified client certificate CommonName. Must run after RequirePeerIdentity.
func RequirePeerProcedure(allowlist map[string]map[string]struct{}, next http.Handler) http.Handler {
	if allowlist == nil {
		allowlist = defaultPeerProcedures
	}

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := r.URL.Path
		if !strings.HasPrefix(path, mqHubServicePrefix) {
			slog.WarnContext(r.Context(), "mqhub.procedure_not_found", "path", path)
			http.Error(w, "forbidden: unknown procedure", http.StatusForbidden)
			return
		}

		procName := strings.TrimPrefix(path, mqHubServicePrefix)
		if procName == "" || strings.Contains(procName, "/") {
			slog.WarnContext(r.Context(), "mqhub.procedure_not_found", "path", path)
			http.Error(w, "forbidden: unknown procedure", http.StatusForbidden)
			return
		}

		if r.TLS == nil || len(r.TLS.VerifiedChains) == 0 || len(r.TLS.VerifiedChains[0]) == 0 {
			http.Error(w, "forbidden: request arrived without a verified client certificate", http.StatusForbidden)
			return
		}

		peer := r.TLS.VerifiedChains[0][0].Subject.CommonName
		allowedProcs, peerExists := allowlist[peer]
		if !peerExists || allowedProcs == nil {
			slog.WarnContext(r.Context(), "mqhub.peer_procedure_rejected",
				"peer", peer,
				"procedure", procName,
				"path", path,
				"reason", "peer_not_in_allowlist",
			)
			http.Error(w, "forbidden: peer not authorized for any procedure", http.StatusForbidden)
			return
		}

		if _, ok := allowedProcs[procName]; !ok {
			slog.WarnContext(r.Context(), "mqhub.peer_procedure_rejected",
				"peer", peer,
				"procedure", procName,
				"path", path,
				"reason", "procedure_not_allowed",
			)
			http.Error(w, "forbidden: peer not authorized for this procedure", http.StatusForbidden)
			return
		}

		next.ServeHTTP(w, r)
	})
}
