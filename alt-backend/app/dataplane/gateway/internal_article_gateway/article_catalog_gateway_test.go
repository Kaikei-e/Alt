package internal_article_gateway

import (
	"testing"
	"time"

	"alt/dataplane/port/internal_article_port"
	"alt/shared/driver/alt_db"
	"alt/utils/logger"

	"github.com/google/uuid"
	"github.com/pashagolub/pgxmock/v6"
	"github.com/stretchr/testify/require"
)

type recentTime struct{}

func (recentTime) Match(v any) bool {
	at, ok := v.(time.Time)
	return ok && time.Since(at) < time.Minute
}

func TestSaveArticleSummary_RecordsTheVersionInTheSameTransaction(t *testing.T) {
	logger.InitLogger()
	mock, err := pgxmock.NewPool()
	require.NoError(t, err)
	defer mock.Close()
	articleID, userID := uuid.New(), uuid.New()

	mock.ExpectBegin()
	mock.ExpectExec("INSERT INTO article_summaries").
		WithArgs(articleID.String(), userID.String(), "", "Example summary.").
		WillReturnResult(pgxmock.NewResult("INSERT", 1))
	mock.ExpectExec("INSERT INTO summary_versions").
		WithArgs(pgxmock.AnyArg(), articleID, userID, recentTime{}, "pre-processor", "", "",
			(*float64)(nil), "Example summary.", (*uuid.UUID)(nil)).
		WillReturnResult(pgxmock.NewResult("INSERT", 1))
	mock.ExpectCommit()
	mock.ExpectRollback()

	require.NoError(t, NewArticleCatalogGateway(alt_db.NewAltDBRepository(mock)).SaveArticleSummary(t.Context(),
		internal_article_port.SaveArticleSummaryParams{
			ArticleID:    articleID.String(),
			UserID:       userID.String(),
			Summary:      "Example summary.",
			VersionModel: "pre-processor",
		}))
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestSaveArticleSummary_WritesNoVersionWithoutAModel(t *testing.T) {
	logger.InitLogger()
	mock, err := pgxmock.NewPool()
	require.NoError(t, err)
	defer mock.Close()
	articleID, userID := uuid.NewString(), uuid.NewString()

	mock.ExpectExec("INSERT INTO article_summaries").
		WithArgs(articleID, userID, "Example article", "Example summary.").
		WillReturnResult(pgxmock.NewResult("INSERT", 1))

	require.NoError(t, NewArticleCatalogGateway(alt_db.NewAltDBRepository(mock)).SaveArticleSummary(t.Context(),
		internal_article_port.SaveArticleSummaryParams{
			ArticleID:    articleID,
			UserID:       userID,
			ArticleTitle: "Example article",
			Summary:      "Example summary.",
		}))
	require.NoError(t, mock.ExpectationsWereMet())
}
