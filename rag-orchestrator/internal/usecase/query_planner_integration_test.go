package usecase_test

import (
	"context"
	"log/slog"
	"strings"
	"testing"
	"time"

	"rag-orchestrator/internal/domain"
	"rag-orchestrator/internal/usecase"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

const testPlannerUserID = "11111111-1111-4111-8111-111111111111"

// mockQueryPlannerPort implements domain.QueryPlannerPort for testing.
type mockQueryPlannerPort struct {
	mock.Mock
}

func (m *mockQueryPlannerPort) PlanQuery(ctx context.Context, input domain.QueryPlannerInput) (*domain.QueryPlan, error) {
	args := m.Called(ctx, input)
	if args.Get(0) == nil {
		return nil, args.Error(1)
	}
	return args.Get(0).(*domain.QueryPlan), args.Error(1)
}

func TestExecute_WithQueryPlanner_UsesResolvedQuery(t *testing.T) {
	mockRetrieve := new(mockRetrieveContextUsecase)
	mockLLM := new(mockLLMClient)
	mockQP := new(mockQueryPlannerPort)
	testLogger := slog.New(slog.DiscardHandler)

	// QueryPlanner returns a plan with resolved_query
	mockQP.On("PlanQuery", mock.Anything, mock.MatchedBy(func(input domain.QueryPlannerInput) bool {
		return strings.Contains(input.Query, "世界的な物流混乱はなぜ起きた？")
	})).Return(&domain.QueryPlan{
		ResolvedQuery:   "世界的な物流混乱が発生した背景と直接的原因",
		SearchQueries:   []string{"物流混乱 原因", "global supply disruption causes"},
		Intent:          "causal_explanation",
		RetrievalPolicy: "global_only",
		AnswerFormat:    "causal_analysis",
		ShouldClarify:   false,
		TopicEntities:   []string{"物流", "供給網"},
	}, nil)

	// Retrieve should be called with the RESOLVED query, not the original
	mockRetrieve.On("Execute", mock.Anything, mock.MatchedBy(func(input usecase.RetrieveContextInput) bool {
		return input.Query == "世界的な物流混乱が発生した背景と直接的原因"
	})).Return(&usecase.RetrieveContextOutput{
		Contexts: []usecase.ContextItem{
			{
				ChunkText: "供給制約と港湾処理の逼迫が輸送停滞を招いた",
				Title:     "Global logistics disruption analysis",
				URL:       "https://example.com/logistics",
				Score:     0.85,
				ChunkID:   uuid.New(),
			},
		},
		ExpandedQueries: []string{"物流混乱 原因", "global supply disruption causes"},
	}, nil)
	mockRetrieve.On("Execute", mock.Anything, mock.Anything).Return(&usecase.RetrieveContextOutput{
		Contexts: []usecase.ContextItem{
			{
				ChunkText: "世界的な物流混乱は供給制約と港湾滞留の組み合わせで悪化した",
				Title:     "Detailed logistics disruption analysis",
				URL:       "https://example.com/logistics-detail",
				Score:     0.92,
				ChunkID:   uuid.New(),
			},
		},
		ExpandedQueries: []string{"物流混乱 原因", "global supply disruption causes"},
	}, nil)

	// LLM Chat returns a valid JSON answer
	mockLLM.On("Chat", mock.Anything, mock.Anything, mock.Anything).Return(&domain.LLMResponse{
		Text: `{"answer":"短い","citations":[{"chunk_id":"1","reason":"短い"}],"fallback":false,"reason":""}`,
	}, nil).Once()
	mockLLM.On("Chat", mock.Anything, mock.Anything, mock.Anything).Return(&domain.LLMResponse{
		Text: `{"answer":"世界的な物流混乱は、供給制約、港湾滞留、輸送網の同期失敗が重なって発生しました。[1]","citations":[{"chunk_id":"1","reason":"供給制約による影響"}],"fallback":false,"reason":""}`,
	}, nil)

	uc := usecase.NewAnswerWithRAGUsecase(
		mockRetrieve,
		usecase.NewXMLPromptBuilder(),
		mockLLM,
		usecase.NewOutputValidator(20),
		7, 512, 6000,
		"v1", "ja",
		testLogger,
		testPromptBudgetOpt(),
		usecase.WithQueryPlanner(mockQP),
	)

	output, err := uc.Execute(context.Background(), usecase.AnswerWithRAGInput{
		Query:  "世界的な物流混乱はなぜ起きた？",
		UserID: testPlannerUserID,
	})

	require.NoError(t, err)
	assert.NotNil(t, output)
	assert.False(t, output.Fallback)
	assert.Contains(t, output.Answer, "供給制約")

	// Verify QueryPlanner was called
	mockQP.AssertCalled(t, "PlanQuery", mock.Anything, mock.Anything)

	// Verify retrieval used resolved query
	mockRetrieve.AssertCalled(t, "Execute", mock.Anything, mock.MatchedBy(func(input usecase.RetrieveContextInput) bool {
		return input.Query == "世界的な物流混乱が発生した背景と直接的原因"
	}))
}

func TestExecute_WithQueryPlanner_PropagatesPlannedIntentToStrategy(t *testing.T) {
	mockRetrieve := new(mockRetrieveContextUsecase)
	mockLLM := new(mockLLMClient)
	mockQP := new(mockQueryPlannerPort)
	mockStrategy := &mockRetrievalStrategy{name: "causal-custom"}
	testLogger := slog.New(slog.DiscardHandler)

	chunkID := uuid.New()
	mockQP.On("PlanQuery", mock.Anything, mock.Anything).Return(&domain.QueryPlan{
		ResolvedQuery:   "世界的な物流混乱が発生した背景と直接的原因",
		SearchQueries:   []string{"物流混乱 原因", "global supply disruption causes"},
		Intent:          "causal_explanation",
		RetrievalPolicy: "global_only",
		AnswerFormat:    "causal_analysis",
	}, nil).Once()

	mockStrategy.On("Retrieve", mock.Anything,
		mock.MatchedBy(func(input usecase.RetrieveContextInput) bool {
			return input.Query == "世界的な物流混乱が発生した背景と直接的原因"
		}),
		mock.MatchedBy(func(intent usecase.QueryIntent) bool {
			return intent.IntentType == usecase.IntentCausalExplanation
		}),
	).Return(&usecase.RetrieveContextOutput{
		Contexts: []usecase.ContextItem{
			{
				ChunkID:   chunkID,
				ChunkText: "供給制約と港湾滞留が連鎖した",
				Title:     "Logistics disruption",
				URL:       "https://example.com/logistics-intent",
				Score:     0.91,
			},
		},
		ExpandedQueries: []string{"物流混乱 原因"},
	}, nil).Once()

	mockLLM.On("Chat", mock.Anything, mock.Anything, mock.Anything).Return(&domain.LLMResponse{
		Text: `{"answer":"供給制約と港湾滞留が重なり、物流混乱が連鎖しました。","citations":[{"chunk_id":"` + chunkID.String() + `","reason":"直接原因"}],"fallback":false,"reason":""}`,
		Done: true,
	}, nil).Once()

	uc := usecase.NewAnswerWithRAGUsecase(
		mockRetrieve,
		usecase.NewXMLPromptBuilder(),
		mockLLM,
		usecase.NewOutputValidator(20),
		7, 512, 6000,
		"v1", "ja",
		testLogger,
		testPromptBudgetOpt(),
		usecase.WithQueryPlanner(mockQP),
		usecase.WithStrategy(usecase.IntentCausalExplanation, mockStrategy),
	)

	output, err := uc.Execute(context.Background(), usecase.AnswerWithRAGInput{
		Query:  "世界的な物流混乱はなぜ起きた？",
		UserID: testPlannerUserID,
	})

	require.NoError(t, err)
	assert.NotNil(t, output)
	assert.False(t, output.Fallback)
	assert.Contains(t, output.Answer, "供給制約")
	mockStrategy.AssertExpectations(t)
}

func TestExecute_WithQueryPlanner_ClarificationSkipsRetrieval(t *testing.T) {
	mockRetrieve := new(mockRetrieveContextUsecase)
	mockLLM := new(mockLLMClient)
	mockQP := new(mockQueryPlannerPort)
	testLogger := slog.New(slog.DiscardHandler)

	mockQP.On("PlanQuery", mock.Anything, mock.Anything).Return(&domain.QueryPlan{
		ResolvedQuery:    "",
		SearchQueries:    nil,
		Intent:           "general",
		RetrievalPolicy:  "no_retrieval",
		AnswerFormat:     "detail",
		ShouldClarify:    true,
		ClarificationMsg: "何を詳しく知りたいですか？",
		TopicEntities:    nil,
	}, nil)

	uc := usecase.NewAnswerWithRAGUsecase(
		mockRetrieve,
		usecase.NewXMLPromptBuilder(),
		mockLLM,
		usecase.NewOutputValidator(100),
		7, 512, 6000,
		"v1", "ja",
		testLogger,
		testPromptBudgetOpt(),
		usecase.WithQueryPlanner(mockQP),
	)

	// Use Stream to test clarification path
	ch := uc.Stream(context.Background(), usecase.AnswerWithRAGInput{
		Query:  "もっと詳しく",
		UserID: testPlannerUserID,
		ConversationHistory: []domain.Message{
			{Role: "user", Content: "AIの動向は？"},
			{Role: "assistant", Content: "LLMが進化しています。"},
		},
	})

	var events []usecase.StreamEvent
	for ev := range ch {
		events = append(events, ev)
	}

	// Should have a clarification event
	hasClarification := false
	for _, ev := range events {
		if ev.Kind == usecase.StreamEventKindClarification {
			hasClarification = true
			clar := ev.Payload.(usecase.StreamClarification)
			assert.Equal(t, "何を詳しく知りたいですか？", clar.Message)
		}
	}
	assert.True(t, hasClarification, "expected clarification event")

	// Retrieve should NOT have been called
	mockRetrieve.AssertNotCalled(t, "Execute", mock.Anything, mock.Anything)
}

// TestExecute_WithQueryPlanner_ClarificationSkipsRetrieval_NonStreaming
// guards against a missing-branch bug: unlike Stream() (verified above),
// the non-streaming Execute() did not check NeedsClarification before
// calling llmClient.Chat, so a ShouldClarify plan (messages=nil) reached
// the LLM client directly.
func TestExecute_WithQueryPlanner_ClarificationSkipsRetrieval_NonStreaming(t *testing.T) {
	mockRetrieve := new(mockRetrieveContextUsecase)
	mockLLM := new(mockLLMClient)
	mockQP := new(mockQueryPlannerPort)
	testLogger := slog.New(slog.DiscardHandler)

	mockQP.On("PlanQuery", mock.Anything, mock.Anything).Return(&domain.QueryPlan{
		ResolvedQuery:    "",
		SearchQueries:    nil,
		Intent:           "general",
		RetrievalPolicy:  "no_retrieval",
		AnswerFormat:     "detail",
		ShouldClarify:    true,
		ClarificationMsg: "何を詳しく知りたいですか？",
		TopicEntities:    nil,
	}, nil)

	uc := usecase.NewAnswerWithRAGUsecase(
		mockRetrieve,
		usecase.NewXMLPromptBuilder(),
		mockLLM,
		usecase.NewOutputValidator(100),
		7, 512, 6000,
		"v1", "ja",
		testLogger,
		testPromptBudgetOpt(),
		usecase.WithQueryPlanner(mockQP),
	)

	output, err := uc.Execute(context.Background(), usecase.AnswerWithRAGInput{
		Query:  "もっと詳しく",
		UserID: testPlannerUserID,
		ConversationHistory: []domain.Message{
			{Role: "user", Content: "AIの動向は？"},
			{Role: "assistant", Content: "LLMが進化しています。"},
		},
	})

	require.NoError(t, err)
	require.NotNil(t, output)
	assert.Equal(t, "何を詳しく知りたいですか？", output.Answer)
	assert.True(t, output.Debug.NeedsClarification)

	// Neither retrieval nor the LLM client should have been reached.
	mockRetrieve.AssertNotCalled(t, "Execute", mock.Anything, mock.Anything)
	mockLLM.AssertNotCalled(t, "Chat", mock.Anything, mock.Anything, mock.Anything)
}

func TestExecute_WithQueryPlanner_NilRetrievalReturnsFallbackInsteadOfPanic(t *testing.T) {
	mockRetrieve := new(mockRetrieveContextUsecase)
	mockLLM := new(mockLLMClient)
	mockQP := new(mockQueryPlannerPort)
	mockStrategy := &mockRetrievalStrategy{name: "causal-custom"}
	testLogger := slog.New(slog.DiscardHandler)

	mockQP.On("PlanQuery", mock.Anything, mock.Anything).Return(&domain.QueryPlan{
		ResolvedQuery:   "物流危機の背景要因",
		SearchQueries:   []string{"物流危機 背景"},
		Intent:          "causal_explanation",
		RetrievalPolicy: "global_only",
		AnswerFormat:    "causal_analysis",
	}, nil).Once()

	mockStrategy.On("Retrieve", mock.Anything, mock.Anything, mock.Anything).
		Return((*usecase.RetrieveContextOutput)(nil), nil).Once()

	uc := usecase.NewAnswerWithRAGUsecase(
		mockRetrieve,
		usecase.NewXMLPromptBuilder(),
		mockLLM,
		usecase.NewOutputValidator(20),
		7, 512, 6000,
		"v1", "ja",
		testLogger,
		testPromptBudgetOpt(),
		usecase.WithQueryPlanner(mockQP),
		usecase.WithStrategy(usecase.IntentCausalExplanation, mockStrategy),
	)

	output, err := uc.Execute(context.Background(), usecase.AnswerWithRAGInput{
		Query:  "物流危機の背景を詳しく教えて",
		UserID: testPlannerUserID,
	})

	require.NoError(t, err)
	assert.NotNil(t, output)
	assert.True(t, output.Fallback)
	assert.Contains(t, output.Reason, "no context returned")
}

type stubTool struct {
	name   string
	result *domain.ToolResult
}

func (t *stubTool) Name() string        { return t.name }
func (t *stubTool) Description() string { return "stub tool" }
func (t *stubTool) Execute(_ context.Context, _ map[string]string) (*domain.ToolResult, error) {
	return t.result, nil
}

func TestExecute_WithQueryPlanner_TemporalIntentDispatchesDateRangeFilterTool(t *testing.T) {
	mockRetrieve := new(mockRetrieveContextUsecase)
	mockLLM := new(mockLLMClient)
	mockQP := new(mockQueryPlannerPort)
	testLogger := slog.New(slog.DiscardHandler)

	chunkID := uuid.New()
	mockQP.On("PlanQuery", mock.Anything, mock.Anything).Return(&domain.QueryPlan{
		ResolvedQuery:   "最近のAIニュースの動向",
		SearchQueries:   []string{"AI ニュース 最新"},
		Intent:          "temporal",
		RetrievalPolicy: "global_only",
		AnswerFormat:    "summary",
	}, nil).Once()

	mockRetrieve.On("Execute", mock.Anything, mock.Anything).Return(&usecase.RetrieveContextOutput{
		Contexts: []usecase.ContextItem{
			{
				ChunkID:   chunkID,
				ChunkText: "直近のAIモデルの発表が続いている。",
				Title:     "Recent AI News",
				URL:       "https://example.com/recent-ai",
				Score:     0.9,
			},
		},
	}, nil).Once()

	mockLLM.On("Chat", mock.Anything, mock.Anything, mock.Anything).Return(&domain.LLMResponse{
		Text: `{"answer":"直近では新しいAIモデルの発表が続いています。[1]","citations":[{"chunk_id":"` + chunkID.String() + `","reason":"最新動向"}],"fallback":false,"reason":""}`,
		Done: true,
	}, nil).Once()

	dateTool := &stubTool{
		name:   "date_range_filter",
		result: &domain.ToolResult{Data: "Recent articles (2026-11)", Success: true},
	}
	dispatcher := usecase.NewToolDispatcher(map[string]domain.Tool{
		"date_range_filter": dateTool,
	}, testLogger)

	uc := usecase.NewAnswerWithRAGUsecase(
		mockRetrieve,
		usecase.NewXMLPromptBuilder(),
		mockLLM,
		usecase.NewOutputValidator(10),
		7, 512, 6000,
		"v1", "ja",
		testLogger,
		testPromptBudgetOpt(),
		usecase.WithQueryPlanner(mockQP),
		usecase.WithToolDispatcher(dispatcher),
	)

	output, err := uc.Execute(context.Background(), usecase.AnswerWithRAGInput{
		Query:  "最近のAIニュースは？",
		UserID: testPlannerUserID,
	})

	require.NoError(t, err)
	require.NotNil(t, output)
	assert.False(t, output.Fallback)
	assert.Contains(t, output.Debug.ToolsUsed, "date_range_filter",
		"planner-classified temporal intent must reach ToolDispatcher so date_range_filter is selected")
}

type argsTool struct {
	name string
	args map[string]string
}

func (t *argsTool) Name() string        { return t.name }
func (t *argsTool) Description() string { return "records its arguments" }
func (t *argsTool) Execute(_ context.Context, args map[string]string) (*domain.ToolResult, error) {
	t.args = args
	return &domain.ToolResult{Data: "ok", Success: true}, nil
}

func TestExecute_WithQueryPlanner_PeriodOfTheQuestionReachesRetrievalAndTheDateTool(t *testing.T) {
	mockRetrieve := new(mockRetrieveContextUsecase)
	mockLLM := new(mockLLMClient)
	mockQP := new(mockQueryPlannerPort)
	// The planner rewrites the period away; the user's own words must decide.
	mockQP.On("PlanQuery", mock.Anything, mock.Anything).Return(&domain.QueryPlan{
		ResolvedQuery: "AIニュースの動向", SearchQueries: []string{"AI ニュース"},
		Intent: "temporal", RetrievalPolicy: "global_only", AnswerFormat: "summary",
	}, nil)
	var got usecase.RetrieveContextInput
	mockRetrieve.On("Execute", mock.Anything, mock.Anything).Run(func(args mock.Arguments) {
		got = args.Get(1).(usecase.RetrieveContextInput)
	}).Return(&usecase.RetrieveContextOutput{Contexts: []usecase.ContextItem{
		{ChunkID: uuid.New(), ChunkText: "先週の発表。", Title: "AI News", Score: 0.9},
	}}, nil)
	mockLLM.On("Chat", mock.Anything, mock.Anything, mock.Anything).Return(&domain.LLMResponse{
		Text: `{"answer":"先週は新しいモデルが発表されました。[1]","citations":[{"chunk_id":"1","reason":"r"}],"fallback":false,"reason":""}`,
		Done: true,
	}, nil)
	dateTool := &argsTool{name: "date_range_filter"}

	uc := usecase.NewAnswerWithRAGUsecase(
		mockRetrieve, usecase.NewXMLPromptBuilder(), mockLLM, usecase.NewOutputValidator(10),
		7, 512, 6000, "v1", "ja", slog.New(slog.DiscardHandler),
		testPromptBudgetOpt(),
		usecase.WithQueryPlanner(mockQP),
		usecase.WithToolDispatcher(usecase.NewToolDispatcher(map[string]domain.Tool{"date_range_filter": dateTool}, nil)),
	)
	_, err := uc.Execute(context.Background(), usecase.AnswerWithRAGInput{Query: "先週のAIニュースは？", UserID: testPlannerUserID})
	require.NoError(t, err)

	require.NotNil(t, got.Period, "the retrieval must know the period")
	assert.Equal(t, 7*24*time.Hour, got.Period.To.Sub(got.Period.From))
	assert.Equal(t, got.Period.From.Format(time.RFC3339), dateTool.args["published_from"])
	assert.Equal(t, got.Period.To.Format(time.RFC3339), dateTool.args["published_to"])
}

func TestExecute_WithQueryPlanner_NoMaterialNeverReachesTheModel(t *testing.T) {
	for name, tc := range map[string]struct {
		policy string
		intent string
		tool   *domain.ToolResult
		answer bool
	}{
		"no_retrieval":                      {policy: "no_retrieval", intent: "general"},
		"tool_only, no tool for the intent": {policy: "tool_only", intent: "general"},
		"tool_only, the tool found nothing": {
			policy: "tool_only", intent: "temporal",
			tool: &domain.ToolResult{Data: "no recent results", Success: true, NothingFound: true},
		},
		"tool_only, the tool found an article": {
			policy: "tool_only", intent: "temporal",
			tool:   &domain.ToolResult{Data: "- New model: released", Success: true},
			answer: true,
		},
	} {
		t.Run(name, func(t *testing.T) {
			mockRetrieve := new(mockRetrieveContextUsecase)
			mockLLM := new(mockLLMClient)
			mockQP := new(mockQueryPlannerPort)
			mockQP.On("PlanQuery", mock.Anything, mock.Anything).Return(&domain.QueryPlan{
				ResolvedQuery: "AIニュースの動向", SearchQueries: []string{"AI ニュース"},
				Intent: tc.intent, RetrievalPolicy: tc.policy, AnswerFormat: "summary",
			}, nil)
			mockLLM.On("Chat", mock.Anything, mock.Anything, mock.Anything).Return(&domain.LLMResponse{
				Text: `{"answer":"新しいモデルが発表されました。","citations":[],"fallback":false,"reason":""}`,
				Done: true,
			}, nil)
			available := map[string]domain.Tool{}
			if tc.tool != nil {
				available["date_range_filter"] = &stubTool{name: "date_range_filter", result: tc.tool}
			}

			uc := usecase.NewAnswerWithRAGUsecase(
				mockRetrieve, usecase.NewXMLPromptBuilder(), mockLLM, usecase.NewOutputValidator(10),
				7, 512, 6000, "v1", "ja", slog.New(slog.DiscardHandler),
				testPromptBudgetOpt(),
				usecase.WithQueryPlanner(mockQP),
				usecase.WithToolDispatcher(usecase.NewToolDispatcher(available, slog.New(slog.DiscardHandler))),
			)
			output, err := uc.Execute(context.Background(), usecase.AnswerWithRAGInput{Query: "AIニュースの動向は？", UserID: testPlannerUserID})
			require.NoError(t, err)

			if tc.answer {
				assert.False(t, output.Fallback, output.Reason)
				mockLLM.AssertCalled(t, "Chat", mock.Anything, mock.Anything, mock.Anything)
				return
			}
			assert.True(t, output.Fallback, "an answer with no material behind it: %s", output.Answer)
			assert.Contains(t, output.Reason, "no context returned")
			mockLLM.AssertNotCalled(t, "Chat", mock.Anything, mock.Anything, mock.Anything)
		})
	}
}
