package usecase_test

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"rag-orchestrator/internal/domain"
	"rag-orchestrator/internal/usecase"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

// MockArticleClient mocks the ArticleClient interface
type MockArticleClient struct {
	mock.Mock
}

func (m *MockArticleClient) GetRecentArticles(ctx context.Context, withinHours int, limit int) ([]domain.ArticleMetadata, error) {
	args := m.Called(ctx, withinHours, limit)
	if args.Get(0) == nil {
		return nil, args.Error(1)
	}
	return args.Get(0).([]domain.ArticleMetadata), args.Error(1)
}

// MockMorningLetterPromptBuilder mocks the MorningLetterPromptBuilder
type MockMorningLetterPromptBuilder struct {
	mock.Mock
}

func (m *MockMorningLetterPromptBuilder) Build(input usecase.MorningLetterPromptInput) ([]domain.Message, error) {
	args := m.Called(input)
	if args.Get(0) == nil {
		return nil, args.Error(1)
	}
	return args.Get(0).([]domain.Message), args.Error(1)
}

func TestMorningLetterUsecase_Execute_Success(t *testing.T) {
	mockArticleClient := new(MockArticleClient)
	mockRetrieveUC := new(mockRetrieveContextUsecase) // Reuse from answer_with_rag_usecase_test.go
	mockPromptBuilder := new(MockMorningLetterPromptBuilder)
	mockLLM := new(mockLLMClient) // Reuse from answer_with_rag_usecase_test.go
	testLogger := slog.New(slog.DiscardHandler)

	uc := usecase.NewMorningLetterUsecase(
		mockArticleClient,
		mockRetrieveUC,
		mockPromptBuilder,
		mockLLM,
		4096,
		6000,
		usecase.DefaultTemporalBoostConfig(),
		testLogger,
	)

	ctx := context.Background()
	input := usecase.MorningLetterInput{
		Query:       "What are the important news?",
		UserID:      uuid.NewString(),
		WithinHours: 24,
		TopicLimit:  5,
		Locale:      "ja",
	}

	articleID := uuid.New()
	now := time.Now()

	// Mock GetRecentArticles (limit=0 means no limit, relying on time constraint only)
	mockArticleClient.On("GetRecentArticles", ctx, 24, 0).Return([]domain.ArticleMetadata{
		{
			ID:          articleID,
			Title:       "Test Article",
			URL:         "https://example.com/article",
			PublishedAt: now.Add(-2 * time.Hour),
			FeedID:      uuid.New(),
			Tags:        []string{"tech"},
		},
	}, nil)

	// Mock RetrieveContext
	mockRetrieveUC.On("Execute", ctx, mock.MatchedBy(func(input usecase.RetrieveContextInput) bool {
		return input.Query == "What are the important news?" &&
			len(input.CandidateArticleIDs) == 1 &&
			input.CandidateArticleIDs[0] == articleID.String()
	})).Return(&usecase.RetrieveContextOutput{
		Contexts: []usecase.ContextItem{
			{
				ChunkText:   "Test article content about tech news.",
				URL:         "https://example.com/article",
				Title:       "Test Article",
				PublishedAt: now.Add(-2 * time.Hour).Format(time.RFC3339),
				Score:       0.95,
			},
		},
	}, nil)

	// Mock PromptBuilder
	mockPromptBuilder.On("Build", mock.AnythingOfType("usecase.MorningLetterPromptInput")).Return([]domain.Message{
		{Role: "system", Content: "You are a news analyst..."},
		{Role: "user", Content: "Analyze these articles..."},
	}, nil)

	// Mock LLM Chat
	mockLLM.On("Chat", ctx, mock.AnythingOfType("[]domain.Message"), 4096).Return(&domain.LLMResponse{
		Text: `{
			"topics": [
				{
					"topic": "Tech News",
					"headline": "Major tech announcement",
					"summary": "A significant tech development was announced today.",
					"importance": 0.9,
					"article_refs": [],
					"keywords": ["tech", "announcement"]
				}
			],
			"meta": {
				"topics_found": 1,
				"coverage_assessment": "comprehensive"
			}
		}`,
		Done: true,
	}, nil)

	output, err := uc.Execute(ctx, input)
	require.NoError(t, err)
	assert.NotNil(t, output)
	assert.Len(t, output.Topics, 1)
	assert.Equal(t, "Tech News", output.Topics[0].Topic)
	assert.Equal(t, 1, output.ArticlesScanned)
	assert.False(t, output.GenerationInfo.Fallback)

	mockArticleClient.AssertExpectations(t)
	mockRetrieveUC.AssertExpectations(t)
	mockPromptBuilder.AssertExpectations(t)
	mockLLM.AssertExpectations(t)
}

