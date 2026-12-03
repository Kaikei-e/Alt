package usecase_test

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"rag-orchestrator/internal/domain"
	"rag-orchestrator/internal/port"
	"rag-orchestrator/internal/usecase"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

const (
	exampleArticleTitle  = "Example Strait Liveblog"
	exampleArticleURL    = "https://example.com/example-strait-liveblog"
	exampleAnswerText    = "Article 12 caps the strait transit toll at 420 credits per vessel."
	exampleTotalChunks   = 58
	exampleAnswerOrdinal = 53
)

type fakeVersionChunkRanker struct {
	mu        sync.Mutex
	ranked    []port.RankedVersionChunk
	rankByVec func([]float32) []port.RankedVersionChunk
	err       error
	calls     int
	seenVecs  [][]float32
}

func (f *fakeVersionChunkRanker) RankChunksByVersion(_ context.Context, _ uuid.UUID, queryEmbedding []float32) ([]port.RankedVersionChunk, error) {
	f.mu.Lock()
	f.calls++
	vecCopy := append([]float32(nil), queryEmbedding...)
	f.seenVecs = append(f.seenVecs, vecCopy)
	f.mu.Unlock()
	if f.err != nil {
		return nil, f.err
	}
	if f.rankByVec != nil {
		return f.rankByVec(vecCopy), nil
	}
	return f.ranked, nil
}

var _ port.VersionChunkRanker = (*fakeVersionChunkRanker)(nil)

type fakeArticleVectorEncoder struct {
	vec        []float32
	vecsByText map[string][]float32
	err        error
	calls      int
	seenTexts  []string
}

func (f *fakeArticleVectorEncoder) Encode(_ context.Context, texts []string) ([][]float32, error) {
	f.calls++
	f.seenTexts = append(f.seenTexts, texts...)
	if f.err != nil {
		return nil, f.err
	}
	out := make([][]float32, len(texts))
	for i, text := range texts {
		if v, ok := f.vecsByText[text]; ok {
			out[i] = v
		} else {
			out[i] = f.vec
		}
	}
	return out, nil
}

func (f *fakeArticleVectorEncoder) Version() string { return "fake-multilingual-v1" }

var _ domain.VectorEncoder = (*fakeArticleVectorEncoder)(nil)

type capturedSlogHandler struct {
	mu      sync.Mutex
	records []slog.Record
}

func (h *capturedSlogHandler) Enabled(_ context.Context, _ slog.Level) bool { return true }

func (h *capturedSlogHandler) Handle(_ context.Context, r slog.Record) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.records = append(h.records, r.Clone())
	return nil
}

func (h *capturedSlogHandler) WithAttrs(_ []slog.Attr) slog.Handler { return h }

func (h *capturedSlogHandler) WithGroup(_ string) slog.Handler { return h }

func (h *capturedSlogHandler) hasLevel(level slog.Level) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, r := range h.records {
		if r.Level == level {
			return true
		}
	}
	return false
}

func buildExampleArticleChunks(versionID uuid.UUID, padded bool) []domain.RagChunk {
	chunks := make([]domain.RagChunk, exampleTotalChunks)
	padding := ""
	if padded {
		padding = " Additional harbor scheduling notes, tidal clearance checks, and routine buoy maintenance logs for maritime observers."
	}
	for i := 0; i < exampleTotalChunks; i++ {
		content := fmt.Sprintf("Example Strait Liveblog update %02d: routine harbor inspection bulletin and vessel traffic notice.%s", i, padding)
		if i == exampleAnswerOrdinal {
			content = fmt.Sprintf("Example Strait Liveblog update %02d: %s%s", i, exampleAnswerText, padding)
		}
		chunks[i] = domain.RagChunk{
			ID:        uuid.New(),
			VersionID: versionID,
			Ordinal:   i,
			Content:   content,
		}
	}
	return chunks
}

func buildExampleGlobalHits(count int) []usecase.ContextItem {
	hits := make([]usecase.ContextItem, count)
	for i := 0; i < count; i++ {
		hits[i] = usecase.ContextItem{
			ChunkID:         uuid.New(),
			ChunkText:       fmt.Sprintf("Example global maritime report %d discussing international strait transit tariffs.", i+1),
			URL:             fmt.Sprintf("https://example.com/global-maritime-%d", i+1),
			Title:           fmt.Sprintf("Example Maritime Report %d", i+1),
			Score:           0.90 - float32(i)*0.04,
			ScoreKind:       domain.ScoreKindRerank,
			RerankScore:     0.90 - float32(i)*0.04,
			RerankApplied:   true,
			ArticleID:       fmt.Sprintf("example-global-%d", i+1),
			DocumentVersion: 1,
		}
	}
	return hits
}

