package rag_http_test

import (
	"bytes"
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
	"rag-orchestrator/internal/indextest"
	"rag-orchestrator/internal/usecase"

	"github.com/google/uuid"
	"github.com/labstack/echo/v5"
	"github.com/stretchr/testify/require"
)

func savedText(n int) string {
	return "This is the text number " + strconv.Itoa(n) + ", long enough to be one chunk of its own."
}

// savedAt puts neighbouring times one microsecond apart, the finest step PostgreSQL stores.
func savedAt(n int) time.Time {
	return time.Date(2026, 1, 1, 0, 0, 0, n*1000, time.UTC)
}

func newIndexHandler(uc usecase.IndexArticleUsecase) *rag_http.Handler {
	return rag_http.NewHandler(nil, nil, uc, nil, nil, slog.New(slog.DiscardHandler))
}

func postText(t *testing.T, handler *rag_http.Handler, articleID, text string, at *time.Time) *httptest.ResponseRecorder {
	t.Helper()
	body, err := json.Marshal(openapi.UpsertIndexRequest{
		ArticleId: articleID, UserId: testUserID, Title: "t", Url: "https://example.com/a", Body: text, UpdatedAt: at,
	})
	require.NoError(t, err)
	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/internal/rag/index/upsert", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	require.NoError(t, handler.UpsertIndex(echo.New().NewContext(req, rec)))
	return rec
}

func upsertSavedText(t *testing.T, handler *rag_http.Handler, text, at int) {
	t.Helper()
	when := savedAt(at)
	rec := postText(t, handler, "a", savedText(text), &when)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
}

func seedText(index *indextest.Index, text int, chunker domain.ChunkerVersion, indexedAt int) {
	index.Seed(uuid.MustParse(testUserID), "t", "https://example.com/a", savedText(text), chunker, savedAt(indexedAt))
}

type textAt struct{ text, at int }

func parseTextAt(t *testing.T, field string) textAt {
	t.Helper()
	text, at, ok := strings.Cut(field, "@")
	require.True(t, ok, field)
	n, err := strconv.Atoi(text)
	require.NoError(t, err)
	when, err := strconv.Atoi(at)
	require.NoError(t, err)
	return textAt{n, when}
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
		require.Len(t, fields, 4, "regenerate with `make tla-vectors`")
		held, arriving, after := parseTextAt(t, fields[1]), parseTextAt(t, fields[2]), parseTextAt(t, fields[3])
		for _, saveTimeRecorded := range []bool{true, false} {
			name := "holds " + fields[1] + " gets " + fields[2]
			if !saveTimeRecorded {
				if held.text == 0 {
					continue
				}
				name = "holds " + fields[1] + " by index time gets " + fields[2]
			}
			t.Run(name, func(t *testing.T) {
				const disagree = "the model and UpsertIndex disagree; see .claude/skills/verify-formal/SKILL.md"
				index := &indextest.Index{}
				handler := newIndexHandler(index.Usecase(nil, slog.New(slog.DiscardHandler)))
				switch {
				case held.text == 0:
				case saveTimeRecorded:
					upsertSavedText(t, handler, held.text, held.at)
				default:
					seedText(index, held.text, domain.NewChunker().Version(), held.at)
				}

				upsertSavedText(t, handler, arriving.text, arriving.at)
				require.Equal(t, savedText(after.text), index.Text(), disagree)

				const probe = 9
				upsertSavedText(t, handler, probe, after.at-1)
				require.Equal(t, savedText(after.text), index.Text(), "the held time is too early: "+disagree)
				upsertSavedText(t, handler, probe, after.at)
				require.Equal(t, savedText(probe), index.Text(), "the held time is too late: "+disagree)
			})
		}
	}
	require.Positive(t, replayed)
}
