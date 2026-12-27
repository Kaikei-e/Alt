package retrieval

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"sync/atomic"
	"time"

	"rag-orchestrator/internal/domain"

	"golang.org/x/sync/errgroup"
)

// BM25MaxConcurrency bounds how many lexical queries hit search-indexer at
// once. Query expansion yields up to nine queries per retrieval, and a single
// user question must not open nine simultaneous connections to a service that
// is also serving the rest of the platform.
const BM25MaxConcurrency = 4

// EmbedAndSearch runs BM25 search, original vector search, and expanded embedding in parallel (Stage 2).
//
// hybridSearcher, when non-nil and hybridEnabled, replaces both the BM25 arm
// (bm25Searcher) and the plain vector arm for the *original* query with a
// single in-database hybrid (vector + tsvector RRF) call — the fusion that
// would otherwise happen in FuseResults' fuseHybridResults is already done
// inside the SQL query. It only applies to the unscoped (no candidate
// article IDs) case: HybridSearcher has no SearchWithinArticles-equivalent,
// so candidate-scoped retrieval (e.g. Morning Letter) falls back to the
// chunkRepo path below.
//
// Candidate-scoped retrieval runs the vector arm alone. SearchBM25 takes no
// article filter, so a BM25 arm would search the whole corpus and
// fuseHybridResults would inject its out-of-scope hits — a 24h Morning Letter
// citing a half-year-old article.
func EmbedAndSearch(
	ctx context.Context,
	sc *StageContext,
	encoder domain.VectorEncoder,
	bm25Searcher domain.BM25Searcher,
	hybridSearcher domain.HybridSearcher,
	chunkRepo domain.RagChunkRepository,
	hybridEnabled bool,
	bm25Limit int,
	logger *slog.Logger,
) error {
	// Build the full list of additional queries that need embedding
	sc.AdditionalQueries = buildAdditionalQueries(sc.ExpandedQueries, sc.TagQueries)

	hasCandidateArticles := len(sc.CandidateArticleIDs) > 0
	useHybridSearcher := hybridEnabled && hybridSearcher != nil && !hasCandidateArticles

	g, gctx := errgroup.WithContext(ctx)

	// goroutine D: Embed expanded + tag queries
	if len(sc.AdditionalQueries) > 0 {
		g.Go(func() error {
			embs, err := encoder.Encode(gctx, sc.AdditionalQueries)
			if err != nil {
				logger.Warn("expanded_embedding_failed",
					slog.String("retrieval_id", sc.RetrievalID),
					slog.String("error", err.Error()))
				return nil // non-fatal
			}
			sc.AdditionalEmbeddings = embs
			return nil
		})
	}

	// goroutine E: BM25 Search (original + expanded queries for cross-language matching)
	// Skipped when useHybridSearcher: the in-DB hybrid search below already
	// fuses lexical + vector signals, so a separate BM25 arm would be redundant.
	// Skipped when hasCandidateArticles: BM25 cannot honour the article scope
	// (see the doc comment above).
	bm25Available := hybridEnabled && bm25Searcher != nil
	if bm25Available && hasCandidateArticles {
		logger.Info("hybrid_bm25_search_skipped",
			slog.String("retrieval_id", sc.RetrievalID),
			slog.String("reason", "candidate_article_scope"),
			slog.Int("candidate_articles", len(sc.CandidateArticleIDs)))
	}
	if bm25Available && !useHybridSearcher && !hasCandidateArticles {
		g.Go(func() error {
			bm25Start := time.Now()

			queries := bm25Queries(sc.Query, sc.ExpandedQueries)
			allResults, failed := searchLexical(gctx, sc, queries, func(ctx context.Context, query string) ([]domain.BM25SearchResult, error) {
				return bm25Searcher.SearchBM25(ctx, query, bm25Limit, sc.UserID)
			}, logger)
			sc.BM25Results = allResults

			bm25Duration := time.Since(bm25Start)
			logger.Info("hybrid_bm25_search_completed",
				slog.String("retrieval_id", sc.RetrievalID),
				slog.Int("bm25_queries", len(queries)),
				slog.Int("bm25_failed_queries", failed),
				slog.Int("bm25_hits", len(allResults)),
				slog.Int64("duration_ms", bm25Duration.Milliseconds()))
			return nil
		})
	}

	// goroutine F: Original Vector Search (skipped when embedding unavailable)
	if sc.OriginalEmbedding != nil {
		g.Go(func() error {
			var results []domain.SearchResult
			var err error
			switch {
			case useHybridSearcher:
				hybridStart := time.Now()
				results, err = hybridSearcher.HybridSearch(gctx, sc.OriginalEmbedding, sc.Query, sc.SearchLimit, sc.UserUUID)
				if err == nil {
					logger.Info("hybrid_db_search_completed",
						slog.String("retrieval_id", sc.RetrievalID),
						slog.Int("hits", len(results)),
						slog.Int64("duration_ms", time.Since(hybridStart).Milliseconds()))
				}
			case hasCandidateArticles:
				results, err = chunkRepo.SearchWithinArticles(gctx, sc.OriginalEmbedding, sc.CandidateArticleIDs, sc.SearchLimit, sc.UserUUID)
			default:
				results, err = chunkRepo.Search(gctx, sc.OriginalEmbedding, sc.SearchLimit, sc.UserUUID)
			}
			if err != nil {
				return fmt.Errorf("failed to search original query: %w", err)
			}
			sc.OriginalResults = results
			return nil
		})
	} else {
		logger.Warn("vector_search_skipped",
			slog.String("retrieval_id", sc.RetrievalID),
			slog.String("reason", "original_embedding_unavailable"),
			slog.String("degraded_mode", "bm25_only"))
	}

	return g.Wait()
}

