package backfill

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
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
	srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		assert.NoError(t, json.NewDecoder(r.Body).Decode(&got))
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
