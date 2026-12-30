package usecase_test

import (
	"context"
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

// fakePublicationDates answers from a fixed table; an article outside it has no known date.
type fakePublicationDates map[string]time.Time

func (f fakePublicationDates) PublicationDates(_ context.Context, ids []string) map[string]time.Time {
	out := map[string]time.Time{}
	for _, id := range ids {
		if at, ok := f[id]; ok {
			out[id] = at
		}
	}
	return out
}

func TestRetrieveContext_DatesAreThePublicationDatesNotTheIndexDates(t *testing.T) {
	indexedAt := time.Date(2026, 12, 20, 3, 0, 0, 0, time.UTC)
	userID := uuid.New()
	queryVec := []float32{0.1, 0.2, 0.3}

	chunkRepo := new(MockRagChunkRepository)
	encoder := new(MockVectorEncoder)
	expander := new(MockQueryExpander)
	bm25 := new(MockBM25Searcher)
	expander.On("ExpandQuery", mock.Anything, mock.Anything, 1, 3).Return([]string{"port strike"}, nil)
	encoder.On("Encode", mock.Anything, mock.Anything).Return([][]float32{queryVec}, nil)
	bm25.On("SearchBM25", mock.Anything, mock.Anything, mock.Anything, mock.Anything).Return([]domain.BM25SearchResult{
		{ArticleID: "lexical-only", Title: "港湾スト", Content: "港湾ストの経緯", Rank: 1},
	}, nil)
	chunkRepo.On("Search", mock.Anything, queryVec, 50, userID).Return([]domain.SearchResult{
		{Chunk: domain.RagChunk{ID: uuid.New(), Content: "a", CreatedAt: indexedAt}, ArticleID: "dated", Score: 0.9},
		{Chunk: domain.RagChunk{ID: uuid.New(), Content: "b", CreatedAt: indexedAt}, ArticleID: "undated", Score: 0.8},
	}, nil)

	uc := usecase.NewRetrieveContextUsecase(
		chunkRepo, new(MockRagDocumentRepository), encoder, new(mockLLMClient), nil, expander,
		usecase.DefaultRetrievalConfig(), testLogger(),
		usecase.WithBM25Searcher(bm25),
		usecase.WithContextPublicationDates(fakePublicationDates{
			"dated":        time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC),
			"lexical-only": time.Date(2026, 4, 2, 9, 0, 0, 0, time.UTC),
		}),
	)

	out, err := uc.Execute(context.Background(), usecase.RetrieveContextInput{Query: "港湾スト", UserID: userID.String()})
	require.NoError(t, err)

	got := map[string]string{}
	for _, c := range out.Contexts {
		got[c.ArticleID] = c.PublishedAt
	}
	assert.Equal(t, map[string]string{
		"dated":        "2026-03-01T00:00:00Z",
		"lexical-only": "2026-04-02T09:00:00Z",
		"undated":      "",
	}, got)
}