func TestArticleScopeSelection_Turn1RanksChunksAndPresentsInOrdinalOrder(t *testing.T) {
	articleID := uuid.New().String()
	versionID := uuid.New()
	ownerUUID := uuid.MustParse(testScopeUserID)
	chunks := buildExampleArticleChunks(versionID, false)

	ordinalByChunkID := make(map[string]int, len(chunks))
	for _, c := range chunks {
		ordinalByChunkID[c.ID.String()] = c.Ordinal
	}

	// Return chunks sorted by similarity descending, with chunk 53 first and
	// remaining chunks in reverse-ordinal order so ordinal sorting must happen
	// explicitly before prompt construction.
	ranked := make([]port.RankedVersionChunk, 0, len(chunks))
	ranked = append(ranked, port.RankedVersionChunk{
		Chunk: chunks[exampleAnswerOrdinal],
		Score: 0.97,
	})
	step := 0
	for i := len(chunks) - 1; i >= 0; i-- {
		if i == exampleAnswerOrdinal {
			continue
		}
		ranked = append(ranked, port.RankedVersionChunk{
			Chunk: chunks[i],
			Score: 0.50 - float32(step)*0.005,
		})
		step++
	}

	docRepo := new(MockRagDocumentRepository)
	chunkRepo := new(MockRagChunkRepository)
	docRepo.On("GetByArticleID", mock.Anything, articleID).Return(&domain.RagDocument{
		ID:               uuid.New(),
		ArticleID:        articleID,
		UserID:           &ownerUUID,
		CurrentVersionID: &versionID,
	}, nil)
	docRepo.On("GetVersionByID", mock.Anything, versionID).Return(&domain.RagDocumentVersion{
		ID:            versionID,
		VersionNumber: 1,
		Title:         exampleArticleTitle,
		URL:           exampleArticleURL,
		CreatedAt:     time.Date(2026, 4, 1, 9, 0, 0, 0, time.UTC),
	}, nil)
	chunkRepo.On("GetChunksByVersionID", mock.Anything, versionID).Return(chunks, nil).Maybe()

	fakeEncoder := &fakeArticleVectorEncoder{vec: []float32{1.0, 0.0, 0.0}}
	fakeRanker := &fakeVersionChunkRanker{ranked: ranked}

	articleStrategy := usecase.NewArticleScopedStrategyWithRanker(
		docRepo,
		chunkRepo,
		slog.New(slog.DiscardHandler),
		nil,
		fakeEncoder,
		fakeRanker,
	)

	mockRetrieve := new(mockRetrieveContextUsecase)
	mockLLM := new(mockLLMClient)
	mockQP := new(mockQueryPlannerPort)
	promptBuilder := &recordingPromptBuilder{inner: usecase.NewXMLPromptBuilder()}

	mockQP.On("PlanQuery", mock.Anything, mock.Anything).Return(&domain.QueryPlan{
		ResolvedQuery:   "第12条の通行料上限はいくらですか？",
		SearchQueries:   []string{"Article 12 transit toll cap"},
		Intent:          "general",
		RetrievalPolicy: "article_only",
		AnswerFormat:    "detail",
	}, nil)
	mockRetrieve.On("Execute", mock.Anything, mock.Anything).
		Return(&usecase.RetrieveContextOutput{}, nil)
	mockLLM.On("Chat", mock.Anything, mock.Anything, mock.Anything).
		Return(&domain.LLMResponse{Text: answerJSON("通行料の上限は420クレジットです。[1]")}, nil)

	uc := usecase.NewAnswerWithRAGUsecase(
		mockRetrieve,
		promptBuilder,
		mockLLM,
		usecase.NewOutputValidator(5),
		10, 512, 12000,
		"v1", "ja",
		slog.New(slog.DiscardHandler),
		testPromptBudgetOpt(),
		usecase.WithQueryPlanner(mockQP),
		usecase.WithStrategy(usecase.IntentArticleScoped, articleStrategy),
	)

	_, err := uc.Execute(context.Background(), usecase.AnswerWithRAGInput{
		Query:               articleScopedQuery(articleID, exampleArticleTitle, "第12条の通行料上限はいくらですか？"),
		UserID:              testScopeUserID,
		ConversationHistory: nil,
	})
	require.NoError(t, err)

	assert.Positive(t, fakeEncoder.calls, "embedder must be called on turn 1")
	assert.Positive(t, fakeRanker.calls, "version chunk ranker must be called on turn 1")

	selected := promptBuilder.last.Contexts
	assert.Greater(t, len(selected), 10, "more than 10 article chunks must be allowed when token budget permits")
	assert.Len(t, selected, exampleTotalChunks, "all 58 chunks fit within the 12000-token budget")

	foundAnswer := false
	prevOrdinal := -1
	for _, pc := range selected {
		if strings.Contains(pc.ChunkText, exampleAnswerText) {
			foundAnswer = true
		}
		ord, ok := ordinalByChunkID[pc.ChunkID]
		require.True(t, ok, "unexpected chunk ID %s in prompt contexts", pc.ChunkID)
		assert.Greater(t, ord, prevOrdinal, "article chunks must reach prompt building in ascending chunk-ordinal order")
		prevOrdinal = ord
	}
	assert.True(t, foundAnswer, "chunk 53 holding the answer sentence must reach prompt building")
}

func TestArticleScopeSelection_TokenBudgetDropsLeastRelevantAndKeepsAnswerChunk(t *testing.T) {
	articleID := uuid.New().String()
	versionID := uuid.New()
	chunks := buildExampleArticleChunks(versionID, true)

	articleContexts := make([]usecase.ContextItem, len(chunks))
	ordinalByChunkID := make(map[string]int, len(chunks))
	scoreByChunkID := make(map[string]float32, len(chunks))
	for i, c := range chunks {
		var score float32
		switch {
		case i == exampleAnswerOrdinal:
			score = 0.98
		case i >= 40:
			score = 0.60 + float32(i-40)*0.01
		default:
			score = 0.05 + float32(i)*0.01
		}
		articleContexts[i] = usecase.ContextItem{
			ChunkID:         c.ID,
			ChunkText:       c.Content,
			URL:             exampleArticleURL,
			Title:           exampleArticleTitle,
			Score:           score,
			ScoreKind:       domain.ScoreKindVector,
			ArticleID:       articleID,
			DocumentVersion: 1,
		}
		ordinalByChunkID[c.ID.String()] = c.Ordinal
		scoreByChunkID[c.ID.String()] = score
	}

	mockRetrieve := new(mockRetrieveContextUsecase)
	mockLLM := new(mockLLMClient)
	mockQP := new(mockQueryPlannerPort)
	articleStrategy := &mockRetrievalStrategy{name: "article_scoped"}
	promptBuilder := &recordingPromptBuilder{inner: usecase.NewXMLPromptBuilder()}

	mockQP.On("PlanQuery", mock.Anything, mock.Anything).Return(&domain.QueryPlan{
		ResolvedQuery:   "第12条の通行料上限はいくらですか？",
		SearchQueries:   []string{"Article 12 transit toll cap"},
		Intent:          "general",
		RetrievalPolicy: "article_only",
		AnswerFormat:    "detail",
	}, nil)
	articleStrategy.On("Retrieve", mock.Anything, mock.Anything, mock.Anything).
		Return(&usecase.RetrieveContextOutput{Contexts: articleContexts}, nil)
	mockRetrieve.On("Execute", mock.Anything, mock.Anything).
		Return(&usecase.RetrieveContextOutput{}, nil)
	mockLLM.On("Chat", mock.Anything, mock.Anything, mock.Anything).
		Return(&domain.LLMResponse{Text: answerJSON("通行料の上限は420クレジットです。[1]")}, nil)

	// Budget holds roughly 12-15 padded chunks, well below all 58 chunks.
	uc := usecase.NewAnswerWithRAGUsecase(
		mockRetrieve,
		promptBuilder,
		mockLLM,
		usecase.NewOutputValidator(5),
		10, 512, 1100,
		"v1", "ja",
		slog.New(slog.DiscardHandler),
		testPromptBudgetOpt(),
		usecase.WithQueryPlanner(mockQP),
		usecase.WithStrategy(usecase.IntentArticleScoped, articleStrategy),
	)

	_, err := uc.Execute(context.Background(), usecase.AnswerWithRAGInput{
		Query:  articleScopedQuery(articleID, exampleArticleTitle, "第12条の通行料上限はいくらですか？"),
		UserID: testScopeUserID,
	})
	require.NoError(t, err)

	selected := promptBuilder.last.Contexts
	require.NotEmpty(t, selected)
	assert.Less(t, len(selected), exampleTotalChunks, "tight token budget must trim the article")

	selectedIDs := make(map[string]bool, len(selected))
	var minSelectedScore float32 = 2.0
	foundAnswer := false
	prevOrdinal := -1
	for _, pc := range selected {
		selectedIDs[pc.ChunkID] = true
		if strings.Contains(pc.ChunkText, exampleAnswerText) {
			foundAnswer = true
		}
		if s := scoreByChunkID[pc.ChunkID]; s < minSelectedScore {
			minSelectedScore = s
		}
		ord := ordinalByChunkID[pc.ChunkID]
		assert.Greater(t, ord, prevOrdinal, "surviving article chunks must reach the prompt in ascending ordinal order")
		prevOrdinal = ord
	}

	assert.True(t, foundAnswer, "most relevant chunk (chunk 53) must survive token budget trimming")

	var maxDroppedScore float32 = -1.0
	for id, score := range scoreByChunkID {
		if !selectedIDs[id] && score > maxDroppedScore {
			maxDroppedScore = score
		}
	}
	assert.GreaterOrEqual(t, minSelectedScore, maxDroppedScore,
		"least relevant chunks must be dropped before higher-relevance chunks")
}

