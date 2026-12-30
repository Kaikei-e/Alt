package metrics

import (
	"context"
	"log/slog"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
)

var (
	// documentCoverage is the corpus census: how many documents currently sit
	// on each (chunker_version, embedder_version) pair, and whether that pair
	// is the one this deployment writes today.
	//
	// Corpus rot is invisible from the request path. A document embedded by a
	// superseded model still returns from a query, still scores, still gets
	// cited — it is simply ranked against vectors from a different space. The
	// only way to see it is to count what the store holds and compare it to
	// what the service is configured to produce.
	documentCoverage = promauto.NewGaugeVec(prometheus.GaugeOpts{
		Namespace: namespace,
		Subsystem: "rag",
		Name:      "document_coverage",
		Help: "Documents (current version) per (chunker_version, " +
			"embedder_version). target=\"true\" marks the pair this deployment " +
			"currently produces.",
	}, []string{"chunker_version", "embedder_version", "target"})

	// coverageScrapeTimestamp goes stale when the sampler stops, which a
	// gauge of counts cannot show: the last-known numbers would simply stay
	// on the dashboard looking healthy.
	coverageScrapeTimestamp = promauto.NewGauge(prometheus.GaugeOpts{
		Namespace: namespace,
		Subsystem: "rag",
		Name:      "document_coverage_scrape_timestamp_seconds",
		Help:      "Unix timestamp of the last successful coverage sample.",
	})

	// chunkEmbeddingCoverage counts chunks that carry a vector against chunks
	// that do not. The document census above cannot see this: a document is
	// stamped with the embedder version it was indexed under whether or not
	// the embedding survived, so a corpus can report a healthy version split
	// while almost none of its chunks are reachable by vector search at all.
	chunkEmbeddingCoverage = promauto.NewGaugeVec(prometheus.GaugeOpts{
		Namespace: namespace,
		Subsystem: "rag",
		Name:      "chunk_embedding_coverage",
		Help: "Chunks by embedding state (embedded, missing). A chunk with a " +
			"NULL embedding is retrievable lexically and invisible to vector search.",
	}, []string{"state"})

	// Retrieval filters by d.user_id = $owner; target separates current-pair docs needing owner backfill from off-target orphans.
	documentOwnerCoverage = promauto.NewGaugeVec(prometheus.GaugeOpts{
		Namespace: namespace,
		Subsystem: "rag",
		Name:      "document_owner_coverage",
		Help: "Documents (current version) by owner state (owned, unowned) and " +
			"whether the version pair is the deployment target (target=\"true\"|\"false\"). " +
			"A document with a NULL user_id is invisible to tenant-scoped retrieval.",
	}, []string{"state", "target"})

	documentAIMaterialCoverage = promauto.NewGaugeVec(prometheus.GaugeOpts{
		Namespace: namespace,
		Subsystem: "rag",
		Name:      "document_ai_material_coverage",
		Help:      "Documents (current version) by ai_material state (\"true\", \"false\").",
	}, []string{"ai_material"})

	coverageScrapeFailures = promauto.NewCounter(prometheus.CounterOpts{
		Namespace: namespace,
		Subsystem: "rag",
		Name:      "document_coverage_scrape_failures_total",
		Help:      "Coverage sampling attempts that failed to query rag-db.",
	})
)

// CoverageSampler periodically counts indexed documents by version pair.
type CoverageSampler struct {
	pool            *pgxpool.Pool
	interval        time.Duration
	targetChunker   string
	targetEmbedder  string
	logger          *slog.Logger
	stop            chan struct{}
	stopped         chan struct{}
	previousLabels  map[[2]string]struct{}
	queryTimeoutSec int
}

