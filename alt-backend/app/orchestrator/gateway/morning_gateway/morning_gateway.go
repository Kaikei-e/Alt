package morning_gateway

import (
	"alt/domain"
	"alt/orchestrator/port/morning_letter_port"
	"alt/utils/logger"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"time"

	"github.com/google/uuid"
)

// articleBatchReader is catalog §2.C W3-C5, served by alt-data-hub since
// ADR-000954 Wave 3 batch 2. The recap-worker call below stays an outbound
// HTTP request made from here, which is what D4 keeps on the calling side.
type articleBatchReader interface {
	FetchArticlesByIDs(ctx context.Context, articleIDs []uuid.UUID) ([]*domain.Article, error)
}

type MorningGateway struct {
	articles       articleBatchReader
	httpClient     *http.Client
	recapWorkerURL string
}

// NewMorningGatewayWithConfig creates a MorningGateway using the injected HTTP
// client and recap-worker base URL. It panics on missing dependencies so
// unwired composition fails at startup rather than falling back to plaintext or
// rendering every group as "article not found".
func NewMorningGatewayWithConfig(articles articleBatchReader, httpClient *http.Client, recapWorkerURL string) morning_letter_port.MorningRepository {
	if articles == nil {
		panic("morning_gateway: an article batch reader is required — articles moved to alt-data-hub in ADR-000954 Wave 3")
	}
	if httpClient == nil {
		panic("morning_gateway: an HTTP client is required")
	}
	if recapWorkerURL == "" {
		panic("morning_gateway: recap-worker URL is required")
	}

	return &MorningGateway{
		articles:       articles,
		httpClient:     httpClient,
		recapWorkerURL: recapWorkerURL,
	}
}

type MorningArticleGroupResponse struct {
	GroupID   uuid.UUID `json:"group_id"`
	ArticleID uuid.UUID `json:"article_id"`
	IsPrimary bool      `json:"is_primary"`
	CreatedAt time.Time `json:"created_at"`
}

func (g *MorningGateway) GetMorningArticleGroups(ctx context.Context, since time.Time) ([]*domain.MorningArticleGroup, error) {
	// 1. Fetch groups from recap-worker
	requestURL := buildMorningUpdatesURL(g.recapWorkerURL, since)
	logger.Logger.InfoContext(ctx, "Fetching morning updates from recap-worker", "url", requestURL, "since", since)

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, requestURL, nil)
	if err != nil {
		logger.Logger.ErrorContext(ctx, "Failed to create request to recap-worker", "error", err, "url", requestURL)
		return nil, fmt.Errorf("failed to create request: %w", err)
	}

	resp, err := g.httpClient.Do(req)
	if err != nil {
		logger.Logger.ErrorContext(ctx, "Failed to fetch morning updates from recap-worker", "error", err, "url", requestURL)
		return nil, fmt.Errorf("failed to fetch morning updates: %w", err)
	}
	defer func() {
		if closeErr := resp.Body.Close(); closeErr != nil {
			logger.Logger.DebugContext(ctx, "Failed to close response body", "error", closeErr)
		}
	}()

	if resp.StatusCode != http.StatusOK {
		bodyBytes, _ := io.ReadAll(resp.Body)
		logger.Logger.ErrorContext(ctx, "recap-worker returned non-OK status",
			"status", resp.StatusCode,
			"url", requestURL,
			"response_body", string(bodyBytes))
		return nil, fmt.Errorf("recap-worker returned status %d: %s", resp.StatusCode, string(bodyBytes))
	}

	var groupResps []MorningArticleGroupResponse
	if err := json.NewDecoder(resp.Body).Decode(&groupResps); err != nil {
		logger.Logger.ErrorContext(ctx, "Failed to decode recap-worker response", "error", err, "url", requestURL)
		return nil, fmt.Errorf("failed to decode response: %w", err)
	}

	logger.Logger.InfoContext(ctx, "Fetched morning article groups from recap-worker", "count", len(groupResps))

	if len(groupResps) == 0 {
		return []*domain.MorningArticleGroup{}, nil
	}

	// 2. Collect Article IDs
	articleIDs := extractArticleIDs(groupResps)
	if len(articleIDs) == 0 {
		logger.Logger.InfoContext(ctx, "No article IDs to fetch from database")
		return []*domain.MorningArticleGroup{}, nil
	}

	logger.Logger.InfoContext(ctx, "Fetching articles from database", "article_count", len(articleIDs))

	// 3. Fetch Articles from DB using Driver layer
	articles, err := g.articles.FetchArticlesByIDs(ctx, articleIDs)
	if err != nil {
		logger.Logger.ErrorContext(ctx, "Failed to fetch articles from database", "error", err, "article_count", len(articleIDs))
		return nil, fmt.Errorf("failed to fetch articles: %w", err)
	}

	// Create a map for quick lookup
	articleMap := make(map[uuid.UUID]*domain.Article, len(articles))
	for _, article := range articles {
		articleMap[article.ID] = article
	}

	// 4. Map to Domain
	var result []*domain.MorningArticleGroup
	missingArticles := 0
	for _, gr := range groupResps {
		article, ok := articleMap[gr.ArticleID]
		if !ok {
			missingArticles++
			logger.Logger.WarnContext(ctx, "Article not found in database", "article_id", gr.ArticleID, "group_id", gr.GroupID)
			continue // Article might have been deleted or not found
		}

		result = append(result, mapArticleGroupToDomain(gr, article))
	}

	if missingArticles > 0 {
		logger.Logger.WarnContext(ctx, "Some articles were not found in database", "missing_count", missingArticles, "total_groups", len(groupResps))
	}

	logger.Logger.InfoContext(ctx, "Successfully fetched morning article groups", "result_count", len(result), "total_groups", len(groupResps))
	return result, nil
}

func buildMorningUpdatesURL(baseURL string, since time.Time) string {
	query := url.Values{}
	query.Set("since", since.Format(time.RFC3339))
	return fmt.Sprintf("%s/v1/morning/updates?%s", baseURL, query.Encode())
}

func extractArticleIDs(groupResps []MorningArticleGroupResponse) []uuid.UUID {
	articleIDs := make([]uuid.UUID, 0, len(groupResps))
	for _, gr := range groupResps {
		articleIDs = append(articleIDs, gr.ArticleID)
	}
	return articleIDs
}

func mapArticleGroupToDomain(gr MorningArticleGroupResponse, article *domain.Article) *domain.MorningArticleGroup {
	return &domain.MorningArticleGroup{
		GroupID:   gr.GroupID,
		ArticleID: gr.ArticleID,
		IsPrimary: gr.IsPrimary,
		CreatedAt: gr.CreatedAt,
		Article:   article,
	}
}
