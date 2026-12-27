package usecase_test

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"testing"
	"time"

	"rag-orchestrator/internal/domain"
	"rag-orchestrator/internal/indextest"
	"rag-orchestrator/internal/usecase"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestIndexArticle_Upsert_TextWithoutChunksKeepsTheSearchableOne(t *testing.T) {
	const heldText = "The full text of an article, long enough to be one searchable chunk."
	owner := uuid.New()
	indexedAt := time.Date(2026, 3, 1, 9, 0, 0, 0, time.UTC)
	savedAt := indexedAt.Add(time.Hour)

	var logs bytes.Buffer
	index := &indextest.Index{}
	index.Seed(owner, "Title", "https://news.example.com/a", heldText, domain.ChunkerVersionV9, indexedAt)

	outcome, err := index.Usecase(nil, slog.New(slog.NewTextHandler(&logs, nil))).
		Upsert(context.Background(), "a", owner.String(), "Title", "https://news.example.com/a", "<p> </p>", &savedAt)

	require.NoError(t, err)
	assert.Equal(t, heldText, index.Text(), "the article must stay searchable")
	assert.Equal(t, usecase.UpsertDropped, outcome)
	assert.Equal(t, 1, strings.Count(logs.String(), "reason=no_searchable_text"), logs.String())
}

func TestIndexArticle_Upsert_TextWithoutChunksIsTakenWhenNothingIsSearchable(t *testing.T) {
	savedAt := time.Date(2026, 3, 1, 9, 0, 0, 0, time.UTC)
	index := &indextest.Index{}

	outcome, err := index.Usecase(nil, slog.New(slog.DiscardHandler)).
		Upsert(context.Background(), "a", uuid.NewString(), "Title", "https://news.example.com/a", "<p> </p>", &savedAt)

	require.NoError(t, err)
	assert.Equal(t, usecase.UpsertIndexed, outcome)
}
