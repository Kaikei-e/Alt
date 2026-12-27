package usecase

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"search-indexer/domain"
	"search-indexer/port"
	"search-indexer/tokenize"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/ikawaha/kagome/v2/tokenizer"
)

type IndexPhase int

const (
	PhaseBackfill    IndexPhase = iota // Phase 1: Backfill (past direction)
	PhaseIncremental                   // Phase 2: Incremental (future direction)
)

type IndexArticlesUsecase struct {
	articleRepo  port.ArticleRepository
	searchEngine port.SearchEngine
	tokenizer    *tokenizer.Tokenizer

	// synonymsMu guards synonyms and synonymsDirty. synonyms is the
	// process-wide union of every synonym map registered so far. Meilisearch's
	// synonyms PUT is a full replace, not a merge (there is no incremental/
	// patch endpoint: https://www.meilisearch.com/docs/reference/api/settings/update-synonyms),
	// so a flush always sends the accumulated union rather than just the
	// latest batch's map — otherwise it would erase every synonym registered
	// by earlier batches. synonymsDirty decouples "a batch changed the union"
	// from "Meilisearch received a PUT": registerBatchSynonyms only marks
	// dirty, and FlushSynonyms is the sole place that actually calls
	// RegisterSynonyms. A periodic caller (bootstrap.runSynonymsFlushLoop)
	// controls how often that PUT fires — Meilisearch's own task history
	// retains each settingsUpdate task's full payload indefinitely, so PUTting
	// on every batch (the pre-2026-07-22 behavior) filled the task database
	// and locked out all writes (PM-2026-047).
	synonymsMu    sync.Mutex
	synonyms      map[string][]string
	synonymsDirty bool

	// lateTagsOffset is IndexLateTags' resume point; only the index loop goroutine touches it.
	lateTagsOffset int
}

type IndexResult struct {
	IndexedCount    int
	DeletedCount    int
	LastCreatedAt   *time.Time
	LastID          string
	LastDeletedAt   *time.Time
	Phase           IndexPhase
	BackfillDone    bool
	IncrementalMark *time.Time

	// IndexedIDs, SkippedIDs and FailedIDs partition the article IDs handed
	// to ExecuteBatchArticles by outcome, so an event-driven caller can ACK
	// per message instead of per batch. IndexedIDs are durably written,
	// SkippedIDs no longer exist upstream (terminal — retrying can only
	// fail again), and FailedIDs hit a retryable error and must be left
	// un-ACKed for redelivery. Only ExecuteBatchArticles populates them.
	IndexedIDs []string
	SkippedIDs []string
	FailedIDs  []string
}

func NewIndexArticlesUsecase(articleRepo port.ArticleRepository, searchEngine port.SearchEngine, tokenizer *tokenizer.Tokenizer) *IndexArticlesUsecase {
	return &IndexArticlesUsecase{
		articleRepo:  articleRepo,
		searchEngine: searchEngine,
		tokenizer:    tokenizer,
	}
}

// ExecuteBackfill executes Phase 1: Backfill (past direction)
func (u *IndexArticlesUsecase) ExecuteBackfill(ctx context.Context, lastCreatedAt *time.Time, lastID string, batchSize int) (*IndexResult, error) {
	articles, newLastCreatedAt, newLastID, err := u.articleRepo.GetArticlesWithTags(ctx, lastCreatedAt, lastID, batchSize)
	if err != nil {
		return nil, err
	}

	if len(articles) == 0 {
		if hasPageCursor(lastCreatedAt, lastID, newLastCreatedAt, newLastID) {
			return &IndexResult{
				IndexedCount:  0,
				LastCreatedAt: newLastCreatedAt,
				LastID:        newLastID,
				Phase:         PhaseBackfill,
				BackfillDone:  false,
			}, nil
		}
		return &IndexResult{
			IndexedCount:  0,
			LastCreatedAt: lastCreatedAt,
			LastID:        lastID,
			Phase:         PhaseBackfill,
			BackfillDone:  true,
		}, nil
	}

	docs := make([]domain.SearchDocument, 0, len(articles))
	for _, article := range articles {
		docs = append(docs, domain.NewSearchDocument(article))
	}

	if err := u.searchEngine.IndexDocuments(ctx, docs); err != nil {
		return nil, err
	}

	u.registerBatchSynonyms(ctx, docs)

	return &IndexResult{
		IndexedCount:  len(docs),
		LastCreatedAt: newLastCreatedAt,
		LastID:        newLastID,
		Phase:         PhaseBackfill,
		BackfillDone:  false,
	}, nil
}

