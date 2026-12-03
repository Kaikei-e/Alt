package usecase_test

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"testing"

	"rag-orchestrator/internal/domain"
	"rag-orchestrator/internal/usecase"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

type capturedBudgetWarnHandler struct {
	mu      sync.Mutex
	records []slog.Record
}

func (h *capturedBudgetWarnHandler) Enabled(_ context.Context, _ slog.Level) bool { return true }

func (h *capturedBudgetWarnHandler) Handle(_ context.Context, r slog.Record) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.records = append(h.records, r.Clone())
	return nil
}

func (h *capturedBudgetWarnHandler) WithAttrs(_ []slog.Attr) slog.Handler { return h }
func (h *capturedBudgetWarnHandler) WithGroup(_ string) slog.Handler      { return h }

func (h *capturedBudgetWarnHandler) hasWarnMessage(msg string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, r := range h.records {
		if r.Level == slog.LevelWarn && r.Message == msg {
			return true
		}
	}
	return false
}

type chatCallRecord struct {
	messages  []domain.Message
	maxTokens int
}

type recordingBudgetLLM struct {
	mu        sync.Mutex
	responses []string
	calls     []chatCallRecord
}

func (r *recordingBudgetLLM) Version() string { return "recording-budget-llm" }

func (r *recordingBudgetLLM) Generate(_ context.Context, _ string, _ int) (*domain.LLMResponse, error) {
	panic("unexpected Generate call")
}

func (r *recordingBudgetLLM) GenerateStream(_ context.Context, _ string, _ int) (<-chan domain.LLMStreamChunk, <-chan error, error) {
	panic("unexpected GenerateStream call")
}

func (r *recordingBudgetLLM) ChatStream(_ context.Context, _ []domain.Message, _ int) (<-chan domain.LLMStreamChunk, <-chan error, error) {
	panic("unexpected ChatStream call")
}

func (r *recordingBudgetLLM) Chat(_ context.Context, messages []domain.Message, maxTokens int) (*domain.LLMResponse, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	copied := make([]domain.Message, len(messages))
	copy(copied, messages)
	idx := len(r.calls)
	r.calls = append(r.calls, chatCallRecord{
		messages:  copied,
		maxTokens: maxTokens,
	})

	respText := answerJSON("回答です。[1]")
	if idx < len(r.responses) {
		respText = r.responses[idx]
	} else if len(r.responses) > 0 {
		respText = r.responses[len(r.responses)-1]
	}
	return &domain.LLMResponse{Text: respText, Done: true}, nil
}

type multiCallPromptBuilder struct {
	inner usecase.PromptBuilder
	calls []usecase.PromptInput
}

func (b *multiCallPromptBuilder) Build(input usecase.PromptInput) ([]domain.Message, error) {
	b.calls = append(b.calls, input)
	return b.inner.Build(input)
}

func buildNumericTableChunk(idx int) string {
	const row = "| 2026-04-01 | 123456.78 | 987654.32 | +12.34% | 0042 |\n"
	return fmt.Sprintf("CHUNK_MARKER_%02d\n%s", idx, strings.Repeat(row, 10))
}

func buildNumericTableContexts(count int, articleID string) []usecase.ContextItem {
	items := make([]usecase.ContextItem, count)
	for i := range count {
		artID := articleID
		if artID == "" {
			artID = fmt.Sprintf("numeric-article-%d", i+1)
		}
		items[i] = usecase.ContextItem{
			ChunkID:         uuid.New(),
			ChunkOrdinal:    i,
			ChunkText:       buildNumericTableChunk(i),
			URL:             fmt.Sprintf("https://example.com/metrics/%d", i+1),
			Title:           "Quarterly Metrics Table",
			PublishedAt:     "2026-04-01T09:00:00Z",
			Score:           0.95 - float32(i)*0.02,
			ScoreKind:       domain.ScoreKindRerank,
			RerankScore:     0.95 - float32(i)*0.02,
			RerankApplied:   true,
			ArticleID:       artID,
			DocumentVersion: 1,
		}
	}
	return items
}

