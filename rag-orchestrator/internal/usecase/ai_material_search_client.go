package usecase

import (
	"context"
	"fmt"
	"strings"

	"rag-orchestrator/internal/domain"

	"github.com/google/uuid"
)

const (
	defaultSearchIndexerLimit = 20
	maxSearchIndexerLimit     = 1000
)

// KeywordSearcher combines the three keyword search operations served by search-indexer.
type KeywordSearcher interface {
	domain.SearchClient
	domain.BM25Searcher
	domain.PeriodSearcher
}

// AIMaterialSearchClient filters keyword search results to documents marked ai_material = true.
type AIMaterialSearchClient struct {
	inner  KeywordSearcher
	filter domain.AIMaterialArticleFilter
}

var _ KeywordSearcher = (*AIMaterialSearchClient)(nil)

// NewAIMaterialSearchClient wraps inner with an ai_material filter and panics on nil dependencies.
func NewAIMaterialSearchClient(inner KeywordSearcher, filter domain.AIMaterialArticleFilter) *AIMaterialSearchClient {
	if inner == nil {
		panic("NewAIMaterialSearchClient: inner must not be nil")
	}
	if filter == nil {
		panic("NewAIMaterialSearchClient: filter must not be nil")
	}
	return &AIMaterialSearchClient{
		inner:  inner,
		filter: filter,
	}
}

func parseScopedUserID(userID string) (uuid.UUID, string, error) {
	trimmed := strings.TrimSpace(userID)
	parsed, err := uuid.Parse(trimmed)
	if err != nil || parsed == uuid.Nil {
		return uuid.Nil, "", fmt.Errorf("ai_material_search_client: user_id must be a valid UUID")
	}
	return parsed, trimmed, nil
}

func overfetchSearchLimit(limit int) (target, fetch int) {
	target = limit
	if target <= 0 {
		target = defaultSearchIndexerLimit
	}
	fetch = target * 2
	if fetch > maxSearchIndexerLimit {
		fetch = maxSearchIndexerLimit
	}
	return target, fetch
}

// Search delegates to the underlying client and keeps only ai_material = true hits in order.
func (c *AIMaterialSearchClient) Search(ctx context.Context, query string, userID string) ([]domain.SearchHit, error) {
	userUUID, trimmed, err := parseScopedUserID(userID)
	if err != nil {
		return nil, err
	}

	hits, err := c.inner.Search(ctx, query, trimmed)
	if err != nil {
		return nil, err
	}
	if len(hits) == 0 {
		return hits, nil
	}

	ids := make([]string, len(hits))
	for i, h := range hits {
		ids[i] = h.ID
	}
	allowed, err := c.filter.FilterAIMaterialArticleIDs(ctx, ids, userUUID)
	if err != nil {
		return nil, fmt.Errorf("filter ai_material search hits: %w", err)
	}

	out := make([]domain.SearchHit, 0, len(hits))
	for _, h := range hits {
		if allowed[h.ID] {
			out = append(out, h)
		}
	}
	return out, nil
}

// SearchBM25 overfetches up to search-indexer's limit, filters in one query, re-numbers Rank, and cuts to limit.
func (c *AIMaterialSearchClient) SearchBM25(ctx context.Context, query string, limit int, userID string) ([]domain.BM25SearchResult, error) {
	userUUID, trimmed, err := parseScopedUserID(userID)
	if err != nil {
		return nil, err
	}
	target, fetch := overfetchSearchLimit(limit)

	hits, err := c.inner.SearchBM25(ctx, query, fetch, trimmed)
	if err != nil {
		return nil, err
	}
	return c.filterBM25(ctx, hits, target, userUUID)
}

// SearchPeriod overfetches up to search-indexer's limit, filters in one query, re-numbers Rank, and cuts to limit.
func (c *AIMaterialSearchClient) SearchPeriod(ctx context.Context, query string, period domain.Period, limit int, userID string) ([]domain.BM25SearchResult, error) {
	userUUID, trimmed, err := parseScopedUserID(userID)
	if err != nil {
		return nil, err
	}
	target, fetch := overfetchSearchLimit(limit)

	hits, err := c.inner.SearchPeriod(ctx, query, period, fetch, trimmed)
	if err != nil {
		return nil, err
	}
	return c.filterBM25(ctx, hits, target, userUUID)
}

func (c *AIMaterialSearchClient) filterBM25(ctx context.Context, hits []domain.BM25SearchResult, limit int, userUUID uuid.UUID) ([]domain.BM25SearchResult, error) {
	if len(hits) == 0 {
		return hits, nil
	}

	ids := make([]string, len(hits))
	for i, h := range hits {
		ids[i] = h.ArticleID
	}
	allowed, err := c.filter.FilterAIMaterialArticleIDs(ctx, ids, userUUID)
	if err != nil {
		return nil, fmt.Errorf("filter ai_material bm25 hits: %w", err)
	}

	out := make([]domain.BM25SearchResult, 0, min(len(hits), limit))
	for _, h := range hits {
		if !allowed[h.ArticleID] {
			continue
		}
		h.Rank = len(out) + 1
		out = append(out, h)
		if len(out) == limit {
			break
		}
	}
	return out, nil
}
