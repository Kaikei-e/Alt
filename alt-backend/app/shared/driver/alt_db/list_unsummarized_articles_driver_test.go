package alt_db

import (
	"context"
	"testing"
	"time"

	pgxmock "github.com/pashagolub/pgxmock/v6"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestListUnsummarizedArticles_FiltersByAllowedHosts(t *testing.T) {
	mock, err := pgxmock.NewPool()
	require.NoError(t, err)
	defer mock.Close()

	repo := &InternalRepository{pool: mock}
	now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	hosts := []string{"alpha.example.com", "beta.example.com"}

	t.Run("first page includes host filter and limit args", func(t *testing.T) {
		rows := pgxmock.NewRows([]string{"id", "title", "content", "url", "created_at", "user_id"}).
			AddRow("a1", "Title", "Body", "https://alpha.example.com/1", now, "u1")

		mock.ExpectQuery(`substring\(lower\(x\.url\) from '.*'\) FROM articles x WHERE x\.id = \w+\.id\) = ANY\(\$2::text\[\]\)`).
			WithArgs(20, hosts).
			WillReturnRows(rows)

		got, nextAt, nextID, err := repo.ListUnsummarizedArticles(context.Background(), nil, "", 20, hosts)
		require.NoError(t, err)
		require.Len(t, got, 1)
		assert.Equal(t, "a1", got[0].ID)
		assert.Equal(t, "a1", nextID)
		require.NotNil(t, nextAt)
		assert.NoError(t, mock.ExpectationsWereMet())
	})

	t.Run("paginated includes cursor limit and host filter", func(t *testing.T) {
		cursor := now.Add(-time.Hour)
		rows := pgxmock.NewRows([]string{"id", "title", "content", "url", "created_at", "user_id"})

		mock.ExpectQuery(`substring\(lower\(x\.url\) from '.*'\) FROM articles x WHERE x\.id = \w+\.id\) = ANY\(\$4::text\[\]\)`).
			WithArgs(cursor, "a1", 20, hosts).
			WillReturnRows(rows)

		got, _, _, err := repo.ListUnsummarizedArticles(context.Background(), &cursor, "a1", 20, hosts)
		require.NoError(t, err)
		assert.Empty(t, got)
		assert.NoError(t, mock.ExpectationsWereMet())
	})

	t.Run("nil host list passes empty non-nil slice", func(t *testing.T) {
		rows := pgxmock.NewRows([]string{"id", "title", "content", "url", "created_at", "user_id"})

		mock.ExpectQuery(`substring\(lower\(x\.url\) from '.*'\) FROM articles x WHERE x\.id = \w+\.id\) = ANY\(\$2::text\[\]\)`).
			WithArgs(20, []string{}).
			WillReturnRows(rows)

		got, _, _, err := repo.ListUnsummarizedArticles(context.Background(), nil, "", 20, nil)
		require.NoError(t, err)
		assert.Empty(t, got)
		assert.NoError(t, mock.ExpectationsWereMet())
	})
}

func TestHasUnsummarizedArticles_FiltersByAllowedHosts(t *testing.T) {
	mock, err := pgxmock.NewPool()
	require.NoError(t, err)
	defer mock.Close()

	repo := &InternalRepository{pool: mock}

	t.Run("passes allowed hosts", func(t *testing.T) {
		hosts := []string{"alpha.example.com"}
		mock.ExpectQuery(`substring\(lower\(x\.url\) from '.*'\) FROM articles x WHERE x\.id = \w+\.id\) = ANY\(\$1::text\[\]\)`).
			WithArgs(hosts).
			WillReturnRows(pgxmock.NewRows([]string{"exists"}).AddRow(true))

		has, err := repo.HasUnsummarizedArticles(context.Background(), hosts)
		require.NoError(t, err)
		assert.True(t, has)
		assert.NoError(t, mock.ExpectationsWereMet())
	})

	t.Run("nil host list passes empty slice", func(t *testing.T) {
		mock.ExpectQuery(`substring\(lower\(x\.url\) from '.*'\) FROM articles x WHERE x\.id = \w+\.id\) = ANY\(\$1::text\[\]\)`).
			WithArgs([]string{}).
			WillReturnRows(pgxmock.NewRows([]string{"exists"}).AddRow(false))

		has, err := repo.HasUnsummarizedArticles(context.Background(), nil)
		require.NoError(t, err)
		assert.False(t, has)
		assert.NoError(t, mock.ExpectationsWereMet())
	})
}
