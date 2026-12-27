package rag_http

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestArticleRef_OmitsAnUnknownPublicationDate(t *testing.T) {
	undated, err := json.Marshal(ArticleRef{ID: "a", Title: "t", URL: "https://example.com/a"})
	require.NoError(t, err)
	assert.JSONEq(t, `{"id":"a","title":"t","url":"https://example.com/a"}`, string(undated))

	dated, err := json.Marshal(ArticleRef{ID: "a", PublishedAt: time.Date(2026, 1, 15, 6, 0, 0, 0, time.UTC)})
	require.NoError(t, err)
	assert.Contains(t, string(dated), `"published_at":"2026-01-15T06:00:00Z"`)
}
