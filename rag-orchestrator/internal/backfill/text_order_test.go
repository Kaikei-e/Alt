package backfill

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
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

const newerText = "The text of a save that the backfill did not see, long enough to be one chunk."

type targetEncoder struct{}

func (targetEncoder) Version() string { return testTarget().EmbedderVersion }

func (targetEncoder) Encode(_ context.Context, texts []string) ([][]float32, error) {
	out := make([][]float32, len(texts))
	for i := range out {
		out[i] = make([]float32, domain.EmbeddingDimension)
	}
	return out, nil
}

func holdText(index *indextest.Index, a Article, body string, indexedAt time.Time) {
	index.Seed(uuid.MustParse(a.UserID), a.Title, a.URL, body, domain.ChunkerVersionV9, indexedAt)
}

func TestRunner_SendsTheTimeItsTextWasCurrent(t *testing.T) {
	var got struct {
		UpdatedAt string `json:"updated_at"`
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.NoError(t, json.NewDecoder(r.Body).Decode(&got))
		_, _ = w.Write([]byte(`{"status":"indexed"}`))
	}))
	defer srv.Close()

	runner := newTestRunner(t, filepath.Join(t.TempDir(), "cursor.json"), srv.URL, []Article{testArticle("a", testAsOf)})
	require.NoError(t, runner.Run(context.Background()))
	assert.Equal(t, testAsOf.Format(time.RFC3339Nano), got.UpdatedAt)
}

func TestDirectIndexer_ReplacesOnlyWhatWasIndexedBeforeItsRead(t *testing.T) {
	article := testArticle("a", testAsOf)
	tests := map[string]struct {
		indexedAt time.Time
		want      string
	}{
		"a text indexed since then stays":     {testAsOf.Add(time.Second), newerText},
		"a text indexed before then replaced": {testAsOf.Add(-time.Second), article.Body},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			index := &indextest.Index{}
			holdText(index, article, newerText, tt.indexedAt)
			runner := newTestRunner(t, filepath.Join(t.TempDir(), "cursor.json"), "", []Article{article})
			runner.cfg.Direct = true
			runner.cfg.DirectIndexer = NewDirectIndexer(index.Usecase(targetEncoder{}, rebuildTestLogger()), 1, rebuildTestLogger())

			require.NoError(t, runner.Run(context.Background()))
			assert.Equal(t, tt.want, index.Text())
		})
	}
}

// totals runs the backfill and returns the counts its completion log reports.
func totals(t *testing.T, runner *Runner) map[string]int {
	t.Helper()
	var logged bytes.Buffer
	runner.logger = slog.New(slog.NewJSONHandler(&logged, nil))
	runErr := runner.Run(context.Background())

	for line := range strings.Lines(logged.String()) {
		var entry map[string]any
		require.NoError(t, json.Unmarshal([]byte(line), &entry))
		if entry["msg"] != "backfill completed" {
			continue
		}
		got := map[string]int{}
		for key, value := range entry {
			if number, ok := value.(float64); ok {
				got[key] = int(number)
			}
		}
		require.Equal(t, got["total_failed"] > 0, runErr != nil, "%v", runErr)
		return got
	}
	t.Fatalf("no completion log in:\n%s", logged.String())
	return nil
}

func TestRunner_CountsADroppedTextApart(t *testing.T) {
	answers := map[string]string{
		"d": `{"status":"indexed"}`,
		"c": `{"status":"dropped"}`,
		"b": `<html>not the orchestrator</html>`,
		"a": `{"status":"indexed"}`,
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var article struct {
			ID string `json:"article_id"`
		}
		assert.NoError(t, json.NewDecoder(r.Body).Decode(&article))
		_, _ = w.Write([]byte(answers[article.ID]))
	}))
	defer srv.Close()

	rows := []Article{testArticle("d", testAsOf), testArticle("c", testAsOf), testArticle("b", testAsOf), testArticle("a", testAsOf)}
	runner := newTestRunner(t, filepath.Join(t.TempDir(), "cursor.json"), srv.URL, rows)
	assert.Equal(t, map[string]int{"total_processed": 2, "total_dropped": 1, "total_failed": 1, "total_skipped": 0}, totals(t, runner))

	cursor, err := runner.GetCursor()
	require.NoError(t, err)
	assert.Equal(t, "c", cursor.LastID, "a drop is no failure, so the cursor moves past it")
}

func TestDirectIndexer_CountsADroppedTextApart(t *testing.T) {
	article := testArticle("a", testAsOf)
	index := &indextest.Index{}
	holdText(index, article, newerText, testAsOf.Add(time.Second))
	runner := newTestRunner(t, filepath.Join(t.TempDir(), "cursor.json"), "", []Article{article})
	runner.cfg.Direct = true
	runner.cfg.DirectIndexer = NewDirectIndexer(index.Usecase(targetEncoder{}, rebuildTestLogger()), 1, rebuildTestLogger())

	assert.Equal(t, map[string]int{"total_processed": 0, "total_dropped": 1, "total_failed": 0, "total_skipped": 0}, totals(t, runner))
}

type indexState struct{ index *indextest.Index }

func (s indexState) CurrentState(context.Context, string) (VersionState, bool, error) {
	chunker, embedder := s.index.Derivation()
	return VersionState{ChunkerVersion: chunker, EmbedderVersion: embedder}, true, nil
}

func (s indexState) ArticleIDsAt(context.Context, RebuildTarget) (map[string]struct{}, error) {
	return nil, nil
}

func TestRebuild_QueuedCopyDoesNotReplaceANewerText(t *testing.T) {
	article := testArticle("a", testAsOf)
	db := sql.OpenDB(&fakeArticleConnector{rows: []Article{article}})
	defer func() { _ = db.Close() }()
	source, err := NewSQLArticleSource(db, 10)
	require.NoError(t, err)

	target := RebuildTarget{ChunkerVersion: string(domain.NewChunker().Version()), EmbedderVersion: testTarget().EmbedderVersion}
	index := &indextest.Index{}
	queue := newStubJobQueue()
	enqueuer, err := NewEnqueuer(source, indexState{index}, queue, testEnqueueConfig(target), rebuildTestLogger())
	require.NoError(t, err)
	_, err = enqueuer.Run(context.Background())
	require.NoError(t, err)
	require.Len(t, queue.enqueued, 1)
	job := queue.enqueued[0]
	stored, err := json.Marshal(job.Payload)
	require.NoError(t, err)
	job.Payload = nil
	require.NoError(t, json.Unmarshal(stored, &job.Payload))
	queue.pending = append(queue.pending, job)

	holdText(index, article, newerText, testAsOf.Add(time.Second))
	cfg := testRebuildConfig(target)
	cfg.Workers = 1
	engine, err := NewRebuildEngine(queue, []usecase.IndexArticleUsecase{index.Usecase(targetEncoder{}, rebuildTestLogger())},
		indexState{index}, cfg, rebuildTestLogger())
	require.NoError(t, err)
	stats, err := engine.Run(context.Background())
	require.NoError(t, err)

	assert.Equal(t, newerText, index.Text())
	assert.Equal(t, int64(1), stats.Failed, "the article is still not at the target, and the run must say so")
	assert.Contains(t, queue.errorOf(job.ID), "dropped")
}
