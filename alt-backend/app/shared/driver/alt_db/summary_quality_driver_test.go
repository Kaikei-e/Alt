package alt_db

import (
	"context"
	"testing"
	"time"

	pgxmock "github.com/pashagolub/pgxmock/v6"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestFindArticlesWithSummaries_FiltersByAllowedHosts(t *testing.T) {
	mock, err := pgxmock.NewPool()
	require.NoError(t, err)
	defer mock.Close()

	repo := &SummaryRepository{pool: mock}
	now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	hosts := []string{"alpha.example.com"}

	t.Run("first page filters by allowed hosts", func(t *testing.T) {
		rows := pgxmock.NewRows([]string{"article_id", "content", "url", "id", "summary_japanese", "created_at"}).
			AddRow("a1", "Body", "https://alpha.example.com/1", "s1", "Summary", now)

		mock.ExpectQuery(`substring\(lower\(a\.url\) from '.*'\) = ANY\(\$2::text\[\]\)`).
			WithArgs(10, hosts).
			WillReturnRows(rows)

		got, nextAt, nextID, err := repo.FindArticlesWithSummaries(context.Background(), nil, "", 10, hosts)
		require.NoError(t, err)
		require.Len(t, got, 1)
		assert.Equal(t, "a1", got[0].ArticleID)
		assert.Equal(t, "s1", nextID)
		require.NotNil(t, nextAt)
		assert.NoError(t, mock.ExpectationsWereMet())
	})

	t.Run("paginated filters by allowed hosts", func(t *testing.T) {
		cursor := now.Add(-time.Hour)
		rows := pgxmock.NewRows([]string{"article_id", "content", "url", "id", "summary_japanese", "created_at"})

		mock.ExpectQuery(`substring\(lower\(a\.url\) from '.*'\) = ANY\(\$4::text\[\]\)`).
			WithArgs(cursor, "s1", 10, hosts).
			WillReturnRows(rows)

		got, _, _, err := repo.FindArticlesWithSummaries(context.Background(), &cursor, "s1", 10, hosts)
		require.NoError(t, err)
		assert.Empty(t, got)
		assert.NoError(t, mock.ExpectationsWereMet())
	})

	t.Run("nil host list passes empty non-nil slice", func(t *testing.T) {
		rows := pgxmock.NewRows([]string{"article_id", "content", "url", "id", "summary_japanese", "created_at"})

		mock.ExpectQuery(`substring\(lower\(a\.url\) from '.*'\) = ANY\(\$2::text\[\]\)`).
			WithArgs(10, []string{}).
			WillReturnRows(rows)

		got, _, _, err := repo.FindArticlesWithSummaries(context.Background(), nil, "", 10, nil)
		require.NoError(t, err)
		assert.Empty(t, got)
		assert.NoError(t, mock.ExpectationsWereMet())
	})
}