// ExecuteIncremental executes Phase 2: Incremental (future direction) + deletion sync
func (u *IndexArticlesUsecase) ExecuteIncremental(ctx context.Context, incrementalMark *time.Time, lastCreatedAt *time.Time, lastID string, lastDeletedAt *time.Time, batchSize int) (*IndexResult, error) {
	result := &IndexResult{
		Phase:           PhaseIncremental,
		IncrementalMark: incrementalMark,
		LastCreatedAt:   lastCreatedAt,
		LastID:          lastID,
		LastDeletedAt:   lastDeletedAt,
	}

	// 1. Index new articles (future direction)
	articles, newLastCreatedAt, newLastID, err := u.articleRepo.GetArticlesWithTagsForward(ctx, incrementalMark, lastCreatedAt, lastID, batchSize)
	if err != nil {
		return nil, err
	}

	if len(articles) > 0 {
		docs := make([]domain.SearchDocument, 0, len(articles))
		for _, article := range articles {
			docs = append(docs, domain.NewSearchDocument(article))
		}

		if err := u.searchEngine.IndexDocuments(ctx, docs); err != nil {
			return nil, err
		}

		u.registerBatchSynonyms(ctx, docs)

		result.IndexedCount = len(docs)
		result.LastCreatedAt = newLastCreatedAt
		result.LastID = newLastID
	} else if hasPageCursor(lastCreatedAt, lastID, newLastCreatedAt, newLastID) {
		result.LastCreatedAt = newLastCreatedAt
		result.LastID = newLastID
	}

	// 2. Sync deletions
	deletedIDs, newLastDeletedAt, err := u.articleRepo.GetDeletedArticles(ctx, lastDeletedAt, batchSize)
	if err != nil {
		return nil, err
	}

	if len(deletedIDs) > 0 {
		if err := u.searchEngine.DeleteDocuments(ctx, deletedIDs); err != nil {
			return nil, err
		}
		result.DeletedCount = len(deletedIDs)
		result.LastDeletedAt = newLastDeletedAt
	}

	return result, nil
}

func hasPageCursor(lastCreatedAt *time.Time, lastID string, newLastCreatedAt *time.Time, newLastID string) bool {
	if newLastCreatedAt == nil && newLastID == "" {
		return false
	}
	if newLastID != lastID {
		return true
	}
	if lastCreatedAt == nil {
		return newLastCreatedAt != nil
	}
	return newLastCreatedAt != nil && !newLastCreatedAt.Equal(*lastCreatedAt)
}

// GetIncrementalMark gets the latest created_at to use as incrementalMark
func (u *IndexArticlesUsecase) GetIncrementalMark(ctx context.Context) (*time.Time, error) {
	return u.articleRepo.GetLatestCreatedAt(ctx)
}

// ExecuteSingleArticle indexes a single article by its ID (for event-driven indexing).
func (u *IndexArticlesUsecase) ExecuteSingleArticle(ctx context.Context, articleID string) (*IndexResult, error) {
	article, err := u.articleRepo.GetArticleByID(ctx, articleID)
	if errors.Is(err, domain.ErrArticleNotFound) {
		return &IndexResult{
			IndexedCount: 0,
		}, nil
	}
	if err != nil {
		return nil, err
	}

	doc := domain.NewSearchDocument(article)
	if err := u.searchEngine.IndexDocuments(ctx, []domain.SearchDocument{doc}); err != nil {
		return nil, err
	}

	u.registerBatchSynonyms(ctx, []domain.SearchDocument{doc})

	return &IndexResult{
		IndexedCount: 1,
	}, nil
}