func TestArticleScopeSelection_ArticlePlusGlobal_RunsGeneralAfterArticleCappedAtThree(t *testing.T) {
	articleID := uuid.New().String()
	versionID := uuid.New()
	chunks := buildExampleArticleChunks(versionID, false)

	articleContexts := make([]usecase.ContextItem, len(chunks))
	for i, c := range chunks {
		score := float32(0.80)
		if i == exampleAnswerOrdinal {
			score = 1.0
		}
		articleContexts[i] = usecase.ContextItem{
			ChunkID:         c.ID,
			ChunkText:       c.Content,
			URL:             exampleArticleURL,
			Title:           exampleArticleTitle,
			Score:           score,
			ScoreKind:       domain.ScoreKindUnknown,
			ArticleID:       articleID,
			DocumentVersion: 1,
		}
	}

	mockRetrieve := new(mockRetrieveContextUsecase)
	mockLLM := new(mockLLMClient)
	mockQP := new(mockQueryPlannerPort)
	articleStrategy := &mockRetrievalStrategy{name: "article_scoped"}
	promptBuilder := &recordingPromptBuilder{inner: usecase.NewXMLPromptBuilder()}

	mockQP.On("PlanQuery", mock.Anything, mock.Anything).Return(&domain.QueryPlan{
		ResolvedQuery:   "第12条の通行料上限は国際水準と比べてどうですか？",
		SearchQueries:   []string{"Article 12 toll cap international comparison"},
		Intent:          "comparison",
		RetrievalPolicy: "article_plus_global",
		AnswerFormat:    "detail",
	}, nil)
	articleStrategy.On("Retrieve", mock.Anything, mock.Anything, mock.Anything).
		Return(&usecase.RetrieveContextOutput{Contexts: articleContexts}, nil)
	mockRetrieve.On("Execute", mock.Anything, mock.Anything).
		Return(&usecase.RetrieveContextOutput{Contexts: buildExampleGlobalHits(5)}, nil)
	mockLLM.On("Chat", mock.Anything, mock.Anything, mock.Anything).
		Return(&domain.LLMResponse{Text: answerJSON("通行料上限は420クレジットです。[1]")}, nil)

	assessor := usecase.NewRetrievalQualityAssessor(0.5, 0.25, 1)
	uc := usecase.NewAnswerWithRAGUsecase(
		mockRetrieve,
		promptBuilder,
		mockLLM,
		usecase.NewOutputValidator(5),
		10, 512, 12000,
		"v1", "ja",
		slog.New(slog.DiscardHandler),
		testPromptBudgetOpt(),
		usecase.WithQueryPlanner(mockQP),
		usecase.WithQualityAssessor(assessor, nil),
		usecase.WithStrategy(usecase.IntentArticleScoped, articleStrategy),
	)

	_, err := uc.Execute(context.Background(), usecase.AnswerWithRAGInput{
		Query:  articleScopedQuery(articleID, exampleArticleTitle, "第12条の通行料上限は国際水準と比べてどうですか？"),
		UserID: testScopeUserID,
	})
	require.NoError(t, err)

	mockRetrieve.AssertCalled(t, "Execute", mock.Anything, mock.Anything)

	selected := promptBuilder.last.Contexts
	require.NotEmpty(t, selected)

	seenGeneral := false
	articleCount := 0
	generalCount := 0
	foundAnswer := false
	for _, pc := range selected {
		if pc.URL == exampleArticleURL {
			assert.False(t, seenGeneral, "article chunks must come before general hits")
			articleCount++
			if strings.Contains(pc.ChunkText, exampleAnswerText) {
				foundAnswer = true
			}
		} else {
			seenGeneral = true
			generalCount++
		}
	}

	assert.Positive(t, articleCount, "article chunks must be present")
	assert.Positive(t, generalCount, "general hits must be merged")
	assert.LessOrEqual(t, generalCount, 3, "general hits must be capped at 3")
	assert.True(t, foundAnswer, "chunk 53 must survive when merging general hits")
}

func TestArticleScopeSelection_AnalyticalSubIntent_ArticleFirstGeneralCappedAtThree(t *testing.T) {
	articleID := uuid.New().String()

	articleContexts := make([]usecase.ContextItem, 5)
	for i := range articleContexts {
		articleContexts[i] = usecase.ContextItem{
			ChunkID:         uuid.New(),
			ChunkText:       fmt.Sprintf("Example Strait Liveblog analytical section %d on toll enforcement.", i),
			URL:             exampleArticleURL,
			Title:           exampleArticleTitle,
			Score:           0.85 - float32(i)*0.05,
			ScoreKind:       domain.ScoreKindVector,
			ArticleID:       articleID,
			DocumentVersion: 1,
		}
	}

	mockRetrieve := new(mockRetrieveContextUsecase)
	mockLLM := new(mockLLMClient)
	articleStrategy := &mockRetrievalStrategy{name: "article_scoped"}
	promptBuilder := &recordingPromptBuilder{inner: usecase.NewXMLPromptBuilder()}

	articleStrategy.On("Retrieve", mock.Anything, mock.Anything, mock.Anything).
		Return(&usecase.RetrieveContextOutput{Contexts: articleContexts}, nil)
	mockRetrieve.On("Execute", mock.Anything, mock.Anything).
		Return(&usecase.RetrieveContextOutput{Contexts: buildExampleGlobalHits(5)}, nil)
	mockLLM.On("Chat", mock.Anything, mock.Anything, mock.Anything).
		Return(&domain.LLMResponse{Text: answerJSON("通行料規制には運用上の課題が指摘されています。[1]")}, nil)

	assessor := usecase.NewRetrievalQualityAssessor(0.5, 0.25, 1)
	classifier := usecase.NewQueryClassifier(nil, 0)
	uc := usecase.NewAnswerWithRAGUsecase(
		mockRetrieve,
		promptBuilder,
		mockLLM,
		usecase.NewOutputValidator(5),
		10, 512, 6000,
		"v1", "ja",
		slog.New(slog.DiscardHandler),
		testPromptBudgetOpt(),
		usecase.WithQueryClassifier(classifier),
		usecase.WithQualityAssessor(assessor, nil),
		usecase.WithStrategy(usecase.IntentArticleScoped, articleStrategy),
	)

	out, err := uc.Execute(context.Background(), usecase.AnswerWithRAGInput{
		Query:  "この記事の主張に対する反論や問題点は何ですか？",
		UserID: testScopeUserID,
		ConversationHistory: []domain.Message{
			{Role: "user", Content: articleScopedQuery(articleID, exampleArticleTitle, "この記事の要点は？")},
			{Role: "assistant", Content: "海峡の通行料上限について述べています。"},
		},
	})
	require.NoError(t, err)
	require.NotNil(t, out)
	assert.Equal(t, "article_scoped+general_analytical", out.Debug.StrategyUsed)

	selected := promptBuilder.last.Contexts
	require.NotEmpty(t, selected)

	seenGeneral := false
	articleCount := 0
	generalCount := 0
	for _, pc := range selected {
		if pc.URL == exampleArticleURL {
			assert.False(t, seenGeneral, "article chunks must come before general hits on critique/opinion/implication path")
			articleCount++
		} else {
			seenGeneral = true
			generalCount++
		}
	}

	assert.Equal(t, len(articleContexts), articleCount, "all article chunks should precede general hits")
	assert.Positive(t, generalCount, "general hits should be merged on analytical sub-intent path")
	assert.LessOrEqual(t, generalCount, 3, "general hits must be capped at 3 on analytical sub-intent path")
}