func assertAllSelectedContextsSurvived(t *testing.T, selected []usecase.PromptContext, sentMessages []domain.Message) {
	t.Helper()
	require.NotEmpty(t, selected, "at least one context chunk must be selected")
	require.NotEmpty(t, sentMessages, "LLM must receive non-empty messages")

	finalUser := sentMessages[len(sentMessages)-1]
	require.Equal(t, "user", finalUser.Role)

	assert.Equal(t, len(selected), strings.Count(finalUser.Content, "</context>"),
		"BudgetedLLMClient must not drop any upfront-selected <context> blocks")
	for _, pc := range selected {
		firstLine, _, _ := strings.Cut(pc.ChunkText, "\n")
		assert.Contains(t, finalUser.Content, firstLine,
			"selected chunk %q must survive intact in the final user message sent to the LLM", firstLine)
	}
}

func TestNewAnswerWithRAGUsecase_RequiresPromptBudget(t *testing.T) {
	mockRetrieve := new(mockRetrieveContextUsecase)
	mockLLM := new(mockLLMClient)
	builder := usecase.NewXMLPromptBuilder()
	validator := usecase.NewOutputValidator(0)
	logger := slog.New(slog.DiscardHandler)

	t.Run("panics_when_WithPromptBudget_omitted", func(t *testing.T) {
		assert.Panics(t, func() {
			usecase.NewAnswerWithRAGUsecase(
				mockRetrieve, builder, mockLLM, validator,
				10, 512, 6000, "alpha-v2", "ja", logger,
			)
		}, "unwired WithPromptBudget must panic at construction instead of silently disabling the hard budget")
	})

	t.Run("panics_when_ContextWindow_is_zero", func(t *testing.T) {
		assert.Panics(t, func() {
			usecase.NewAnswerWithRAGUsecase(
				mockRetrieve, builder, mockLLM, validator,
				10, 512, 6000, "alpha-v2", "ja", logger,
				usecase.WithPromptBudget(usecase.PromptBudgetConfig{
					ContextWindow:     0,
					DefaultNumPredict: 3072,
				}),
			)
		}, "zero ContextWindow must panic")
	})

	t.Run("panics_when_ContextWindow_is_negative", func(t *testing.T) {
		assert.Panics(t, func() {
			usecase.NewAnswerWithRAGUsecase(
				mockRetrieve, builder, mockLLM, validator,
				10, 512, 6000, "alpha-v2", "ja", logger,
				usecase.WithPromptBudget(usecase.PromptBudgetConfig{
					ContextWindow:     -1024,
					DefaultNumPredict: 3072,
				}),
			)
		}, "negative ContextWindow must panic")
	})
}

