package metrics

import (
	"bytes"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus/testutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func newTestSampler(targetChunker, targetEmbedder string) *CoverageSampler {
	return NewCoverageSampler(nil, time.Minute, targetChunker, targetEmbedder,
		slog.New(slog.DiscardHandler))
}

// The target label is the whole point: without it the census is a list of
// version pairs with no statement about which one is current, and 27k
// documents on a superseded embedder look exactly like 27k healthy ones.
func TestCoverageSampler_MarksTargetPair(t *testing.T) {
	documentCoverage.Reset()
	s := newTestSampler("v10", "bge-m3/1024")

	s.publish([]coverageRow{
		{chunkerVersion: "v10", embedderVersion: "bge-m3/1024", documents: 1105},
		{chunkerVersion: "v9", embedderVersion: "embeddinggemma", documents: 27927},
	})

	assert.InDelta(t, 1105.0,
		testutil.ToFloat64(documentCoverage.WithLabelValues("v10", "bge-m3/1024", "true")), 1e-9)
	assert.InDelta(t, 27927.0,
		testutil.ToFloat64(documentCoverage.WithLabelValues("v9", "embeddinggemma", "false")), 1e-9)
}

// A pair that has been fully rebuilt away must stop reporting. A gauge that
// keeps its last value turns a completed migration into a permanent alert.
func TestCoverageSampler_RetiresVanishedVersionPairs(t *testing.T) {
	documentCoverage.Reset()
	s := newTestSampler("v10", "bge-m3/1024")

	s.publish([]coverageRow{
		{chunkerVersion: "v9", embedderVersion: "v1", documents: 21849},
		{chunkerVersion: "v10", embedderVersion: "bge-m3/1024", documents: 10},
	})
	require.Equal(t, 2, testutil.CollectAndCount(documentCoverage))

	s.publish([]coverageRow{
		{chunkerVersion: "v10", embedderVersion: "bge-m3/1024", documents: 21859},
	})

	assert.Equal(t, 1, testutil.CollectAndCount(documentCoverage),
		"the drained version pair must be dropped, not frozen at its last count")
	assert.InDelta(t, 21859.0,
		testutil.ToFloat64(documentCoverage.WithLabelValues("v10", "bge-m3/1024", "true")), 1e-9)
}

// A NULL embedding is invisible to the document census — the version stamp
// says the document was indexed either way — and invisible to vector search.
// Splitting the chunk count is the only place that state shows up.
func TestCoverageSampler_SplitsChunksByEmbeddingState(t *testing.T) {
	chunkEmbeddingCoverage.Reset()
	s := newTestSampler("v10", "bge-m3/1024")

	s.publishChunkEmbeddings(2177875, 29022)

	assert.InDelta(t, 29022.0, testutil.ToFloat64(chunkEmbeddingCoverage.WithLabelValues("embedded")), 1e-9)
	assert.InDelta(t, 2148853.0, testutil.ToFloat64(chunkEmbeddingCoverage.WithLabelValues("missing")), 1e-9)
}

// The scrape timestamp is what distinguishes "the corpus is healthy" from
// "the sampler died an hour ago and the numbers are stale".
func TestCoverageSampler_AdvancesScrapeTimestamp(t *testing.T) {
	documentCoverage.Reset()
	coverageScrapeTimestamp.Set(0)
	s := newTestSampler("v10", "bge-m3/1024")

	s.publish([]coverageRow{{chunkerVersion: "v10", embedderVersion: "bge-m3/1024", documents: 1}})

	assert.Greater(t, testutil.ToFloat64(coverageScrapeTimestamp), 0.0)
}

func TestCoverageSampler_ChunkEmbeddingsQuerySeparatesTotalAndMissingCounts(t *testing.T) {
	q := strings.Join(strings.Fields(chunkEmbeddingsQuery), " ")
	lower := strings.ToLower(q)

	assert.NotContains(t, lower, "filter",
		"total and NULL counts must not share an aggregate; a FILTER forces heap reads for every current chunk")
	assert.NotContains(t, lower, "count(embedding)")
	assert.NotContains(t, lower, "count(c.embedding)")

	assert.Contains(t, q, "WITH counts AS MATERIALIZED")
	assert.Equal(t, 2, strings.Count(q, "SELECT COUNT(*)"),
		"expected two scalar sub-queries: one for total current chunks and one for NULL embeddings")
	assert.Equal(t, 2, strings.Count(q, "JOIN rag_documents d ON d.current_version_id = c.version_id"),
		"both scalar sub-queries must scope to current document versions")
	assert.Contains(t, q, "WHERE c.embedding IS NULL")
	assert.Equal(t, 1, strings.Count(lower, "embedding"),
		"only the missing-count predicate should reference embedding so total can avoid it")
	assert.Contains(t, q, "SELECT total, total - missing FROM counts")
}

// Null-owner rows are excluded by tenant-scoped retrieval and must be split by target pair for backfill alerting.
func TestCoverageSampler_SplitsDocumentsByOwnerStateAndWarnsWhenUnowned(t *testing.T) {
	documentCoverage.Reset()
	documentOwnerCoverage.Reset()
	var buf bytes.Buffer
	s := NewCoverageSampler(nil, time.Minute, "v10", "bge-m3/1024",
		slog.New(slog.NewJSONHandler(&buf, nil)))

	s.publish([]coverageRow{
		{chunkerVersion: "v10", embedderVersion: "bge-m3/1024", documents: 1000, unowned: 950},
		{chunkerVersion: "v9", embedderVersion: "embeddinggemma", documents: 120, unowned: 100},
	})

	assert.InDelta(t, 50.0, testutil.ToFloat64(documentOwnerCoverage.WithLabelValues("owned", "true")), 1e-9)
	assert.InDelta(t, 950.0, testutil.ToFloat64(documentOwnerCoverage.WithLabelValues("unowned", "true")), 1e-9)
	assert.InDelta(t, 20.0, testutil.ToFloat64(documentOwnerCoverage.WithLabelValues("owned", "false")), 1e-9)
	assert.InDelta(t, 100.0, testutil.ToFloat64(documentOwnerCoverage.WithLabelValues("unowned", "false")), 1e-9)

	logs := buf.String()
	assert.Contains(t, logs, `"msg":"rag_document_coverage_sampled"`)
	assert.Contains(t, logs, `"documents_unowned":1050`)
	assert.Contains(t, logs, `"documents_unowned_on_target":950`)
	assert.Contains(t, logs, `"level":"WARN"`)
	assert.Contains(t, logs, `"msg":"rag_documents_missing_owner"`)
	assert.Contains(t, logs, `"documents_owned_on_target":50`)
}

// Off-target unowned rows are orphans whose source article is gone; warning on them after backfill would never clear.
func TestCoverageSampler_UnownedOnlyOffTargetDoesNotWarn(t *testing.T) {
	documentCoverage.Reset()
	documentOwnerCoverage.Reset()
	var buf bytes.Buffer
	s := NewCoverageSampler(nil, time.Minute, "v10", "bge-m3/1024",
		slog.New(slog.NewJSONHandler(&buf, nil)))

	s.publish([]coverageRow{
		{chunkerVersion: "v10", embedderVersion: "bge-m3/1024", documents: 1000, unowned: 0},
		{chunkerVersion: "v9", embedderVersion: "embeddinggemma", documents: 120, unowned: 100},
	})

	assert.InDelta(t, 1000.0, testutil.ToFloat64(documentOwnerCoverage.WithLabelValues("owned", "true")), 1e-9)
	assert.InDelta(t, 0.0, testutil.ToFloat64(documentOwnerCoverage.WithLabelValues("unowned", "true")), 1e-9)
	assert.InDelta(t, 20.0, testutil.ToFloat64(documentOwnerCoverage.WithLabelValues("owned", "false")), 1e-9)
	assert.InDelta(t, 100.0, testutil.ToFloat64(documentOwnerCoverage.WithLabelValues("unowned", "false")), 1e-9)

	logs := buf.String()
	assert.Contains(t, logs, `"documents_unowned":100`)
	assert.Contains(t, logs, `"documents_unowned_on_target":0`)
	assert.NotContains(t, logs, "rag_documents_missing_owner")
}

// All four (state, target) series must be written even when a bucket is zero so gauges do not hold stale values.
func TestCoverageSampler_OmitsMissingOwnerWarnWhenAllOwned(t *testing.T) {
	documentCoverage.Reset()
	documentOwnerCoverage.Reset()
	var buf bytes.Buffer
	s := NewCoverageSampler(nil, time.Minute, "v10", "bge-m3/1024",
		slog.New(slog.NewJSONHandler(&buf, nil)))

	s.publish([]coverageRow{
		{chunkerVersion: "v10", embedderVersion: "bge-m3/1024", documents: 84367, unowned: 0},
	})

	assert.InDelta(t, 84367.0, testutil.ToFloat64(documentOwnerCoverage.WithLabelValues("owned", "true")), 1e-9)
	assert.InDelta(t, 0.0, testutil.ToFloat64(documentOwnerCoverage.WithLabelValues("unowned", "true")), 1e-9)
	assert.InDelta(t, 0.0, testutil.ToFloat64(documentOwnerCoverage.WithLabelValues("owned", "false")), 1e-9)
	assert.InDelta(t, 0.0, testutil.ToFloat64(documentOwnerCoverage.WithLabelValues("unowned", "false")), 1e-9)
	assert.NotContains(t, buf.String(), "rag_documents_missing_owner")
}

// Counting NULL user_id inside the version-pair scan avoids a second pass over rag_documents.
func TestCoverageSampler_DocumentCoverageQueryCountsNullOwnerWithFilter(t *testing.T) {
	assert.Contains(t, documentCoverageQuery, "COUNT(*) FILTER (WHERE d.user_id IS NULL)")
}

func TestCoverageSampler_DocumentCoverageQueryCountsAIMaterialWithFilter(t *testing.T) {
	assert.Contains(t, documentCoverageQuery, "COUNT(*) FILTER (WHERE d.ai_material)")
}

func TestCoverageSampler_SplitsDocumentsByAIMaterialAndAlwaysExportsBothLabels(t *testing.T) {
	cases := []struct {
		name      string
		rows      []coverageRow
		wantTrue  float64
		wantFalse float64
		wantLog   string
	}{
		{
			name: "mixed rows across version pairs",
			rows: []coverageRow{
				{chunkerVersion: "v10", embedderVersion: "bge-m3/1024", documents: 100, aiMaterial: 70},
				{chunkerVersion: "v9", embedderVersion: "embeddinggemma", documents: 20, aiMaterial: 5},
			},
			wantTrue:  75,
			wantFalse: 45,
			wantLog:   `"documents_ai_material":75`,
		},
		{
			name: "all false still exports true as zero",
			rows: []coverageRow{
				{chunkerVersion: "v10", embedderVersion: "bge-m3/1024", documents: 50, aiMaterial: 0},
			},
			wantTrue:  0,
			wantFalse: 50,
			wantLog:   `"documents_ai_material":0`,
		},
		{
			name: "all true still exports false as zero",
			rows: []coverageRow{
				{chunkerVersion: "v10", embedderVersion: "bge-m3/1024", documents: 42, aiMaterial: 42},
			},
			wantTrue:  42,
			wantFalse: 0,
			wantLog:   `"documents_ai_material":42`,
		},
		{
			name:      "empty corpus exports both labels as zero",
			rows:      nil,
			wantTrue:  0,
			wantFalse: 0,
			wantLog:   `"documents_ai_material":0`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			documentCoverage.Reset()
			documentAIMaterialCoverage.Reset()
			var buf bytes.Buffer
			s := NewCoverageSampler(nil, time.Minute, "v10", "bge-m3/1024",
				slog.New(slog.NewJSONHandler(&buf, nil)))

			s.publish(tc.rows)

			assert.Equal(t, 2, testutil.CollectAndCount(documentAIMaterialCoverage))
			assert.InDelta(t, tc.wantTrue, testutil.ToFloat64(documentAIMaterialCoverage.WithLabelValues("true")), 1e-9)
			assert.InDelta(t, tc.wantFalse, testutil.ToFloat64(documentAIMaterialCoverage.WithLabelValues("false")), 1e-9)
			assert.Contains(t, buf.String(), tc.wantLog)
		})
	}
}