func TestArticleScopeSelection_RankerOrEmbedderFailure_FallsBackToBM25AndLogsWarn(t *testing.T) {
	cases := []struct {
		name       string
		encoderErr error
		rankerErr  error
	}{
		{
			name:       "embedder_failure",
			encoderErr: errors.New("embedder unavailable"),
		},
		{
			name:      "ranker_failure",
			rankerErr: errors.New("version chunk ranker query failed"),
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			articleID := uuid.New().String()
			versionID := uuid.New()

			docRepo := new(MockRagDocumentRepository)
			chunkRepo := new(MockRagChunkRepository)
			mockExpander := new(MockQueryExpander)

			docRepo.On("GetByArticleID", mock.Anything, articleID).Return(&domain.RagDocument{
				ID:               uuid.New(),
				ArticleID:        articleID,
				UserID:           &testOwnerUUID,
				CurrentVersionID: &versionID,
			}, nil)
			docRepo.On("GetVersionByID", mock.Anything, versionID).Return(&domain.RagDocumentVersion{
				ID:            versionID,
				VersionNumber: 1,
				Title:         exampleArticleTitle,
				URL:           exampleArticleURL,
				CreatedAt:     time.Date(2026, 4, 1, 9, 0, 0, 0, time.UTC),
			}, nil)
			chunkRepo.On("GetChunksByVersionID", mock.Anything, versionID).Return([]domain.RagChunk{
				{ID: uuid.New(), VersionID: versionID, Ordinal: 0, Content: "Example Strait Liveblog bulletin 00: routine harbor maintenance schedule."},
				{ID: uuid.New(), VersionID: versionID, Ordinal: 1, Content: "Example Strait Liveblog bulletin 01: seasonal tide calendar and buoy checks."},
				{ID: uuid.New(), VersionID: versionID, Ordinal: 2, Content: "Example Strait Liveblog bulletin 02: Article 12 toll cap limits transit fees to 420 credits."},
				{ID: uuid.New(), VersionID: versionID, Ordinal: 3, Content: "Example Strait Liveblog bulletin 03: regional weather outlook for port staff."},
			}, nil)
			mockExpander.On("ExpandQueryWithHistory", mock.Anything, "第12条の通行料上限は？", mock.Anything, 0, 1).
				Return([]string{"Article 12 toll cap"}, nil).Maybe()

			fakeEncoder := &fakeArticleVectorEncoder{
				vec: []float32{1.0, 0.0, 0.0},
				err: tc.encoderErr,
			}
			fakeRanker := &fakeVersionChunkRanker{
				err: tc.rankerErr,
			}

			logHandler := &capturedSlogHandler{}
			strategy := usecase.NewArticleScopedStrategyWithRanker(
				docRepo,
				chunkRepo,
				slog.New(logHandler),
				mockExpander,
				fakeEncoder,
				fakeRanker,
			)

			output, err := strategy.Retrieve(
				context.Background(),
				usecase.RetrieveContextInput{
					Query:  "第12条の通行料上限は？",
					UserID: testOwnerIDStr,
				},
				usecase.QueryIntent{
					IntentType:   usecase.IntentArticleScoped,
					ArticleID:    articleID,
					UserQuestion: "第12条の通行料上限は？",
				},
			)
			require.NoError(t, err)
			require.Len(t, output.Contexts, 4)

			assert.Positive(t, fakeEncoder.calls, "embedder must be attempted before falling back to BM25")
			if tc.encoderErr == nil {
				assert.Positive(t, fakeRanker.calls, "ranker must be attempted when embedder succeeds")
			}
			assert.Contains(t, output.Contexts[0].ChunkText, "Article 12 toll cap",
				"BM25 fallback must rank the matching chunk first")
			assert.Equal(t, domain.ScoreKindBM25, output.Contexts[0].ScoreKind,
				"BM25 fallback must mark scores as ScoreKindBM25")
			assert.True(t, logHandler.hasLevel(slog.LevelWarn),
				"vector ranking fallback must emit a WARN log")
		})
	}
}

func TestArticleScopeSelection_RankingUsesVerbatimUserQuestion(t *testing.T) {
	const (
		articleID     = "40f6e415-0ce1-4506-b598-70e866029920"
		articleTitle  = "Risk of war spreading, Rubio says"
		userQuestion  = "第5条が具体的に何を指しているか教えて。"
		resolvedQuery = "ウクライナ戦争の拡大リスクに関連する国際的な枠組みにおける第5条の定義"
	)

	versionID := uuid.New()
	ownerUUID := uuid.MustParse(testScopeUserID)
	chunks := []domain.RagChunk{
		{
			ID:        uuid.New(),
			VersionID: versionID,
			Ordinal:   0,
			Content:   "Rubio warned of the risk of the conflict spreading to neighboring countries.",
		},
		{
			ID:        uuid.New(),
			VersionID: versionID,
			Ordinal:   1,
			Content:   "NATO's Article 5 commits allies to collective defense if a member is attacked.",
		},
	}
	ranked := []port.RankedVersionChunk{
		{Chunk: chunks[1], Score: 0.95},
		{Chunk: chunks[0], Score: 0.60},
	}

	docRepo := new(MockRagDocumentRepository)
	chunkRepo := new(MockRagChunkRepository)
	docRepo.On("GetByArticleID", mock.Anything, articleID).Return(&domain.RagDocument{
		ID:               uuid.New(),
		ArticleID:        articleID,
		UserID:           &ownerUUID,
		CurrentVersionID: &versionID,
	}, nil)
	docRepo.On("GetVersionByID", mock.Anything, versionID).Return(&domain.RagDocumentVersion{
		ID:            versionID,
		VersionNumber: 1,
		Title:         articleTitle,
		URL:           "https://example.com/rubio-article",
		CreatedAt:     time.Date(2026, 4, 1, 9, 0, 0, 0, time.UTC),
	}, nil)
	chunkRepo.On("GetChunksByVersionID", mock.Anything, versionID).Return(chunks, nil).Maybe()

	fakeEncoder := &fakeArticleVectorEncoder{vec: []float32{1.0, 0.0, 0.0}}
	fakeRanker := &fakeVersionChunkRanker{ranked: ranked}

	articleStrategy := usecase.NewArticleScopedStrategyWithRanker(
		docRepo,
		chunkRepo,
		slog.New(slog.DiscardHandler),
		nil,
		fakeEncoder,
		fakeRanker,
	)

	mockRetrieve := new(mockRetrieveContextUsecase)
	mockLLM := new(mockLLMClient)
	mockQP := new(mockQueryPlannerPort)

	mockQP.On("PlanQuery", mock.Anything, mock.Anything).Return(&domain.QueryPlan{
		ResolvedQuery:   resolvedQuery,
		SearchQueries:   []string{"Article 5 NATO"},
		Intent:          "synthesis",
		RetrievalPolicy: "article_only",
		AnswerFormat:    "summary",
	}, nil)
	mockRetrieve.On("Execute", mock.Anything, mock.Anything).
		Return(&usecase.RetrieveContextOutput{}, nil)
	mockLLM.On("Chat", mock.Anything, mock.Anything, mock.Anything).
		Return(&domain.LLMResponse{Text: answerJSON("第5条はNATOの集団防衛条項を指します。[1]")}, nil)

	uc := usecase.NewAnswerWithRAGUsecase(
		mockRetrieve,
		usecase.NewXMLPromptBuilder(),
		mockLLM,
		usecase.NewOutputValidator(5),
		10, 512, 12000,
		"alpha-v2", "ja",
		slog.New(slog.DiscardHandler),
		testPromptBudgetOpt(),
		usecase.WithQueryPlanner(mockQP),
		usecase.WithStrategy(usecase.IntentArticleScoped, articleStrategy),
	)

	_, err := uc.Execute(context.Background(), usecase.AnswerWithRAGInput{
		Query:  articleScopedQuery(articleID, articleTitle, userQuestion),
		UserID: testScopeUserID,
	})
	require.NoError(t, err)

	require.NotEmpty(t, fakeEncoder.seenTexts, "embedder must be called to rank article chunks")
	assert.Contains(t, fakeEncoder.seenTexts[0], userQuestion,
		"text embedded to rank article chunks must contain the user's verbatim question")
}

