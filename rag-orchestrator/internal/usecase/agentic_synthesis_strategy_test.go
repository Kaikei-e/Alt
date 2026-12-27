package usecase

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"testing"
	"testing/synctest"
	"time"

	"rag-orchestrator/internal/domain"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type mockToolCaller struct {
	responses []*domain.LLMResponse
	calls     int
}

func (m *mockToolCaller) ChatWithTools(ctx context.Context, messages []domain.Message, tools []domain.ToolDefinition, maxTokens int) (*domain.LLMResponse, error) {
	if m.calls >= len(m.responses) {
		return &domain.LLMResponse{Text: "", Done: true}, nil
	}
	resp := m.responses[m.calls]
	m.calls++
	return resp, nil
}

func TestAgenticSynthesisStrategy_UsesToolCalls(t *testing.T) {
	retrieve := &mockRetrieveUsecase{
		output: &RetrieveContextOutput{
			Contexts: []ContextItem{
				{ChunkID: uuid.New(), ChunkText: "Base context", Title: "Base", Score: 0.8},
			},
		},
	}
	tagTool := &mockTool{name: "tag_search", result: &domain.ToolResult{Data: "tag result", Success: true}}
	dispatcher := NewToolDispatcher(map[string]domain.Tool{
		"tag_search": tagTool,
	}, nil)
	planner := NewToolPlanner(&mockPlannerLLM{response: `{"steps":[{"tool_name":"tag_search","params":{"query":"test"}}]}`}, []domain.ToolDescriptor{
		{Name: "tag_search", Description: "Search tags"},
	}, nil)
	llm := &mockToolCaller{
		responses: []*domain.LLMResponse{
			{
				Text: "",
				ToolCalls: []domain.ToolCall{
					{Function: domain.ToolCallFunction{Name: "tag_search", Arguments: map[string]any{"query": "test"}}},
				},
				Done: true,
			},
			{
				Text: "tool loop complete",
				Done: true,
			},
		},
	}

	strategy := NewAgenticSynthesisStrategy(planner, dispatcher, retrieve, llm, nil)

	output, err := strategy.Retrieve(context.Background(), RetrieveContextInput{Query: "test"}, QueryIntent{
		IntentType:   IntentSynthesis,
		UserQuestion: "test",
	})
	require.NoError(t, err)
	require.NotNil(t, output)
	assert.Contains(t, output.SupplementaryInfo, "tag result")
	assert.Contains(t, output.ToolsUsed, "tag_search")
	assert.GreaterOrEqual(t, llm.calls, 2)
}

func TestAgenticSynthesisStrategy_DeduplicatesRepeatedToolCalls(t *testing.T) {
	retrieve := &mockRetrieveUsecase{
		output: &RetrieveContextOutput{
			Contexts: []ContextItem{
				{ChunkID: uuid.New(), ChunkText: "Base context", Title: "Base", Score: 0.8},
			},
		},
	}
	tagTool := &mockTool{name: "tag_search", result: &domain.ToolResult{Data: "tag result", Success: true}}
	dispatcher := NewToolDispatcher(map[string]domain.Tool{
		"tag_search": tagTool,
	}, nil)
	planner := NewToolPlanner(&mockPlannerLLM{response: `{"steps":[{"tool_name":"tag_search","params":{"query":"test"}}]}`}, []domain.ToolDescriptor{
		{Name: "tag_search", Description: "Search tags"},
	}, nil)
	llm := &mockToolCaller{
		responses: []*domain.LLMResponse{
			{
				ToolCalls: []domain.ToolCall{
					{Function: domain.ToolCallFunction{Name: "tag_search", Arguments: map[string]any{"query": "test"}}},
				},
				Done: true,
			},
			{
				ToolCalls: []domain.ToolCall{
					{Function: domain.ToolCallFunction{Name: "tag_search", Arguments: map[string]any{"query": "test"}}},
				},
				Done: true,
			},
		},
	}

	strategy := NewAgenticSynthesisStrategy(planner, dispatcher, retrieve, llm, nil)
	output, err := strategy.Retrieve(context.Background(), RetrieveContextInput{Query: "test"}, QueryIntent{
		IntentType:   IntentSynthesis,
		UserQuestion: "test",
	})
	require.NoError(t, err)
	require.NotNil(t, output)
	assert.Len(t, output.ToolsUsed, 1)
	assert.Len(t, output.SupplementaryInfo, 1)
}