func TestUpfrontSelection_ConservativeHardBudgetPreventsWrapperTrimming(t *testing.T) {
	const (
		contextWindow = 3600
		maxTokens     = 512
		softCap       = 6000
	)
	budgetCfg := usecase.PromptBudgetConfig{
		ContextWindow:     contextWindow,
		DefaultNumPredict: maxTokens,
	}

	history := []domain.Message{
		{Role: "user", Content: "2026-01-01 から 2026-03-31 の売上推移 123456.78 を確認したい"},
		{Role: "assistant", Content: "前期の数値は | 2026-01 | 111222.33 | でした。"},
	}
	supplementary := []string{
		"| 2026-Q1 | 999888.77 | +15.25% | 0019 |",
	}

	t.Run("legacy_path", func(t *testing.T) {
		contexts := buildNumericTableContexts(8, "")
		mockRetrieve := new(mockRetrieveContextUsecase)
		mockRetrieve.On("Execute", mock.Anything, mock.Anything).Return(&usecase.RetrieveContextOutput{
			Contexts:          contexts,
			SupplementaryInfo: supplementary,
		}, nil)

		warnHandler := &capturedBudgetWarnHandler{}
		innerLLM := &recordingBudgetLLM{}
		budgetedLLM := usecase.NewBudgetedLLMClient(innerLLM, budgetCfg, slog.New(warnHandler))
		promptBuilder := &multiCallPromptBuilder{inner: usecase.NewXMLPromptBuilder()}

		uc := usecase.NewAnswerWithRAGUsecase(
			mockRetrieve, promptBuilder, budgetedLLM, usecase.NewOutputValidator(0),
			10, maxTokens, softCap, "alpha-v2", "ja", slog.New(slog.DiscardHandler),
			usecase.WithPromptBudget(budgetCfg),
		)

		out, err := uc.Execute(context.Background(), usecase.AnswerWithRAGInput{
			Query:               "四半期の数値をまとめて",
			UserID:              testScopeUserID,
			ConversationHistory: history,
			MaxTokens:           maxTokens,
		})
		require.NoError(t, err)
		require.False(t, out.Fallback)
		require.Len(t, promptBuilder.calls, 1)
		require.Len(t, innerLLM.calls, 1)

		selected := promptBuilder.calls[0].Contexts
		assert.Less(t, len(selected), len(contexts),
			"conservative hard budget must shrink digit/markup-heavy chunks below what estimateTokens would admit")
		assert.False(t, warnHandler.hasWarnMessage("prompt_budget_trimmed"),
			"BudgetedLLMClient must not need to trim when upfront selection uses the conservative estimator")
		assertAllSelectedContextsSurvived(t, selected, innerLLM.calls[0].messages)
	})

	t.Run("query_planner_path", func(t *testing.T) {
		contexts := buildNumericTableContexts(8, "")
		mockRetrieve := new(mockRetrieveContextUsecase)
		mockQP := new(mockQueryPlannerPort)
		mockQP.On("PlanQuery", mock.Anything, mock.Anything).Return(&domain.QueryPlan{
			ResolvedQuery:   "四半期の数値まとめ",
			SearchQueries:   []string{"四半期 数値"},
			Intent:          "general",
			RetrievalPolicy: "global_only",
			AnswerFormat:    "summary",
		}, nil)
		mockRetrieve.On("Execute", mock.Anything, mock.Anything).Return(&usecase.RetrieveContextOutput{
			Contexts:          contexts,
			SupplementaryInfo: supplementary,
		}, nil)

		warnHandler := &capturedBudgetWarnHandler{}
		innerLLM := &recordingBudgetLLM{}
		budgetedLLM := usecase.NewBudgetedLLMClient(innerLLM, budgetCfg, slog.New(warnHandler))
		promptBuilder := &multiCallPromptBuilder{inner: usecase.NewXMLPromptBuilder()}

		uc := usecase.NewAnswerWithRAGUsecase(
			mockRetrieve, promptBuilder, budgetedLLM, usecase.NewOutputValidator(0),
			10, maxTokens, softCap, "alpha-v2", "ja", slog.New(slog.DiscardHandler),
			usecase.WithPromptBudget(budgetCfg),
			usecase.WithQueryPlanner(mockQP),
		)

		out, err := uc.Execute(context.Background(), usecase.AnswerWithRAGInput{
			Query:               "四半期の数値をまとめて",
			UserID:              testScopeUserID,
			ConversationHistory: history,
			MaxTokens:           maxTokens,
		})
		require.NoError(t, err)
		require.False(t, out.Fallback)
		require.Len(t, promptBuilder.calls, 1)
		require.Len(t, innerLLM.calls, 1)

		selected := promptBuilder.calls[0].Contexts
		assert.Less(t, len(selected), len(contexts),
			"query-planner path must shrink digit/markup-heavy chunks under conservative hard budget")
		assert.False(t, warnHandler.hasWarnMessage("prompt_budget_trimmed"),
			"BudgetedLLMClient must not emit prompt_budget_trimmed on the query-planner path")
		assertAllSelectedContextsSurvived(t, selected, innerLLM.calls[0].messages)
	})

	t.Run("article_scoped_path_preserves_late_high_relevance_chunk", func(t *testing.T) {
		articleID := uuid.NewString()
		contexts := buildNumericTableContexts(8, articleID)
		// Put the highest-relevance chunk at the very end of document order (ordinal 7).
		// If upfront selection over-admits chunks using estimateTokens, BudgetedLLMClient
		// trims <context> blocks from the tail and drops this late answer chunk (violating ADR-001064).
		for i := range contexts {
			contexts[i].Score = 0.10 + float32(i)*0.02
			contexts[i].RerankScore = contexts[i].Score
		}
		lateIdx := len(contexts) - 1
		contexts[lateIdx].Score = 0.99
		contexts[lateIdx].RerankScore = 0.99
		contexts[lateIdx].ChunkText = "LATE_HIGH_RELEVANCE_MARKER_07\n" + buildNumericTableChunk(lateIdx)

		mockRetrieve := new(mockRetrieveContextUsecase)
		mockQP := new(mockQueryPlannerPort)
		articleStrategy := &mockRetrievalStrategy{name: "article_scoped"}

		mockQP.On("PlanQuery", mock.Anything, mock.Anything).Return(&domain.QueryPlan{
			ResolvedQuery:   "第4四半期の確定値は？",
			SearchQueries:   []string{"Q4 figure"},
			Intent:          "general",
			RetrievalPolicy: "article_only",
			AnswerFormat:    "detail",
		}, nil)
		articleStrategy.On("Retrieve", mock.Anything, mock.Anything, mock.Anything).
			Return(&usecase.RetrieveContextOutput{
				Contexts:          contexts,
				SupplementaryInfo: supplementary,
			}, nil)
		mockRetrieve.On("Execute", mock.Anything, mock.Anything).
			Return(&usecase.RetrieveContextOutput{}, nil)

		warnHandler := &capturedBudgetWarnHandler{}
		innerLLM := &recordingBudgetLLM{}
		budgetedLLM := usecase.NewBudgetedLLMClient(innerLLM, budgetCfg, slog.New(warnHandler))
		promptBuilder := &multiCallPromptBuilder{inner: usecase.NewXMLPromptBuilder()}

		uc := usecase.NewAnswerWithRAGUsecase(
			mockRetrieve, promptBuilder, budgetedLLM, usecase.NewOutputValidator(0),
			10, maxTokens, softCap, "alpha-v2", "ja", slog.New(slog.DiscardHandler),
			usecase.WithArticleContextTokens(softCap),
			usecase.WithPromptBudget(budgetCfg),
			usecase.WithQueryPlanner(mockQP),
			usecase.WithStrategy(usecase.IntentArticleScoped, articleStrategy),
		)

		out, err := uc.Execute(context.Background(), usecase.AnswerWithRAGInput{
			Query:               articleScopedQuery(articleID, "Quarterly Metrics Table", "第4四半期の確定値は？"),
			UserID:              testScopeUserID,
			ConversationHistory: history,
			MaxTokens:           maxTokens,
		})
		require.NoError(t, err)
		require.False(t, out.Fallback)
		require.Len(t, promptBuilder.calls, 1)
		require.Len(t, innerLLM.calls, 1)

		selected := promptBuilder.calls[0].Contexts
		assert.Less(t, len(selected), len(contexts),
			"article-scoped path must shrink digit/markup-heavy chunks under conservative hard budget")
		assert.False(t, warnHandler.hasWarnMessage("prompt_budget_trimmed"),
			"BudgetedLLMClient must not emit prompt_budget_trimmed on the article-scoped path")
		assertAllSelectedContextsSurvived(t, selected, innerLLM.calls[0].messages)

		finalUser := innerLLM.calls[0].messages[len(innerLLM.calls[0].messages)-1]
		assert.Contains(t, finalUser.Content, "LATE_HIGH_RELEVANCE_MARKER_07",
			"late high-relevance article chunk must survive to the LLM instead of being tail-trimmed")
	})

	t.Run("corrective_retry_larger_max_tokens_shrinks_without_wrapper_trimming", func(t *testing.T) {
		const (
			retryContextWindow = 6200
			baseMaxTokens      = 2048
		)
		retryBudgetCfg := usecase.PromptBudgetConfig{
			ContextWindow:     retryContextWindow,
			DefaultNumPredict: baseMaxTokens,
		}
		contexts := buildNumericTableContexts(8, "")
		mockRetrieve := new(mockRetrieveContextUsecase)
		mockRetrieve.On("Execute", mock.Anything, mock.Anything).Return(&usecase.RetrieveContextOutput{
			Contexts: contexts,
		}, nil)

		shortResp := `{"answer":"短い","citations":[{"chunk_id":"1","reason":"short"}],"fallback":false,"reason":""}`
		fullResp := `{"answer":"` + strings.Repeat("世界的な物流混乱は、供給制約、輸送遅延、港湾処理の逼迫が重なって発生しました。背景には需要の急回復と在庫の偏在があり、構造要因として物流網の集中と代替輸送能力の不足が影響しています。", 3) + `","citations":[{"chunk_id":"1","reason":"retry"},{"chunk_id":"1","reason":"detail"}],"fallback":false,"reason":""}`

		warnHandler := &capturedBudgetWarnHandler{}
		innerLLM := &recordingBudgetLLM{
			responses: []string{shortResp, fullResp},
		}
		budgetedLLM := usecase.NewBudgetedLLMClient(innerLLM, retryBudgetCfg, slog.New(warnHandler))
		promptBuilder := &multiCallPromptBuilder{inner: usecase.NewXMLPromptBuilder()}

		uc := usecase.NewAnswerWithRAGUsecase(
			mockRetrieve, promptBuilder, budgetedLLM, usecase.NewOutputValidator(500),
			10, baseMaxTokens, softCap, "alpha-v2", "ja", slog.New(slog.DiscardHandler),
			usecase.WithPromptBudget(retryBudgetCfg),
		)

		out, err := uc.Execute(context.Background(), usecase.AnswerWithRAGInput{
			Query:     "世界的な物流混乱はなぜ起きた？詳しく教えて。",
			UserID:    testScopeUserID,
			MaxTokens: baseMaxTokens,
		})
		require.NoError(t, err)
		require.False(t, out.Fallback)
		require.Len(t, promptBuilder.calls, 2, "expected initial attempt plus one corrective retry")
		require.Len(t, innerLLM.calls, 2, "expected two LLM Chat calls")

		assert.Equal(t, domain.CorrectiveRetryMaxTokens(baseMaxTokens), innerLLM.calls[1].maxTokens,
			"corrective retry must request domain.CorrectiveRetryMaxTokens(baseMaxTokens)")
		assert.Less(t, len(promptBuilder.calls[1].Contexts), len(promptBuilder.calls[0].Contexts),
			"corrective retry's larger maxTokens must shrink upfront selected chunks further")
		assert.False(t, warnHandler.hasWarnMessage("prompt_budget_trimmed"),
			"neither initial attempt nor corrective retry should trigger BudgetedLLMClient trimming")
		assertAllSelectedContextsSurvived(t, promptBuilder.calls[0].Contexts, innerLLM.calls[0].messages)
		assertAllSelectedContextsSurvived(t, promptBuilder.calls[1].Contexts, innerLLM.calls[1].messages)
	})

	t.Run("soft_cap_stays_in_estimateTokens_units_when_window_is_large", func(t *testing.T) {
		// 4 digit/markup-heavy chunks cost ~760 tokens in estimateTokens units but
		// ~2200 tokens in conservative units. With softCap=1200 and a huge window,
		// all 4 chunks must still fit the soft cap.
		contexts := buildNumericTableContexts(4, "")
		mockRetrieve := new(mockRetrieveContextUsecase)
		mockRetrieve.On("Execute", mock.Anything, mock.Anything).Return(&usecase.RetrieveContextOutput{
			Contexts: contexts,
		}, nil)

		innerLLM := &recordingBudgetLLM{}
		promptBuilder := &multiCallPromptBuilder{inner: usecase.NewXMLPromptBuilder()}

		uc := usecase.NewAnswerWithRAGUsecase(
			mockRetrieve, promptBuilder, innerLLM, usecase.NewOutputValidator(0),
			10, 512, 1200, "alpha-v2", "ja", slog.New(slog.DiscardHandler),
			testPromptBudgetOpt(),
		)

		out, err := uc.Execute(context.Background(), usecase.AnswerWithRAGInput{
			Query:     "四半期の数値をまとめて",
			UserID:    testScopeUserID,
			MaxTokens: 512,
		})
		require.NoError(t, err)
		require.False(t, out.Fallback)
		require.Len(t, promptBuilder.calls, 1)
		assert.Len(t, promptBuilder.calls[0].Contexts, len(contexts),
			"soft cap RAG_MAX_PROMPT_TOKENS must stay in estimateTokens units when the hard window budget is ample")
	})

	t.Run("article_context_soft_cap_stays_in_estimateTokens_units_when_window_is_large", func(t *testing.T) {
		// 4 digit/markup-heavy article chunks cost ~512 tokens in estimateTokens units
		// but ~1880 tokens in conservative units. With articleContextTokens=900 and a
		// huge window, all 4 article chunks must still fit the soft article cap.
		articleID := uuid.NewString()
		contexts := buildNumericTableContexts(4, articleID)
		mockRetrieve := new(mockRetrieveContextUsecase)
		mockQP := new(mockQueryPlannerPort)
		articleStrategy := &mockRetrievalStrategy{name: "article_scoped"}

		mockQP.On("PlanQuery", mock.Anything, mock.Anything).Return(&domain.QueryPlan{
			ResolvedQuery:   "四半期の数値をまとめて",
			SearchQueries:   []string{"四半期 数値"},
			Intent:          "general",
			RetrievalPolicy: "article_only",
			AnswerFormat:    "detail",
		}, nil)
		articleStrategy.On("Retrieve", mock.Anything, mock.Anything, mock.Anything).
			Return(&usecase.RetrieveContextOutput{Contexts: contexts}, nil)
		mockRetrieve.On("Execute", mock.Anything, mock.Anything).
			Return(&usecase.RetrieveContextOutput{}, nil)

		innerLLM := &recordingBudgetLLM{}
		promptBuilder := &multiCallPromptBuilder{inner: usecase.NewXMLPromptBuilder()}

		uc := usecase.NewAnswerWithRAGUsecase(
			mockRetrieve, promptBuilder, innerLLM, usecase.NewOutputValidator(0),
			10, 512, 6000, "alpha-v2", "ja", slog.New(slog.DiscardHandler),
			usecase.WithArticleContextTokens(900),
			testPromptBudgetOpt(),
			usecase.WithQueryPlanner(mockQP),
			usecase.WithStrategy(usecase.IntentArticleScoped, articleStrategy),
		)

		out, err := uc.Execute(context.Background(), usecase.AnswerWithRAGInput{
			Query:     articleScopedQuery(articleID, "Quarterly Metrics Table", "四半期の数値をまとめて"),
			UserID:    testScopeUserID,
			MaxTokens: 512,
		})
		require.NoError(t, err)
		require.False(t, out.Fallback)
		require.Len(t, promptBuilder.calls, 1)
		assert.Len(t, promptBuilder.calls[0].Contexts, len(contexts),
			"soft cap RAG_ARTICLE_CONTEXT_TOKENS must stay in estimateTokens units when the hard window budget is ample")
	})
}