func TestArticleScopeSelection_RanksByMaxOfQuestionAndResolvedSimilarity(t *testing.T) {
	const (
		question = "Amazon Linux や RHEL で修正済みカーネルを適用するコマンドは？"
		resolved = "CVE-2026-99288 NoisyTCP の修正カーネル適用手順"
	)

	questionVec := []float32{1.0, 0.0, 0.0}
	resolvedVec := []float32{0.0, 1.0, 0.0}
	fallbackVec := []float32{0.0, 0.0, 1.0}

	newFixtures := func() (string, uuid.UUID, domain.RagChunk, domain.RagChunk, domain.RagChunk, *MockRagDocumentRepository, *MockRagChunkRepository) {
		articleID := uuid.New().String()
		versionID := uuid.New()
		chunkA := domain.RagChunk{
			ID:        uuid.New(),
			VersionID: versionID,
			Ordinal:   66,
			Content:   "Run dnf update kernel on Amazon Linux or RHEL to install the patched kernel.",
		}
		chunkB := domain.RagChunk{
			ID:        uuid.New(),
			VersionID: versionID,
			Ordinal:   3,
			Content:   "CVE-2026-99288 NoisyTCP mitigation requires upgrading to a fixed kernel.",
		}
		chunkC := domain.RagChunk{
			ID:        uuid.New(),
			VersionID: versionID,
			Ordinal:   10,
			Content:   "General advisory timeline and reboot verification notes.",
		}

		docRepo := new(MockRagDocumentRepository)
		chunkRepo := new(MockRagChunkRepository)
		docRepo.On("GetByArticleID", mock.Anything, articleID).Return(&domain.RagDocument{
			ID:               uuid.New(),
			ArticleID:        articleID,
			UserID:           &testOwnerUUID,
			CurrentVersionID: &versionID,
		}, nil)
		docRepo.On("GetVersionByID", mock.Anything, versionID).Return(&domain.RagDocumentVersion{
			ID:            versionID,
			VersionNumber: 1,
			Title:         "CVE-2026-99288 NoisyTCP Advisory",
			URL:           "https://example.com/cve-2026-99288",
			CreatedAt:     time.Date(2026, 4, 1, 9, 0, 0, 0, time.UTC),
		}, nil)
		chunkRepo.On("GetChunksByVersionID", mock.Anything, versionID).
			Return([]domain.RagChunk{chunkB, chunkC, chunkA}, nil).Maybe()

		return articleID, versionID, chunkA, chunkB, chunkC, docRepo, chunkRepo
	}

	t.Run("distinct_question_and_resolved_scores_by_max", func(t *testing.T) {
		articleID, _, chunkA, chunkB, chunkC, docRepo, chunkRepo := newFixtures()

		fakeEncoder := &fakeArticleVectorEncoder{
			vec: fallbackVec,
			vecsByText: map[string][]float32{
				question: questionVec,
				resolved: resolvedVec,
			},
		}
		fakeRanker := &fakeVersionChunkRanker{
			rankByVec: func(vec []float32) []port.RankedVersionChunk {
				switch {
				case len(vec) == 3 && vec[0] == 1.0:
					return []port.RankedVersionChunk{
						{Chunk: chunkA, Score: 0.65},
						{Chunk: chunkC, Score: 0.50},
						{Chunk: chunkB, Score: 0.20},
					}
				case len(vec) == 3 && vec[1] == 1.0:
					return []port.RankedVersionChunk{
						{Chunk: chunkB, Score: 0.60},
						{Chunk: chunkC, Score: 0.50},
						{Chunk: chunkA, Score: 0.30},
					}
				default:
					return []port.RankedVersionChunk{
						{Chunk: chunkC, Score: 0.40},
						{Chunk: chunkB, Score: 0.35},
						{Chunk: chunkA, Score: 0.25},
					}
				}
			},
		}

		strategy := usecase.NewArticleScopedStrategyWithRanker(
			docRepo,
			chunkRepo,
			slog.New(slog.DiscardHandler),
			nil,
			fakeEncoder,
			fakeRanker,
		)

		output, err := strategy.Retrieve(
			context.Background(),
			usecase.RetrieveContextInput{
				Query:  resolved,
				UserID: testOwnerIDStr,
			},
			usecase.QueryIntent{
				IntentType:   usecase.IntentArticleScoped,
				ArticleID:    articleID,
				UserQuestion: question,
			},
		)
		require.NoError(t, err)
		require.Len(t, output.Contexts, 3)

		assert.Equal(t, 1, fakeEncoder.calls, "embedder must be called once for both texts")
		assert.Equal(t, []string{question, resolved}, fakeEncoder.seenTexts,
			"embedder must receive [question, resolved] in order without concatenation")
		assert.Equal(t, 2, fakeRanker.calls, "ranker must be queried once per query vector")
		assert.ElementsMatch(t, [][]float32{questionVec, resolvedVec}, fakeRanker.seenVecs,
			"ranker must receive both question and resolved vectors")

		gotIDs := []uuid.UUID{
			output.Contexts[0].ChunkID,
			output.Contexts[1].ChunkID,
			output.Contexts[2].ChunkID,
		}
		assert.Equal(t, []uuid.UUID{chunkA.ID, chunkB.ID, chunkC.ID}, gotIDs,
			"chunks must be ordered by max(question, resolved) similarity: A (0.65), B (0.60), C (0.50)")
		assert.InDelta(t, float32(0.65), output.Contexts[0].Score, 1e-6, "chunk A score must be max(0.65, 0.30)")
		assert.InDelta(t, float32(0.60), output.Contexts[1].Score, 1e-6, "chunk B score must be max(0.20, 0.60)")
		assert.InDelta(t, float32(0.50), output.Contexts[2].Score, 1e-6, "chunk C score must be max(0.50, 0.50)")
		for _, item := range output.Contexts {
			assert.Equal(t, domain.ScoreKindVector, item.ScoreKind)
		}
	})

	t.Run("resolved_equals_question_embeds_and_ranks_once", func(t *testing.T) {
		articleID, _, chunkA, chunkB, chunkC, docRepo, chunkRepo := newFixtures()

		fakeEncoder := &fakeArticleVectorEncoder{
			vec: fallbackVec,
			vecsByText: map[string][]float32{
				question: questionVec,
			},
		}
		fakeRanker := &fakeVersionChunkRanker{
			rankByVec: func(vec []float32) []port.RankedVersionChunk {
				if len(vec) == 3 && vec[0] == 1.0 {
					return []port.RankedVersionChunk{
						{Chunk: chunkA, Score: 0.65},
						{Chunk: chunkC, Score: 0.50},
						{Chunk: chunkB, Score: 0.20},
					}
				}
				return nil
			},
		}

		strategy := usecase.NewArticleScopedStrategyWithRanker(
			docRepo,
			chunkRepo,
			slog.New(slog.DiscardHandler),
			nil,
			fakeEncoder,
			fakeRanker,
		)

		output, err := strategy.Retrieve(
			context.Background(),
			usecase.RetrieveContextInput{
				Query:  question,
				UserID: testOwnerIDStr,
			},
			usecase.QueryIntent{
				IntentType:   usecase.IntentArticleScoped,
				ArticleID:    articleID,
				UserQuestion: question,
			},
		)
		require.NoError(t, err)
		require.Len(t, output.Contexts, 3)

		assert.Equal(t, 1, fakeEncoder.calls, "embedder must be called once")
		assert.Equal(t, []string{question}, fakeEncoder.seenTexts,
			"when resolved equals question, only the question must be embedded")
		assert.Equal(t, 1, fakeRanker.calls, "ranker must be queried once")
		assert.Equal(t, [][]float32{questionVec}, fakeRanker.seenVecs)

		gotIDs := []uuid.UUID{
			output.Contexts[0].ChunkID,
			output.Contexts[1].ChunkID,
			output.Contexts[2].ChunkID,
		}
		assert.Equal(t, []uuid.UUID{chunkA.ID, chunkC.ID, chunkB.ID}, gotIDs)
		assert.InDelta(t, float32(0.65), output.Contexts[0].Score, 1e-6)
		assert.InDelta(t, float32(0.50), output.Contexts[1].Score, 1e-6)
		assert.InDelta(t, float32(0.20), output.Contexts[2].Score, 1e-6)
	})
}

