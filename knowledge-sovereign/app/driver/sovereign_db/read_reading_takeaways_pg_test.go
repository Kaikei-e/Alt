//go:build integration

package sovereign_db

// Real-PostgreSQL pins for the takeaway revisit / connections folds. The pgx
// mock tests prove which SQL is issued; these prove what the server does with
// it under replay and reordering.

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"knowledge-sovereign/test_utils/pgtest"
)

func TestPG_CreatedReplayAfterHideAndResolveKeepsBoth(t *testing.T) {
	ctx := context.Background()
	repo := NewRepository(pgtest.NewDB(t))
	userID, tenantID, annID, artID := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	at := time.Date(2026, 11, 28, 9, 0, 0, 0, time.UTC)
	created := ReadingAnnotation{
		UserID: userID, TenantID: tenantID, AnnotationID: annID, ArticleID: artID,
		Stance: "question", CreatedAt: at, LastEventSeq: 1,
	}

	require.NoError(t, repo.UpsertReadingAnnotation(ctx, created))
	require.NoError(t, repo.HideReadingAnnotation(ctx, userID, annID, at.Add(time.Hour)))
	require.NoError(t, repo.HideReadingAnnotation(ctx, userID, annID, at.Add(2*time.Hour)))
	require.NoError(t, repo.ResolveReadingAnnotation(ctx, userID, annID, at.Add(3*time.Hour), "first"))
	require.NoError(t, repo.ResolveReadingAnnotation(ctx, userID, annID, at.Add(4*time.Hour), "second"))
	require.NoError(t, repo.UpsertReadingAnnotation(ctx, created))

	got, err := repo.ListReadingAnnotations(ctx, userID, ListReadingAnnotationsParams{})
	require.NoError(t, err)
	require.Len(t, got, 1)
	require.NotNil(t, got[0].HiddenAt)
	assert.True(t, at.Add(time.Hour).Equal(*got[0].HiddenAt))
	require.NotNil(t, got[0].ResolvedAt)
	assert.True(t, at.Add(3*time.Hour).Equal(*got[0].ResolvedAt))
	assert.Equal(t, "first", got[0].ResolutionNote)
}

func TestPG_ListReadingAnnotationsKeysetPagesWithoutGapsOrDuplicates(t *testing.T) {
	ctx := context.Background()
	repo := NewRepository(pgtest.NewDB(t))
	userID, tenantID := uuid.New(), uuid.New()
	at := time.Date(2026, 11, 28, 9, 0, 0, 0, time.UTC)

	// Three rows share one created_at so the annotation_id tiebreaker is exercised.
	for i := 0; i < 5; i++ {
		ts := at
		if i >= 3 {
			ts = at.Add(-time.Duration(i) * time.Hour)
		}
		require.NoError(t, repo.UpsertReadingAnnotation(ctx, ReadingAnnotation{
			UserID: userID, TenantID: tenantID, AnnotationID: uuid.New(), ArticleID: uuid.New(),
			Stance: "insight", CreatedAt: ts, LastEventSeq: int64(i + 1),
		}))
	}

	seen := map[uuid.UUID]bool{}
	var params ListReadingAnnotationsParams
	params.Limit = 2
	for page := 0; page < 5; page++ {
		rows, err := repo.ListReadingAnnotations(ctx, userID, params)
		require.NoError(t, err)
		if len(rows) == 0 {
			break
		}
		for _, r := range rows {
			require.False(t, seen[r.AnnotationID], "duplicate across pages")
			seen[r.AnnotationID] = true
		}
		last := rows[len(rows)-1]
		params.CursorCreatedAt, params.CursorAnnotationID = &last.CreatedAt, &last.AnnotationID
	}
	assert.Len(t, seen, 5)
}

func TestPG_ConnectionProposedAndJudgedConverge(t *testing.T) {
	ctx := context.Background()
	repo := NewRepository(pgtest.NewDB(t))
	userID, tenantID, origin, target := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	at := time.Date(2026, 11, 28, 9, 0, 0, 0, time.UTC)
	judgedAt := at.Add(time.Hour)
	base := ReadingConnection{
		UserID: userID, TenantID: tenantID, OriginArticleID: origin, TargetArticleID: target, ThresholdVersion: 1,
	}
	proposed := base
	proposed.Similarity, proposed.Representation, proposed.Rank, proposed.ProposedAt = 0.9, "first_chunk", 1, &at
	judged := func(j string, seq int64) ReadingConnection {
		c := base
		c.Judgment, c.JudgedAt, c.LastEventSeq = j, &judgedAt, seq
		return c
	}

	// Judged first, then proposed, then a replayed older judgment.
	require.NoError(t, repo.UpsertReadingConnectionJudged(ctx, judged("connected", 5)))
	listed, _, err := repo.ListReadingConnections(ctx, userID, []uuid.UUID{origin}, 1)
	require.NoError(t, err)
	assert.Empty(t, listed, "a judged-only row is not a proposal")

	require.NoError(t, repo.UpsertReadingConnectionProposed(ctx, proposed))
	require.NoError(t, repo.UpsertReadingConnectionJudged(ctx, judged("not_connected", 3)))
	require.NoError(t, repo.UpsertReadingConnectionProposed(ctx, proposed))

	listed, _, err = repo.ListReadingConnections(ctx, userID, []uuid.UUID{origin}, 1)
	require.NoError(t, err)
	require.Len(t, listed, 1)
	assert.Equal(t, "connected", listed[0].Judgment)
	assert.InDelta(t, 0.9, listed[0].Similarity, 1e-9)

	require.NoError(t, repo.UpsertReadingConnectionJudged(ctx, judged("not_connected", 6)))
	listed, _, err = repo.ListReadingConnections(ctx, userID, []uuid.UUID{origin}, 1)
	require.NoError(t, err)
	assert.Equal(t, "not_connected", listed[0].Judgment)

	other, _, err := repo.ListReadingConnections(ctx, uuid.New(), []uuid.UUID{origin}, 1)
	require.NoError(t, err)
	assert.Empty(t, other, "reads are tenant/user scoped")
}

