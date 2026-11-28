package sovereign_db

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestListReadingAnnotations_KeysetCursorAndIDFilter(t *testing.T) {
	mock := &mockPgx{}
	repo := NewRepository(mock)
	userID := uuid.New()
	annID := uuid.New()
	cursorID := uuid.New()
	cursorAt := time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)

	_, err := repo.ListReadingAnnotations(context.Background(), userID, ListReadingAnnotationsParams{
		AnnotationIDs:      []uuid.UUID{annID},
		Limit:              30,
		CursorCreatedAt:    &cursorAt,
		CursorAnnotationID: &cursorID,
	})
	require.NoError(t, err)
	require.Len(t, mock.queryCalls, 1)
	sql := mock.queryCalls[0].SQL
	assert.Contains(t, sql, "deleted_at IS NULL")
	assert.NotContains(t, sql, "hidden_at IS NULL", "hidden rows must be listed")
	assert.Contains(t, sql, "annotation_id = ANY($2::uuid[])")
	assert.Contains(t, sql, "created_at < $3 OR (created_at = $3 AND annotation_id > $4)")
	assert.Contains(t, sql, "ORDER BY created_at DESC, annotation_id ASC")
	assert.Contains(t, sql, "LIMIT $5")
	assert.Equal(t, []any{userID, []uuid.UUID{annID}, cursorAt, cursorID, 30}, mock.queryCalls[0].Args)
}

func TestListReadingAnnotations_DefaultAndMaxLimit(t *testing.T) {
	mock := &mockPgx{}
	repo := NewRepository(mock)
	userID := uuid.New()

	_, err := repo.ListReadingAnnotations(context.Background(), userID, ListReadingAnnotationsParams{})
	require.NoError(t, err)
	_, err = repo.ListReadingAnnotations(context.Background(), userID, ListReadingAnnotationsParams{Limit: 9999})
	require.NoError(t, err)
	require.Len(t, mock.queryCalls, 2)
	assert.Equal(t, []any{userID, 100}, mock.queryCalls[0].Args)
	assert.Equal(t, []any{userID, 500}, mock.queryCalls[1].Args)
}

// The created upsert must never write the hidden/resolved columns: replaying it
// after the hide/resolve folds would otherwise erase them.
func TestUpsertReadingAnnotation_DoesNotTouchHiddenOrResolvedColumns(t *testing.T) {
	mock := &mockPgx{}
	repo := NewRepository(mock)
	require.NoError(t, repo.UpsertReadingAnnotation(context.Background(), ReadingAnnotation{UserID: uuid.New()}))
	require.Len(t, mock.execCalls, 1)
	sql := mock.execCalls[0].SQL
	assert.NotContains(t, sql, "hidden_at")
	assert.NotContains(t, sql, "resolved_at")
	assert.NotContains(t, sql, "resolution_note")
	assert.Contains(t, sql, "reading_annotations.last_event_seq <= EXCLUDED.last_event_seq")
}

func TestHideAndResolveReadingAnnotation_FirstWinsAndKeepEventSeq(t *testing.T) {
	mock := &mockPgx{}
	repo := NewRepository(mock)
	userID, annID := uuid.New(), uuid.New()
	at := time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)

	require.NoError(t, repo.HideReadingAnnotation(context.Background(), userID, annID, at))
	require.NoError(t, repo.ResolveReadingAnnotation(context.Background(), userID, annID, at, "answered"))
	require.Len(t, mock.execCalls, 2)

	hide := mock.execCalls[0].SQL
	assert.Contains(t, hide, "hidden_at = COALESCE(hidden_at, $3)")
	assert.NotContains(t, hide, "last_event_seq")
	assert.Equal(t, []any{userID, annID, at}, mock.execCalls[0].Args)

	resolve := mock.execCalls[1].SQL
	assert.Contains(t, resolve, "resolution_note = CASE WHEN resolved_at IS NULL THEN $4 ELSE resolution_note END")
	assert.Contains(t, resolve, "resolved_at     = COALESCE(resolved_at, $3)")
	assert.NotContains(t, resolve, "last_event_seq")
	assert.Equal(t, []any{userID, annID, at, "answered"}, mock.execCalls[1].Args)
}
