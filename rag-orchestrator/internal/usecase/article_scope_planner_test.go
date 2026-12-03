package usecase_test

import (
	"context"
	"log/slog"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"rag-orchestrator/internal/domain"
	"rag-orchestrator/internal/usecase"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

const testScopeUserID = "11111111-1111-4111-8111-111111111111"

// articleScopedQuery reproduces the envelope alt-frontend-sv's AskSheet sends
// for a question asked from an article page.
func articleScopedQuery(articleID, title, question string) string {
	return "Regarding the article: " + title + " [articleId: " + articleID + "]" +
		"\n\nQuestion:\n" + question
}

func answerJSON(text string) string {
	return `{"answer":"` + text + `","citations":[{"chunk_id":"1","reason":"r"}],"fallback":false,"reason":""}`
}

// The query planner's intent vocabulary (domain.QueryPlan.Intent) has no
// article_scoped member, so mapping result.intentType straight off the plan
// meant selectStrategy could never return the article-scoped strategy. The
// article the user is reading was dropped from retrieval on every turn, while
// the debug payload still claimed retrieval_policy=article_only.
func TestBuildPrompt_ArticleScopedSurvivesPlannerIntent(t *testing.T) {
	articleID := uuid.New().String()

	mockRetrieve := new(mockRetrieveContextUsecase)
	mockLLM := new(mockLLMClient)
	mockQP := new(mockQueryPlannerPort)
	articleStrategy := &mockRetrievalStrategy{name: "article_scoped"}
	testLogger := slog.New(slog.DiscardHandler)

	mockQP.On("PlanQuery", mock.Anything, mock.Anything).Return(&domain.QueryPlan{
		ResolvedQuery:   "この記事の要点は何ですか",
		SearchQueries:   []string{"要点"},
		Intent:          "general",
		RetrievalPolicy: "article_only",
		AnswerFormat:    "summary",
	}, nil)

	articleStrategy.On("Retrieve", mock.Anything, mock.Anything, mock.Anything).
		Return(&usecase.RetrieveContextOutput{
			Contexts: []usecase.ContextItem{{
				ChunkText: "記事本文のチャンク。供給網の逼迫について述べている。",
				Title:     "Supply chain report",
				URL:       "https://example.com/a",
				ArticleID: articleID,
				Score:     1.0,
				ChunkID:   uuid.New(),
			}},
		}, nil)
	mockRetrieve.On("Execute", mock.Anything, mock.Anything).
		Return(&usecase.RetrieveContextOutput{}, nil)
	mockLLM.On("Chat", mock.Anything, mock.Anything, mock.Anything).
		Return(&domain.LLMResponse{Text: answerJSON("記事の要点は供給網の逼迫です。[1]")}, nil)

	uc := usecase.NewAnswerWithRAGUsecase(
		mockRetrieve,
		usecase.NewXMLPromptBuilder(),
		mockLLM,
		usecase.NewOutputValidator(5),
		7, 512, 6000,
		"v1", "ja",
		testLogger,
		testPromptBudgetOpt(),
		usecase.WithQueryPlanner(mockQP),
		usecase.WithStrategy(usecase.IntentArticleScoped, articleStrategy),
	)

	out, err := uc.Execute(context.Background(), usecase.AnswerWithRAGInput{
		Query:  articleScopedQuery(articleID, "Supply chain report", "この記事の要点は何ですか"),
		UserID: testScopeUserID,
	})
	require.NoError(t, err)
	require.NotNil(t, out)

	articleStrategy.AssertCalled(t, "Retrieve", mock.Anything, mock.Anything, mock.Anything)
	assert.Equal(t, string(usecase.IntentArticleScoped), out.Debug.IntentType,
		"article scope comes from the request envelope, not from the planner's guess")
	assert.Equal(t, "article_scoped", out.Debug.StrategyUsed)
}

// Even when the strategy that runs is not the article-scoped one, the article
// has to reach retrieval as a candidate. Without this the "article_only"
// policy label sat on top of a completely unscoped global search.
func TestBuildPrompt_ArticleScopedPassesCandidateArticleID(t *testing.T) {
	articleID := uuid.New().String()

	mockRetrieve := new(mockRetrieveContextUsecase)
	mockLLM := new(mockLLMClient)
	mockQP := new(mockQueryPlannerPort)
	articleStrategy := &mockRetrievalStrategy{name: "article_scoped"}
	testLogger := slog.New(slog.DiscardHandler)

	mockQP.On("PlanQuery", mock.Anything, mock.Anything).Return(&domain.QueryPlan{
		ResolvedQuery:   "この記事の背景",
		Intent:          "topic_deep_dive",
		RetrievalPolicy: "global_only",
		AnswerFormat:    "detail",
	}, nil)

	var seen usecase.RetrieveContextInput
	articleStrategy.On("Retrieve", mock.Anything, mock.Anything, mock.Anything).
		Run(func(args mock.Arguments) {
			seen = args.Get(1).(usecase.RetrieveContextInput)
		}).
		Return(&usecase.RetrieveContextOutput{
			Contexts: []usecase.ContextItem{{
				ChunkText: "背景の説明チャンク。",
				Title:     "Supply chain report",
				ArticleID: articleID,
				Score:     1.0,
				ChunkID:   uuid.New(),
			}},
		}, nil)
	mockRetrieve.On("Execute", mock.Anything, mock.Anything).
		Return(&usecase.RetrieveContextOutput{}, nil)
	mockLLM.On("Chat", mock.Anything, mock.Anything, mock.Anything).
		Return(&domain.LLMResponse{Text: answerJSON("背景は供給網の逼迫です。[1]")}, nil)

	uc := usecase.NewAnswerWithRAGUsecase(
		mockRetrieve,
		usecase.NewXMLPromptBuilder(),
		mockLLM,
		usecase.NewOutputValidator(5),
		7, 512, 6000,
		"v1", "ja",
		testLogger,
		testPromptBudgetOpt(),
		usecase.WithQueryPlanner(mockQP),
		usecase.WithStrategy(usecase.IntentArticleScoped, articleStrategy),
	)

	_, err := uc.Execute(context.Background(), usecase.AnswerWithRAGInput{
		Query:  articleScopedQuery(articleID, "Supply chain report", "この記事の背景"),
		UserID: testScopeUserID,
	})
	require.NoError(t, err)

	assert.Contains(t, seen.CandidateArticleIDs, articleID,
		"the article under discussion must be in the candidate set regardless of planner policy")
}

// The legacy path degrades gracefully when the article is not indexed; the
// planner path used to turn the same condition into a hard fallback answer.
func TestBuildPrompt_ArticleScopedNotIndexed_FallsBackToConstrainedGeneral(t *testing.T) {
	articleID := uuid.New().String()

	mockRetrieve := new(mockRetrieveContextUsecase)
	mockLLM := new(mockLLMClient)
	mockQP := new(mockQueryPlannerPort)
	articleStrategy := &mockRetrievalStrategy{name: "article_scoped"}
	testLogger := slog.New(slog.DiscardHandler)

	mockQP.On("PlanQuery", mock.Anything, mock.Anything).Return(&domain.QueryPlan{
		ResolvedQuery:   "この記事の要点",
		Intent:          "general",
		RetrievalPolicy: "article_only",
		AnswerFormat:    "summary",
	}, nil)

	articleStrategy.On("Retrieve", mock.Anything, mock.Anything, mock.Anything).
		Return(nil, usecase.ErrArticleNotIndexed)
	mockRetrieve.On("Execute", mock.Anything, mock.Anything).
		Return(&usecase.RetrieveContextOutput{
			Contexts: []usecase.ContextItem{{
				ChunkText: "一般検索で見つかったチャンク。",
				Title:     "Fallback source",
				ArticleID: articleID,
				Score:     0.6,
				ChunkID:   uuid.New(),
			}},
		}, nil)
	mockLLM.On("Chat", mock.Anything, mock.Anything, mock.Anything).
		Return(&domain.LLMResponse{Text: answerJSON("要点は供給網の逼迫です。[1]")}, nil)

	uc := usecase.NewAnswerWithRAGUsecase(
		mockRetrieve,
		usecase.NewXMLPromptBuilder(),
		mockLLM,
		usecase.NewOutputValidator(5),
		7, 512, 6000,
		"v1", "ja",
		testLogger,
		testPromptBudgetOpt(),
		usecase.WithQueryPlanner(mockQP),
		usecase.WithStrategy(usecase.IntentArticleScoped, articleStrategy),
	)

	out, err := uc.Execute(context.Background(), usecase.AnswerWithRAGInput{
		Query:  articleScopedQuery(articleID, "Supply chain report", "この記事の要点"),
		UserID: testScopeUserID,
	})
	require.NoError(t, err)
	require.NotNil(t, out)
	assert.False(t, out.Fallback, "an unindexed article must degrade to constrained general retrieval, not a fallback answer")
	assert.Equal(t, "article_constrained_fallback", out.Debug.StrategyUsed)
}

type recordingPromptBuilder struct {
	inner usecase.PromptBuilder
	last  usecase.PromptInput
}

func (r *recordingPromptBuilder) Build(input usecase.PromptInput) ([]domain.Message, error) {
	r.last = input
	return r.inner.Build(input)
}

func TestBuildPrompt_ArticleScopedFollowUp_InheritsScopeAndSetsArticleContext(t *testing.T) {
	articleID := uuid.New().String()

	mockRetrieve := new(mockRetrieveContextUsecase)
	mockLLM := new(mockLLMClient)
	mockQP := new(mockQueryPlannerPort)
	articleStrategy := &mockRetrievalStrategy{name: "article_scoped"}
	promptBuilder := &recordingPromptBuilder{inner: usecase.NewXMLPromptBuilder()}
	testLogger := slog.New(slog.DiscardHandler)

	var seenQPInput domain.QueryPlannerInput
	mockQP.On("PlanQuery", mock.Anything, mock.Anything).
		Run(func(args mock.Arguments) {
			seenQPInput = args.Get(1).(domain.QueryPlannerInput)
		}).
		Return(&domain.QueryPlan{
			ResolvedQuery:   "供給網の逼迫が起きた背景は何ですか",
			SearchQueries:   []string{"供給網 背景"},
			Intent:          "general",
			RetrievalPolicy: "article_only",
			AnswerFormat:    "summary",
		}, nil)

	articleStrategy.On("Retrieve", mock.Anything, mock.Anything, mock.Anything).
		Return(&usecase.RetrieveContextOutput{
			Contexts: []usecase.ContextItem{{
				ChunkText: "記事本文のチャンク。供給網の逼迫の背景を説明している。",
				Title:     "Supply chain report",
				URL:       "https://example.com/a",
				ArticleID: articleID,
				Score:     1.0,
				ChunkID:   uuid.New(),
			}},
		}, nil)
	mockRetrieve.On("Execute", mock.Anything, mock.Anything).
		Return(&usecase.RetrieveContextOutput{
			Contexts: []usecase.ContextItem{{
				ChunkText: "一般検索チャンク。",
				Title:     "Other",
				URL:       "https://example.com/other",
				Score:     0.5,
				ChunkID:   uuid.New(),
			}},
		}, nil)
	mockLLM.On("Chat", mock.Anything, mock.Anything, mock.Anything).
		Return(&domain.LLMResponse{Text: answerJSON("供給網の逼迫の背景は需要の急回復です。[1]")}, nil)

	uc := usecase.NewAnswerWithRAGUsecase(
		mockRetrieve,
		promptBuilder,
		mockLLM,
		usecase.NewOutputValidator(5),
		7, 512, 6000,
		"v1", "ja",
		testLogger,
		testPromptBudgetOpt(),
		usecase.WithQueryPlanner(mockQP),
		usecase.WithStrategy(usecase.IntentArticleScoped, articleStrategy),
	)

	out, err := uc.Execute(context.Background(), usecase.AnswerWithRAGInput{
		Query:  "その背景は何ですか",
		UserID: testScopeUserID,
		ConversationHistory: []domain.Message{
			{Role: "user", Content: articleScopedQuery(articleID, "Supply chain report", "この記事の要点は何ですか")},
			{Role: "assistant", Content: "記事の要点は供給網の逼迫です。"},
		},
	})
	require.NoError(t, err)
	require.NotNil(t, out)

	assert.Equal(t, articleID, seenQPInput.ArticleID,
		"follow-up turn must forward the article_id inherited from conversation history to the query planner")
	assert.Equal(t, "Supply chain report", seenQPInput.ArticleTitle)
	articleStrategy.AssertCalled(t, "Retrieve", mock.Anything, mock.Anything, mock.Anything)
	assert.Equal(t, string(usecase.IntentArticleScoped), out.Debug.IntentType)
	assert.Equal(t, "article_scoped", out.Debug.StrategyUsed)
	require.NotNil(t, promptBuilder.last.ArticleContext,
		"PromptInput.ArticleContext must be populated on the query planner path")
	assert.Equal(t, articleID, promptBuilder.last.ArticleContext.ArticleID)
	assert.Equal(t, "Supply chain report", promptBuilder.last.ArticleContext.Title)
}

func extractPromptQuerySection(t *testing.T, userMessage string) string {
	t.Helper()
	const marker = "### Query\n"
	idx := strings.LastIndex(userMessage, marker)
	require.GreaterOrEqual(t, idx, 0, "user message must contain %q section", marker)
	return userMessage[idx+len(marker):]
}

func TestBuildPromptWithQueryPlanner_PreservesVerbatimUserQuestion(t *testing.T) {
	t.Run("article-scoped query keeps verbatim user question instead of resolved query", func(t *testing.T) {
		const (
			articleID     = "40f6e415-0ce1-4506-b598-70e866029920"
			articleTitle  = "Risk of war spreading, Rubio says"
			userQuestion  = "第5条が具体的に何を指しているか教えて。"
			resolvedQuery = "ウクライナ戦争の拡大リスクに関連する国際的な枠組みにおける第5条の定義"
		)

		mockRetrieve := new(mockRetrieveContextUsecase)
		mockLLM := new(mockLLMClient)
		mockQP := new(mockQueryPlannerPort)
		articleStrategy := &mockRetrievalStrategy{name: "article_scoped"}
		testLogger := slog.New(slog.DiscardHandler)

		mockQP.On("PlanQuery", mock.Anything, mock.Anything).Return(&domain.QueryPlan{
			ResolvedQuery:   resolvedQuery,
			SearchQueries:   []string{"Article 5 collective defense"},
			Intent:          "synthesis",
			RetrievalPolicy: "article_only",
			AnswerFormat:    "summary",
		}, nil)

		articleStrategy.On("Retrieve", mock.Anything, mock.Anything, mock.Anything).
			Return(&usecase.RetrieveContextOutput{
				Contexts: []usecase.ContextItem{{
					ChunkText: "Article 5 of the NATO treaty states that an attack on one ally is an attack on all.",
					Title:     articleTitle,
					URL:       "https://example.com/rubio-article",
					ArticleID: articleID,
					Score:     0.95,
					ChunkID:   uuid.New(),
				}},
			}, nil)
		mockRetrieve.On("Execute", mock.Anything, mock.Anything).
			Return(&usecase.RetrieveContextOutput{}, nil)

		var sentMessages []domain.Message
		mockLLM.On("Chat", mock.Anything, mock.Anything, mock.Anything).
			Run(func(args mock.Arguments) {
				sentMessages = args.Get(1).([]domain.Message)
			}).
			Return(&domain.LLMResponse{Text: answerJSON("第5条はNATOの集団防衛条項を指します。[1]")}, nil)

		uc := usecase.NewAnswerWithRAGUsecase(
			mockRetrieve,
			usecase.NewXMLPromptBuilder(),
			mockLLM,
			usecase.NewOutputValidator(5),
			7, 512, 6000,
			"alpha-v2", "ja",
			testLogger,
			testPromptBudgetOpt(),
			usecase.WithQueryPlanner(mockQP),
			usecase.WithStrategy(usecase.IntentArticleScoped, articleStrategy),
		)

		out, err := uc.Execute(context.Background(), usecase.AnswerWithRAGInput{
			Query:  articleScopedQuery(articleID, articleTitle, userQuestion),
			UserID: testScopeUserID,
		})
		require.NoError(t, err)
		require.NotNil(t, out)
		require.NotEmpty(t, sentMessages)

		finalUserMsg := sentMessages[len(sentMessages)-1]
		require.Equal(t, "user", finalUserMsg.Role)

		querySection := extractPromptQuerySection(t, finalUserMsg.Content)
		assert.Contains(t, querySection, userQuestion,
			"### Query must contain the user's verbatim question")
		assert.NotContains(t, finalUserMsg.Content, resolvedQuery,
			"final user message must not contain the planner's resolved query")
	})

	t.Run("non-article query keeps verbatim user question instead of resolved query", func(t *testing.T) {
		const (
			userQuestion  = "なぜ円安が進んだのか？"
			resolvedQuery = "円安進行の要因"
		)

		mockRetrieve := new(mockRetrieveContextUsecase)
		mockLLM := new(mockLLMClient)
		mockQP := new(mockQueryPlannerPort)
		testLogger := slog.New(slog.DiscardHandler)

		mockQP.On("PlanQuery", mock.Anything, mock.Anything).Return(&domain.QueryPlan{
			ResolvedQuery:   resolvedQuery,
			SearchQueries:   []string{"円安 要因", "yen depreciation causes"},
			Intent:          "general",
			RetrievalPolicy: "global_only",
			AnswerFormat:    "summary",
		}, nil)

		mockRetrieve.On("Execute", mock.Anything, mock.Anything).
			Return(&usecase.RetrieveContextOutput{
				Contexts: []usecase.ContextItem{{
					ChunkText: "日米金利差の拡大が円安進行の主因となっている。",
					Title:     "為替市場レポート",
					URL:       "https://example.com/fx",
					ArticleID: uuid.New().String(),
					Score:     0.91,
					ChunkID:   uuid.New(),
				}},
			}, nil)

		var sentMessages []domain.Message
		mockLLM.On("Chat", mock.Anything, mock.Anything, mock.Anything).
			Run(func(args mock.Arguments) {
				sentMessages = args.Get(1).([]domain.Message)
			}).
			Return(&domain.LLMResponse{Text: answerJSON("日米金利差の拡大が円安の主因です。[1]")}, nil)

		uc := usecase.NewAnswerWithRAGUsecase(
			mockRetrieve,
			usecase.NewXMLPromptBuilder(),
			mockLLM,
			usecase.NewOutputValidator(5),
			7, 512, 6000,
			"alpha-v2", "ja",
			testLogger,
			testPromptBudgetOpt(),
			usecase.WithQueryPlanner(mockQP),
		)

		out, err := uc.Execute(context.Background(), usecase.AnswerWithRAGInput{
			Query:  userQuestion,
			UserID: testScopeUserID,
		})
		require.NoError(t, err)
		require.NotNil(t, out)
		require.NotEmpty(t, sentMessages)

		finalUserMsg := sentMessages[len(sentMessages)-1]
		require.Equal(t, "user", finalUserMsg.Role)

		querySection := extractPromptQuerySection(t, finalUserMsg.Content)
		assert.Contains(t, querySection, userQuestion,
			"### Query must contain the user's verbatim question for non-article queries too")
		assert.NotContains(t, querySection, resolvedQuery,
			"### Query must not substitute the planner's resolved query for the user's question")
	})
}

func TestArticleScoped_DirectJapaneseAnswerEndingWithCitation_DoesNotRetry(t *testing.T) {
	const (
		articleID     = "40f6e415-0ce1-4506-b598-70e866029920"
		articleTitle  = "Risk of war spreading, Rubio says"
		userQuestion  = "第5条が具体的に何を指しているか教えて。"
		resolvedQuery = "ウクライナ戦争の拡大リスクに関連する国際的な枠組みにおける第5条の定義"
	)

	// ~250-rune direct Japanese answer with 2 valid citations, ending in "。[2]".
	directAnswer := "記事における第5条は、北大西洋条約機構（NATO）の集団防衛条項を具体的に指しています[1]。" +
		"この条項では、加盟国のいずれか一国に対する武力攻撃を全加盟国への攻撃とみなすと定められており、同盟国が共同で対処する義務の根拠となっています[1]。" +
		"記事中でルビオ氏は、ウクライナ情勢をめぐる紛争が周辺地域へ波及した場合にこの第5条の発動リスクが現実味を帯びる点に言及し、抑止と外交的対応の重要性を強調しています。" +
		"このように第5条は、加盟国間の相互防衛の枠組みを具体的に規定する中核的な条文を指しています。[2]"
	answerRunes := utf8.RuneCountInString(directAnswer)
	require.GreaterOrEqual(t, answerRunes, 200)
	require.LessOrEqual(t, answerRunes, 300)
	require.True(t, strings.HasSuffix(directAnswer, "。[2]"))

	responseJSON := `{"answer":"` + directAnswer + `","citations":[{"chunk_id":"1","reason":"第5条の定義"},{"chunk_id":"2","reason":"記事中の文脈"}],"fallback":false,"reason":""}`

	setupUsecase := func(t *testing.T) (*mockLLMClient, usecase.AnswerWithRAGUsecase) {
		t.Helper()
		mockRetrieve := new(mockRetrieveContextUsecase)
		mockLLM := new(mockLLMClient)
		mockQP := new(mockQueryPlannerPort)
		articleStrategy := &mockRetrievalStrategy{name: "article_scoped"}

		mockQP.On("PlanQuery", mock.Anything, mock.Anything).Return(&domain.QueryPlan{
			ResolvedQuery:   resolvedQuery,
			SearchQueries:   []string{"Article 5 NATO"},
			Intent:          "synthesis",
			RetrievalPolicy: "article_only",
			AnswerFormat:    "summary",
		}, nil)

		articleStrategy.On("Retrieve", mock.Anything, mock.Anything, mock.Anything).
			Return(&usecase.RetrieveContextOutput{
				Contexts: []usecase.ContextItem{
					{
						ChunkText: "NATO Article 5 enshrines collective defense: an attack on one ally is an attack on all.",
						Title:     articleTitle,
						URL:       "https://example.com/rubio-article",
						ArticleID: articleID,
						Score:     0.96,
						ChunkID:   uuid.New(),
					},
					{
						ChunkText: "Rubio warned that wider escalation could test mutual defense commitments under Article 5.",
						Title:     articleTitle,
						URL:       "https://example.com/rubio-article",
						ArticleID: articleID,
						Score:     0.92,
						ChunkID:   uuid.New(),
					},
				},
			}, nil)
		mockRetrieve.On("Execute", mock.Anything, mock.Anything).
			Return(&usecase.RetrieveContextOutput{}, nil)

		// Production default minAnswerLength is 800 (config.go defaultRAGMinAnswerLength),
		// so a ~250-rune answer has ShortAnswer=true and enters the retry guard check.
		uc := usecase.NewAnswerWithRAGUsecase(
			mockRetrieve,
			usecase.NewXMLPromptBuilder(),
			mockLLM,
			usecase.NewOutputValidator(800),
			7, 512, 6000,
			"alpha-v2", "ja",
			slog.New(slog.DiscardHandler),
			testPromptBudgetOpt(),
			usecase.WithHeartbeatInterval(10*time.Millisecond),
			usecase.WithQueryPlanner(mockQP),
			usecase.WithStrategy(usecase.IntentArticleScoped, articleStrategy),
		)
		return mockLLM, uc
	}

	t.Run("non-streaming Execute calls generator exactly once", func(t *testing.T) {
		mockLLM, uc := setupUsecase(t)
		mockLLM.On("Chat", mock.Anything, mock.Anything, mock.Anything).
			Return(&domain.LLMResponse{Text: responseJSON, Done: true}, nil)

		out, err := uc.Execute(context.Background(), usecase.AnswerWithRAGInput{
			Query:  articleScopedQuery(articleID, articleTitle, userQuestion),
			UserID: testScopeUserID,
		})
		require.NoError(t, err)
		require.NotNil(t, out)
		assert.False(t, out.Fallback)
		assert.Len(t, out.Citations, 2)
		assert.Equal(t, 0, out.Debug.RetryCount, "direct answer ending in 。[2] must not trigger corrective retry")
		mockLLM.AssertNumberOfCalls(t, "Chat", 1)
	})

	t.Run("streaming Stream calls generator exactly once without refining retry", func(t *testing.T) {
		mockLLM, uc := setupUsecase(t)
		chunkCh, errCh := makeLLMStream([]domain.LLMStreamChunk{
			{Response: responseJSON},
			{Done: true},
		})
		mockLLM.On("ChatStream", mock.Anything, mock.Anything, mock.Anything).Return(chunkCh, errCh, nil)
		mockLLM.On("Chat", mock.Anything, mock.Anything, mock.Anything).
			Return(&domain.LLMResponse{Text: responseJSON, Done: true}, nil)

		events := collectStreamEvents(uc.Stream(context.Background(), usecase.AnswerWithRAGInput{
			Query:  articleScopedQuery(articleID, articleTitle, userQuestion),
			UserID: testScopeUserID,
		}))

		var doneOut *usecase.AnswerWithRAGOutput
		refiningSeen := false
		for _, evt := range events {
			if evt.Kind == usecase.StreamEventKindProgress && evt.Payload == "refining" {
				refiningSeen = true
			}
			if evt.Kind == usecase.StreamEventKindDone {
				doneOut, _ = evt.Payload.(*usecase.AnswerWithRAGOutput)
			}
		}

		require.NotNil(t, doneOut)
		assert.False(t, doneOut.Fallback)
		assert.Len(t, doneOut.Citations, 2)
		assert.False(t, refiningSeen, "direct answer ending in 。[2] must not emit progress=refining")
		assert.Equal(t, 0, doneOut.Debug.RetryCount)
		mockLLM.AssertNumberOfCalls(t, "ChatStream", 1)
		mockLLM.AssertNotCalled(t, "Chat", mock.Anything, mock.Anything, mock.Anything)
	})
}
