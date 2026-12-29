package tools_test

import (
	"context"
	"testing"
	"time"

	"rag-orchestrator/internal/adapter/tools"
	"rag-orchestrator/internal/domain"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// --- TagSearchTool ---

type mockSearchClient struct {
	hits       []domain.SearchHit
	err        error
	lastUserID string
	called     bool
	period     *domain.Period
}

func (m *mockSearchClient) SearchPeriod(_ context.Context, _ string, period domain.Period, _ int, userID string) ([]domain.BM25SearchResult, error) {
	m.period = &period
	m.lastUserID = userID
	return []domain.BM25SearchResult{{ArticleID: "2", Title: "In the period", Content: "Body"}}, m.err
}

func (m *mockSearchClient) Search(_ context.Context, _, userID string) ([]domain.SearchHit, error) {
	m.called = true
	m.lastUserID = userID
	return m.hits, m.err
}

func TestTagSearchTool_Name(t *testing.T) {
	tool := tools.NewTagSearchTool(&mockSearchClient{})
	assert.Equal(t, "tag_search", tool.Name())
}

func TestTagSearchTool_Execute_Success(t *testing.T) {
	client := &mockSearchClient{
		hits: []domain.SearchHit{
			{ID: "1", Title: "Article about Rust", Content: "Rust content"},
			{ID: "2", Title: "Article about Go", Content: "Go content"},
		},
	}
	tool := tools.NewTagSearchTool(client)
	ctx := domain.WithUserID(context.Background(), "00000000-0000-0000-0000-000000000001")

	result, err := tool.Execute(ctx, map[string]string{"query": "Rust"})
	require.NoError(t, err)
	assert.True(t, result.Success)
	assert.Contains(t, result.Data, "Rust")
}

func TestTagSearchTool_Execute_Empty(t *testing.T) {
	client := &mockSearchClient{hits: nil}
	tool := tools.NewTagSearchTool(client)
	ctx := domain.WithUserID(context.Background(), "00000000-0000-0000-0000-000000000001")

	result, err := tool.Execute(ctx, map[string]string{"query": "nonexistent"})
	require.NoError(t, err)
	assert.True(t, result.Success)
	assert.Equal(t, "no results", result.Data)
}

func TestTagSearchTool_Execute_PrefersContextUserIDOverParams(t *testing.T) {
	client := &mockSearchClient{
		hits: []domain.SearchHit{{ID: "1", Title: "Owned", Content: "Owned content"}},
	}
	tool := tools.NewTagSearchTool(client)
	ctx := domain.WithUserID(context.Background(), "authenticated-user")

	result, err := tool.Execute(ctx, map[string]string{
		"query":   "Rust",
		"user_id": "forged-victim-user",
	})
	require.NoError(t, err)
	assert.True(t, result.Success)
	assert.Equal(t, "authenticated-user", client.lastUserID)
}

func TestTagSearchTool_Execute_RejectsParamsOnlyUserID(t *testing.T) {
	client := &mockSearchClient{
		hits: []domain.SearchHit{{ID: "1", Title: "Victim", Content: "Victim content"}},
	}
	tool := tools.NewTagSearchTool(client)

	result, err := tool.Execute(context.Background(), map[string]string{
		"query":   "Rust",
		"user_id": "forged-victim-user",
	})
	require.Error(t, err)
	if result != nil {
		assert.False(t, result.Success)
	}
	assert.False(t, client.called)
}

// --- DateRangeFilterTool ---

func TestDateRangeFilterTool_Name(t *testing.T) {
	tool := tools.NewDateRangeFilterTool(&mockSearchClient{})
	assert.Equal(t, "date_range_filter", tool.Name())
}

func TestDateRangeFilterTool_Execute(t *testing.T) {
	client := &mockSearchClient{
		hits: []domain.SearchHit{
			{ID: "1", Title: "Recent news", Content: "Today's article"},
		},
	}
	tool := tools.NewDateRangeFilterTool(client)
	ctx := domain.WithUserID(context.Background(), "00000000-0000-0000-0000-000000000001")

	result, err := tool.Execute(ctx, map[string]string{"query": "最近のAIニュース"})
	require.NoError(t, err)
	assert.True(t, result.Success)
}

func TestDateRangeFilterTool_Execute_SearchesOnlyThePeriod(t *testing.T) {
	client := &mockSearchClient{hits: []domain.SearchHit{{ID: "1", Title: "Any time", Content: "Body"}}}
	ctx := domain.WithUserID(context.Background(), "authenticated-user")

	result, err := tools.NewDateRangeFilterTool(client).Execute(ctx, map[string]string{
		"query":          "先週のAIニュース",
		"published_from": "2026-12-07T00:00:00+09:00",
		"published_to":   "2026-12-14T00:00:00+09:00",
	})
	require.NoError(t, err)
	assert.Contains(t, result.Data, "In the period")
	assert.NotContains(t, result.Data, "Any time")
	require.NotNil(t, client.period)
	assert.Equal(t, 7*24*time.Hour, client.period.To.Sub(client.period.From))
	assert.Equal(t, "authenticated-user", client.lastUserID)
}

func TestDateRangeFilterTool_Execute_PrefersContextUserIDOverParams(t *testing.T) {
	client := &mockSearchClient{
		hits: []domain.SearchHit{{ID: "1", Title: "Recent news", Content: "Today's article"}},
	}
	tool := tools.NewDateRangeFilterTool(client)
	ctx := domain.WithUserID(context.Background(), "authenticated-user")

	result, err := tool.Execute(ctx, map[string]string{
		"query":   "最近のAIニュース",
		"user_id": "forged-victim-user",
	})
	require.NoError(t, err)
	assert.True(t, result.Success)
	assert.Equal(t, "authenticated-user", client.lastUserID)
}

func TestDateRangeFilterTool_Execute_RejectsParamsOnlyUserID(t *testing.T) {
	client := &mockSearchClient{
		hits: []domain.SearchHit{{ID: "1", Title: "Recent news", Content: "Today's article"}},
	}
	tool := tools.NewDateRangeFilterTool(client)

	result, err := tool.Execute(context.Background(), map[string]string{
		"query":   "最近のAIニュース",
		"user_id": "forged-victim-user",
	})
	require.Error(t, err)
	if result != nil {
		assert.False(t, result.Success)
	}
	assert.False(t, client.called)
}

// --- RelatedArticlesTool ---

func TestRelatedArticlesTool_Execute_PrefersContextUserIDOverParams(t *testing.T) {
	client := &mockSearchClient{
		hits: []domain.SearchHit{{ID: "1", Title: "Related article", Content: "Body"}},
	}
	tool := tools.NewRelatedArticlesTool(client)
	ctx := domain.WithUserID(context.Background(), "authenticated-user")

	result, err := tool.Execute(ctx, map[string]string{
		"query":   "AI",
		"user_id": "forged-victim-user",
	})
	require.NoError(t, err)
	assert.True(t, result.Success)
	assert.Equal(t, "authenticated-user", client.lastUserID)
}

func TestRelatedArticlesTool_Execute_RejectsParamsOnlyUserID(t *testing.T) {
	client := &mockSearchClient{
		hits: []domain.SearchHit{{ID: "1", Title: "Related article", Content: "Body"}},
	}
	tool := tools.NewRelatedArticlesTool(client)

	result, err := tool.Execute(context.Background(), map[string]string{
		"query":   "AI",
		"user_id": "forged-victim-user",
	})
	require.Error(t, err)
	if result != nil {
		assert.False(t, result.Success)
	}
	assert.False(t, client.called)
}

func TestSearchTools_SayWhenNothingWasFound(t *testing.T) {
	ctx := domain.WithUserID(context.Background(), "authenticated-user")
	found := []domain.SearchHit{{ID: "1", Title: "T", Content: "Body"}}

	for name, build := range map[string]func(*mockSearchClient) domain.Tool{
		"tag_search":        func(c *mockSearchClient) domain.Tool { return tools.NewTagSearchTool(c) },
		"date_range_filter": func(c *mockSearchClient) domain.Tool { return tools.NewDateRangeFilterTool(c) },
		"related_articles":  func(c *mockSearchClient) domain.Tool { return tools.NewRelatedArticlesTool(c) },
	} {
		empty, err := build(&mockSearchClient{}).Execute(ctx, map[string]string{"query": "AI"})
		require.NoError(t, err, name)
		assert.True(t, empty.NothingFound, name)

		some, err := build(&mockSearchClient{hits: found}).Execute(ctx, map[string]string{"query": "AI"})
		require.NoError(t, err, name)
		assert.False(t, some.NothingFound, name)
	}
}