func buildUpfrontBudgetTestContexts(count int, title, chunkText string) []usecase.ContextItem {
	items := make([]usecase.ContextItem, count)
	for i := range count {
		items[i] = usecase.ContextItem{
			ChunkID:         uuid.New(),
			ChunkText:       fmt.Sprintf("%s #%d", chunkText, i+1),
			URL:             fmt.Sprintf("https://example.com/budget-article-%d", i+1),
			Title:           title,
			PublishedAt:     "2026-04-01T09:00:00Z",
			Score:           0.95 - float32(i)*0.02,
			ScoreKind:       domain.ScoreKindRerank,
			RerankScore:     0.95 - float32(i)*0.02,
			RerankApplied:   true,
			ArticleID:       fmt.Sprintf("budget-article-%d", i+1),
			DocumentVersion: 1,
		}
	}
	return items
}

func TestBuildPrompt_UpfrontCounting_LegacyPath(t *testing.T) {
	runLegacySelection := func(
		t *testing.T,
		maxPromptTokens int,
		contextWindow int,
		contexts []usecase.ContextItem,
		supplementary []string,
		input usecase.AnswerWithRAGInput,
	) int {
		t.Helper()
		mockRetrieve := new(mockRetrieveContextUsecase)
		mockLLM := new(mockLLMClient)
		promptBuilder := &recordingPromptBuilder{inner: usecase.NewXMLPromptBuilder()}

		mockRetrieve.On("Execute", mock.Anything, mock.Anything).
			Return(&usecase.RetrieveContextOutput{
				Contexts:          contexts,
				SupplementaryInfo: supplementary,
			}, nil)
		mockLLM.On("Chat", mock.Anything, mock.Anything, mock.Anything).
			Return(&domain.LLMResponse{Text: answerJSON("回答です。[1]")}, nil)

		var opts []usecase.AnswerUsecaseOption
		if contextWindow > 0 {
			opts = append(opts, usecase.WithPromptBudget(usecase.PromptBudgetConfig{
				ContextWindow:     contextWindow,
				DefaultNumPredict: 512,
			}))
		} else {
			opts = append(opts, testPromptBudgetOpt())
		}

		uc := usecase.NewAnswerWithRAGUsecase(
			mockRetrieve,
			promptBuilder,
			mockLLM,
			usecase.NewOutputValidator(5),
			10, 512, maxPromptTokens,
			"v1", "ja",
			slog.New(slog.DiscardHandler),
			opts...,
		)

		_, err := uc.Execute(context.Background(), input)
		require.NoError(t, err)
		return len(promptBuilder.last.Contexts)
	}

	standardContexts := buildUpfrontBudgetTestContexts(
		10,
		"通商条約レポート",
		strings.Repeat("国際貿易協定の関税条項の解説。", 15), // ~137 estimated tokens each
	)

	t.Run("history_reduces_selected_chunks", func(t *testing.T) {
		baseline := runLegacySelection(t, 3000, 0, standardContexts, nil, usecase.AnswerWithRAGInput{
			Query:     "第12条の概要は？",
			UserID:    testScopeUserID,
			MaxTokens: 512,
		})
		require.Greater(t, baseline, 5)

		longHistory := []domain.Message{
			{Role: "user", Content: strings.Repeat("過去の質問内容の詳細。", 50)},
			{Role: "assistant", Content: strings.Repeat("過去の回答内容の詳細。", 50)},
			{Role: "user", Content: strings.Repeat("追加の質問内容の詳細。", 50)},
			{Role: "assistant", Content: strings.Repeat("追加の回答内容の詳細。", 50)},
		}
		withHistory := runLegacySelection(t, 3000, 0, standardContexts, nil, usecase.AnswerWithRAGInput{
			Query:               "第12条の概要は？",
			UserID:              testScopeUserID,
			ConversationHistory: longHistory,
			MaxTokens:           512,
		})

		assert.Less(t, withHistory, baseline,
			"legacy buildPrompt must count conversation history against the chunk selection budget")
	})

	t.Run("long_query_reduces_selected_chunks", func(t *testing.T) {
		baseline := runLegacySelection(t, 3000, 0, standardContexts, nil, usecase.AnswerWithRAGInput{
			Query:     "第12条の概要は？",
			UserID:    testScopeUserID,
			MaxTokens: 512,
		})
		require.Greater(t, baseline, 5)

		longQuery := strings.Repeat("国際貿易協定における例外条項の適用条件について詳細に分析してください。", 40)
		withLongQuery := runLegacySelection(t, 3000, 0, standardContexts, nil, usecase.AnswerWithRAGInput{
			Query:     longQuery,
			UserID:    testScopeUserID,
			MaxTokens: 512,
		})

		assert.Less(t, withLongQuery, baseline,
			"legacy buildPrompt must count the user query against the chunk selection budget")
	})

	t.Run("supplementary_info_reduces_selected_chunks", func(t *testing.T) {
		baseline := runLegacySelection(t, 3000, 0, standardContexts, nil, usecase.AnswerWithRAGInput{
			Query:     "第12条の概要は？",
			UserID:    testScopeUserID,
			MaxTokens: 512,
		})
		require.Greater(t, baseline, 5)

		largeSupplementary := []string{
			strings.Repeat("補足ツール結果の詳細データ。", 80),
			strings.Repeat("追加の補足ツール結果データ。", 80),
		}
		withSupplementary := runLegacySelection(t, 3000, 0, standardContexts, largeSupplementary, usecase.AnswerWithRAGInput{
			Query:     "第12条の概要は？",
			UserID:    testScopeUserID,
			MaxTokens: 512,
		})

		assert.Less(t, withSupplementary, baseline,
			"legacy buildPrompt must count supplementary info against the chunk selection budget")
	})

	t.Run("chunk_envelope_title_and_tags_counted", func(t *testing.T) {
		// Short body (~10 tokens) but long Japanese title (~110 tokens) + tags/publishedAt:
		// text-only counting fits all 10 chunks easily inside 1600 tokens, whereas
		// counting chunk envelopes must trim below 10.
		envelopeHeavy := buildUpfrontBudgetTestContexts(
			10,
			strings.Repeat("通", 180),
			"Short maritime bulletin note for daily shipping.",
		)
		selected := runLegacySelection(t, 1600, 0, envelopeHeavy, nil, usecase.AnswerWithRAGInput{
			Query:     "要点は？",
			UserID:    testScopeUserID,
			MaxTokens: 256,
		})

		assert.Less(t, selected, len(envelopeHeavy),
			"legacy general chunk selection must count title, published_at, and XML wrapper per chunk")
	})

	t.Run("output_limit_reduces_selected_chunks", func(t *testing.T) {
		mediumContexts := buildUpfrontBudgetTestContexts(
			10,
			"通商条約レポート",
			strings.Repeat("国際貿易協定の関税条項および適用除外規定の解説。", 16), // ~220 tokens each
		)
		smallOutputSelected := runLegacySelection(t, 4000, 5000, mediumContexts, nil, usecase.AnswerWithRAGInput{
			Query:     "要点は？",
			UserID:    testScopeUserID,
			MaxTokens: 512,
		})
		largeOutputSelected := runLegacySelection(t, 4000, 5000, mediumContexts, nil, usecase.AnswerWithRAGInput{
			Query:     "要点は？",
			UserID:    testScopeUserID,
			MaxTokens: 2800,
		})

		assert.Less(t, largeOutputSelected, smallOutputSelected,
			"a larger output max_tokens limit must leave a smaller chunk selection budget")
	})
}