func TestExecute_CorrectiveRetry_UsesDomainCorrectiveRetryMaxTokens(t *testing.T) {
	cases := []struct {
		name          string
		baseMaxTokens int
	}{
		{name: "default_3072", baseMaxTokens: 3072},
		{name: "small_256", baseMaxTokens: 256},
		{name: "small_floor_100", baseMaxTokens: 100},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			mockRetrieve := new(mockRetrieveContextUsecase)
			mockRetrieve.On("Execute", mock.Anything, mock.Anything).Return(&usecase.RetrieveContextOutput{
				Contexts: []usecase.ContextItem{
					{
						ChunkID:         uuid.New(),
						ChunkText:       "供給制約と輸送遅延が物流混乱を引き起こした。",
						Title:           "物流レポート",
						URL:             "https://example.com/logistics",
						PublishedAt:     "2026-04-01T09:00:00Z",
						Score:           0.9,
						DocumentVersion: 1,
					},
				},
			}, nil)

			shortResp := `{"answer":"短い","citations":[{"chunk_id":"1","reason":"short"}],"fallback":false,"reason":""}`
			fullResp := `{"answer":"` + strings.Repeat("世界的な物流混乱は、供給制約、輸送遅延、港湾処理の逼迫が重なって発生しました。背景には需要の急回復と在庫の偏在があり、構造要因として物流網の集中と代替輸送能力の不足が影響しています。", 3) + `","citations":[{"chunk_id":"1","reason":"retry"},{"chunk_id":"1","reason":"detail"}],"fallback":false,"reason":""}`

			innerLLM := &recordingBudgetLLM{
				responses: []string{shortResp, fullResp},
			}

			uc := usecase.NewAnswerWithRAGUsecase(
				mockRetrieve, usecase.NewXMLPromptBuilder(), innerLLM, usecase.NewOutputValidator(500),
				10, tc.baseMaxTokens, 6000, "alpha-v2", "ja", slog.New(slog.DiscardHandler),
				testPromptBudgetOpt(),
			)

			out, err := uc.Execute(context.Background(), usecase.AnswerWithRAGInput{
				Query:     "世界的な物流混乱はなぜ起きた？詳しく教えて。",
				UserID:    testScopeUserID,
				MaxTokens: tc.baseMaxTokens,
			})
			require.NoError(t, err)
			require.False(t, out.Fallback)
			require.Len(t, innerLLM.calls, 2, "expected initial call plus one corrective retry")

			assert.Equal(t, tc.baseMaxTokens, innerLLM.calls[0].maxTokens)
			assert.Equal(t, domain.CorrectiveRetryMaxTokens(tc.baseMaxTokens), innerLLM.calls[1].maxTokens,
				"corrective retry must derive its output limit from domain.CorrectiveRetryMaxTokens")
		})
	}
}
