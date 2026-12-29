package datahubapi

import (
	"context"
	"errors"
	"regexp"
	"strings"

	"connectrpc.com/connect"
)

var aiMaterialHostRegexp = regexp.MustCompile(`^[a-z][a-z0-9+.-]*://(?:[^/?#@]*@)?([^/?#:]+)`)

func extractArticleHost(rawURL string) string {
	match := aiMaterialHostRegexp.FindStringSubmatch(strings.ToLower(rawURL))
	if len(match) < 2 {
		return ""
	}
	return match[1]
}

func allowedHostSet(hosts []string) map[string]struct{} {
	allowed := make(map[string]struct{}, len(hosts))
	for _, h := range hosts {
		normalized := strings.ToLower(strings.TrimSpace(h))
		if normalized != "" {
			allowed[normalized] = struct{}{}
		}
	}
	return allowed
}

func isAIMaterialHost(rawURL string, allowed map[string]struct{}) bool {
	host := extractArticleHost(rawURL)
	if host == "" {
		return false
	}
	_, ok := allowed[host]
	return ok
}

func peerHidesNonAIMaterial(peer string) bool {
	switch peer {
	case "tag-generator", "recap-worker", "acolyte-orchestrator":
		return true
	default:
		return false
	}
}

func (h *Handler) loadAIMaterialHosts(ctx context.Context) ([]string, error) {
	if h.sourceUse == nil {
		panic("datahubapi: SourceUseUsecase is nil — wire it via WithSourceUse")
	}
	hosts, err := h.sourceUse.AIMaterialHosts(ctx)
	if err != nil {
		h.logger.ErrorContext(ctx, "failed to load ai material hosts", "error", err)
		return nil, connect.NewError(connect.CodeUnavailable, errors.New("ai material hosts unavailable"))
	}
	return hosts, nil
}
