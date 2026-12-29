package alt_db

import (
	"alt/domain"
	"alt/utils/logger"
	"context"
	"errors"
	"net/url"
	"strings"
)

func addDomainFromURL(domainMap map[string]domain.FeedLinkDomain, rawURL string, httpOnly bool) bool {
	parsedURL, err := url.Parse(rawURL)
	if err != nil {
		return false
	}
	// Normalize domain to lowercase
	domainHost := strings.ToLower(parsedURL.Hostname())
	if domainHost == "" {
		return false
	}
	// Determine scheme (default to https if not specified)
	scheme := strings.ToLower(parsedURL.Scheme)
	if httpOnly {
		if scheme != "http" && scheme != "https" {
			return false
		}
	} else if scheme == "" {
		scheme = "https"
	}
	// Use domain as key to ensure uniqueness (prefer https if same domain appears with different schemes).
	if existing, exists := domainMap[domainHost]; exists {
		if scheme == "https" && existing.Scheme != "https" {
			domainMap[domainHost] = domain.FeedLinkDomain{Domain: domainHost, Scheme: scheme}
		}
		return true
	}
	domainMap[domainHost] = domain.FeedLinkDomain{Domain: domainHost, Scheme: scheme}
	return true
}

// ListFeedLinkDomains extracts unique domains from feed_links table
// Groups by domain and scheme, extracting hostname from URLs
func (r *FeedRepository) ListFeedLinkDomains(ctx context.Context, includeRecentContent bool) ([]domain.FeedLinkDomain, error) {
	rows, err := r.pool.Query(ctx, "SELECT DISTINCT url FROM feed_links WHERE url IS NOT NULL AND url != ''")
	if err != nil {
		logger.SafeErrorContext(ctx, "Error fetching feed link URLs", "error", err)
		return nil, errors.New("error fetching feed link URLs")
	}
	defer rows.Close()

	domainMap := make(map[string]domain.FeedLinkDomain) // key: domain, value: FeedLinkDomain

	for rows.Next() {
		var feedURL string
		if err := rows.Scan(&feedURL); err != nil {
			logger.SafeErrorContext(ctx, "Error scanning feed link URL", "error", err)
			continue // Skip invalid rows
		}
		addDomainFromURL(domainMap, feedURL, false)
	}

	if err := rows.Err(); err != nil {
		logger.SafeErrorContext(ctx, "Row iteration error", "error", err)
		return nil, errors.New("error iterating feed link URLs")
	}

	// Also collect domains from article_heads.og_image_url
	// OGP image domains often differ from feed subscription domains
	ogRows, err := r.pool.Query(ctx, "SELECT DISTINCT og_image_url FROM article_heads WHERE og_image_url IS NOT NULL AND og_image_url != ''")
	if err != nil {
		logger.SafeErrorContext(ctx, "Error fetching OGP image URLs", "error", err)
		// Non-fatal: continue with feed_links domains only
	} else {
		defer ogRows.Close()
		for ogRows.Next() {
			var ogURL string
			if err := ogRows.Scan(&ogURL); err != nil {
				logger.SafeErrorContext(ctx, "Error scanning OGP image URL", "error", err)
				continue
			}
			addDomainFromURL(domainMap, ogURL, false)
		}
		if err := ogRows.Err(); err != nil {
			logger.SafeErrorContext(ctx, "OGP row iteration error", "error", err)
			// Non-fatal: continue with what we have
		}
	}

	if includeRecentContent {
		if err := r.collectRecentURLs(ctx, domainMap,
			"SELECT DISTINCT url FROM articles WHERE url IS NOT NULL AND url != '' AND deleted_at IS NULL AND created_at >= NOW() - INTERVAL '30 days'",
			"article"); err != nil {
			return nil, err
		}
		if err := r.collectRecentURLs(ctx, domainMap,
			"SELECT DISTINCT website_url FROM feeds WHERE website_url IS NOT NULL AND website_url != '' AND (pub_date >= NOW() - INTERVAL '30 days' OR created_at >= NOW() - INTERVAL '30 days')",
			"feed"); err != nil {
			return nil, err
		}
	}

	// Convert map to slice
	domains := make([]domain.FeedLinkDomain, 0, len(domainMap))
	for _, d := range domainMap {
		domains = append(domains, d)
	}

	logger.SafeInfoContext(ctx, "Extracted unique domains from feed_links and article_heads",
		"count", len(domains), "include_recent_content", includeRecentContent)
	return domains, nil
}

func (r *FeedRepository) collectRecentURLs(ctx context.Context, domainMap map[string]domain.FeedLinkDomain, query, source string) error {
	rows, err := r.pool.Query(ctx, query)
	if err != nil {
		logger.SafeErrorContext(ctx, "Error fetching recent URLs", "source", source, "error", err)
		return errors.New("error fetching recent " + source + " URLs")
	}
	defer rows.Close()
	for rows.Next() {
		var rawURL string
		if err := rows.Scan(&rawURL); err != nil {
			logger.SafeErrorContext(ctx, "Error scanning recent URL", "source", source, "error", err)
			continue
		}
		addDomainFromURL(domainMap, rawURL, true)
	}
	if err := rows.Err(); err != nil {
		logger.SafeErrorContext(ctx, "Row iteration error", "source", source, "error", err)
		return errors.New("error iterating recent " + source + " URLs")
	}
	return nil
}