func TestMorningLetterUsecase_Execute_NoArticles(t *testing.T) {
	mockArticleClient := new(MockArticleClient)
	mockRetrieveUC := new(mockRetrieveContextUsecase)
	mockPromptBuilder := new(MockMorningLetterPromptBuilder)
	mockLLM := new(mockLLMClient)
	testLogger := slog.New(slog.DiscardHandler)

	uc := usecase.NewMorningLetterUsecase(
		mockArticleClient,
		mockRetrieveUC,
		mockPromptBuilder,
		mockLLM,
		4096,
		6000,
		usecase.DefaultTemporalBoostConfig(),
		testLogger,
	)

	ctx := context.Background()
	input := usecase.MorningLetterInput{
		Query:  "What are the important news?",
		UserID: uuid.NewString(),
	}

	// Mock GetRecentArticles returning empty (limit=0 means no limit)
	mockArticleClient.On("GetRecentArticles", ctx, 24, 0).Return([]domain.ArticleMetadata{}, nil)

	output, err := uc.Execute(ctx, input)
	require.NoError(t, err)
	assert.Empty(t, output.Topics)
	assert.Equal(t, 0, output.ArticlesScanned)
	assert.True(t, output.GenerationInfo.Fallback)
	assert.Equal(t, "none", output.GenerationInfo.Model)
}

func TestMorningLetterUsecase_Execute_ArticleClientError(t *testing.T) {
	mockArticleClient := new(MockArticleClient)
	mockRetrieveUC := new(mockRetrieveContextUsecase)
	mockPromptBuilder := new(MockMorningLetterPromptBuilder)
	mockLLM := new(mockLLMClient)
	testLogger := slog.New(slog.DiscardHandler)

	uc := usecase.NewMorningLetterUsecase(
		mockArticleClient,
		mockRetrieveUC,
		mockPromptBuilder,
		mockLLM,
		4096,
		6000,
		usecase.DefaultTemporalBoostConfig(),
		testLogger,
	)

	ctx := context.Background()
	input := usecase.MorningLetterInput{
		Query:  "What are the important news?",
		UserID: uuid.NewString(),
	}

	// Mock GetRecentArticles returning error (limit=0 means no limit)
	mockArticleClient.On("GetRecentArticles", ctx, 24, 0).Return(nil, errors.New("connection failed"))

	_, err := uc.Execute(ctx, input)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "failed to fetch recent articles")
}

func TestMorningLetterUsecase_Execute_DefaultValues(t *testing.T) {
	mockArticleClient := new(MockArticleClient)
	mockRetrieveUC := new(mockRetrieveContextUsecase)
	mockPromptBuilder := new(MockMorningLetterPromptBuilder)
	mockLLM := new(mockLLMClient)
	testLogger := slog.New(slog.DiscardHandler)

	uc := usecase.NewMorningLetterUsecase(
		mockArticleClient,
		mockRetrieveUC,
		mockPromptBuilder,
		mockLLM,
		4096,
		6000,
		usecase.DefaultTemporalBoostConfig(),
		testLogger,
	)

	ctx := context.Background()
	input := usecase.MorningLetterInput{
		Query:       "test",
		UserID:      uuid.NewString(),
		WithinHours: 0,  // Should default to 24
		TopicLimit:  0,  // Should default to 5
		Locale:      "", // Should default to "ja"
	}

	// Mock GetRecentArticles - verify default withinHours=24 is used (limit=0 means no limit)
	mockArticleClient.On("GetRecentArticles", ctx, 24, 0).Return([]domain.ArticleMetadata{}, nil)

	output, err := uc.Execute(ctx, input)
	require.NoError(t, err)
	assert.True(t, output.GenerationInfo.Fallback)

	mockArticleClient.AssertExpectations(t)
}