// IndexDocumentsDirectly indexes pre-built search documents without repository lookup.
// Used for fat events where the event payload contains all necessary data.
func (u *IndexArticlesUsecase) IndexDocumentsDirectly(ctx context.Context, docs []domain.SearchDocument) (*IndexResult, error) {
	if len(docs) == 0 {
		return &IndexResult{IndexedCount: 0}, nil
	}

	if err := u.searchEngine.IndexDocuments(ctx, docs); err != nil {
		return nil, err
	}

	u.registerBatchSynonyms(ctx, docs)

	return &IndexResult{IndexedCount: len(docs)}, nil
}

// BatchArticleFailure pairs an article ID with the error that kept it out of
// the batch's index write.
type BatchArticleFailure struct {
	ArticleID string
	Err       error
}

// BatchIndexError reports that some — possibly all — of a batch's article IDs
// could not be indexed. ExecuteBatchArticles returns it alongside a non-nil
// IndexResult so a partial success stays visibly partial: the caller can act
// on the durable articles via IndexResult.IndexedIDs while this error keeps
// the failures from being mistaken for success.
type BatchIndexError struct {
	// Failures lists every article ID that failed and why.
	Failures []BatchArticleFailure
	// Total is how many article IDs the batch was asked to index.
	Total int
}

func (e *BatchIndexError) Error() string {
	const listed = 3
	var b strings.Builder
	fmt.Fprintf(&b, "batch index: %d of %d articles failed", len(e.Failures), e.Total)
	for i, f := range e.Failures {
		if i == listed {
			fmt.Fprintf(&b, "; +%d more", len(e.Failures)-listed)
			break
		}
		sep := "; "
		if i == 0 {
			sep = ": "
		}
		fmt.Fprintf(&b, "%s%s: %v", sep, f.ArticleID, f.Err)
	}
	return b.String()
}

// Unwrap exposes every underlying failure so callers can classify the causes
// with errors.Is / errors.As instead of matching on the message text.
func (e *BatchIndexError) Unwrap() []error {
	errs := make([]error, 0, len(e.Failures))
	for _, f := range e.Failures {
		errs = append(errs, f.Err)
	}
	return errs
}

const (
	// BatchFetchConcurrency bounds how many GetArticleByID RPCs ExecuteBatchArticles
	// issues in parallel so a 200-article consumer batch completes quickly
	// without overwhelming alt-data-hub's connection pool.
	BatchFetchConcurrency = 8
	// MaxSynonymsEntries caps the total number of keys in the process-wide
	// synonyms dictionary so the Meilisearch settingsUpdate payload stays
	// bounded and cannot bloat the task database.
	MaxSynonymsEntries = 2000
	// MaxSynonymsPerTerm caps the number of synonym terms stored per key.
	MaxSynonymsPerTerm = 10
)

type articleFetchOutcome struct {
	article *domain.Article
	err     error
}

// fetchArticles reads the articles in parallel, one outcome per ID in order.
func (u *IndexArticlesUsecase) fetchArticles(ctx context.Context, articleIDs []string) []articleFetchOutcome {
	outcomes := make([]articleFetchOutcome, len(articleIDs))
	sem := make(chan struct{}, BatchFetchConcurrency)
	var wg sync.WaitGroup
	for i, id := range articleIDs {
		wg.Add(1)
		sem <- struct{}{}
		go func(idx int, articleID string) {
			defer wg.Done()
			defer func() { <-sem }()
			article, err := u.articleRepo.GetArticleByID(ctx, articleID)
			outcomes[idx] = articleFetchOutcome{article: article, err: err}
		}(i, id)
	}
	wg.Wait()
	return outcomes
}

