package alt_db

import (
	"alt/domain"
	"context"
	"regexp"
	"testing"
	"time"

	"github.com/google/uuid"
	pgxmock "github.com/pashagolub/pgxmock/v6"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRecapRepository_FetchRecapArticles_FiltersByAllowedHosts(t *testing.T) {
	mock, err := pgxmock.NewPool()
	require.NoError(t, err)
	defer mock.Close()

	repo := NewRecapRepository(mock)
	from := time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)
	to := time.Date(2026, 6, 2, 0, 0, 0, 0, time.UTC)
	hosts := []string{"alpha.example.com"}
	articleID := uuid.New()

	rows := pgxmock.NewRows([]string{"total_count", "id", "title", "fulltext", "url", "published_at", "lang_hint"}).
		AddRow(1, articleID, "Title", "Body", "https://alpha.example.com/1", from, nil)

	mock.ExpectQuery(regexp.QuoteMeta(recapArticlesQuery)).
		WithArgs(from, to, 0, 10, hosts).
		WillReturnRows(rows)

	page, err := repo.FetchRecapArticles(context.Background(), domain.RecapArticlesQuery{
		From:     from,
		To:       to,
		Page:     1,
		PageSize: 10,
	}, hosts)
	require.NoError(t, err)
	assert.Equal(t, 1, page.Total)
	require.Len(t, page.Articles, 1)
	assert.Equal(t, articleID, page.Articles[0].ID)
	assert.Contains(t, recapArticlesQuery, aiMaterialHostMatchSQL("a.url", 5))
	require.NoError(t, mock.ExpectationsWereMet())

	mock.ExpectQuery(regexp.QuoteMeta(recapArticlesQuery)).
		WithArgs(from, to, 0, 10, []string{}).
		WillReturnRows(pgxmock.NewRows([]string{"total_count", "id", "title", "fulltext", "url", "published_at", "lang_hint"}))

	emptyPage, err := repo.FetchRecapArticles(context.Background(), domain.RecapArticlesQuery{
		From:     from,
		To:       to,
		Page:     1,
		PageSize: 10,
	}, nil)
	require.NoError(t, err)
	assert.Equal(t, 0, emptyPage.Total)
	assert.Empty(t, emptyPage.Articles)
	require.NoError(t, mock.ExpectationsWereMet())
}