func TestMorningLetterUsecase_Execute_MaxLimits(t *testing.T) {
	mockArticleClient := new(MockArticleClient)
	mockRetrieveUC := new(mockRetrieveContextUsecase)
	mockPromptBuilder := new(MockMorningLetterPromptBuilder)
	mockLLM := new(mockLLMClient)
	testLogger := slog.New(slog.DiscardHandler)

	uc := usecase.NewMorningLetterUsecase(
		mockArticleClient,
		mockRetrieveUC,
		mockPromptBuilder,
		mockLLM,
		4096,
		6000,
		usecase.DefaultTemporalBoostConfig(),
		testLogger,
	)

	ctx := context.Background()
	input := usecase.MorningLetterInput{
		Query:       "test",
		UserID:      uuid.NewString(),
		WithinHours: 500, // Should be capped to 168
		TopicLimit:  100, // Should be capped to 20
	}

	// Mock GetRecentArticles - verify capped withinHours=168 is used (limit=0 means no limit)
	mockArticleClient.On("GetRecentArticles", ctx, 168, 0).Return([]domain.ArticleMetadata{}, nil)

	output, err := uc.Execute(ctx, input)
	require.NoError(t, err)
	assert.True(t, output.GenerationInfo.Fallback)

	mockArticleClient.AssertExpectations(t)
}

func TestMorningLetterUsecase_Execute_MaxTokensPassedToLLM(t *testing.T) {
	mockArticleClient := new(MockArticleClient)
	mockRetrieveUC := new(mockRetrieveContextUsecase)
	mockPromptBuilder := new(MockMorningLetterPromptBuilder)
	mockLLM := new(mockLLMClient)
	testLogger := slog.New(slog.DiscardHandler)

	customMaxTokens := 6144
	uc := usecase.NewMorningLetterUsecase(
		mockArticleClient,
		mockRetrieveUC,
		mockPromptBuilder,
		mockLLM,
		customMaxTokens,
		6000,
		usecase.DefaultTemporalBoostConfig(),
		testLogger,
	)

	ctx := context.Background()
	input := usecase.MorningLetterInput{
		Query:       "What are the important news?",
		UserID:      uuid.NewString(),
		WithinHours: 24,
		TopicLimit:  5,
		Locale:      "ja",
	}

	articleID := uuid.New()
	now := time.Now()

	mockArticleClient.On("GetRecentArticles", ctx, 24, 0).Return([]domain.ArticleMetadata{
		{
			ID:          articleID,
			Title:       "Test Article",
			URL:         "https://example.com/article",
			PublishedAt: now.Add(-2 * time.Hour),
			FeedID:      uuid.New(),
			Tags:        []string{"tech"},
		},
	}, nil)

	mockRetrieveUC.On("Execute", ctx, mock.MatchedBy(func(input usecase.RetrieveContextInput) bool {
		return input.Query == "What are the important news?"
	})).Return(&usecase.RetrieveContextOutput{
		Contexts: []usecase.ContextItem{
			{
				ChunkText:   "Test article content.",
				URL:         "https://example.com/article",
				Title:       "Test Article",
				PublishedAt: now.Add(-2 * time.Hour).Format(time.RFC3339),
				Score:       0.95,
			},
		},
	}, nil)

	mockPromptBuilder.On("Build", mock.AnythingOfType("usecase.MorningLetterPromptInput")).Return([]domain.Message{
		{Role: "system", Content: "You are a news analyst..."},
		{Role: "user", Content: "Analyze these articles..."},
	}, nil)

	// Verify customMaxTokens is passed through to LLM
	mockLLM.On("Chat", ctx, mock.AnythingOfType("[]domain.Message"), customMaxTokens).Return(&domain.LLMResponse{
		Text: `{"topics": [{"topic": "Tech", "headline": "News", "summary": "Summary", "importance": 0.9, "article_refs": [], "keywords": ["tech"]}], "meta": {"topics_found": 1, "coverage_assessment": "ok"}}`,
		Done: true,
	}, nil)

	output, err := uc.Execute(ctx, input)
	require.NoError(t, err)
	assert.NotNil(t, output)
	assert.Len(t, output.Topics, 1)

	mockLLM.AssertExpectations(t)
}