func TestBuildPrompt_UpfrontCounting_QueryPlannerPath(t *testing.T) {
	runPlannerSelection := func(
		t *testing.T,
		maxPromptTokens int,
		contextWindow int,
		contexts []usecase.ContextItem,
		supplementary []string,
		input usecase.AnswerWithRAGInput,
	) int {
		t.Helper()
		mockRetrieve := new(mockRetrieveContextUsecase)
		mockLLM := new(mockLLMClient)
		mockQP := new(mockQueryPlannerPort)
		promptBuilder := &recordingPromptBuilder{inner: usecase.NewXMLPromptBuilder()}

		mockQP.On("PlanQuery", mock.Anything, mock.Anything).Return(&domain.QueryPlan{
			ResolvedQuery:   input.Query,
			SearchQueries:   []string{input.Query},
			Intent:          "general",
			RetrievalPolicy: "global_only",
			AnswerFormat:    "summary",
		}, nil)
		mockRetrieve.On("Execute", mock.Anything, mock.Anything).
			Return(&usecase.RetrieveContextOutput{
				Contexts:          contexts,
				SupplementaryInfo: supplementary,
			}, nil)
		mockLLM.On("Chat", mock.Anything, mock.Anything, mock.Anything).
			Return(&domain.LLMResponse{Text: answerJSON("回答です。[1]")}, nil)

		opts := []usecase.AnswerUsecaseOption{
			usecase.WithQueryPlanner(mockQP),
		}
		if contextWindow > 0 {
			opts = append(opts, usecase.WithPromptBudget(usecase.PromptBudgetConfig{
				ContextWindow:     contextWindow,
				DefaultNumPredict: 512,
			}))
		} else {
			opts = append(opts, testPromptBudgetOpt())
		}

		uc := usecase.NewAnswerWithRAGUsecase(
			mockRetrieve,
			promptBuilder,
			mockLLM,
			usecase.NewOutputValidator(5),
			10, 512, maxPromptTokens,
			"v1", "ja",
			slog.New(slog.DiscardHandler),
			opts...,
		)

		_, err := uc.Execute(context.Background(), input)
		require.NoError(t, err)
		return len(promptBuilder.last.Contexts)
	}

	standardContexts := buildUpfrontBudgetTestContexts(
		10,
		"通商条約レポート",
		strings.Repeat("国際貿易協定の関税条項の解説。", 15),
	)

	t.Run("supplementary_info_reduces_selected_chunks", func(t *testing.T) {
		baseline := runPlannerSelection(t, 3000, 0, standardContexts, nil, usecase.AnswerWithRAGInput{
			Query:     "第12条の概要は？",
			UserID:    testScopeUserID,
			MaxTokens: 512,
		})
		require.Greater(t, baseline, 5)

		largeSupplementary := []string{
			strings.Repeat("補足ツール結果の詳細データ。", 80),
			strings.Repeat("追加の補足ツール結果データ。", 80),
		}
		withSupplementary := runPlannerSelection(t, 3000, 0, standardContexts, largeSupplementary, usecase.AnswerWithRAGInput{
			Query:     "第12条の概要は？",
			UserID:    testScopeUserID,
			MaxTokens: 512,
		})

		assert.Less(t, withSupplementary, baseline,
			"query-planner buildPrompt must count supplementary info against the chunk selection budget")
	})

	t.Run("chunk_envelope_title_and_tags_counted", func(t *testing.T) {
		envelopeHeavy := buildUpfrontBudgetTestContexts(
			10,
			strings.Repeat("通", 180),
			"Short maritime bulletin note for daily shipping.",
		)
		selected := runPlannerSelection(t, 1600, 0, envelopeHeavy, nil, usecase.AnswerWithRAGInput{
			Query:     "要点は？",
			UserID:    testScopeUserID,
			MaxTokens: 256,
		})

		assert.Less(t, selected, len(envelopeHeavy),
			"query-planner general chunk selection must count title, published_at, and XML wrapper per chunk")
	})

	t.Run("output_limit_reduces_selected_chunks", func(t *testing.T) {
		mediumContexts := buildUpfrontBudgetTestContexts(
			10,
			"通商条約レポート",
			strings.Repeat("国際貿易協定の関税条項および適用除外規定の解説。", 16),
		)
		smallOutputSelected := runPlannerSelection(t, 4000, 5000, mediumContexts, nil, usecase.AnswerWithRAGInput{
			Query:     "要点は？",
			UserID:    testScopeUserID,
			MaxTokens: 512,
		})
		largeOutputSelected := runPlannerSelection(t, 4000, 5000, mediumContexts, nil, usecase.AnswerWithRAGInput{
			Query:     "要点は？",
			UserID:    testScopeUserID,
			MaxTokens: 2800,
		})

		assert.Less(t, largeOutputSelected, smallOutputSelected,
			"query-planner buildPrompt must count the output max_tokens limit against the chunk selection budget")
	})
}

