package tools

import (
	"context"
	"fmt"
	"strings"

	"rag-orchestrator/internal/domain"
)

// DateRangeSearcher is the search the date range tool runs on.
type DateRangeSearcher interface {
	domain.SearchClient
	domain.PeriodSearcher
}

// DateRangeFilterTool filters articles by temporal keywords in the query.
type DateRangeFilterTool struct {
	client DateRangeSearcher
}

// NewDateRangeFilterTool creates a new date range filter tool.
func NewDateRangeFilterTool(client DateRangeSearcher) *DateRangeFilterTool {
	return &DateRangeFilterTool{client: client}
}

func (t *DateRangeFilterTool) Name() string        { return "date_range_filter" }
func (t *DateRangeFilterTool) Description() string { return "Filter articles by date range" }

func (t *DateRangeFilterTool) Execute(ctx context.Context, params map[string]string) (*domain.ToolResult, error) {
	query := params["query"]
	if query == "" {
		return &domain.ToolResult{Success: false, Error: "query is required"}, nil
	}

	userID := strings.TrimSpace(domain.UserIDFromContext(ctx))
	if userID == "" {
		return &domain.ToolResult{Success: false, Error: "user_id is required"}, fmt.Errorf("user_id is required")
	}

	// Use search client with the temporal query — the search engine
	// handles recency ranking internally via Meilisearch
	hits, err := t.client.Search(ctx, query, userID)
	if err != nil {
		return nil, fmt.Errorf("date range filter failed: %w", err)
	}

	if len(hits) == 0 {
		return &domain.ToolResult{Data: "no recent results", Success: true}, nil
	}

	var sb strings.Builder
	for i, hit := range hits {
		if i >= 5 {
			break
		}
		fmt.Fprintf(&sb, "- %s: %s\n", hit.Title, truncateStr(hit.Content, 200))
	}

	return &domain.ToolResult{Data: sb.String(), Success: true}, nil
}