func TestMorningLetterUsecase_Execute_ContextTokenLimiting(t *testing.T) {
	mockArticleClient := new(MockArticleClient)
	mockRetrieveUC := new(mockRetrieveContextUsecase)
	mockPromptBuilder := new(MockMorningLetterPromptBuilder)
	mockLLM := new(mockLLMClient)
	testLogger := slog.New(slog.DiscardHandler)

	uc := usecase.NewMorningLetterUsecase(
		mockArticleClient,
		mockRetrieveUC,
		mockPromptBuilder,
		mockLLM,
		4096,
		6000,
		usecase.DefaultTemporalBoostConfig(),
		testLogger,
	)

	ctx := context.Background()
	input := usecase.MorningLetterInput{
		Query:       "What are the important news?",
		UserID:      uuid.NewString(),
		WithinHours: 24,
		TopicLimit:  5,
		Locale:      "ja",
	}

	articleID := uuid.New()
	now := time.Now()

	mockArticleClient.On("GetRecentArticles", ctx, 24, 0).Return([]domain.ArticleMetadata{
		{ID: articleID, Title: "Test", URL: "https://example.com", PublishedAt: now.Add(-1 * time.Hour), FeedID: uuid.New()},
	}, nil)

	// Create contexts with very large chunks that exceed token limit
	// maxMorningLetterPromptTokens = 6000, overhead = 600
	// So ~5400 tokens available = ~16200 chars
	largeChunk := make([]byte, 15000) // ~5000 tokens each
	for i := range largeChunk {
		largeChunk[i] = 'a'
	}
	largeChunkStr := string(largeChunk)

	mockRetrieveUC.On("Execute", ctx, mock.Anything).Return(&usecase.RetrieveContextOutput{
		Contexts: []usecase.ContextItem{
			{ChunkText: largeChunkStr, URL: "https://example.com/1", Title: "Article 1", PublishedAt: now.Add(-1 * time.Hour).Format(time.RFC3339), Score: 0.95},
			{ChunkText: largeChunkStr, URL: "https://example.com/2", Title: "Article 2", PublishedAt: now.Add(-2 * time.Hour).Format(time.RFC3339), Score: 0.90},
			{ChunkText: largeChunkStr, URL: "https://example.com/3", Title: "Article 3", PublishedAt: now.Add(-3 * time.Hour).Format(time.RFC3339), Score: 0.85},
		},
	}, nil)

	// PromptBuilder should receive limited contexts (not all 3)
	mockPromptBuilder.On("Build", mock.MatchedBy(func(input usecase.MorningLetterPromptInput) bool {
		// With 15000 chars per chunk (~5000 tokens) and overhead=600, max=6000 tokens:
		// First chunk: 600+5000=5600 < 6000 -> include
		// Second chunk: 5600+5000=10600 > 6000 -> stop
		return len(input.Contexts) <= 2
	})).Return([]domain.Message{
		{Role: "system", Content: "analyst"},
		{Role: "user", Content: "analyze"},
	}, nil)

	mockLLM.On("Chat", ctx, mock.AnythingOfType("[]domain.Message"), 4096).Return(&domain.LLMResponse{
		Text: `{"topics": [{"topic": "Tech", "headline": "News", "summary": "Summary", "importance": 0.9, "article_refs": [], "keywords": ["tech"]}], "meta": {"topics_found": 1, "coverage_assessment": "ok"}}`,
		Done: true,
	}, nil)

	output, err := uc.Execute(ctx, input)
	require.NoError(t, err)
	assert.NotNil(t, output)

	mockPromptBuilder.AssertExpectations(t)
}