func TestArticleScopeSelection_UpfrontCounting_SupplementaryAndOutputLimitTightenArticleBudget(t *testing.T) {
	articleID := uuid.New().String()
	versionID := uuid.New()
	chunks := buildExampleArticleChunks(versionID, true)

	articleContexts := make([]usecase.ContextItem, len(chunks))
	ordinalByChunkID := make(map[string]int, len(chunks))
	scoreByChunkID := make(map[string]float32, len(chunks))
	for i, c := range chunks {
		var score float32
		switch {
		case i == exampleAnswerOrdinal:
			score = 0.98
		case i >= 40:
			score = 0.60 + float32(i-40)*0.01
		default:
			score = 0.05 + float32(i)*0.01
		}
		articleContexts[i] = usecase.ContextItem{
			ChunkID:         c.ID,
			ChunkOrdinal:    c.Ordinal,
			ChunkText:       c.Content,
			URL:             exampleArticleURL,
			Title:           exampleArticleTitle,
			PublishedAt:     "2026-04-01T09:00:00Z",
			Score:           score,
			ScoreKind:       domain.ScoreKindVector,
			ArticleID:       articleID,
			DocumentVersion: 1,
		}
		ordinalByChunkID[c.ID.String()] = c.Ordinal
		scoreByChunkID[c.ID.String()] = score
	}

	runArticleScoped := func(
		t *testing.T,
		supplementary []string,
		history []domain.Message,
		maxTokens int,
	) []usecase.PromptContext {
		t.Helper()
		mockRetrieve := new(mockRetrieveContextUsecase)
		mockLLM := new(mockLLMClient)
		mockQP := new(mockQueryPlannerPort)
		articleStrategy := &mockRetrievalStrategy{name: "article_scoped"}
		promptBuilder := &recordingPromptBuilder{inner: usecase.NewXMLPromptBuilder()}

		mockQP.On("PlanQuery", mock.Anything, mock.Anything).Return(&domain.QueryPlan{
			ResolvedQuery:   "第12条の通行料上限はいくらですか？",
			SearchQueries:   []string{"Article 12 transit toll cap"},
			Intent:          "general",
			RetrievalPolicy: "article_only",
			AnswerFormat:    "detail",
		}, nil)
		articleStrategy.On("Retrieve", mock.Anything, mock.Anything, mock.Anything).
			Return(&usecase.RetrieveContextOutput{
				Contexts:          articleContexts,
				SupplementaryInfo: supplementary,
			}, nil)
		mockRetrieve.On("Execute", mock.Anything, mock.Anything).
			Return(&usecase.RetrieveContextOutput{}, nil)
		mockLLM.On("Chat", mock.Anything, mock.Anything, mock.Anything).
			Return(&domain.LLMResponse{Text: answerJSON("通行料の上限は420クレジットです。[1]")}, nil)

		uc := usecase.NewAnswerWithRAGUsecase(
			mockRetrieve,
			promptBuilder,
			mockLLM,
			usecase.NewOutputValidator(5),
			10, 512, 4800,
			"v1", "ja",
			slog.New(slog.DiscardHandler),
			usecase.WithArticleContextTokens(4800),
			usecase.WithPromptBudget(usecase.PromptBudgetConfig{
				ContextWindow:     6000,
				DefaultNumPredict: 512,
			}),
			usecase.WithQueryPlanner(mockQP),
			usecase.WithStrategy(usecase.IntentArticleScoped, articleStrategy),
		)

		_, err := uc.Execute(context.Background(), usecase.AnswerWithRAGInput{
			Query:               articleScopedQuery(articleID, exampleArticleTitle, "第12条の通行料上限はいくらですか？"),
			UserID:              testScopeUserID,
			ConversationHistory: history,
			MaxTokens:           maxTokens,
		})
		require.NoError(t, err)
		return promptBuilder.last.Contexts
	}

	baseline := runArticleScoped(t, nil, nil, 512)
	require.Greater(t, len(baseline), 10)

	longHistory := []domain.Message{
		{Role: "user", Content: strings.Repeat("過去の質問内容の詳細。", 50)},
		{Role: "assistant", Content: strings.Repeat("過去の回答内容の詳細。", 50)},
	}
	largeSupplementary := []string{
		strings.Repeat("補足ツール結果の詳細データ。", 90),
	}
	tight := runArticleScoped(t, largeSupplementary, longHistory, 2400)
	require.NotEmpty(t, tight)
	assert.Less(t, len(tight), len(baseline),
		"conversation history, supplementary info, and a larger output limit must tighten the remaining budget passed to article chunk selection")

	selectedIDs := make(map[string]bool, len(tight))
	var minSelectedScore float32 = 2.0
	foundAnswer := false
	prevOrdinal := -1
	for _, pc := range tight {
		selectedIDs[pc.ChunkID] = true
		if strings.Contains(pc.ChunkText, exampleAnswerText) {
			foundAnswer = true
		}
		if s := scoreByChunkID[pc.ChunkID]; s < minSelectedScore {
			minSelectedScore = s
		}
		ord := ordinalByChunkID[pc.ChunkID]
		assert.Greater(t, ord, prevOrdinal, "surviving article chunks must stay in ascending ordinal order")
		prevOrdinal = ord
	}
	assert.True(t, foundAnswer, "highest-relevance answer chunk must survive tightened article budget")

	var maxDroppedScore float32 = -1.0
	for id, score := range scoreByChunkID {
		if !selectedIDs[id] && score > maxDroppedScore {
			maxDroppedScore = score
		}
	}
	assert.GreaterOrEqual(t, minSelectedScore, maxDroppedScore,
		"least relevant article chunks must be dropped before higher-relevance chunks")
}