// NewCoverageSampler builds the sampler. targetChunker / targetEmbedder are the
// versions this deployment writes today — they come from the same chunker and
// embedder the index path uses, so a config change moves the target on its own
// rather than waiting for someone to update a constant.
func NewCoverageSampler(
	pool *pgxpool.Pool,
	interval time.Duration,
	targetChunker, targetEmbedder string,
	logger *slog.Logger,
) *CoverageSampler {
	if interval <= 0 {
		interval = 15 * time.Minute
	}
	return &CoverageSampler{
		pool:            pool,
		interval:        interval,
		targetChunker:   targetChunker,
		targetEmbedder:  targetEmbedder,
		logger:          logger,
		stop:            make(chan struct{}),
		stopped:         make(chan struct{}),
		previousLabels:  make(map[[2]string]struct{}),
		queryTimeoutSec: 30,
	}
}

// Start samples once immediately, then on the configured interval. The first
// sample runs inline so a freshly started container publishes a real corpus
// state instead of nothing for the first interval.
func (s *CoverageSampler) Start(ctx context.Context) {
	s.logger.Info("rag_document_coverage_sampler_enabled",
		slog.Duration("interval", s.interval),
		slog.String("target_chunker_version", s.targetChunker),
		slog.String("target_embedder_version", s.targetEmbedder))

	go func() {
		defer close(s.stopped)
		ticker := time.NewTicker(s.interval)
		defer ticker.Stop()

		s.sampleOnce(ctx)
		for {
			select {
			case <-ctx.Done():
				return
			case <-s.stop:
				return
			case <-ticker.C:
				s.sampleOnce(ctx)
			}
		}
	}()
}

// Stop ends the sampling loop and waits for it to finish.
func (s *CoverageSampler) Stop() {
	select {
	case <-s.stop:
	default:
		close(s.stop)
	}
	<-s.stopped
}

type coverageRow struct {
	chunkerVersion  string
	embedderVersion string
	documents       int64
	unowned         int64
	aiMaterial      int64
}

func (s *CoverageSampler) sampleOnce(ctx context.Context) {
	queryCtx, cancel := context.WithTimeout(ctx, time.Duration(s.queryTimeoutSec)*time.Second)
	defer cancel()

	rows, err := s.queryCoverage(queryCtx)
	if err != nil {
		coverageScrapeFailures.Inc()
		s.logger.Error("rag_document_coverage_sample_failed",
			slog.String("error", err.Error()))
		return
	}
	s.publish(rows)

	total, embedded, err := s.queryChunkEmbeddings(queryCtx)
	if err != nil {
		coverageScrapeFailures.Inc()
		s.logger.Error("rag_chunk_embedding_sample_failed",
			slog.String("error", err.Error()))
		return
	}
	s.publishChunkEmbeddings(total, embedded)
}

func (s *CoverageSampler) publishChunkEmbeddings(total, embedded int64) {
	chunkEmbeddingCoverage.WithLabelValues("embedded").Set(float64(embedded))
	chunkEmbeddingCoverage.WithLabelValues("missing").Set(float64(total - embedded))
	s.logger.Info("rag_chunk_embedding_sampled",
		slog.Int64("chunks_total", total),
		slog.Int64("chunks_embedded", embedded))
}

const chunkEmbeddingsQuery = `
	WITH counts AS MATERIALIZED (
		SELECT
			(SELECT COUNT(*)
			 FROM rag_chunks c
			 JOIN rag_documents d ON d.current_version_id = c.version_id) AS total,
			(SELECT COUNT(*)
			 FROM rag_chunks c
			 JOIN rag_documents d ON d.current_version_id = c.version_id
			 WHERE c.embedding IS NULL) AS missing
	)
	SELECT total, total - missing
	FROM counts
`

// queryChunkEmbeddings counts current-version chunks with and without a vector.
// Separate MATERIALIZED scalar sub-queries avoid touching c.embedding for total and let missing use idx_rag_chunks_missing_embedding in one snapshot.
func (s *CoverageSampler) queryChunkEmbeddings(ctx context.Context) (total, embedded int64, err error) {
	err = s.pool.QueryRow(ctx, chunkEmbeddingsQuery).Scan(&total, &embedded)
	return total, embedded, err
}

