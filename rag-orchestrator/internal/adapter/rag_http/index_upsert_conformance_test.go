package rag_http_test

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"rag-orchestrator/internal/adapter/rag_http"
	"rag-orchestrator/internal/adapter/rag_http/openapi"
	"rag-orchestrator/internal/domain"
	"rag-orchestrator/internal/usecase"

	"github.com/google/uuid"
	"github.com/labstack/echo/v5"
	"github.com/stretchr/testify/require"
)

// oneArticleIndex embeds nil interfaces, so a repository call this test does not know panics.
type oneArticleIndex struct {
	domain.RagDocumentRepository
	domain.RagChunkRepository
	doc      *domain.RagDocument
	versions []domain.RagDocumentVersion
	chunks   map[uuid.UUID][]domain.RagChunk
}

func (x *oneArticleIndex) RunInTx(ctx context.Context, fn func(context.Context) error) error {
	return fn(ctx)
}

func (x *oneArticleIndex) GetByArticleID(context.Context, string) (*domain.RagDocument, error) {
	return x.doc, nil
}

func (x *oneArticleIndex) CreateDocument(_ context.Context, doc *domain.RagDocument) error {
	x.doc = doc
	return nil
}

func (x *oneArticleIndex) GetLatestVersion(context.Context, uuid.UUID) (*domain.RagDocumentVersion, error) {
	return &x.versions[len(x.versions)-1], nil
}

func (x *oneArticleIndex) CreateVersion(_ context.Context, v *domain.RagDocumentVersion) error {
	x.versions = append(x.versions, *v)
	return nil
}

func (x *oneArticleIndex) UpdateCurrentVersion(_ context.Context, _, versionID uuid.UUID) error {
	x.doc.CurrentVersionID = &versionID
	return nil
}

func (x *oneArticleIndex) DeleteObsoleteVersions(_ context.Context, _, keep uuid.UUID) error {
	for id := range x.chunks {
		if id != keep {
			delete(x.chunks, id)
		}
	}
	return nil
}

func (x *oneArticleIndex) BulkInsertChunks(_ context.Context, chunks []domain.RagChunk) error {
	for _, c := range chunks {
		x.chunks[c.VersionID] = append(x.chunks[c.VersionID], c)
	}
	return nil
}

func (x *oneArticleIndex) GetChunksByVersionID(_ context.Context, id uuid.UUID) ([]domain.RagChunk, error) {
	return x.chunks[id], nil
}

func (x *oneArticleIndex) InsertEvents(context.Context, []domain.RagChunkEvent) error { return nil }

func (x *oneArticleIndex) currentText(t *testing.T) string {
	t.Helper()
	chunks := x.chunks[*x.doc.CurrentVersionID]
	require.Len(t, chunks, 1)
	return chunks[0].Content
}

func savedText(n int) string {
	return "This is the text of save number " + strconv.Itoa(n) + ", long enough to be one chunk of its own."
}

// Every pair of held and arriving text that specs/tla/article-outbox-rag/IndexUpsert.tla allows, on the real handler.
func TestModelConformance_UpsertIndex(t *testing.T) {
	raw, err := os.ReadFile("testdata/index_upsert_vectors.txt")
	require.NoError(t, err)

	replayed := 0
	for line := range strings.Lines(string(raw)) {
		fields := strings.Split(strings.TrimSpace(line), "|")
		if fields[0] != "UPSERT" {
			continue
		}
		replayed++
		t.Run("holds "+fields[1]+" gets "+fields[2], func(t *testing.T) {
			var n [3]int
			for i := range n {
				n[i], err = strconv.Atoi(fields[i+1])
				require.NoError(t, err)
			}
			held, arriving, after := n[0], n[1], n[2]
			index := &oneArticleIndex{chunks: map[uuid.UUID][]domain.RagChunk{}}
			handler := rag_http.NewHandler(nil, nil, usecase.NewIndexArticleUsecase(
				index, index, index, domain.NewSourceHashPolicy(), domain.NewChunker(), nil,
			), nil, nil, slog.New(slog.DiscardHandler))

			if held > 0 {
				upsertSavedText(t, handler, held)
			}
			upsertSavedText(t, handler, arriving)
			require.Equal(t, savedText(after), index.currentText(t),
				"the model's IndexAfter and UpsertIndex disagree; see .claude/skills/verify-formal/SKILL.md")
		})
	}
	require.Positive(t, replayed)
}

func upsertSavedText(t *testing.T, handler *rag_http.Handler, save int) {
	t.Helper()
	savedAt := time.Date(2026, 1, 1, 0, save, 0, 0, time.UTC)
	body, err := json.Marshal(openapi.UpsertIndexRequest{
		ArticleId: "a", UserId: testUserID, Title: "t", Url: "https://example.com/a",
		Body: savedText(save), UpdatedAt: &savedAt,
	})
	require.NoError(t, err)
	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/internal/rag/index/upsert", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	require.NoError(t, handler.UpsertIndex(echo.New().NewContext(req, rec)))
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
}