// IndexLateTags covers articles tagged after indexing, which the created_at cursor never revisits (ADR-001124).
func (u *IndexArticlesUsecase) IndexLateTags(ctx context.Context, batchSize int) (int, error) {
	ids, err := u.searchEngine.ListUntaggedDocumentIDs(ctx, u.lateTagsOffset, batchSize)
	if err != nil {
		return 0, err
	}

	var docs []domain.SearchDocument
	var failures []BatchArticleFailure
	for i, outcome := range u.fetchArticles(ctx, ids) {
		switch {
		case errors.Is(outcome.err, domain.ErrArticleNotFound):
		case outcome.err != nil:
			failures = append(failures, BatchArticleFailure{ArticleID: ids[i], Err: outcome.err})
		case len(outcome.article.Tags()) > 0:
			docs = append(docs, domain.NewSearchDocument(outcome.article))
		}
	}

	if len(docs) > 0 {
		if err := u.searchEngine.IndexDocuments(ctx, docs); err != nil {
			return 0, err
		}
		u.registerBatchSynonyms(ctx, docs)
	}

	if len(ids) < batchSize {
		u.lateTagsOffset = 0
	} else {
		// Rewritten documents drop out of the list, so the rest shift down.
		u.lateTagsOffset += len(ids) - len(docs)
	}

	if len(failures) > 0 {
		return len(docs), &BatchIndexError{Failures: failures, Total: len(ids)}
	}
	return len(docs), nil
}

// ExecuteBatchArticles indexes multiple articles by their IDs in a single
// batch, partitioning them by outcome instead of collapsing the batch on the
// first problem. Each article ID reaches this call from its own Redis Stream
// message, so an all-or-nothing batch made one bad article cost every other
// message in the batch a delivery attempt: nothing was indexed, nothing was
// ACKed, and a backend outage lasting a few reaper intervals pushed healthy
// messages past MaxDeliveries into the DLQ. Now the healthy articles are
// written and reported in IndexedIDs, deleted ones land in SkippedIDs
// (terminal — the caller may ACK them), and only genuinely failed IDs land in
// FailedIDs, paired with a non-nil *BatchIndexError so the partial failure
// cannot read as success.
//
// The returned *IndexResult is always non-nil, including when the error is.
func (u *IndexArticlesUsecase) ExecuteBatchArticles(ctx context.Context, articleIDs []string) (*IndexResult, error) {
	result := &IndexResult{}
	if len(articleIDs) == 0 {
		return result, nil
	}

	outcomes := u.fetchArticles(ctx, articleIDs)

	docs := make([]domain.SearchDocument, 0, len(articleIDs))
	fetched := make([]string, 0, len(articleIDs))
	var failures []BatchArticleFailure

	for i, id := range articleIDs {
		article, err := outcomes[i].article, outcomes[i].err
		if errors.Is(err, domain.ErrArticleNotFound) {
			// The article was deleted (or the ID was never valid) between
			// the event being published and this batch running. Terminal:
			// a retry can only produce the same answer.
			result.SkippedIDs = append(result.SkippedIDs, id)
			continue
		}
		if err != nil {
			// Retryable: alt-data-hub reports pool exhaustion and database
			// blips as CodeInternal / CodeUnavailable rather than folding
			// them into CodeNotFound, so this branch is where a transient
			// outage shows up. Isolate it to this ID.
			failures = append(failures, BatchArticleFailure{ArticleID: id, Err: err})
			continue
		}
		docs = append(docs, domain.NewSearchDocument(article))
		fetched = append(fetched, id)
	}

	if len(docs) > 0 {
		if err := u.searchEngine.IndexDocuments(ctx, docs); err != nil {
			// One write covers the whole batch, so on failure nothing in it
			// is durable: every fetched ID is a failure, none is indexed.
			for _, id := range fetched {
				failures = append(failures, BatchArticleFailure{ArticleID: id, Err: err})
			}
		} else {
			u.registerBatchSynonyms(ctx, docs)
			result.IndexedIDs = fetched
			result.IndexedCount = len(fetched)
		}
	}

	if len(failures) == 0 {
		return result, nil
	}

	result.FailedIDs = make([]string, 0, len(failures))
	for _, f := range failures {
		result.FailedIDs = append(result.FailedIDs, f.ArticleID)
	}
	return result, &BatchIndexError{Failures: failures, Total: len(articleIDs)}
}