func TestArticleScoped_DateIsThePublicationDateNotTheIndexDate(t *testing.T) {
	const articleID = "test-article-123"
	versionID := uuid.New()
	chunks := []domain.RagChunk{
		{ID: uuid.New(), VersionID: versionID, Ordinal: 0, Content: "first"},
		{ID: uuid.New(), VersionID: versionID, Ordinal: 1, Content: "second"},
	}

	for _, tc := range []struct {
		name   string
		ranker *fakeVersionChunkRanker
	}{
		{"vector ranking", &fakeVersionChunkRanker{ranked: []port.RankedVersionChunk{
			{Chunk: chunks[0], Score: 0.9}, {Chunk: chunks[1], Score: 0.8},
		}}},
		{"lexical fallback", &fakeVersionChunkRanker{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			docRepo := new(MockRagDocumentRepository)
			chunkRepo := new(MockRagChunkRepository)
			docRepo.On("GetByArticleID", mock.Anything, articleID).Return(&domain.RagDocument{
				ID: uuid.New(), ArticleID: articleID, UserID: &testOwnerUUID, CurrentVersionID: &versionID,
			}, nil)
			docRepo.On("GetVersionByID", mock.Anything, versionID).Return(&domain.RagDocumentVersion{
				ID: versionID, VersionNumber: 1, Title: "Test Article",
				CreatedAt: time.Date(2026, 12, 20, 3, 0, 0, 0, time.UTC),
			}, nil)
			chunkRepo.On("GetChunksByVersionID", mock.Anything, versionID).Return(chunks, nil)

			strategy := usecase.NewArticleScopedStrategyWithRanker(
				docRepo, chunkRepo, testLogger(), nil,
				&fakeArticleVectorEncoder{vec: []float32{1, 0}}, tc.ranker,
				usecase.WithArticlePublicationDates(fakePublicationDates{
					articleID: time.Date(2026, 1, 15, 10, 0, 0, 0, time.UTC),
				}),
			)

			out, err := strategy.Retrieve(context.Background(),
				usecase.RetrieveContextInput{Query: "first", UserID: testOwnerIDStr},
				usecase.QueryIntent{IntentType: usecase.IntentArticleScoped, ArticleID: articleID, UserQuestion: "first"})
			require.NoError(t, err)
			require.Len(t, out.Contexts, 2)
			for _, c := range out.Contexts {
				assert.Equal(t, "2026-01-15T10:00:00Z", c.PublishedAt)
			}
		})
	}
}

type fixedPeriodSearcher []domain.BM25SearchResult

func (f fixedPeriodSearcher) SearchPeriod(context.Context, string, domain.Period, int, string) ([]domain.BM25SearchResult, error) {
	return f, nil
}

func TestRetrieveContext_DropsAContextKnownToBeOutsideThePeriod(t *testing.T) {
	userID := uuid.New()
	queryVec := []float32{0.1, 0.2, 0.3}
	chunkRepo := new(MockRagChunkRepository)
	encoder := new(MockVectorEncoder)
	encoder.On("Encode", mock.Anything, mock.Anything).Return([][]float32{queryVec}, nil)
	chunkRepo.On("Search", mock.Anything, mock.Anything, mock.Anything, mock.Anything).Return([]domain.SearchResult{}, nil)
	chunkRepo.On("SearchWithinArticles", mock.Anything, mock.Anything, mock.Anything, mock.Anything, mock.Anything, mock.Anything).
		Return([]domain.SearchResult{}, nil)

	uc := usecase.NewRetrieveContextUsecase(
		chunkRepo, new(MockRagDocumentRepository), encoder, new(mockLLMClient), nil, nil,
		usecase.DefaultRetrievalConfig(), testLogger(),
		usecase.WithPeriodSearcher(fixedPeriodSearcher{
			{ArticleID: "inside", Content: "a", Rank: 1},
			{ArticleID: "stale-index-date", Content: "b", Rank: 2},
			{ArticleID: "undated", Content: "c", Rank: 3},
		}),
		usecase.WithContextPublicationDates(fakePublicationDates{
			"inside":           time.Date(2026, 12, 9, 0, 0, 0, 0, time.UTC),
			"stale-index-date": time.Date(2026, 5, 1, 0, 0, 0, 0, time.UTC),
		}),
	)

	out, err := uc.Execute(context.Background(), usecase.RetrieveContextInput{
		Query: "先週のAIニュース", SearchQueries: []string{"AI news week"}, UserID: userID.String(),
		Period: &domain.Period{
			From: time.Date(2026, 12, 7, 0, 0, 0, 0, time.UTC),
			To:   time.Date(2026, 12, 14, 0, 0, 0, 0, time.UTC),
		},
	})
	require.NoError(t, err)

	var ids []string
	for _, c := range out.Contexts {
		ids = append(ids, c.ArticleID)
	}
	assert.Equal(t, []string{"inside", "undated"}, ids)
}
