package alt_db

import (
	"alt/domain"
	"alt/utils/logger"
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/pashagolub/pgxmock/v6"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func cooccurrenceUserContext(userID uuid.UUID) context.Context {
	return domain.SetUserContext(context.Background(), &domain.UserContext{
		UserID:    userID,
		Email:     "u@example.com",
		TenantID:  userID,
		ExpiresAt: time.Now().Add(time.Hour),
	})
}

func TestTagRepository_FetchTagCooccurrences_EmptyInputSkipsQuery(t *testing.T) {
	logger.InitLogger()
	mock, err := pgxmock.NewPool()
	require.NoError(t, err)
	defer mock.Close()

	repo := NewTagRepository(mock)
	ctx := cooccurrenceUserContext(testTagUserID)

	items, err := repo.FetchTagCooccurrences(ctx, nil)
	require.NoError(t, err)
	assert.Nil(t, items)

	items, err = repo.FetchTagCooccurrences(ctx, []string{})
	require.NoError(t, err)
	assert.Nil(t, items)

	require.NoError(t, mock.ExpectationsWereMet())
}

func TestTagRepository_FetchTagCooccurrences_RequiresUserContext(t *testing.T) {
	logger.InitLogger()
	mock, err := pgxmock.NewPool()
	require.NoError(t, err)
	defer mock.Close()

	repo := NewTagRepository(mock)

	_, err = repo.FetchTagCooccurrences(context.Background(), []string{"rust", "tokio"})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "user id")

	_, err = repo.FetchTagCooccurrences(cooccurrenceUserContext(uuid.Nil), []string{"rust", "tokio"})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "user id")

	require.NoError(t, mock.ExpectationsWereMet())
}

func TestTagRepository_FetchTagCooccurrences_ScopesByUserAndExcludesDeleted(t *testing.T) {
	logger.InitLogger()
	mock, err := pgxmock.NewPool()
	require.NoError(t, err)
	defer mock.Close()

	repo := NewTagRepository(mock)
	tagNames := []string{"rust", "tokio"}

	mock.ExpectQuery(`tag_counts AS \([\s\S]*JOIN articles a ON a\.id = at\.article_id[\s\S]*a\.user_id = \$2[\s\S]*a\.deleted_at IS NULL[\s\S]*pair_counts AS \([\s\S]*JOIN articles a ON a\.id = at1\.article_id[\s\S]*a\.user_id = \$2[\s\S]*a\.deleted_at IS NULL`).
		WithArgs(tagNames, testTagUserID).
		WillReturnRows(pgxmock.NewRows([]string{"tag_a", "tag_b", "shared_count"}).
			AddRow("rust", "tokio", 3))

	items, err := repo.FetchTagCooccurrences(cooccurrenceUserContext(testTagUserID), tagNames)
	require.NoError(t, err)
	require.Len(t, items, 1)
	assert.Equal(t, "rust", items[0].TagNameA)
	assert.Equal(t, "tokio", items[0].TagNameB)
	assert.Equal(t, 3, items[0].SharedCount)
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestTagRepository_FetchTagCooccurrences_ScanAndRowsErrors(t *testing.T) {
	logger.InitLogger()
	mock, err := pgxmock.NewPool()
	require.NoError(t, err)
	defer mock.Close()

	repo := NewTagRepository(mock)
	ctx := cooccurrenceUserContext(testTagUserID)
	tagNames := []string{"rust", "tokio"}

	mock.ExpectQuery("SELECT").
		WithArgs(tagNames, testTagUserID).
		WillReturnRows(pgxmock.NewRows([]string{"tag_a", "tag_b", "shared_count"}).
			AddRow("rust", "tokio", "not-an-int"))

	items, err := repo.FetchTagCooccurrences(ctx, tagNames)
	require.Error(t, err)
	assert.Nil(t, items)

	mock.ExpectQuery("SELECT").
		WithArgs(tagNames, testTagUserID).
		WillReturnRows(pgxmock.NewRows([]string{"tag_a", "tag_b", "shared_count"}).
			AddRow("rust", "tokio", 5).
			RowError(0, errors.New("stream interrupted")))

	items, err = repo.FetchTagCooccurrences(ctx, tagNames)
	require.Error(t, err)
	assert.Nil(t, items)

	require.NoError(t, mock.ExpectationsWereMet())
}