// registerBatchSynonyms merges synonyms for every doc in the batch into the
// process-wide union accumulated across all batches and marks it dirty if
// the batch introduced anything new. It never calls Meilisearch itself —
// FlushSynonyms does that — so indexing throughput never determines how
// often Meilisearch receives a settingsUpdate task.
func (u *IndexArticlesUsecase) registerBatchSynonyms(ctx context.Context, docs []domain.SearchDocument) {
	if len(docs) == 0 {
		return
	}
	batch := make(map[string][]string)
	for _, doc := range docs {
		maps.Copy(batch, tokenize.ProcessTagToSynonyms(u.tokenizer, doc.Tags))
	}
	if len(batch) == 0 {
		return
	}

	u.synonymsMu.Lock()
	defer u.synonymsMu.Unlock()
	merged := maps.Clone(u.synonyms)
	if merged == nil {
		merged = make(map[string][]string, len(batch))
	}
	for k, v := range batch {
		merged[k] = v[:min(len(v), MaxSynonymsPerTerm)]
	}
	capSynonyms(merged)
	if maps.EqualFunc(merged, u.synonyms, slices.Equal) {
		slog.DebugContext(ctx, "batch introduces no new or changed synonym entries", "batch_size", len(batch))
		return
	}
	u.synonyms = merged
	u.synonymsDirty = true
}

// capSynonyms keeps the shortest headwords, ties in code-point order, so the
// surviving entries never depend on the order articles arrive in.
func capSynonyms(synonyms map[string][]string) {
	if len(synonyms) <= MaxSynonymsEntries {
		return
	}
	headwords := slices.SortedFunc(maps.Keys(synonyms), func(a, b string) int {
		return cmp.Or(
			cmp.Compare(utf8.RuneCountInString(a), utf8.RuneCountInString(b)),
			cmp.Compare(a, b),
		)
	})
	for _, k := range headwords[MaxSynonymsEntries:] {
		delete(synonyms, k)
	}
}

// ResetSynonyms clears the in-memory synonyms map and PUTs an empty dictionary
// to Meilisearch so any previously persisted polluted dictionary is wiped clean
// on startup.
func (u *IndexArticlesUsecase) ResetSynonyms(ctx context.Context) error {
	u.synonymsMu.Lock()
	u.synonyms = make(map[string][]string)
	u.synonymsDirty = false
	u.synonymsMu.Unlock()

	if err := u.searchEngine.RegisterSynonyms(ctx, map[string][]string{}); err != nil {
		slog.WarnContext(ctx, "failed to reset synonyms", "error", err)
		return err
	}
	return nil
}

// FlushSynonyms PUTs the accumulated synonyms union to Meilisearch if
// registerBatchSynonyms has marked it dirty since the last flush, and is a
// no-op otherwise. Meilisearch's synonyms setting has no incremental/patch
// update — only a full-replace PUT
// (https://www.meilisearch.com/docs/reference/api/settings/update-synonyms) —
// and retains every settingsUpdate task's full payload in its task history
// indefinitely. PUTting on every indexed batch (the pre-2026-07-22 behavior)
// generated one such task per batch and, as the union grew, per-task payload
// size grew with it, filling the task database and locking out all writes
// (PM-2026-047). The Meilisearch team's own guidance for task-database growth
// is to control how often settings PUTs are issued rather than expect an
// incremental update path (github.com/meilisearch/meilisearch/discussions/567
// via meilisearch/product#567). Call this from a periodic loop
// (bootstrap.runSynonymsFlushLoop) instead of per batch.
func (u *IndexArticlesUsecase) FlushSynonyms(ctx context.Context) error {
	u.synonymsMu.Lock()
	if !u.synonymsDirty {
		u.synonymsMu.Unlock()
		return nil
	}
	union := maps.Clone(u.synonyms)
	u.synonymsDirty = false
	u.synonymsMu.Unlock()

	if err := u.searchEngine.RegisterSynonyms(ctx, union); err != nil {
		u.synonymsMu.Lock()
		u.synonymsDirty = true
		u.synonymsMu.Unlock()
		// Non-fatal: search still works without synonyms, just with reduced
		// recall for the affected tags. But this used to be silently
		// swallowed entirely, so a persistent Meilisearch problem here was
		// invisible until someone noticed synonym search wasn't working.
		slog.WarnContext(ctx, "failed to register synonyms", "error", err, "synonym_count", len(union))
		return err
	}
	return nil
}
