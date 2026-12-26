//go:build integration

package alt_db

import (
	"context"
	"testing"
	"time"

	"alt/domain"
	"alt/test_utils/pgtest"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func insertArticle(t *testing.T, repo *SummaryRepository, userID uuid.UUID, title string) uuid.UUID {
	t.Helper()

	id := uuid.New()
	_, err := repo.pool.Exec(context.Background(),
		`INSERT INTO articles (id, title, content, url, user_id) VALUES ($1, $2, 'Example body.', $3, $4)`,
		id, title, "https://example.com/"+id.String(), userID)
	require.NoError(t, err)
	return id
}

func versionOf(articleID, userID uuid.UUID, generatedAt time.Time, text string) domain.SummaryVersion {
	return domain.SummaryVersion{
		SummaryVersionID: uuid.New(),
		ArticleID:        articleID,
		UserID:           userID,
		GeneratedAt:      generatedAt,
		Model:            "pgtest",
		SummaryText:      text,
	}
}

func saveVersioned(t *testing.T, repo *SummaryRepository, sv domain.SummaryVersion) uuid.UUID {
	t.Helper()
	require.NoError(t, repo.SaveVersionedArticleSummary(context.Background(), "", sv))
	return sv.SummaryVersionID
}

func owedIDs(t *testing.T, repo *SummaryRepository, limit int) []uuid.UUID {
	t.Helper()
	owed, err := repo.ListOwedSummaryVersions(context.Background(), limit)
	require.NoError(t, err)
	var ids []uuid.UUID
	for _, v := range owed {
		ids = append(ids, v.SummaryVersionID)
	}
	return ids
}

func TestSaveVersionedArticleSummary_WritesBothRowsOrNeither(t *testing.T) {
	repo := NewSummaryRepository(pgtest.NewDB(t))
	ctx := context.Background()
	userID := uuid.New()
	articleID := insertArticle(t, repo, userID, "Example article")

	first := versionOf(articleID, userID, epoch, "First summary.")
	require.NoError(t, repo.SaveVersionedArticleSummary(ctx, "Example title", first))

	clash := versionOf(articleID, userID, epoch.Add(time.Minute), "Second summary.")
	clash.SummaryVersionID = first.SummaryVersionID
	require.Error(t, repo.SaveVersionedArticleSummary(ctx, "Example title", clash))

	var saved string
	require.NoError(t, repo.pool.QueryRow(ctx,
		`SELECT summary_japanese FROM article_summaries WHERE article_id = $1`, articleID).Scan(&saved))
	require.Equal(t, "First summary.", saved, "a summary whose version cannot be written must not be saved")
	require.Equal(t, []uuid.UUID{first.SummaryVersionID}, latestSummaries(t, repo, articleID))
}

func TestListOwedSummaryVersions_CarriesWhatTheEventNeeds(t *testing.T) {
	repo := NewSummaryRepository(pgtest.NewDB(t))
	ctx := context.Background()
	userID := uuid.New()
	articleID := insertArticle(t, repo, userID, "Example article")

	v1 := saveVersioned(t, repo, versionOf(articleID, userID, epoch, "First summary."))
	owed, err := repo.ListOwedSummaryVersions(ctx, 10)
	require.NoError(t, err)
	require.Len(t, owed, 1)
	require.Equal(t, v1, owed[0].SummaryVersionID)
	require.Equal(t, articleID, owed[0].ArticleID)
	require.Equal(t, userID, owed[0].UserID)
	require.True(t, epoch.Equal(owed[0].GeneratedAt))
	require.Equal(t, "pgtest", owed[0].Model)
	require.Equal(t, "First summary.", owed[0].SummaryText)
	require.Equal(t, "Example article", owed[0].ArticleTitle)
	require.Equal(t, "First summary.", owed[0].SavedText)
	require.Nil(t, owed[0].Previous)

	v2 := saveVersioned(t, repo, versionOf(articleID, userID, epoch.Add(time.Minute), "Second summary."))
	// A run that stopped after marking the old version must still see it.
	_, err = repo.MarkSummaryVersionSuperseded(ctx, articleID, v2, userID)
	require.NoError(t, err)
	require.NoError(t, repo.SaveArticleSummary(ctx, articleID.String(), userID.String(), "", "Placeholder."))

	owed, err = repo.ListOwedSummaryVersions(ctx, 10)
	require.NoError(t, err)
	require.Len(t, owed, 1)
	require.Equal(t, v2, owed[0].SummaryVersionID)
	require.Equal(t, "Second summary.", owed[0].SummaryText)
	require.Equal(t, "Placeholder.", owed[0].SavedText)
	require.NotNil(t, owed[0].Previous)
	require.Equal(t, v1, owed[0].Previous.SummaryVersionID)
	require.Equal(t, "First summary.", owed[0].Previous.SummaryText)
}

// The projection keeps the text of the last event it reads, so sending an
// older version after a newer one would take the reader back to the old text.
func TestListOwedSummaryVersions_NeverOffersAVersionThatHasASuccessor(t *testing.T) {
	repo := NewSummaryRepository(pgtest.NewDB(t))
	userID := uuid.New()
	articleID := insertArticle(t, repo, userID, "Example article")
	saveVersioned(t, repo, versionOf(articleID, userID, epoch, "First summary."))
	newest := saveVersioned(t, repo, versionOf(articleID, userID, epoch.Add(time.Minute), "Second summary."))

	require.Equal(t, []uuid.UUID{newest}, owedIDs(t, repo, 10))

	require.NoError(t, repo.SettleSummaryVersionEvent(context.Background(), newest))
	require.Empty(t, owedIDs(t, repo, 10), "the older version stays quiet after the newest one is settled")
}

func TestListOwedSummaryVersions_NewestFirstUpToTheLimit(t *testing.T) {
	repo := NewSummaryRepository(pgtest.NewDB(t))
	userID := uuid.New()
	var ids []uuid.UUID
	for i := range 3 {
		articleID := insertArticle(t, repo, userID, "Example article")
		ids = append(ids, saveVersioned(t, repo, versionOf(articleID, userID, epoch.Add(time.Duration(i)*time.Hour), "Summary.")))
	}

	require.Equal(t, []uuid.UUID{ids[2], ids[1]}, owedIDs(t, repo, 2))
}

// alt-backend writes the version before the summary. Until the summary is
// saved the version is not a fact the reader should hear about.
func TestListOwedSummaryVersions_WaitsForTheSummaryToBeSaved(t *testing.T) {
	repo := NewSummaryRepository(pgtest.NewDB(t))
	ctx := context.Background()
	userID := uuid.New()
	articleID := insertArticle(t, repo, userID, "Example article")
	sv := versionOf(articleID, userID, epoch, "Streamed summary.")
	require.NoError(t, repo.CreateSummaryVersion(ctx, sv))

	require.Empty(t, owedIDs(t, repo, 10))

	require.NoError(t, repo.SaveArticleSummary(ctx, articleID.String(), userID.String(), "Example article", "Streamed summary."))
	require.Equal(t, []uuid.UUID{sv.SummaryVersionID}, owedIDs(t, repo, 10))
}