func (s *CoverageSampler) publish(rows []coverageRow) {
	// Retire label sets that no longer exist, or a version fully rebuilt away
	// keeps reporting its last count forever.
	current := make(map[[2]string]struct{}, len(rows))
	var total, onTarget, unowned, unownedOnTarget, aiMaterialTrue int64
	for _, row := range rows {
		key := [2]string{row.chunkerVersion, row.embedderVersion}
		current[key] = struct{}{}
		isTarget := row.chunkerVersion == s.targetChunker && row.embedderVersion == s.targetEmbedder
		documentCoverage.
			WithLabelValues(row.chunkerVersion, row.embedderVersion, strconv.FormatBool(isTarget)).
			Set(float64(row.documents))
		total += row.documents
		unowned += row.unowned
		aiMaterialTrue += row.aiMaterial
		if isTarget {
			onTarget += row.documents
			unownedOnTarget += row.unowned
		}
	}
	for key := range s.previousLabels {
		if _, still := current[key]; still {
			continue
		}
		isTarget := key[0] == s.targetChunker && key[1] == s.targetEmbedder
		documentCoverage.DeleteLabelValues(key[0], key[1], strconv.FormatBool(isTarget))
	}
	s.previousLabels = current

	ownedOnTarget := onTarget - unownedOnTarget
	offTarget := total - onTarget
	unownedOffTarget := unowned - unownedOnTarget
	ownedOffTarget := offTarget - unownedOffTarget
	documentOwnerCoverage.WithLabelValues("owned", "true").Set(float64(ownedOnTarget))
	documentOwnerCoverage.WithLabelValues("unowned", "true").Set(float64(unownedOnTarget))
	documentOwnerCoverage.WithLabelValues("owned", "false").Set(float64(ownedOffTarget))
	documentOwnerCoverage.WithLabelValues("unowned", "false").Set(float64(unownedOffTarget))
	documentAIMaterialCoverage.WithLabelValues("true").Set(float64(aiMaterialTrue))
	documentAIMaterialCoverage.WithLabelValues("false").Set(float64(total - aiMaterialTrue))

	coverageScrapeTimestamp.Set(float64(time.Now().Unix()))
	s.logger.Info("rag_document_coverage_sampled",
		slog.Int("version_pairs", len(rows)),
		slog.Int64("documents_total", total),
		slog.Int64("documents_on_target", onTarget),
		slog.Int64("documents_unowned", unowned),
		slog.Int64("documents_unowned_on_target", unownedOnTarget),
		slog.Int64("documents_ai_material", aiMaterialTrue),
		slog.String("target_chunker_version", s.targetChunker),
		slog.String("target_embedder_version", s.targetEmbedder))
	if unownedOnTarget > 0 {
		s.logger.Warn("rag_documents_missing_owner",
			slog.Int64("documents_unowned_on_target", unownedOnTarget),
			slog.Int64("documents_owned_on_target", ownedOnTarget),
			slog.Int64("documents_on_target", onTarget),
			slog.Int64("documents_unowned", unowned),
			slog.Int64("documents_total", total))
	}
}

const documentCoverageQuery = `
	SELECT
		v.chunker_version,
		v.embedder_version,
		COUNT(*),
		COUNT(*) FILTER (WHERE d.user_id IS NULL),
		COUNT(*) FILTER (WHERE d.ai_material)
	FROM rag_documents d
	JOIN rag_document_versions v ON d.current_version_id = v.id
	GROUP BY v.chunker_version, v.embedder_version
`

// queryCoverage counts each document once, through its current version only:
// superseded versions are history, not corpus.
func (s *CoverageSampler) queryCoverage(ctx context.Context) ([]coverageRow, error) {
	rows, err := s.pool.Query(ctx, documentCoverageQuery)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []coverageRow
	for rows.Next() {
		var r coverageRow
		if err := rows.Scan(&r.chunkerVersion, &r.embedderVersion, &r.documents, &r.unowned, &r.aiMaterial); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}
