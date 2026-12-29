package alt_db

import (
	"context"
	"regexp"
	"testing"
	"time"

	"alt/domain"
	"alt/utils/logger"

	"github.com/google/uuid"
	pgxmock "github.com/pashagolub/pgxmock/v6"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestFetchArticlesByTagForUser_ScopesByUserAndPreventsCrossUserRead(t *testing.T) {
	logger.InitLogger()
	mock, err := pgxmock.NewPool()
	require.NoError(t, err)
	defer mock.Close()

	repo := &TagRepository{pool: mock}
	userA := uuid.MustParse("11111111-1111-4111-8111-111111111111")
	userB := uuid.MustParse("99999999-9999-4999-8999-999999999999")
	tagID := "22222222-2222-4222-8222-222222222222"
	now := time.Date(2026, 7, 31, 9, 0, 0, 0, time.UTC)
	cols := []string{"id", "title", "url", "created_at", "feed_id", "feed_title"}

	mock.ExpectQuery(regexp.QuoteMeta(fetchArticlesByTagFirstPageWithUserQuery)).
		WithArgs(tagID, userA, 20).
		WillReturnRows(pgxmock.NewRows(cols).
			AddRow("a1", "Private A", "https://example.com/a", now, "f1", "Feed A"))

	articlesA, err := repo.FetchArticlesByTagForUser(context.Background(), tagID, &userA, nil, 20)
	require.NoError(t, err)
	require.Len(t, articlesA, 1)
	assert.Equal(t, "Private A", articlesA[0].Title)

	mock.ExpectQuery(regexp.QuoteMeta(fetchArticlesByTagFirstPageWithUserQuery)).
		WithArgs(tagID, userB, 20).
		WillReturnRows(pgxmock.NewRows(cols))

	articlesB, err := repo.FetchArticlesByTagForUser(context.Background(), tagID, &userB, nil, 20)
	require.NoError(t, err)
	assert.Empty(t, articlesB)

	require.NoError(t, mock.ExpectationsWereMet())
}

func TestFetchArticlesByTagForUser_RejectsMissingUser(t *testing.T) {
	logger.InitLogger()
	mock, err := pgxmock.NewPool()
	require.NoError(t, err)
	defer mock.Close()

	repo := &TagRepository{pool: mock}
	tagID := "22222222-2222-4222-8222-222222222222"

	articles, err := repo.FetchArticlesByTagForUser(context.Background(), tagID, nil, nil, 20)
	require.Error(t, err)
	require.ErrorContains(t, err, "user")
	assert.Nil(t, articles)

	ctxWithUser := domain.SetUserContext(context.Background(), &domain.UserContext{UserID: uuid.New()})
	articles, err = repo.FetchArticlesByTagForUser(ctxWithUser, tagID, nil, nil, 20)
	require.Error(t, err)
	require.ErrorContains(t, err, "user")
	assert.Nil(t, articles)

	require.NoError(t, mock.ExpectationsWereMet())
}

func TestFetchArticlesByTagNameForUser_ScopesByUserAndPreventsCrossUserRead(t *testing.T) {
	logger.InitLogger()
	mock, err := pgxmock.NewPool()
	require.NoError(t, err)
	defer mock.Close()

	repo := &TagRepository{pool: mock}
	userA := uuid.MustParse("11111111-1111-4111-8111-111111111111")
	userB := uuid.MustParse("99999999-9999-4999-8999-999999999999")
	now := time.Date(2026, 7, 31, 9, 0, 0, 0, time.UTC)
	cols := []string{"id", "title", "url", "created_at", "feed_id", "feed_title"}

	mock.ExpectQuery(regexp.QuoteMeta(fetchArticlesByTagNameFirstPageWithUserQuery)).
		WithArgs("golang", userA, 20).
		WillReturnRows(pgxmock.NewRows(cols).
			AddRow("a1", "Private A", "https://example.com/a", now, "f1", "Feed A"))

	articlesA, err := repo.FetchArticlesByTagNameForUser(context.Background(), "golang", &userA, nil, 20)
	require.NoError(t, err)
	require.Len(t, articlesA, 1)
	assert.Equal(t, "Private A", articlesA[0].Title)

	mock.ExpectQuery(regexp.QuoteMeta(fetchArticlesByTagNameFirstPageWithUserQuery)).
		WithArgs("golang", userB, 20).
		WillReturnRows(pgxmock.NewRows(cols))

	articlesB, err := repo.FetchArticlesByTagNameForUser(context.Background(), "golang", &userB, nil, 20)
	require.NoError(t, err)
	assert.Empty(t, articlesB)

	require.NoError(t, mock.ExpectationsWereMet())
}

func TestFetchArticlesByTagNameForUser_RejectsMissingUser(t *testing.T) {
	logger.InitLogger()
	mock, err := pgxmock.NewPool()
	require.NoError(t, err)
	defer mock.Close()

	repo := &TagRepository{pool: mock}

	articles, err := repo.FetchArticlesByTagNameForUser(context.Background(), "golang", nil, nil, 20)
	require.Error(t, err)
	require.ErrorContains(t, err, "user")
	assert.Nil(t, articles)

	ctxWithUser := domain.SetUserContext(context.Background(), &domain.UserContext{UserID: uuid.New()})
	articles, err = repo.FetchArticlesByTagNameForUser(ctxWithUser, "golang", nil, nil, 20)
	require.Error(t, err)
	require.ErrorContains(t, err, "user")
	assert.Nil(t, articles)

	require.NoError(t, mock.ExpectationsWereMet())
}

func TestFetchArticlesByTagName_FiltersByAllowedHosts(t *testing.T) {
	logger.InitLogger()
	mock, err := pgxmock.NewPool()
	require.NoError(t, err)
	defer mock.Close()

	repo := &TagRepository{pool: mock}
	userID := uuid.MustParse("11111111-1111-4111-8111-111111111111")
	now := time.Date(2026, 7, 31, 9, 0, 0, 0, time.UTC)
	cursor := time.Date(2026, 7, 31, 12, 0, 0, 0, time.UTC)
	hosts := []string{"alpha.example.com"}
	cols := []string{"id", "title", "url", "created_at", "feed_id", "feed_title"}

	t.Run("first page filters by allowed hosts", func(t *testing.T) {
		mock.ExpectQuery(regexp.QuoteMeta(fetchArticlesByTagNameFirstPageQuery)).
			WithArgs("golang", userID, 20, hosts).
			WillReturnRows(pgxmock.NewRows(cols).AddRow("a1", "Title 1", "https://alpha.example.com/1", now, "f1", "Feed 1"))

		got, err := repo.FetchArticlesByTagName(context.Background(), "golang", &userID, nil, 20, hosts)
		require.NoError(t, err)
		require.Len(t, got, 1)
		assert.Contains(t, fetchArticlesByTagNameFirstPageQuery, aiMaterialHostMatchSQL("a.url", 4))
		assert.NoError(t, mock.ExpectationsWereMet())
	})

	t.Run("paginated filters by allowed hosts", func(t *testing.T) {
		mock.ExpectQuery(regexp.QuoteMeta(fetchArticlesByTagNamePaginatedQuery)).
			WithArgs("golang", userID, &cursor, 20, hosts).
			WillReturnRows(pgxmock.NewRows(cols))

		got, err := repo.FetchArticlesByTagName(context.Background(), "golang", &userID, &cursor, 20, hosts)
		require.NoError(t, err)
		assert.Empty(t, got)
		assert.Contains(t, fetchArticlesByTagNamePaginatedQuery, aiMaterialHostMatchSQL("a.url", 5))
		assert.NoError(t, mock.ExpectationsWereMet())
	})

	t.Run("nil host list passes empty non-nil slice", func(t *testing.T) {
		mock.ExpectQuery(regexp.QuoteMeta(fetchArticlesByTagNameFirstPageQuery)).
			WithArgs("golang", userID, 20, []string{}).
			WillReturnRows(pgxmock.NewRows(cols))

		got, err := repo.FetchArticlesByTagName(context.Background(), "golang", &userID, nil, 20, nil)
		require.NoError(t, err)
		assert.Empty(t, got)
		assert.NoError(t, mock.ExpectationsWereMet())
	})
}
