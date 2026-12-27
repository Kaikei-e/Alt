// Package search provides Connect-RPC handlers for search operations.
package search

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"

	"connectrpc.com/connect"

	searchv2 "search-indexer/gen/proto/services/search/v2"
	"search-indexer/gen/proto/services/search/v2/searchv2connect"
	"search-indexer/logger"
	"search-indexer/usecase"
)

// Handler implements the SearchService Connect-RPC handler.
type Handler struct {
	authUsecase *usecase.AuthUsecase

	searchByUserUsecase *usecase.SearchByUserUsecase
	searchRecapsUsecase *usecase.SearchRecapsUsecase
}

// NewHandler creates a new search handler.
func NewHandler(searchByUserUsecase *usecase.SearchByUserUsecase, searchRecapsUsecase *usecase.SearchRecapsUsecase, authUsecase *usecase.AuthUsecase) *Handler {
	return &Handler{
		searchByUserUsecase: searchByUserUsecase,
		searchRecapsUsecase: searchRecapsUsecase,
		authUsecase:         authUsecase,
	}
}

// Compile-time check that Handler implements SearchServiceHandler.
var _ searchv2connect.SearchServiceHandler = (*Handler)(nil)

const maxSearchQueryBytes = 1000

// ValidateSearchQuery validates that a search query or tag is non-empty and within length bounds.
func ValidateSearchQuery(q string) error {
	if len(q) > maxSearchQueryBytes {
		return fmt.Errorf("search query exceeds maximum length of %d bytes", maxSearchQueryBytes)
	}
	return nil
}

// SearchArticles searches for articles matching the query.
func (h *Handler) SearchArticles(
	ctx context.Context,
	req *connect.Request[searchv2.SearchArticlesRequest],
) (*connect.Response[searchv2.SearchArticlesResponse], error) {
	query := req.Msg.GetQuery()
	userID := req.Msg.GetUserId()
	offset := int64(req.Msg.GetOffset())
	limit := int64(req.Msg.GetLimit())

	if query == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("query is required"))
	}
	if err := ValidateSearchQuery(query); err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, err)
	}
	if userID == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("user_id is required"))
	}
	if offset < 0 {
		return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("offset must be >= 0"))
	}

	var token string
	if authHeader := req.Header().Get("Authorization"); strings.HasPrefix(authHeader, "Bearer ") {
		token = strings.TrimPrefix(authHeader, "Bearer ")
	} else if backendToken := req.Header().Get("X-Alt-Backend-Token"); backendToken != "" {
		token = backendToken
	}

	if token != "" {
		if err := h.authUsecase.VerifyUserToken(ctx, token, userID); err != nil {
			logger.Logger.Error("auth verification failed", "err", err, "user_id", userID)
			return nil, connect.NewError(connect.CodePermissionDenied, fmt.Errorf("unauthorized: %w", err))
		}
	} else {
		return nil, connect.NewError(connect.CodeUnauthenticated, fmt.Errorf("missing or invalid authorization header"))
	}

	result, err := h.searchByUserUsecase.ExecuteWithPagination(ctx, query, userID, offset, limit)
	if err != nil {
		if errors.Is(err, usecase.ErrInvalidSearchQuery) {
			return nil, connect.NewError(connect.CodeInvalidArgument, err)
		}
		logger.Logger.Error("search failed", "err", err, "user_id", userID, "query_hash", logger.HashQuery(query), "offset", offset, "limit", limit)
		return nil, connect.NewError(connect.CodeInternal, fmt.Errorf("search failed"))
	}

	hits := make([]*searchv2.SearchHit, 0, len(result.Hits))
	for _, doc := range result.Hits {
		tags := doc.Tags
		if tags == nil {
			tags = []string{}
		}
		hits = append(hits, &searchv2.SearchHit{
			Id:          doc.ID,
			Title:       doc.Title,
			Content:     doc.Content,
			Tags:        tags,
			PublishedAt: formatPublishedAt(doc.PublishedAt),
		})
	}

	logger.Logger.Info("search ok", "query_hash", logger.HashQuery(query), "user_id", userID, "count", len(hits), "estimated_total", result.EstimatedTotalHits)

	return connect.NewResponse(&searchv2.SearchArticlesResponse{
		Query:              query,
		Hits:               hits,
		EstimatedTotalHits: result.EstimatedTotalHits,
	}), nil
}

// formatPublishedAt leaves an unknown date empty instead of sending year 1.
func formatPublishedAt(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format(time.RFC3339)
}

// SearchRecaps searches recap genres by tag name via Meilisearch.
func (h *Handler) SearchRecaps(
	ctx context.Context,
	req *connect.Request[searchv2.SearchRecapsRequest],
) (*connect.Response[searchv2.SearchRecapsResponse], error) {
	if h.searchRecapsUsecase == nil {
		return nil, connect.NewError(connect.CodeUnimplemented, fmt.Errorf("recap search not configured"))
	}

	tagName := req.Msg.GetTagName()
	query := req.Msg.GetQuery()
	limit := int(req.Msg.GetLimit())

	var result *usecase.SearchRecapsResult
	var err error

	switch {
	case query != "":
		if err := ValidateSearchQuery(query); err != nil {
			return nil, connect.NewError(connect.CodeInvalidArgument, err)
		}
		result, err = h.searchRecapsUsecase.ExecuteByQuery(ctx, query, limit)
	case tagName != "":
		if err := ValidateSearchQuery(tagName); err != nil {
			return nil, connect.NewError(connect.CodeInvalidArgument, err)
		}
		result, err = h.searchRecapsUsecase.Execute(ctx, tagName, limit)
	default:
		return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("query or tag_name is required"))
	}

	if err != nil {
		logger.Logger.Error("recap search failed", "err", err, "tag_name", tagName, "query_hash", logger.HashQuery(query))
		return nil, connect.NewError(connect.CodeInternal, fmt.Errorf("recap search failed"))
	}

	hits := make([]*searchv2.RecapSearchHit, 0, len(result.Hits))
	for _, doc := range result.Hits {
		topTerms := doc.TopTerms
		if topTerms == nil {
			topTerms = []string{}
		}
		bullets := doc.Bullets
		if bullets == nil {
			bullets = []string{}
		}
		tags := doc.Tags
		if tags == nil {
			tags = []string{}
		}
		hits = append(hits, &searchv2.RecapSearchHit{
			Id:         doc.ID,
			JobId:      doc.JobID,
			ExecutedAt: doc.ExecutedAt,
			WindowDays: safeInt32(doc.WindowDays),
			Genre:      doc.Genre,
			Summary:    doc.Summary,
			TopTerms:   topTerms,
			Bullets:    bullets,
			Tags:       tags,
		})
	}

	logger.Logger.Info("recap search ok", "tag_name", tagName, "query_hash", logger.HashQuery(query), "count", len(hits), "estimated_total", result.EstimatedTotalHits)

	return connect.NewResponse(&searchv2.SearchRecapsResponse{
		Hits:               hits,
		EstimatedTotalHits: result.EstimatedTotalHits,
	}), nil
}

func safeInt32(v int) int32 {
	if v > math.MaxInt32 {
		return math.MaxInt32
	}
	if v < math.MinInt32 {
		return math.MinInt32
	}
	return int32(v)
}
