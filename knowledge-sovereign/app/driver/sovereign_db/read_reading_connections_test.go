package sovereign_db

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestUpsertReadingConnectionProposed_NeverTouchesJudgment(t *testing.T) {
	mock := &mockPgx{}
	repo := NewRepository(mock)
	at := time.Date(2026, 11, 28, 9, 0, 0, 0, time.UTC)
	require.NoError(t, repo.UpsertReadingConnectionProposed(context.Background(), ReadingConnection{
		UserID: uuid.New(), ProposedAt: &at,
	}))
	require.Len(t, mock.execCalls, 1)
	sql := mock.execCalls[0].SQL
	assert.Contains(t, sql, "ON CONFLICT (user_id, origin_article_id, target_article_id, threshold_version) DO UPDATE")
	assert.NotContains(t, sql, "judgment       =")
	assert.NotContains(t, sql, "judged_at      =")
	assert.NotContains(t, sql, "last_event_seq =")
}

func TestUpsertReadingConnectionJudged_LastSeqWins(t *testing.T) {
	mock := &mockPgx{}
	repo := NewRepository(mock)
	at := time.Date(2026, 11, 28, 9, 0, 0, 0, time.UTC)
	require.NoError(t, repo.UpsertReadingConnectionJudged(context.Background(), ReadingConnection{
		UserID: uuid.New(), Judgment: "connected", JudgedAt: &at, LastEventSeq: 7,
	}))
	require.Len(t, mock.execCalls, 1)
	sql := mock.execCalls[0].SQL
	assert.Contains(t, sql, "WHERE reading_connections.last_event_seq <= EXCLUDED.last_event_seq")
	assert.NotContains(t, sql, "similarity", "judged-before-proposed row must leave proposal columns to the proposal fold")
}

func TestUpsertReadingConnectionEvaluation_GuardedBySeq(t *testing.T) {
	mock := &mockPgx{}
	repo := NewRepository(mock)
	require.NoError(t, repo.UpsertReadingConnectionEvaluation(context.Background(), ReadingConnectionEvaluation{UserID: uuid.New()}))
	require.Len(t, mock.execCalls, 1)
	sql := mock.execCalls[0].SQL
	assert.Contains(t, sql, "WHERE reading_connection_evaluations.last_event_seq <= EXCLUDED.last_event_seq")
	assert.Contains(t, sql, "candidates_without_embedding")
	assert.Contains(t, sql, "target_article_ids")
}

func TestListReadingConnections_ScopedByUserOriginsAndVersion(t *testing.T) {
	mock := &mockPgx{}
	repo := NewRepository(mock)
	userID := uuid.New()
	origins := []uuid.UUID{uuid.New(), uuid.New()}

	_, _, err := repo.ListReadingConnections(context.Background(), userID, origins, 3)
	require.NoError(t, err)
	require.Len(t, mock.queryCalls, 2)
	conn, eval := mock.queryCalls[0], mock.queryCalls[1]
	assert.Contains(t, conn.SQL, "FROM reading_connections")
	assert.Contains(t, conn.SQL, "user_id = $1")
	assert.Contains(t, conn.SQL, "origin_article_id = ANY($2::uuid[])")
	assert.Contains(t, conn.SQL, "threshold_version = $3")
	assert.Contains(t, conn.SQL, "AND rc.proposed")
	assert.Contains(t, conn.SQL, "LEFT JOIN reading_connection_evaluations")
	assert.Contains(t, conn.SQL, "rc.target_article_id = ANY(e.target_article_ids)")
	assert.Contains(t, conn.SQL, "rc.rank ASC")
	assert.Equal(t, []any{userID, origins, 3}, conn.Args)
	assert.Contains(t, eval.SQL, "FROM reading_connection_evaluations")
	assert.Contains(t, eval.SQL, "user_id = $1")
	assert.Equal(t, []any{userID, origins, 3}, eval.Args)
}

func TestListReadingConnections_EmptyOriginsSkipsQuery(t *testing.T) {
	mock := &mockPgx{}
	repo := NewRepository(mock)
	conns, evaluated, err := repo.ListReadingConnections(context.Background(), uuid.New(), nil, 1)
	require.NoError(t, err)
	assert.Empty(t, conns)
	assert.Empty(t, evaluated)
	assert.Empty(t, mock.queryCalls)
}

func TestListReadingThemeIdsForArticles_JoinsCurrentThemesScopedByUser(t *testing.T) {
	mock := &mockPgx{}
	repo := NewRepository(mock)
	userID := uuid.New()
	articles := []uuid.UUID{uuid.New()}

	_, err := repo.ListReadingThemeIdsForArticles(context.Background(), userID, articles)
	require.NoError(t, err)
	require.Len(t, mock.queryCalls, 1)
	sql := mock.queryCalls[0].SQL
	assert.Contains(t, sql, "FROM reading_theme_members m")
	assert.Contains(t, sql, "JOIN reading_themes t ON t.user_id = m.user_id AND t.theme_id = m.theme_id")
	assert.Contains(t, sql, "m.user_id = $1")
	assert.Contains(t, sql, "m.article_id = ANY($2::uuid[])")
	assert.Equal(t, []any{userID, articles}, mock.queryCalls[0].Args)
}
