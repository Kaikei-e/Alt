package alt_db

import (
	"alt/utils/logger"
	"bytes"
	"context"
	"log/slog"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	pgxmock "github.com/pashagolub/pgxmock/v6"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func init() {
	// Initialize logger for tests
	var buf bytes.Buffer
	testLogger := slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelInfo}))
	logger.Logger = testLogger
}

func TestAltDBRepository_FetchRecentArticles_Success(t *testing.T) {
	mock, err := pgxmock.NewPool()
	require.NoError(t, err)
	defer mock.Close()

	repo := &ArticleRepository{pool: mock}

	ctx := context.Background()
	since := time.Now().Add(-24 * time.Hour)
	limit := 10
	hosts := []string{"example.com"}

	articleID := uuid.New()
	feedID := uuid.New()
	publishedAt := time.Now().Add(-6 * time.Hour)
	savedAt := time.Now().Add(-2 * time.Hour)
	tags := []string{"tech", "news"}

	// Mock article query with tags
	articleRows := pgxmock.NewRows([]string{
		"id", "feed_id", "title", "url", "content", "published_at", "pub_date", "created_at", "tags",
	}).AddRow(
		articleID, feedID, "Test Article", "https://example.com/article", "Article content", nil, &publishedAt, savedAt, tags,
	)

	mock.ExpectQuery("SELECT").
		WithArgs(pgxmock.AnyArg(), hosts, limit).
		WillReturnRows(articleRows)

	articles, err := repo.FetchRecentArticles(ctx, since, limit, hosts)
	require.NoError(t, err)
	assert.Len(t, articles, 1)
	assert.Equal(t, articleID, articles[0].ID)
	assert.Equal(t, "Test Article", articles[0].Title)
	assert.Equal(t, "https://example.com/article", articles[0].URL)
	assert.Equal(t, feedID, articles[0].FeedID)
	assert.Contains(t, articles[0].Tags, "tech")
	assert.Contains(t, articles[0].Tags, "news")
	assert.Equal(t, publishedAt, articles[0].PublishedAt)
	assert.Equal(t, savedAt, articles[0].CreatedAt)

	require.NoError(t, mock.ExpectationsWereMet())
}

func TestAltDBRepository_FetchRecentArticles_MultipleArticles(t *testing.T) {
	mock, err := pgxmock.NewPool()
	require.NoError(t, err)
	defer mock.Close()

	repo := &ArticleRepository{pool: mock}

	ctx := context.Background()
	since := time.Now().Add(-24 * time.Hour)
	limit := 10
	hosts := []string{"example.com"}

	article1ID := uuid.New()
	article2ID := uuid.New()
	feedID := uuid.New()
	time1 := time.Now().Add(-1 * time.Hour)
	time2 := time.Now().Add(-2 * time.Hour)

	articleRows := pgxmock.NewRows([]string{
		"id", "feed_id", "title", "url", "content", "published_at", "pub_date", "created_at", "tags",
	}).
		AddRow(article1ID, feedID, "Article 1", "https://example.com/1", "Content 1", &time1, nil, time1, []string{"tech"}).
		AddRow(article2ID, feedID, "Article 2", "https://example.com/2", "Content 2", nil, nil, time2, []string{})

	mock.ExpectQuery("SELECT").
		WithArgs(pgxmock.AnyArg(), hosts, limit).
		WillReturnRows(articleRows)

	articles, err := repo.FetchRecentArticles(ctx, since, limit, hosts)
	require.NoError(t, err)
	assert.Len(t, articles, 2)
	assert.Equal(t, "Article 1", articles[0].Title)
	assert.Equal(t, "Article 2", articles[1].Title)
	assert.True(t, articles[1].PublishedAt.IsZero(), "an unknown date must not be filled with the save time")

	require.NoError(t, mock.ExpectationsWereMet())
}

func TestAltDBRepository_FetchRecentArticles_EmptyResult(t *testing.T) {
	mock, err := pgxmock.NewPool()
	require.NoError(t, err)
	defer mock.Close()

	repo := &ArticleRepository{pool: mock}

	ctx := context.Background()
	since := time.Now().Add(-24 * time.Hour)
	limit := 10
	hosts := []string{"example.com"}

	articleRows := pgxmock.NewRows([]string{
		"id", "feed_id", "title", "url", "content", "published_at", "pub_date", "created_at", "tags",
	})

	mock.ExpectQuery("SELECT").
		WithArgs(pgxmock.AnyArg(), hosts, limit).
		WillReturnRows(articleRows)

	articles, err := repo.FetchRecentArticles(ctx, since, limit, hosts)
	require.NoError(t, err)
	assert.Empty(t, articles)

	require.NoError(t, mock.ExpectationsWereMet())
}

func TestAltDBRepository_FetchRecentArticles_NilRepository(t *testing.T) {
	ctx := context.Background()
	since := time.Now().Add(-24 * time.Hour)
	limit := 10

	var repo *ArticleRepository
	_, err := repo.FetchRecentArticles(ctx, since, limit, nil)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "database connection not available")
}

func TestAltDBRepository_FetchRecentArticles_NilPool(t *testing.T) {
	ctx := context.Background()
	since := time.Now().Add(-24 * time.Hour)
	limit := 10

	repo := &ArticleRepository{}
	_, err := repo.FetchRecentArticles(ctx, since, limit, nil)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "database connection not available")
}

