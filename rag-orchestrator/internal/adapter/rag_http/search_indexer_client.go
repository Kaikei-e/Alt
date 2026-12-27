package rag_http

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"rag-orchestrator/internal/domain"
	"rag-orchestrator/internal/domain/authcontext"
)

type SearchIndexerClient struct {
	BaseURL string
	Client  *http.Client
}

// NewSearchIndexerClient constructs a client for search-indexer's REST API.
// Peer authentication happens at the TLS layer, so client must present the
// rag-orchestrator leaf (httpclient.NewPeerMTLSClient).
func NewSearchIndexerClient(baseURL string, client *http.Client) *SearchIndexerClient {
	return &SearchIndexerClient{
		BaseURL: baseURL,
		Client:  client,
	}
}

// requireUserScope returns the caller's user JWT, refusing an unscoped or
// unauthenticated search before it reaches search-indexer.
func requireUserScope(ctx context.Context, userID string) (string, error) {
	if strings.TrimSpace(userID) == "" {
		return "", fmt.Errorf("search_indexer_client: user_id is required")
	}
	token, ok := authcontext.JWTFromContext(ctx)
	if !ok {
		return "", fmt.Errorf("search_indexer_client: user JWT is required (search-indexer verifies it against user_id)")
	}
	return token, nil
}

type searchArticlesResponse struct {
	Query string  `json:"query"`
	Hits  []dhHit `json:"hits"`
}

type dhHit struct {
	ID      string   `json:"id"`
	Title   string   `json:"title"`
	Content string   `json:"content"`
	Tags    []string `json:"tags"`
}

// Search runs a user-scoped article search for tool/tag-extraction paths.
//
// user_id and the caller's user JWT are required. search-indexer scopes hits to
// that user's indexed documents (Meilisearch user_id = "...") and refuses a JWT
// that does not belong to user_id. Either one missing fails before sending.
func (c *SearchIndexerClient) Search(ctx context.Context, query string, userID string) ([]domain.SearchHit, error) {
	token, err := requireUserScope(ctx, userID)
	if err != nil {
		return nil, err
	}

	u, err := url.Parse(fmt.Sprintf("%s/v1/search", c.BaseURL))
	if err != nil {
		return nil, fmt.Errorf("invalid base url: %w", err)
	}

	q := u.Query()
	q.Set("q", query)
	q.Set("user_id", strings.TrimSpace(userID))
	u.RawQuery = q.Encode()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, fmt.Errorf("failed to create request: %w", err)
	}

	req.Header.Set("X-Alt-Backend-Token", token)

	clientCopy := *c.Client
	clientCopy.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		return http.ErrUseLastResponse
	}

	resp, err := clientCopy.Do(req)
	if err != nil {
		return nil, fmt.Errorf("search request failed: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("search returned status: %d", resp.StatusCode)
	}

	var sResp searchArticlesResponse
	if err := json.NewDecoder(resp.Body).Decode(&sResp); err != nil {
		return nil, fmt.Errorf("failed to decode search response: %w", err)
	}

	hits := make([]domain.SearchHit, len(sResp.Hits))
	for i, h := range sResp.Hits {
		hits[i] = domain.SearchHit{
			ID:      h.ID,
			Title:   h.Title,
			Content: h.Content,
			Tags:    h.Tags,
		}
	}

	return hits, nil
}

// SearchPeriod is SearchBM25 over the articles published within a period.
func (c *SearchIndexerClient) SearchPeriod(ctx context.Context, query string, period domain.Period, limit int, userID string) ([]domain.BM25SearchResult, error) {
	return c.searchBM25(ctx, query, limit, userID, url.Values{
		"published_after": {period.From.UTC().Format(time.RFC3339)},
		// search-indexer includes this end, and compares whole seconds.
		"published_before": {period.To.UTC().Add(-time.Second).Format(time.RFC3339)},
	})
}

// SearchBM25 performs user-scoped BM25 (keyword) search for hybrid search fusion.
// Implements domain.BM25Searcher interface.
//
// user_id and the caller's user JWT are required, as for Search.
func (c *SearchIndexerClient) SearchBM25(ctx context.Context, query string, limit int, userID string) ([]domain.BM25SearchResult, error) {
	return c.searchBM25(ctx, query, limit, userID, url.Values{})
}

func (c *SearchIndexerClient) searchBM25(ctx context.Context, query string, limit int, userID string, q url.Values) ([]domain.BM25SearchResult, error) {
	token, err := requireUserScope(ctx, userID)
	if err != nil {
		return nil, err
	}

	u, err := url.Parse(fmt.Sprintf("%s/v1/search", c.BaseURL))
	if err != nil {
		return nil, fmt.Errorf("invalid base url: %w", err)
	}

	q.Set("q", query)
	q.Set("limit", fmt.Sprintf("%d", limit))
	q.Set("user_id", strings.TrimSpace(userID))
	u.RawQuery = q.Encode()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, fmt.Errorf("failed to create request: %w", err)
	}

	req.Header.Set("X-Alt-Backend-Token", token)

	clientCopy := *c.Client
	clientCopy.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		return http.ErrUseLastResponse
	}

	resp, err := clientCopy.Do(req)
	if err != nil {
		return nil, fmt.Errorf("bm25 search request failed: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("bm25 search returned status: %d", resp.StatusCode)
	}

	var sResp searchArticlesResponse
	if err := json.NewDecoder(resp.Body).Decode(&sResp); err != nil {
		return nil, fmt.Errorf("failed to decode bm25 search response: %w", err)
	}

	results := make([]domain.BM25SearchResult, len(sResp.Hits))
	for i, h := range sResp.Hits {
		results[i] = domain.BM25SearchResult{
			ArticleID: h.ID,
			ChunkID:   "", // Meilisearch returns article-level, not chunk-level
			Content:   h.Content,
			Title:     h.Title,
			URL:       "", // Not available from current response
			Rank:      i + 1,
			Score:     0, // BM25 score not exposed by search-indexer currently
		}
	}

	return results, nil
}