// agentTurns answers each tool-calling turn from a script and keeps the
// messages it was sent.
type agentTurns struct {
	responses []*domain.LLMResponse
	took      time.Duration
	sent      [][]domain.Message
}

func (a *agentTurns) ChatWithTools(ctx context.Context, messages []domain.Message, _ []domain.ToolDefinition, _ int) (*domain.LLMResponse, error) {
	a.sent = append(a.sent, append([]domain.Message(nil), messages...))
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-time.After(a.took):
	}
	if len(a.sent) > len(a.responses) {
		return &domain.LLMResponse{Done: true}, nil
	}
	return a.responses[len(a.sent)-1], nil
}

func callTool(name, query string) domain.ToolCall {
	return domain.ToolCall{Function: domain.ToolCallFunction{Name: name, Arguments: map[string]any{"query": query}}}
}

// synthesizeWithAgent runs the strategy with a planner that plans no tools, so
// every supplementary item comes from the agent loop.
func synthesizeWithAgent(t *testing.T, agent *agentTurns, tools ...*mockTool) *RetrieveContextOutput {
	t.Helper()
	toolMap := make(map[string]domain.Tool, len(tools))
	for _, tool := range tools {
		toolMap[tool.name] = tool
	}
	retrieve := &mockRetrieveUsecase{output: &RetrieveContextOutput{
		Contexts: []ContextItem{{ChunkID: uuid.New(), ChunkText: "Base context", Title: "Base", Score: 0.8}},
	}}
	planner := NewToolPlanner(&mockPlannerLLM{response: `{"steps":[]}`}, nil, nil)
	strategy := NewAgenticSynthesisStrategy(planner, NewToolDispatcher(toolMap, slog.Default()), retrieve, agent, nil)

	output, err := strategy.Retrieve(context.Background(), RetrieveContextInput{Query: "test"}, QueryIntent{
		IntentType:   IntentSynthesis,
		UserQuestion: "test",
	})
	require.NoError(t, err)
	require.NotNil(t, output)
	return output
}

func TestAgenticSynthesisStrategy_ModelNotesAreNotEvidence(t *testing.T) {
	tool := &mockTool{name: "tag_search", result: &domain.ToolResult{Data: "tag result", Success: true}}

	t.Run("without a tool call", func(t *testing.T) {
		output := synthesizeWithAgent(t, &agentTurns{responses: []*domain.LLMResponse{
			{Text: "Prices rose 40% last year.", Done: true},
		}}, tool)

		assert.Empty(t, output.SupplementaryInfo)
	})

	t.Run("after a tool call", func(t *testing.T) {
		output := synthesizeWithAgent(t, &agentTurns{responses: []*domain.LLMResponse{
			{ToolCalls: []domain.ToolCall{callTool("tag_search", "prices")}, Done: true},
			{Text: "Prices rose 40% last year.", Done: true},
		}}, tool)

		assert.Equal(t, []string{"tag result"}, output.SupplementaryInfo)
	})
}

func TestAgenticSynthesisStrategy_AllTurnsShareOneTimeLimit(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		tool := &mockTool{name: "tag_search", result: &domain.ToolResult{NothingFound: true, Data: "no results", Success: true}}
		slow := &agentTurns{took: 45 * time.Second, responses: []*domain.LLMResponse{
			{ToolCalls: []domain.ToolCall{callTool("tag_search", "first")}, Done: true},
			{ToolCalls: []domain.ToolCall{callTool("tag_search", "second")}, Done: true},
			{ToolCalls: []domain.ToolCall{callTool("tag_search", "third")}, Done: true},
		}}

		start := time.Now()
		output := synthesizeWithAgent(t, slow, tool)

		assert.LessOrEqual(t, time.Since(start), time.Minute)
		assert.True(t, output.AgenticDegraded)
		assert.Len(t, output.Contexts, 1)
	})
}