func TestAltDBRepository_FetchRecentArticles_LimitBounds(t *testing.T) {
	mock, err := pgxmock.NewPool()
	require.NoError(t, err)
	defer mock.Close()

	repo := &ArticleRepository{pool: mock}
	ctx := context.Background()
	since := time.Now().Add(-24 * time.Hour)
	hosts := []string{"example.com"}

	t.Run("negative limit fetches all articles (no limit)", func(t *testing.T) {
		articleRows := pgxmock.NewRows([]string{
			"id", "feed_id", "title", "url", "content", "published_at", "pub_date", "created_at", "tags",
		})

		// When limit <= 0, no LIMIT clause is applied (only time constraint and host filter)
		mock.ExpectQuery("SELECT").
			WithArgs(pgxmock.AnyArg(), hosts).
			WillReturnRows(articleRows)

		_, err := repo.FetchRecentArticles(ctx, since, -1, hosts)
		require.NoError(t, err)
		require.NoError(t, mock.ExpectationsWereMet())
	})

	t.Run("zero limit means no limit - only time constraint", func(t *testing.T) {
		articleRows := pgxmock.NewRows([]string{
			"id", "feed_id", "title", "url", "content", "published_at", "pub_date", "created_at", "tags",
		})

		// When limit=0, query should only have 'since' and host filter parameters (no LIMIT clause)
		mock.ExpectQuery("SELECT").
			WithArgs(pgxmock.AnyArg(), hosts).
			WillReturnRows(articleRows)

		_, err := repo.FetchRecentArticles(ctx, since, 0, hosts)
		require.NoError(t, err)
		require.NoError(t, mock.ExpectationsWereMet())
	})

	t.Run("positive limit applies LIMIT clause", func(t *testing.T) {
		articleRows := pgxmock.NewRows([]string{
			"id", "feed_id", "title", "url", "content", "published_at", "pub_date", "created_at", "tags",
		})

		mock.ExpectQuery("SELECT").
			WithArgs(pgxmock.AnyArg(), hosts, 50).
			WillReturnRows(articleRows)

		_, err := repo.FetchRecentArticles(ctx, since, 50, hosts)
		require.NoError(t, err)
		require.NoError(t, mock.ExpectationsWereMet())
	})
}

func TestAltDBRepository_FetchRecentArticles_QueryError(t *testing.T) {
	mock, err := pgxmock.NewPool()
	require.NoError(t, err)
	defer mock.Close()

	repo := &ArticleRepository{pool: mock}

	ctx := context.Background()
	since := time.Now().Add(-24 * time.Hour)
	limit := 10
	hosts := []string{"example.com"}

	mock.ExpectQuery("SELECT").
		WithArgs(pgxmock.AnyArg(), hosts, limit).
		WillReturnError(pgx.ErrNoRows)

	_, err = repo.FetchRecentArticles(ctx, since, limit, hosts)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "error fetching recent articles")

	require.NoError(t, mock.ExpectationsWereMet())
}

func TestArticleRepository_FetchRecentArticles_FiltersByAllowedHosts(t *testing.T) {
	mock, err := pgxmock.NewPool()
	require.NoError(t, err)
	defer mock.Close()

	repo := &ArticleRepository{pool: mock}
	ctx := context.Background()
	since := time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)
	hosts := []string{"alpha.example.com"}
	articleID := uuid.New()
	feedID := uuid.New()
	cols := []string{"id", "feed_id", "title", "url", "content", "published_at", "pub_date", "created_at", "tags"}

	t.Run("no limit includes host filter at $2", func(t *testing.T) {
		mock.ExpectQuery(`substring\(lower\(a\.url\) from '.*'\) = ANY\(\$2::text\[\]\)`).
			WithArgs(since, hosts).
			WillReturnRows(pgxmock.NewRows(cols).AddRow(articleID, feedID, "T", "https://alpha.example.com/1", "C", nil, nil, since, []string{}))

		got, err := repo.FetchRecentArticles(ctx, since, 0, hosts)
		require.NoError(t, err)
		require.Len(t, got, 1)
		assert.NoError(t, mock.ExpectationsWereMet())
	})

	t.Run("positive limit includes host filter at $2 and limit at $3", func(t *testing.T) {
		mock.ExpectQuery(`substring\(lower\(a\.url\) from '.*'\) = ANY\(\$2::text\[\]\).*LIMIT \$3`).
			WithArgs(since, hosts, 50).
			WillReturnRows(pgxmock.NewRows(cols).AddRow(articleID, feedID, "T", "https://alpha.example.com/1", "C", nil, nil, since, []string{}))

		got, err := repo.FetchRecentArticles(ctx, since, 50, hosts)
		require.NoError(t, err)
		require.Len(t, got, 1)
		assert.NoError(t, mock.ExpectationsWereMet())
	})

	t.Run("nil host list passes empty non-nil slice", func(t *testing.T) {
		mock.ExpectQuery(`substring\(lower\(a\.url\) from '.*'\) = ANY\(\$2::text\[\]\)`).
			WithArgs(since, []string{}).
			WillReturnRows(pgxmock.NewRows(cols))

		got, err := repo.FetchRecentArticles(ctx, since, 0, nil)
		require.NoError(t, err)
		assert.Empty(t, got)
		assert.NoError(t, mock.ExpectationsWereMet())
	})
}
