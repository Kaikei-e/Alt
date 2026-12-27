package tools

import (
	"context"
	"fmt"
	"strings"
	"time"

	"rag-orchestrator/internal/domain"
)

// DateRangeSearcher is the search the date range tool runs on.
type DateRangeSearcher interface {
	domain.SearchClient
	domain.PeriodSearcher
}

// dateRangeLimit is how many articles the tool lists.
const dateRangeLimit = 5

// DateRangeFilterTool lists articles for a temporal question. The dispatcher
// passes the question's period, when it names one, as published_from (inside
// the period) and published_to (outside it), both RFC3339.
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

	var sb strings.Builder
	if params["published_from"] != "" {
		period, err := parsePeriod(params["published_from"], params["published_to"])
		if err != nil {
			return nil, err
		}
		hits, err := t.client.SearchPeriod(ctx, query, period, dateRangeLimit, userID)
		if err != nil {
			return nil, fmt.Errorf("date range filter failed: %w", err)
		}
		for _, hit := range hits {
			fmt.Fprintf(&sb, "- %s: %s\n", hit.Title, truncateStr(hit.Content, 200))
		}
	} else {
		hits, err := t.client.Search(ctx, query, userID)
		if err != nil {
			return nil, fmt.Errorf("date range filter failed: %w", err)
		}
		for _, hit := range hits[:min(len(hits), dateRangeLimit)] {
			fmt.Fprintf(&sb, "- %s: %s\n", hit.Title, truncateStr(hit.Content, 200))
		}
	}

	if sb.Len() == 0 {
		return &domain.ToolResult{Data: "no recent results", Success: true, NothingFound: true}, nil
	}
	return &domain.ToolResult{Data: sb.String(), Success: true}, nil
}

func parsePeriod(from, to string) (domain.Period, error) {
	start, err := time.Parse(time.RFC3339, from)
	if err != nil {
		return domain.Period{}, fmt.Errorf("published_from: %w", err)
	}
	end, err := time.Parse(time.RFC3339, to)
	if err != nil {
		return domain.Period{}, fmt.Errorf("published_to: %w", err)
	}
	return domain.Period{From: start, To: end}, nil
}