func TestAgenticSynthesisStrategy_AnswersEveryToolCallItKeeps(t *testing.T) {
	agent := &agentTurns{responses: []*domain.LLMResponse{
		{ToolCalls: []domain.ToolCall{
			callTool("tag_search", "prices"),
			callTool("tag_search", "prices"),
			callTool("related_articles", "prices"),
		}, Done: true},
	}}

	output := synthesizeWithAgent(t, agent,
		&mockTool{name: "tag_search", result: &domain.ToolResult{Data: "tag result", Success: true}},
		&mockTool{name: "related_articles", err: errors.New("search-indexer refused the connection")},
	)

	require.Len(t, agent.sent, 2)
	calls, replies := 0, map[string]string{}
	for _, msg := range agent.sent[1] {
		calls += len(msg.ToolCalls)
		if msg.Role == "tool" {
			replies[msg.Name] = msg.Content
		}
	}
	assert.Equal(t, 2, calls, "the repeated call is not shown to the model as made")
	assert.Equal(t, "tag result", replies["tag_search"])
	assert.NotEmpty(t, replies["related_articles"], "the model has to learn that the tool failed")
	assert.NotContains(t, replies["related_articles"], "search-indexer")
	assert.Equal(t, []string{"tag result"}, output.SupplementaryInfo)
}

func TestAgenticSynthesisStrategy_LeavesRoomForArticles(t *testing.T) {
	results := 0
	tool := &mockTool{name: "tag_search"}
	tool.onExecute = func() {
		results++
		tool.result = &domain.ToolResult{Data: fmt.Sprintf("result %d", results), Success: true}
	}
	agent := &agentTurns{responses: []*domain.LLMResponse{
		{ToolCalls: []domain.ToolCall{callTool("tag_search", "first")}, Done: true},
		{ToolCalls: []domain.ToolCall{callTool("tag_search", "second")}, Done: true},
		{ToolCalls: []domain.ToolCall{callTool("tag_search", "third")}, Done: true},
	}}
	retrieve := &mockRetrieveUsecase{output: &RetrieveContextOutput{
		Contexts: []ContextItem{{ChunkID: uuid.New(), ChunkText: "Base context", Title: "Base", Score: 0.8}},
	}}
	planner := NewToolPlanner(&mockPlannerLLM{
		response: `{"steps":[{"tool_name":"tag_search","params":{"query":"planned"}},{"tool_name":"tag_search","params":{"query":"planned too"},"depends_on":[0]}]}`,
	}, []domain.ToolDescriptor{{Name: "tag_search", Description: "Search tags"}}, nil)
	strategy := NewAgenticSynthesisStrategy(planner,
		NewToolDispatcher(map[string]domain.Tool{"tag_search": tool}, slog.Default()), retrieve, agent, nil)

	output, err := strategy.Retrieve(context.Background(), RetrieveContextInput{Query: "test"}, QueryIntent{
		IntentType:   IntentSynthesis,
		UserQuestion: "test",
	})

	require.NoError(t, err)
	assert.Equal(t, []string{"result 1", "result 2", "result 3"}, output.SupplementaryInfo)
	assert.Len(t, agent.sent, 1, "no further model turn once the results are full")
}

func TestSynthesis_ToolThatFoundNothingIsNotEvidence(t *testing.T) {
	nothing := &mockTool{name: "tag_search", result: &domain.ToolResult{Data: "no results", Success: true, NothingFound: true}}

	t.Run("planned tool", func(t *testing.T) {
		planner := NewToolPlanner(&mockPlannerLLM{response: `{"steps":[{"tool_name":"tag_search","params":{"query":"test"}}]}`},
			[]domain.ToolDescriptor{{Name: "tag_search", Description: "Search tags"}}, nil)
		strategy := NewSynthesisStrategy(planner,
			NewToolDispatcher(map[string]domain.Tool{"tag_search": nothing}, slog.Default()),
			&mockRetrieveUsecase{output: &RetrieveContextOutput{}}, nil)

		output, err := strategy.Retrieve(context.Background(), RetrieveContextInput{Query: "test"}, QueryIntent{IntentType: IntentSynthesis})

		require.NoError(t, err)
		assert.Empty(t, output.SupplementaryInfo)
	})

	t.Run("tool the agent called", func(t *testing.T) {
		agent := &agentTurns{responses: []*domain.LLMResponse{
			{ToolCalls: []domain.ToolCall{callTool("tag_search", "prices")}, Done: true},
		}}
		output := synthesizeWithAgent(t, agent, nothing)

		assert.Empty(t, output.SupplementaryInfo)
		require.Len(t, agent.sent, 2)
		last := agent.sent[1][len(agent.sent[1])-1]
		assert.Equal(t, "no results", last.Content, "the model still learns that nothing was found")
	})
}