func TestPG_ThemeIdsReflectCurrentVersionMembership(t *testing.T) {
	ctx := context.Background()
	repo := NewRepository(pgtest.NewDB(t))
	userID, tenantID, themeID := uuid.New(), uuid.New(), uuid.New()
	kept, dropped := uuid.New(), uuid.New()
	at := time.Date(2026, 11, 28, 9, 0, 0, 0, time.UTC)

	theme := ReadingTheme{UserID: userID, TenantID: tenantID, ThemeID: themeID, Title: "t", CreatedAt: at, UpdatedAt: at}
	theme.LatestVersion, theme.ArticleCount = 1, 2
	require.NoError(t, repo.UpsertReadingThemeVersion(ctx, theme, []uuid.UUID{kept, dropped}))
	theme.LatestVersion, theme.ArticleCount = 2, 1
	require.NoError(t, repo.UpsertReadingThemeVersion(ctx, theme, []uuid.UUID{kept}))

	got, err := repo.ListReadingThemeIdsForArticles(ctx, userID, []uuid.UUID{kept, dropped})
	require.NoError(t, err)
	require.Len(t, got, 1)
	assert.Equal(t, kept, got[0].ArticleID)
	assert.Equal(t, []uuid.UUID{themeID}, got[0].ThemeIDs)
}

func TestPG_ListReturnsOnlyTheEvaluatedTargetSet(t *testing.T) {
	ctx := context.Background()
	repo := NewRepository(pgtest.NewDB(t))
	userID, tenantID, origin := uuid.New(), uuid.New(), uuid.New()
	a, b, c, orphan := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	at := time.Date(2026, 11, 28, 9, 0, 0, 0, time.UTC)
	propose := func(target uuid.UUID, rank int) {
		require.NoError(t, repo.UpsertReadingConnectionProposed(ctx, ReadingConnection{
			UserID: userID, TenantID: tenantID, OriginArticleID: origin, TargetArticleID: target,
			ThresholdVersion: 1, Similarity: 0.9, Representation: "first_chunk", Rank: rank, ProposedAt: &at,
		}))
	}
	evaluate := func(seq int64, targets []uuid.UUID) {
		require.NoError(t, repo.UpsertReadingConnectionEvaluation(ctx, ReadingConnectionEvaluation{
			UserID: userID, TenantID: tenantID, OriginArticleID: origin, ThresholdVersion: 1,
			Representation: "first_chunk", MinSimilarity: 0.7, CandidateCount: 5, ProposedCount: len(targets),
			TargetArticleIDs: targets, EvaluatedAt: at, LastEventSeq: seq,
		}))
	}
	list := func() []uuid.UUID {
		rows, _, err := repo.ListReadingConnections(ctx, userID, []uuid.UUID{origin}, 1)
		require.NoError(t, err)
		ids := make([]uuid.UUID, 0, len(rows))
		for _, r := range rows {
			ids = append(ids, r.TargetArticleID)
		}
		return ids
	}

	// A judgment that arrived before any proposal leaves an unlisted orphan row.
	require.NoError(t, repo.UpsertReadingConnectionJudged(ctx, ReadingConnection{
		UserID: userID, TenantID: tenantID, OriginArticleID: origin, TargetArticleID: orphan,
		ThresholdVersion: 1, Judgment: "connected", JudgedAt: &at, LastEventSeq: 1,
	}))

	// Attempt 1 adopted a and b; attempt 2 re-proposed with a different set, so ranks collide.
	propose(a, 1)
	propose(b, 2)
	evaluate(10, []uuid.UUID{a, b})
	propose(c, 1)
	propose(a, 2)
	evaluate(20, []uuid.UUID{c, a})

	assert.Equal(t, []uuid.UUID{c, a}, list(), "only the latest evaluation's targets; orphan and stale b excluded")
}