func TestMorningLetterUsecase_MaxTokensDefaultsWhenZero(t *testing.T) {
	mockArticleClient := new(MockArticleClient)
	mockRetrieveUC := new(mockRetrieveContextUsecase)
	mockPromptBuilder := new(MockMorningLetterPromptBuilder)
	mockLLM := new(mockLLMClient)
	testLogger := slog.New(slog.DiscardHandler)

	// Pass 0 -> should default to 4096
	uc := usecase.NewMorningLetterUsecase(
		mockArticleClient,
		mockRetrieveUC,
		mockPromptBuilder,
		mockLLM,
		0,
		0,
		usecase.DefaultTemporalBoostConfig(),
		testLogger,
	)

	ctx := context.Background()
	input := usecase.MorningLetterInput{
		Query:       "test",
		UserID:      uuid.NewString(),
		WithinHours: 24,
		Locale:      "ja",
	}

	articleID := uuid.New()
	now := time.Now()

	mockArticleClient.On("GetRecentArticles", ctx, 24, 0).Return([]domain.ArticleMetadata{
		{ID: articleID, Title: "Test", URL: "https://example.com", PublishedAt: now.Add(-1 * time.Hour), FeedID: uuid.New()},
	}, nil)

	mockRetrieveUC.On("Execute", ctx, mock.Anything).Return(&usecase.RetrieveContextOutput{
		Contexts: []usecase.ContextItem{
			{ChunkText: "content", URL: "https://example.com", Title: "Test", PublishedAt: now.Add(-1 * time.Hour).Format(time.RFC3339), Score: 0.9},
		},
	}, nil)

	mockPromptBuilder.On("Build", mock.Anything).Return([]domain.Message{
		{Role: "system", Content: "analyst"},
		{Role: "user", Content: "analyze"},
	}, nil)

	// Should use default 4096
	mockLLM.On("Chat", ctx, mock.AnythingOfType("[]domain.Message"), 4096).Return(&domain.LLMResponse{
		Text: `{"topics": [], "meta": {"topics_found": 0, "coverage_assessment": "none"}}`,
		Done: true,
	}, nil)

	_, err := uc.Execute(ctx, input)
	require.NoError(t, err)
	mockLLM.AssertExpectations(t)
}

// TestMorningLetterUsecase_Execute_EnrichesArticleRefsFromPositionalIndices
// guards against a contract mismatch: the prompt instructs the LLM to return
// "article_refs": [1, 3, 5] (1-based positional indices into the numbered
// context list), but domain.TopicSummary.ArticleRefs is []ArticleRef (a
// UUID-bearing struct). Following the prompt's own documented format must
// not fail json.Unmarshal and silently fall back to an empty topic list —
// the indices must be resolved back to the real article UUID/title/URL.
func TestMorningLetterUsecase_Execute_EnrichesArticleRefsFromPositionalIndices(t *testing.T) {
	mockArticleClient := new(MockArticleClient)
	mockRetrieveUC := new(mockRetrieveContextUsecase)
	mockPromptBuilder := new(MockMorningLetterPromptBuilder)
	mockLLM := new(mockLLMClient)
	testLogger := slog.New(slog.DiscardHandler)

	uc := usecase.NewMorningLetterUsecase(
		mockArticleClient,
		mockRetrieveUC,
		mockPromptBuilder,
		mockLLM,
		4096,
		6000,
		usecase.DefaultTemporalBoostConfig(),
		testLogger,
	)

	ctx := context.Background()
	input := usecase.MorningLetterInput{
		Query:       "What are the important news?",
		UserID:      uuid.NewString(),
		WithinHours: 24,
		TopicLimit:  5,
		Locale:      "ja",
	}

	articleID1 := uuid.New()
	articleID2 := uuid.New()
	now := time.Now()
	published1 := now.Add(-1 * time.Hour)
	published2 := now.Add(-3 * time.Hour)

	mockArticleClient.On("GetRecentArticles", ctx, 24, 0).Return([]domain.ArticleMetadata{
		{ID: articleID1, Title: "First Article", URL: "https://example.com/1", PublishedAt: published1, FeedID: uuid.New()},
		{ID: articleID2, Title: "Second Article", URL: "https://example.com/2", PublishedAt: published2, FeedID: uuid.New()},
	}, nil)

	// Context list order determines the 1-based indices the prompt shows the LLM.
	mockRetrieveUC.On("Execute", ctx, mock.Anything).Return(&usecase.RetrieveContextOutput{
		Contexts: []usecase.ContextItem{
			{
				ChunkText:   "First article content.",
				URL:         "https://example.com/1",
				Title:       "First Article",
				PublishedAt: published1.Format(time.RFC3339),
				Score:       0.95,
				ArticleID:   articleID1.String(),
			},
			{
				ChunkText:   "Second article content.",
				URL:         "https://example.com/2",
				Title:       "Second Article",
				PublishedAt: published2.Format(time.RFC3339),
				Score:       0.90,
				ArticleID:   articleID2.String(),
			},
		},
	}, nil)

	mockPromptBuilder.On("Build", mock.AnythingOfType("usecase.MorningLetterPromptInput")).Return([]domain.Message{
		{Role: "system", Content: "You are a news analyst..."},
		{Role: "user", Content: "Analyze these articles..."},
	}, nil)

	// LLM output follows the prompt's own documented contract: integer indices.
	mockLLM.On("Chat", ctx, mock.AnythingOfType("[]domain.Message"), 4096).Return(&domain.LLMResponse{
		Text: `{
			"topics": [
				{
					"topic": "Tech News",
					"headline": "Major tech announcement",
					"summary": "A significant tech development was announced today.",
					"importance": 0.9,
					"article_refs": [1, 2, 99],
					"keywords": ["tech"]
				}
			],
			"meta": {
				"topics_found": 1,
				"coverage_assessment": "comprehensive"
			}
		}`,
		Done: true,
	}, nil)

	output, err := uc.Execute(ctx, input)
	require.NoError(t, err)
	require.NotNil(t, output)
	require.Len(t, output.Topics, 1)
	assert.False(t, output.GenerationInfo.Fallback)

	refs := output.Topics[0].ArticleRefs
	require.Len(t, refs, 2, "out-of-range index 99 should be dropped, in-range 1 and 2 resolved")
	assert.Equal(t, articleID1, refs[0].ID)
	assert.Equal(t, "First Article", refs[0].Title)
	assert.Equal(t, "https://example.com/1", refs[0].URL)
	assert.Equal(t, articleID2, refs[1].ID)
	assert.Equal(t, "Second Article", refs[1].Title)
}

