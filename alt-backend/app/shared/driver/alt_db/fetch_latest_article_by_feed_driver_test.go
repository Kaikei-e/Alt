package alt_db

import (
	"alt/domain"
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/pashagolub/pgxmock/v6"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestAltDBRepository_FetchLatestArticleByFeedID_NilRepository(t *testing.T) {
	var r *ArticleRepository
	_, err := r.FetchLatestArticleByFeedID(context.Background(), uuid.New())
	require.Error(t, err)
	assert.Contains(t, err.Error(), "database connection not available")
}

func TestAltDBRepository_FetchLatestArticleByFeedID_NilPool(t *testing.T) {
	r := &ArticleRepository{pool: nil}
	_, err := r.FetchLatestArticleByFeedID(context.Background(), uuid.New())
	require.Error(t, err)
	assert.Contains(t, err.Error(), "database connection not available")
}

func TestAltDBRepository_FetchLatestArticleByFeedID_RequiresUserContext(t *testing.T) {
	mock, err := pgxmock.NewPool()
	require.NoError(t, err)
	defer mock.Close()

	repo := &ArticleRepository{pool: mock}
	feedID := uuid.New()

	_, err = repo.FetchLatestArticleByFeedID(context.Background(), feedID)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "user id")

	nilUserCtx := domain.SetUserContext(context.Background(), &domain.UserContext{
		UserID:    uuid.Nil,
		ExpiresAt: time.Now().Add(time.Hour),
	})
	_, err = repo.FetchLatestArticleByFeedID(nilUserCtx, feedID)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "user id")

	require.NoError(t, mock.ExpectationsWereMet())
}

func TestAltDBRepository_FetchLatestArticleByFeedID_ScopesByUserAndExcludesDeleted(t *testing.T) {
	mock, err := pgxmock.NewPool()
	require.NoError(t, err)
	defer mock.Close()

	repo := &ArticleRepository{pool: mock}
	feedID := uuid.New()
	userID := uuid.MustParse("11111111-1111-4111-8111-111111111111")
	ctx := domain.SetUserContext(context.Background(), &domain.UserContext{
		UserID:    userID,
		Email:     "u@example.com",
		TenantID:  userID,
		ExpiresAt: time.Now().Add(time.Hour),
	})

	mock.ExpectQuery(`FROM articles[\s\S]*feed_id = \$1[\s\S]*user_id = \$2[\s\S]*deleted_at IS NULL`).
		WithArgs(feedID, userID).
		WillReturnRows(pgxmock.NewRows([]string{"id", "title", "content", "url"}).
			AddRow("a1", "Title", "Body", "https://example.com/a1"))

	got, err := repo.FetchLatestArticleByFeedID(ctx, feedID)
	require.NoError(t, err)
	require.NotNil(t, got)
	assert.Equal(t, "a1", got.ID)
	require.NoError(t, mock.ExpectationsWereMet())
}
