package opml_gateway

import (
	"alt/domain"
	"alt/utils"
	"alt/utils/logger"
	"alt/utils/security"
	"context"
	"fmt"
	"net/url"
	"strings"

	"github.com/google/uuid"
)

// FeedLinkBulkStore is the capability OPML import needs from the feed-link store.
//
// Registration and subscription both run on the provider so OPML import is one RPC.
type FeedLinkBulkStore interface {
	RegisterFeedLinkBulk(ctx context.Context, urls []string) (*domain.OPMLImportResult, error)
}

// ImportGateway implements opml_port.ImportOPMLPort.
type ImportGateway struct {
	store FeedLinkBulkStore
}

func NewImportGateway(store FeedLinkBulkStore) *ImportGateway {
	if store == nil {
		panic("opml_gateway: FeedLinkBulkStore is required (see .claude/rules/di-wiring.md)")
	}
	return &ImportGateway{store: store}
}

// RegisterFeedLinkBulk validates, registers, and subscribes the reader to every registered feed.
//
// The SSRF check, the tracking-parameter strip and the batch-level dedupe are
// pure functions over strings and stay on this side (ADR-000954 D4). They also
// produce part of the answer the user is shown — how many outlines were
// rejected before the data plane ever saw them — which is why the counts are
// merged rather than taken wholesale from the response.
func (g *ImportGateway) RegisterFeedLinkBulk(ctx context.Context, urls []string) (*domain.OPMLImportResult, error) {
	accepted, result := filterAndSanitizeImportURLs(ctx, urls)
	if len(accepted) == 0 {
		return result, nil
	}

	user, err := domain.GetUserFromContext(ctx)
	if err != nil || user == nil || user.UserID == uuid.Nil {
		return nil, fmt.Errorf("authentication required: user_id is empty")
	}

	registered, err := g.store.RegisterFeedLinkBulk(ctx, accepted)
	if err != nil {
		logger.Logger.WarnContext(ctx, "OPML import: bulk registration failed", "url_count", len(accepted), "error", err)
		return nil, err
	}

	return mergeImportResults(result, registered), nil
}

const maxOPMLImportURLs = 500

func filterAndSanitizeImportURLs(ctx context.Context, urls []string) ([]string, *domain.OPMLImportResult) {
	result := &domain.OPMLImportResult{
		Total: len(urls),
	}

	if len(urls) > maxOPMLImportURLs {
		for _, excess := range urls[maxOPMLImportURLs:] {
			result.Failed++
			result.FailedURLs = append(result.FailedURLs, excess)
		}
		urls = urls[:maxOPMLImportURLs]
	}

	seen := make(map[string]struct{})
	accepted := make([]string, 0, len(urls))
	urlValidator := security.NewURLSecurityValidator()

	for _, rawURL := range urls {
		if ctx.Err() != nil {
			result.Failed++
			result.FailedURLs = append(result.FailedURLs, rawURL)
			continue
		}
		trimmed := strings.TrimSpace(rawURL)
		if trimmed == "" {
			result.Failed++
			result.FailedURLs = append(result.FailedURLs, rawURL)
			continue
		}

		// SSRF protection
		parsedURL, err := url.Parse(trimmed)
		if err != nil {
			result.Failed++
			result.FailedURLs = append(result.FailedURLs, trimmed)
			continue
		}
		if err := urlValidator.ValidateParsedRSSURL(parsedURL); err != nil {
			logger.Logger.WarnContext(ctx, "OPML import: URL not allowed", "url", trimmed, "reason", err.Error())
			result.Failed++
			result.FailedURLs = append(result.FailedURLs, trimmed)
			continue
		}

		// Strip tracking parameters
		sanitized, sanitizeErr := utils.StripTrackingParams(trimmed)
		if sanitizeErr != nil {
			sanitized = trimmed
		}

		// Batch-level deduplication (after sanitization, UTM-only differences collapse)
		if _, exists := seen[sanitized]; exists {
			result.Skipped++
			continue
		}
		seen[sanitized] = struct{}{}
		accepted = append(accepted, sanitized)
	}

	return accepted, result
}

func mergeImportResults(initial, registered *domain.OPMLImportResult) *domain.OPMLImportResult {
	initial.Imported = registered.Imported
	initial.Skipped += registered.Skipped
	initial.Failed += registered.Failed
	initial.FailedURLs = append(initial.FailedURLs, registered.FailedURLs...)
	return initial
}