func TestMorningLetterUsecase_Execute_UserScoping(t *testing.T) {
	mockArticleClient := new(MockArticleClient)
	mockRetrieveUC := new(mockRetrieveContextUsecase)
	mockPromptBuilder := new(MockMorningLetterPromptBuilder)
	mockLLM := new(mockLLMClient)
	testLogger := slog.New(slog.DiscardHandler)

	uc := usecase.NewMorningLetterUsecase(
		mockArticleClient,
		mockRetrieveUC,
		mockPromptBuilder,
		mockLLM,
		4096,
		6000,
		usecase.DefaultTemporalBoostConfig(),
		testLogger,
	)

	ctx := context.Background()

	// Empty UserID
	_, err := uc.Execute(ctx, usecase.MorningLetterInput{Query: "test", UserID: ""})
	require.ErrorIs(t, err, usecase.ErrEmptyUserID)

	// Invalid UserID
	_, err = uc.Execute(ctx, usecase.MorningLetterInput{Query: "test", UserID: "not-a-uuid"})
	assert.ErrorIs(t, err, usecase.ErrInvalidUserID)
}

func TestMorningLetterUsecase_Execute_ContextLimitingCountsActualLength(t *testing.T) {
	runMorningLetter := func(
		t *testing.T,
		maxTokens int,
		maxPromptTokens int,
		query string,
		contexts []usecase.ContextItem,
	) int {
		t.Helper()
		mockArticleClient := new(MockArticleClient)
		mockRetrieveUC := new(mockRetrieveContextUsecase)
		mockPromptBuilder := new(MockMorningLetterPromptBuilder)
		mockLLM := new(mockLLMClient)

		now := time.Now()
		articles := make([]domain.ArticleMetadata, len(contexts))
		for i := range contexts {
			id := uuid.New()
			contexts[i].ArticleID = id.String()
			articles[i] = domain.ArticleMetadata{
				ID:          id,
				Title:       contexts[i].Title,
				URL:         contexts[i].URL,
				PublishedAt: now.Add(-time.Duration(i+1) * time.Hour),
				FeedID:      uuid.New(),
			}
		}

		mockArticleClient.On("GetRecentArticles", mock.Anything, 24, 0).Return(articles, nil)
		mockRetrieveUC.On("Execute", mock.Anything, mock.Anything).Return(&usecase.RetrieveContextOutput{
			Contexts: contexts,
		}, nil)

		var selectedCount int
		mockPromptBuilder.On("Build", mock.AnythingOfType("usecase.MorningLetterPromptInput")).
			Run(func(args mock.Arguments) {
				in := args.Get(0).(usecase.MorningLetterPromptInput)
				selectedCount = len(in.Contexts)
			}).
			Return([]domain.Message{
				{Role: "system", Content: "analyst"},
				{Role: "user", Content: "analyze"},
			}, nil)

		mockLLM.On("Chat", mock.Anything, mock.AnythingOfType("[]domain.Message"), maxTokens).Return(&domain.LLMResponse{
			Text: `{"topics": [], "meta": {"topics_found": 0, "coverage_assessment": "ok"}}`,
			Done: true,
		}, nil)

		uc := usecase.NewMorningLetterUsecase(
			mockArticleClient,
			mockRetrieveUC,
			mockPromptBuilder,
			mockLLM,
			maxTokens,
			maxPromptTokens,
			usecase.DefaultTemporalBoostConfig(),
			slog.New(slog.DiscardHandler),
		)

		_, err := uc.Execute(context.Background(), usecase.MorningLetterInput{
			Query:       query,
			UserID:      uuid.NewString(),
			WithinHours: 24,
			TopicLimit:  5,
			Locale:      "ja",
		})
		require.NoError(t, err)
		return selectedCount
	}

	t.Run("counts_title_and_context_envelope_not_only_chunk_text", func(t *testing.T) {
		contexts := make([]usecase.ContextItem, 10)
		longTitle := strings.Repeat("朝", 180) // ~110 estimated tokens per title
		for i := range contexts {
			contexts[i] = usecase.ContextItem{
				ChunkText: "Short daily news summary line.", // ~6 tokens text-only
				URL:       fmt.Sprintf("https://example.com/ml-env-%d", i+1),
				Title:     longTitle,
				Score:     0.95 - float32(i)*0.02,
			}
		}

		// Text-only counting (600 + 10*6 = 660) fits all 10 inside 1200 tokens,
		// but counting actual titles and <context> envelopes (~135+ tokens each)
		// must trim strictly below 10.
		selected := runMorningLetter(t, 512, 1200, "重要ニュースは？", contexts)
		assert.Less(t, selected, len(contexts),
			"morning letter context limiting must count title, published_at, and XML wrapper per context")
	})

	t.Run("counts_actual_query_and_prompt_overhead_not_fixed_600", func(t *testing.T) {
		makeContexts := func() []usecase.ContextItem {
			out := make([]usecase.ContextItem, 10)
			body := strings.Repeat("国内外の主要経済指標と政策発表の要点まとめ。", 12) // ~150 tokens each
			for i := range out {
				out[i] = usecase.ContextItem{
					ChunkText: body,
					URL:       fmt.Sprintf("https://example.com/ml-q-%d", i+1),
					Title:     fmt.Sprintf("主要ニュース %d", i+1),
					Score:     0.95 - float32(i)*0.02,
				}
			}
			return out
		}

		shortQueryCount := runMorningLetter(t, 512, 2200, "重要ニュース", makeContexts())
		longQuery := strings.Repeat("昨日の国際経済およびテクノロジー分野における重要ニュースの背景と影響を整理してください。", 30)
		longQueryCount := runMorningLetter(t, 512, 2200, longQuery, makeContexts())

		assert.Less(t, longQueryCount, shortQueryCount,
			"morning letter context limiting must count actual query length instead of a fixed 600-token overhead")
	})

	t.Run("short_contexts_are_not_charged_fixed_600_each", func(t *testing.T) {
		contexts := make([]usecase.ContextItem, 5)
		for i := range contexts {
			contexts[i] = usecase.ContextItem{
				ChunkText: "Concise update on semiconductor supply chain.",
				URL:       fmt.Sprintf("https://example.com/ml-short-%d", i+1),
				Title:     fmt.Sprintf("Brief %d", i+1),
				Score:     0.95 - float32(i)*0.02,
			}
		}

		selected := runMorningLetter(t, 512, 2000, "重要ニュースは？", contexts)
		assert.Equal(t, len(contexts), selected,
			"short contexts must be measured by actual length rather than a fixed 600 tokens each")
	})
}
