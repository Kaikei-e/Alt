package rag_augur

import (
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"rag-orchestrator/internal/domain"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func newPlanQueryTestServer(t *testing.T, body string) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, http.MethodPost, r.Method)
		assert.Equal(t, "/api/v1/plan-query", r.URL.Path)
		w.Header().Set("Content-Type", "application/json")
		_, err := w.Write([]byte(body))
		assert.NoError(t, err)
	}))
	t.Cleanup(srv.Close)
	return srv
}

func sampleHistory() []domain.Message {
	return []domain.Message{
		{Role: "user", Content: "Tell me about recent technology trends."},
		{Role: "assistant", Content: "Several frameworks updated their runtimes."},
	}
}

func TestPlanQuery_ClearsShouldClarifyWhenMessageMissing(t *testing.T) {
	// Mirrors the news-creator QueryPlan payload, which omits clarification_msg.
	body := `{"plan":{"resolved_query":"Tell me more","search_queries":["technology trends"],"intent":"general","retrieval_policy":"global_only","answer_format":"detail","should_clarify":true,"topic_entities":[]},"original_query":"Tell me more","model":"m","processing_time_ms":1}`
	srv := newPlanQueryTestServer(t, body)
	client := NewQueryPlannerClient(srv.URL, 5, slog.New(slog.DiscardHandler))

	plan, err := client.PlanQuery(context.Background(), domain.QueryPlannerInput{
		Query:               "Tell me more",
		ConversationHistory: sampleHistory(),
	})
	require.NoError(t, err)
	assert.False(t, plan.ShouldClarify)
	assert.Empty(t, plan.ClarificationMsg)
	assert.Equal(t, "Tell me more", plan.ResolvedQuery)
	assert.NotEmpty(t, plan.SearchQueries)
}

func TestPlanQuery_ClearsShouldClarifyWhenMessageBlank(t *testing.T) {
	body := `{"plan":{"resolved_query":"Tell me more","search_queries":[],"intent":"general","retrieval_policy":"global_only","answer_format":"detail","should_clarify":true,"clarification_msg":"   ","topic_entities":[]},"original_query":"Tell me more","model":"m","processing_time_ms":1}`
	srv := newPlanQueryTestServer(t, body)
	client := NewQueryPlannerClient(srv.URL, 5, slog.New(slog.DiscardHandler))

	plan, err := client.PlanQuery(context.Background(), domain.QueryPlannerInput{
		Query:               "Tell me more",
		ConversationHistory: sampleHistory(),
	})
	require.NoError(t, err)
	assert.False(t, plan.ShouldClarify)
	assert.Empty(t, plan.ClarificationMsg)
	assert.Equal(t, []string{"Tell me more"}, plan.SearchQueries)
}

func TestPlanQuery_PreservesShouldClarifyWhenMessagePresent(t *testing.T) {
	body := `{"plan":{"resolved_query":"Tell me more","search_queries":["technology trends"],"intent":"general","retrieval_policy":"no_retrieval","answer_format":"detail","should_clarify":true,"clarification_msg":"Which topic would you like to explore?","topic_entities":[]},"original_query":"Tell me more","model":"m","processing_time_ms":1}`
	srv := newPlanQueryTestServer(t, body)
	client := NewQueryPlannerClient(srv.URL, 5, slog.New(slog.DiscardHandler))

	plan, err := client.PlanQuery(context.Background(), domain.QueryPlannerInput{
		Query:               "Tell me more",
		ConversationHistory: sampleHistory(),
	})
	require.NoError(t, err)
	assert.True(t, plan.ShouldClarify)
	assert.Equal(t, "Which topic would you like to explore?", plan.ClarificationMsg)
}