// scopeToPeriod limits the retrieval to the articles published within a period
// (ADR-001212). rag-db holds no publication date, so the lexical search, which
// can filter on it, names the articles and the vector search stays within them.
// It reports whether the period holds no matching article at all.
func scopeToPeriod(
	ctx context.Context,
	sc *StageContext,
	searcher domain.PeriodSearcher,
	period domain.Period,
	limit int,
	logger *slog.Logger,
) (empty bool) {
	if searcher == nil {
		panic("retrieval: a question about a period reached a graph without a PeriodSearcher")
	}
	queries := bm25Queries(sc.Query, sc.ExpandedQueries)
	results, failed := searchLexical(ctx, sc, queries, func(ctx context.Context, query string) ([]domain.BM25SearchResult, error) {
		return searcher.SearchPeriod(ctx, query, period, limit, sc.UserID)
	}, logger)
	if failed == len(queries) {
		logger.Error("period_search_unavailable",
			slog.String("retrieval_id", sc.RetrievalID),
			slog.String("degraded_mode", "period_checked_on_selected_articles_only"))
		return false
	}

	logger.Info("retrieval_scoped_to_period",
		slog.String("retrieval_id", sc.RetrievalID),
		slog.Time("from", period.From),
		slog.Time("to", period.To),
		slog.Int("failed_queries", failed),
		slog.Int("articles", len(results)))
	sc.BM25Results = results
	for _, r := range results {
		sc.CandidateArticleIDs = append(sc.CandidateArticleIDs, r.ArticleID)
	}
	return len(results) == 0
}

// searchLexical runs one lexical search per query and merges the results in
// query order, keeping an article's first occurrence. A failed query is logged
// and counted, never fatal.
//
// One HTTP round-trip per query, run together rather than in sequence: a
// nine-query expansion used to serialise nine search-indexer calls into the
// critical path. The results are fused into HitsOriginal, so tag queries must
// stay out to avoid polluting the original-query ranking.
func searchLexical(
	ctx context.Context,
	sc *StageContext,
	queries []string,
	search func(ctx context.Context, query string) ([]domain.BM25SearchResult, error),
	logger *slog.Logger,
) (merged []domain.BM25SearchResult, failed int) {
	perQuery := make([][]domain.BM25SearchResult, len(queries))
	var failures atomic.Int32

	g, gctx := errgroup.WithContext(ctx)
	g.SetLimit(min(BM25MaxConcurrency, len(queries)))
	for i, query := range queries {
		g.Go(func() error {
			results, err := search(gctx, query)
			if err != nil {
				logger.Warn("hybrid_bm25_search_failed",
					slog.String("retrieval_id", sc.RetrievalID),
					slog.String("query_preview", queryLogPreview(query)),
					slog.String("error", err.Error()))
				failures.Add(1)
				return nil
			}
			perQuery[i] = results
			return nil
		})
	}
	_ = g.Wait()

	seen := make(map[string]struct{})
	for _, results := range perQuery {
		for _, r := range results {
			if _, exists := seen[r.ArticleID]; exists {
				continue
			}
			seen[r.ArticleID] = struct{}{}
			merged = append(merged, r)
		}
	}
	return merged, int(failures.Load())
}

// bm25Queries builds a deduplicated list of queries for BM25 search.
// Includes the original query plus expanded/translated queries for cross-language matching.
func bm25Queries(original string, expandedQueries []string) []string {
	queries := make([]string, 0, 1+len(expandedQueries))
	queries = append(queries, original)
	seen := map[string]struct{}{original: {}}
	for _, q := range expandedQueries {
		if _, exists := seen[q]; !exists {
			seen[q] = struct{}{}
			queries = append(queries, q)
		}
	}
	return queries
}

func buildAdditionalQueries(expandedQueries, tagQueries []string) []string {
	additional := make([]string, 0, len(expandedQueries)+len(tagQueries))
	additional = append(additional, expandedQueries...)
	for _, tq := range tagQueries {
		exists := false
		for _, eq := range expandedQueries {
			if strings.EqualFold(eq, tq) {
				exists = true
				break
			}
		}
		if !exists {
			additional = append(additional, tq)
		}
	}
	return additional
}
