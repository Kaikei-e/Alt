package driver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode"

	"github.com/meilisearch/meilisearch-go"
	"golang.org/x/sync/singleflight"

	"search-indexer/config"
	"search-indexer/logger"
	appotel "search-indexer/utils/otel"
)

// meilisearchTaskPollInterval and meilisearchTaskWaitTimeout bound every
// WaitForTask call made through the waitForTask helper below.
//
// meilisearch-go's WaitForTask's second argument is a POLLING
// INTERVAL, not a timeout -- confirmed by reading the vendored v0.36.2
// source (meilisearch.go's waitForTask loops on a ticker set to that
// interval and only returns early via ctx.Done(); it never times out on
// its own). The old code called WaitForTask(taskUID, 15*time.Second) with
// a "// 15 seconds timeout" comment that was simply wrong: it polled every
// 15s and, with context.Background() baked in by the non-context variant,
// waited forever if a task never completed. waitForTask fixes this by
// wrapping every call in an explicit context.WithTimeout and using a much
// shorter poll interval so completion is detected promptly.
const (
	meilisearchTaskPollInterval = 500 * time.Millisecond
	meilisearchTaskWaitTimeout  = 15 * time.Second
)

// MeilisearchDriver isolates admin operations (IndexDocuments, Delete,
// EnsureIndex, RegisterSynonyms) from search-only operations. If the operator
// provisions a dedicated Search API key, L-001 lets us use it only for the
// read path while admin writes keep the higher-privilege key.
type MeilisearchDriver struct {
	client      meilisearch.ServiceManager
	index       meilisearch.IndexManager
	searchIndex meilisearch.IndexManager
	indexName   string
	hybrid      *HybridConfig
	cache       *searchCache
	sf          singleflight.Group

	// taskWaitTimeout/taskPollInterval back waitForTask. Exposed as fields
	// (rather than the package constants directly) so tests can shrink the
	// timeout instead of waiting out the full 15s default.
	taskWaitTimeout  time.Duration
	taskPollInterval time.Duration
}

// NewMeilisearchDriver constructs a driver where the same client handles both
// reads and writes. Used when only a single master/admin key is configured.
func NewMeilisearchDriver(client meilisearch.ServiceManager, indexName string) *MeilisearchDriver {
	idx := client.Index(indexName)
	return &MeilisearchDriver{
		client:           client,
		index:            idx,
		searchIndex:      idx,
		indexName:        indexName,
		taskWaitTimeout:  meilisearchTaskWaitTimeout,
		taskPollInterval: meilisearchTaskPollInterval,
	}
}

// NewMeilisearchDriverWithClients splits the read and write paths across two
// clients. Pass nil for searchClient to fall back to the admin client.
func NewMeilisearchDriverWithClients(adminClient meilisearch.ServiceManager, searchClient meilisearch.ServiceManager, indexName string) *MeilisearchDriver {
	d := &MeilisearchDriver{
		client:           adminClient,
		index:            adminClient.Index(indexName),
		searchIndex:      adminClient.Index(indexName),
		indexName:        indexName,
		taskWaitTimeout:  meilisearchTaskWaitTimeout,
		taskPollInterval: meilisearchTaskPollInterval,
	}
	if searchClient != nil {
		d.searchIndex = searchClient.Index(indexName)
	}
	return d
}

// Ping is the /health/deep Meilisearch probe. Errors are opaque so the
// deep envelope cannot leak MEILISEARCH_HOST.
func (d *MeilisearchDriver) Ping(ctx context.Context) error {
	if d.client == nil {
		return errors.New("unavailable")
	}
	_, err := d.client.Health(ctx)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return errors.New("unavailable")
	}
	return nil
}

// waitForTask polls until a Meilisearch task completes or a bounded timeout
// elapses. See the package-level comment on meilisearchTaskWaitTimeout for
// why this can't just call WaitForTask(taskUID, timeout) directly.
//
// meilisearch-go's WaitForTask returns a nil error once the task
// reaches ANY terminal status, including TaskStatusFailed -- a schema
// violation, missing primary key, etc. on the Meilisearch side is reported
// only via the returned task's Status field, not via err. Callers that only
// checked err (the previous bug here) treated a failed write exactly like a
// successful one, so IndexDocuments/DeleteDocuments returned nil and the
// consumer XACKed a message whose write never actually landed -- see
// .claude/rules/event-stream-consumer.md ("ACK after durable write").
func (d *MeilisearchDriver) waitForTask(ctx context.Context, taskUID int64) (*meilisearch.Task, error) {
	waitCtx, cancel := context.WithTimeout(ctx, d.taskWaitTimeout)
	defer cancel()
	task, err := d.index.WaitForTask(waitCtx, taskUID, d.taskPollInterval)
	if err != nil {
		return task, err
	}
	if task != nil && task.Status == meilisearch.TaskStatusFailed {
		return task, fmt.Errorf("meilisearch task %d failed: %s (code=%s)", task.UID, task.Error.Message, task.Error.Code)
	}
	return task, nil
}

// WithHybrid installs a hybrid-search configuration on the driver. Pass nil
// or a HybridConfig with an empty Embedder to disable hybrid mode.
func (d *MeilisearchDriver) WithHybrid(cfg *HybridConfig) *MeilisearchDriver {
	d.hybrid = cfg
	return d
}

// WithCache installs an in-memory LRU cache in front of the search path.
// size=0 disables the cache (leaves it nil). The driver itself remains
// safe to use without a cache; the search methods fall back to direct
// Meilisearch calls when the cache is nil.
func (d *MeilisearchDriver) WithCache(size int, ttl time.Duration) *MeilisearchDriver {
	if size <= 0 {
		d.cache = nil
		return d
	}
	c, err := newSearchCache(size, ttl)
	if err != nil {
		logger.Logger.Warn("failed to construct search cache, continuing without it", "err", err)
		return d
	}
	d.cache = c
	return d
}

// hybridSnapshot returns the embedder name and ratio currently configured on
// the driver. Used as part of the cache key so an env-driven config change
// invalidates cached results.
func (d *MeilisearchDriver) hybridSnapshot() (string, float64) {
	if d.hybrid == nil {
		return "", 0
	}
	return d.hybrid.Embedder, d.hybrid.SemanticRatio
}

// newBaseSearchRequest centralises SearchRequest construction so hybrid
// plumbing stays consistent across the user-scoped search variants.
//
// AttributesToRetrieve excludes the full content field — the driver no
// longer needs the raw body once Meilisearch is asked to crop it.
// AttributesToCrop + CropLength make Meilisearch produce a bounded snippet
// in hit["_formatted"]["content"]; the driver reads that via getCropped and
// places it back into SearchDocumentDriver.Content so downstream layers see
// no shape change. Net effect: ~7.5 KB → ~few hundred bytes per hit on the
// wire and in the LRU cache.
func (d *MeilisearchDriver) newBaseSearchRequest(query string, limit int) *meilisearch.SearchRequest {
	return &meilisearch.SearchRequest{
		Query:                   query,
		Limit:                   int64(limit),
		ShowRankingScore:        true,
		ShowRankingScoreDetails: d.hybrid.Enabled(),
		MatchingStrategy:        meilisearch.Frequency,
		Hybrid:                  d.hybrid.toSDK(),
		AttributesToRetrieve:    []string{"id", "title", "tags", "user_id", "language", "published_at"},
		AttributesToCrop:        []string{"content"},
		CropLength:              120,
	}
}

// recordProcessing surfaces Meilisearch's self-reported processingTimeMs as a
// span attribute + debug log line. Hybrid search runs the embedder inside
// Meilisearch, so this value is the cleanest signal for separating embedder
// cold-start latency from BM25 search cost without invasive driver signature
// changes.
func (d *MeilisearchDriver) recordProcessing(ctx context.Context, op string, result *meilisearch.SearchResponse) {
	if result == nil {
		return
	}
	appotel.RecordMeilisearchProcessing(ctx, op, result.ProcessingTimeMs)
	logger.Logger.DebugContext(ctx, "meilisearch search",
		"op", op,
		"processing_ms", result.ProcessingTimeMs,
		"hits", len(result.Hits),
		"estimated_total", result.EstimatedTotalHits,
	)
}

func (d *MeilisearchDriver) IndexDocuments(ctx context.Context, docs []SearchDocumentDriver) error {
	if len(docs) == 0 {
		return nil
	}

	task, err := d.index.AddDocuments(ctx, docs, nil)
	if err != nil {
		return &DriverError{
			Op:  "IndexDocuments",
			Err: err,
		}
	}

	// Wait for the indexing task to complete
	if _, err := d.waitForTask(ctx, task.TaskUID); err != nil {
		return &DriverError{
			Op:  "IndexDocuments",
			Err: fmt.Errorf("failed to wait for indexing task: %w", err),
		}
	}

	return nil
}

func (d *MeilisearchDriver) DeleteDocuments(ctx context.Context, ids []string) error {
	if len(ids) == 0 {
		return nil
	}

	task, err := d.index.DeleteDocuments(ctx, ids, nil)
	if err != nil {
		return &DriverError{
			Op:  "DeleteDocuments",
			Err: err,
		}
	}

	// Wait for the deletion task to complete
	if _, err := d.waitForTask(ctx, task.TaskUID); err != nil {
		return &DriverError{
			Op:  "DeleteDocuments",
			Err: fmt.Errorf("failed to wait for deletion task: %w", err),
		}
	}

	return nil
}

// ListUntaggedDocumentIDs is a plain read: Meilisearch enqueues no task for it.
func (d *MeilisearchDriver) ListUntaggedDocumentIDs(ctx context.Context, offset, limit int) ([]string, error) {
	var page meilisearch.DocumentsResult
	err := d.index.GetDocuments(ctx, &meilisearch.DocumentsQuery{
		Offset: int64(offset),
		Limit:  int64(limit),
		Fields: []string{"id"},
		Filter: "tags IS EMPTY",
	}, &page)
	if err != nil {
		return nil, &DriverError{
			Op:  "ListUntaggedDocumentIDs",
			Err: err,
		}
	}

	ids := make([]string, 0, len(page.Results))
	for _, hit := range page.Results {
		ids = append(ids, d.getString(hit, "id"))
	}
	return ids, nil
}

// isPureVectorHit reports whether a Meilisearch hit matched exclusively via
// vector similarity (i.e. _rankingScoreDetails contains "vectorSort" and
// has no lexical "words" rule entry).
func isPureVectorHit(hit meilisearch.Hit) bool {
	raw, ok := hit["_rankingScoreDetails"]
	if !ok {
		return false
	}
	var details map[string]json.RawMessage
	if err := json.Unmarshal(raw, &details); err != nil {
		return false
	}
	if _, hasWords := details["words"]; hasWords {
		return false
	}
	_, hasVector := details["vectorSort"]
	return hasVector
}

// filterHitsToDocs flattens a Meilisearch result slice into
// SearchDocumentDriver values while dropping pure-vector noise hits whose
// _rankingScore falls below HybridConfig.MinSemanticScore. BM25 lexical hits
// (where _rankingScoreDetails includes "words") are always preserved.
func (d *MeilisearchDriver) filterHitsToDocs(hits []meilisearch.Hit) ([]SearchDocumentDriver, bool) {
	docs := make([]SearchDocumentDriver, 0, len(hits))
	filteredVectorTail := false
	filterEnabled := d.hybrid.Enabled() && d.hybrid.MinSemanticScore > 0
	for _, hit := range hits {
		score := d.getFloat64(hit, "_rankingScore")
		if filterEnabled && isPureVectorHit(hit) && score < d.hybrid.MinSemanticScore {
			filteredVectorTail = true
			continue
		}
		docs = append(docs, SearchDocumentDriver{
			ID:          d.getString(hit, "id"),
			Title:       d.getString(hit, "title"),
			Content:     d.getCropped(hit, "content"),
			Tags:        d.getStringSlice(hit, "tags"),
			UserID:      d.getString(hit, "user_id"),
			Language:    d.getString(hit, "language"),
			Score:       score,
			PublishedAt: d.getInt64(hit, "published_at"),
		})
	}
	return docs, filteredVectorTail
}

// hitsToDocs flattens a Meilisearch result slice into SearchDocumentDriver
// values, preserving the language and published_at attributes that used to
// be dropped silently at this boundary. Content is sourced from the cropped
// variant (Meilisearch _formatted.content) so the driver never carries the
// full body.
func (d *MeilisearchDriver) hitsToDocs(hits []meilisearch.Hit) []SearchDocumentDriver {
	docs, _ := d.filterHitsToDocs(hits)
	return docs
}

func (d *MeilisearchDriver) EnsureIndex(ctx context.Context) error {
	_, err := d.index.FetchInfo(ctx)
	if err != nil {
		if !isIndexNotFoundErr(err) {
			return &DriverError{
				Op:  "EnsureIndex",
				Err: fmt.Errorf("fetch index info: %w", err),
			}
		}
		task, createErr := d.client.CreateIndex(ctx, &meilisearch.IndexConfig{
			Uid:        d.indexName,
			PrimaryKey: "id",
		})
		if createErr != nil {
			return &DriverError{
				Op:  "EnsureIndex",
				Err: fmt.Errorf("failed to create index: %w", createErr),
			}
		}
		if _, waitErr := d.waitForTask(ctx, task.TaskUID); waitErr != nil {
			return &DriverError{
				Op:  "EnsureIndex",
				Err: fmt.Errorf("failed to wait for index creation: %w", waitErr),
			}
		}
	}

	// Configure index settings (best practice: set before indexing) and wait
	// for each async task so subsequent indexing sees the applied settings.

	searchableAttrs := []string{"title", "content", "tags"}
	searchableTask, err := d.index.UpdateSearchableAttributes(ctx, &searchableAttrs)
	if err != nil {
		return &DriverError{
			Op:  "EnsureIndex",
			Err: fmt.Errorf("failed to set searchable attributes: %w", err),
		}
	}
	if _, err := d.waitForTask(ctx, searchableTask.TaskUID); err != nil {
		return &DriverError{
			Op:  "EnsureIndex",
			Err: fmt.Errorf("failed to wait for searchable attributes update: %w", err),
		}
	}

	// Set filterable attributes for tags / user_id plus the new date and
	// language filters. ``published_at`` is stored as Unix seconds so it
	// supports ``published_at >= X AND published_at <= Y`` windows;
	// ``language`` pairs with the acolyte language_quota rebalancing so
	// cross-lingual recall can be scoped when the caller opts in.
	filterableAttrs := []interface{}{"tags", "user_id", "published_at", "language"}
	filterableTask, err := d.index.UpdateFilterableAttributes(ctx, &filterableAttrs)
	if err != nil {
		return &DriverError{
			Op:  "EnsureIndex",
			Err: fmt.Errorf("failed to set filterable attributes: %w", err),
		}
	}
	if _, err := d.waitForTask(ctx, filterableTask.TaskUID); err != nil {
		return &DriverError{
			Op:  "EnsureIndex",
			Err: fmt.Errorf("failed to wait for filterable attributes update: %w", err),
		}
	}

	rankingRules := []string{
		"words",
		"typo",
		"proximity",
		"attribute",
		"sort",
		"exactness",
	}
	rankingTask, err := d.index.UpdateRankingRules(ctx, &rankingRules)
	if err != nil {
		return &DriverError{
			Op:  "EnsureIndex",
			Err: fmt.Errorf("failed to set ranking rules: %w", err),
		}
	}
	if _, err := d.waitForTask(ctx, rankingTask.TaskUID); err != nil {
		return &DriverError{
			Op:  "EnsureIndex",
			Err: fmt.Errorf("failed to wait for ranking rules update: %w", err),
		}
	}

	// Set localized attributes for Japanese and English content in a single
	// rule (Meilisearch evaluates attributePatterns with first-match-wins, so
	// separate rules with identical patterns leave the second rule unreachable).
	localizedAttrs := []*meilisearch.LocalizedAttributes{
		{
			Locales:           []string{"jpn", "eng"},
			AttributePatterns: []string{"title", "content", "tags"},
		},
	}
	task, localErr := d.index.UpdateLocalizedAttributes(ctx, localizedAttrs)
	if localErr != nil {
		return &DriverError{
			Op:  "EnsureIndex",
			Err: fmt.Errorf("failed to set localized attributes: %w", localErr),
		}
	}
	if _, err := d.waitForTask(ctx, task.TaskUID); err != nil {
		return &DriverError{
			Op:  "EnsureIndex",
			Err: fmt.Errorf("failed to wait for localized attributes update: %w", err),
		}
	}

	// Apply searchCutoffMs so Meilisearch returns partial results within a
	// bounded time budget instead of letting a slow hybrid query consume the
	// full Connect-RPC section timeout. Setting 0 means "no cap" — skip the
	// update in that case to leave the engine default in place.
	if config.MeiliSearchCutoffMs > 0 {
		cutoffTask, cutoffErr := d.index.UpdateSearchCutoffMs(ctx, int64(config.MeiliSearchCutoffMs))
		if cutoffErr != nil {
			return &DriverError{
				Op:  "EnsureIndex",
				Err: fmt.Errorf("failed to set search cutoff ms: %w", cutoffErr),
			}
		}
		if _, err := d.waitForTask(ctx, cutoffTask.TaskUID); err != nil {
			return &DriverError{
				Op:  "EnsureIndex",
				Err: fmt.Errorf("failed to wait for search cutoff update: %w", err),
			}
		}
	}

	return nil
}

// isIndexNotFoundErr reports whether err means the Meilisearch index is absent.
// Network / auth / other API failures must NOT be treated as "missing index".
func isIndexNotFoundErr(err error) bool {
	var merr *meilisearch.Error
	if !errors.As(err, &merr) {
		return false
	}
	if merr.StatusCode == 404 {
		return true
	}
	return merr.APIError.Code == "index_not_found"
}

func (d *MeilisearchDriver) getString(m meilisearch.Hit, key string) string {
	if v, ok := m[key]; ok {
		var s string
		if err := json.Unmarshal(v, &s); err == nil {
			return s
		}
	}
	return ""
}

// getCropped returns the Meilisearch-cropped value of a field, falling back
// to the raw value when no cropped variant is present. Meilisearch puts crop
// output under hit["_formatted"][key] when attributesToCrop is configured.
// Reading the cropped version means the driver never has to ship the full
// content body across the wire, dropping per-hit payload from ~7.5 KB to a
// few hundred bytes.
//
// _formatted is decoded into map[string]json.RawMessage rather than
// map[string]string: it carries every AttributesToRetrieve field alongside
// the cropped ones, and those other fields are frequently non-string (tags
// is an array, numeric fields stay numeric). Decoding straight into
// map[string]string fails the instant any field doesn't fit, which silently
// discards the cropped content this function exists to return. Decoding
// per-key means one field's shape can never break another's.
func (d *MeilisearchDriver) getCropped(m meilisearch.Hit, key string) string {
	if raw, ok := m["_formatted"]; ok {
		var formatted map[string]json.RawMessage
		if err := json.Unmarshal(raw, &formatted); err == nil {
			if fieldRaw, ok := formatted[key]; ok {
				var v string
				if err := json.Unmarshal(fieldRaw, &v); err == nil && v != "" {
					return v
				}
			}
		}
	}
	return d.getString(m, key)
}

func (d *MeilisearchDriver) getStringSlice(m meilisearch.Hit, key string) []string {
	if v, ok := m[key]; ok {
		var slice []string
		if err := json.Unmarshal(v, &slice); err == nil {
			return slice
		}
	}
	return []string{}
}

func (d *MeilisearchDriver) getFloat64(m meilisearch.Hit, key string) float64 {
	if v, ok := m[key]; ok {
		var f float64
		if err := json.Unmarshal(v, &f); err == nil {
			return f
		}
	}
	return 0.0
}

func (d *MeilisearchDriver) getInt64(m meilisearch.Hit, key string) int64 {
	if v, ok := m[key]; ok {
		var n int64
		if err := json.Unmarshal(v, &n); err == nil {
			return n
		}
	}
	return 0
}

func (d *MeilisearchDriver) SearchByUserID(ctx context.Context, query string, userID string, limit int) ([]SearchDocumentDriver, error) {
	if strings.TrimSpace(sanitizeFilterValue(userID)) == "" {
		return nil, &DriverError{Op: "SearchByUserID", Err: errors.New("user_id is required")}
	}
	filter := BuildUserFilter(userID)

	emb, ratio := d.hybridSnapshot()
	key := cacheKey{
		Query:         normalizeCacheKeyQuery(query),
		UserID:        userID,
		Filter:        filter,
		Limit:         int64(limit),
		Embedder:      emb,
		SemanticRatio: ratio,
	}
	if e, ok := d.cache.get(key); ok {
		appotel.RecordMeilisearchProcessing(ctx, "SearchByUserID.cacheHit", e.ProcessingMs)
		return e.Docs, nil
	}

	entry, err := d.singleflightSearch(ctx, key.String(), func() (cacheEntry, error) {
		req := d.newBaseSearchRequest(query, limit)
		req.Filter = filter
		result, err := d.searchIndex.Search(ctx, query, req)
		if err != nil {
			return cacheEntry{}, err
		}
		d.recordProcessing(ctx, "SearchByUserID", result)
		docs := d.hitsToDocs(result.Hits)
		e := cacheEntry{Docs: docs, ProcessingMs: result.ProcessingTimeMs}
		d.cache.put(key, e)
		return e, nil
	})
	if err != nil {
		return nil, &DriverError{Op: "SearchByUserID", Err: err}
	}
	return entry.Docs, nil
}

func (d *MeilisearchDriver) SearchByUserIDWithPagination(ctx context.Context, query string, userID string, offset, limit int64) ([]SearchDocumentDriver, int64, error) {
	if strings.TrimSpace(sanitizeFilterValue(userID)) == "" {
		return nil, 0, &DriverError{Op: "SearchByUserIDWithPagination", Err: errors.New("user_id is required")}
	}
	if limit <= 0 {
		limit = 20
	}
	if limit > 100 {
		limit = 100
	}

	filter := BuildUserFilter(userID)

	emb, ratio := d.hybridSnapshot()
	key := cacheKey{
		Query:         normalizeCacheKeyQuery(query),
		UserID:        userID,
		Filter:        filter,
		Offset:        offset,
		Limit:         limit,
		Embedder:      emb,
		SemanticRatio: ratio,
	}
	if e, ok := d.cache.get(key); ok {
		appotel.RecordMeilisearchProcessing(ctx, "SearchByUserIDWithPagination.cacheHit", e.ProcessingMs)
		return e.Docs, e.EstimatedTotal, nil
	}

	entry, err := d.singleflightSearch(ctx, key.String(), func() (cacheEntry, error) {
		paginReq := d.newBaseSearchRequest(query, int(limit))
		paginReq.Offset = offset
		paginReq.Filter = filter
		result, err := d.searchIndex.Search(ctx, query, paginReq)
		if err != nil {
			return cacheEntry{}, err
		}
		d.recordProcessing(ctx, "SearchByUserIDWithPagination", result)
		docs, filteredVectorTail := d.filterHitsToDocs(result.Hits)
		estimatedTotal := result.EstimatedTotalHits
		if filteredVectorTail {
			estimatedTotal = offset + int64(len(docs))
		}
		e := cacheEntry{
			Docs:           docs,
			EstimatedTotal: estimatedTotal,
			ProcessingMs:   result.ProcessingTimeMs,
		}
		d.cache.put(key, e)
		return e, nil
	})
	if err != nil {
		return nil, 0, &DriverError{Op: "SearchByUserIDWithPagination", Err: err}
	}
	return entry.Docs, entry.EstimatedTotal, nil
}

func (d *MeilisearchDriver) SearchByUserIDWithDateFilter(ctx context.Context, query string, userID string, publishedAfter, publishedBefore *time.Time, limit int) ([]SearchDocumentDriver, error) {
	if strings.TrimSpace(sanitizeFilterValue(userID)) == "" {
		return nil, &DriverError{Op: "SearchByUserIDWithDateFilter", Err: errors.New("user_id is required")}
	}
	filter := BuildUserDateFilter(userID, publishedAfter, publishedBefore)

	emb, ratio := d.hybridSnapshot()
	key := cacheKey{
		Query:         normalizeCacheKeyQuery(query),
		UserID:        userID,
		Filter:        filter,
		Limit:         int64(limit),
		Embedder:      emb,
		SemanticRatio: ratio,
	}
	if e, ok := d.cache.get(key); ok {
		appotel.RecordMeilisearchProcessing(ctx, "SearchByUserIDWithDateFilter.cacheHit", e.ProcessingMs)
		return e.Docs, nil
	}

	entry, err := d.singleflightSearch(ctx, key.String(), func() (cacheEntry, error) {
		req := d.newBaseSearchRequest(query, limit)
		req.Filter = filter
		result, err := d.searchIndex.Search(ctx, query, req)
		if err != nil {
			return cacheEntry{}, err
		}
		d.recordProcessing(ctx, "SearchByUserIDWithDateFilter", result)
		docs := d.hitsToDocs(result.Hits)
		e := cacheEntry{Docs: docs, ProcessingMs: result.ProcessingTimeMs}
		d.cache.put(key, e)
		return e, nil
	})
	if err != nil {
		return nil, &DriverError{Op: "SearchByUserIDWithDateFilter", Err: err}
	}
	return entry.Docs, nil
}

func (d *MeilisearchDriver) RegisterSynonyms(ctx context.Context, synonyms map[string][]string) error {
	task, err := d.index.UpdateSynonyms(ctx, &synonyms)
	if err != nil {
		return &DriverError{
			Op:  "RegisterSynonyms",
			Err: fmt.Errorf("failed to register synonyms: %w", err),
		}
	}

	if _, err := d.waitForTask(ctx, task.TaskUID); err != nil {
		return &DriverError{
			Op:  "RegisterSynonyms",
			Err: fmt.Errorf("failed to wait for synonyms update: %w", err),
		}
	}

	return nil
}

// pruneTaskWaitTimeout bounds how long PruneTaskHistory waits for the
// taskDeletion task Meilisearch enqueues. Deleting thousands of large
// settingsUpdate task payloads has been observed (2026-07-22 incident) to
// take over a minute, well past taskWaitTimeout's 15s default for
// user-facing indexing calls, so this uses its own generous budget.
const pruneTaskWaitTimeout = 5 * time.Minute

// PruneTaskHistory deletes finished (succeeded/failed/canceled) tasks
// enqueued before now-olderThan. Meilisearch retains every completed task's
// full request payload in its task database indefinitely and only runs its
// own automatic cleanup once total stored tasks reach 1M -- a threshold this
// service never reaches because a few thousand large settingsUpdate payloads
// (each carrying the full synonyms dictionary) exhaust the task database's
// ~10GiB byte budget long before the count-based cleanup would fire. Without
// this prune, the task database eventually fills and Meilisearch rejects all
// writes with no_space_left_on_device, silently halting indexing while the
// service stays healthy.
func (d *MeilisearchDriver) PruneTaskHistory(ctx context.Context, olderThan time.Duration) error {
	task, err := d.client.DeleteTasks(ctx, &meilisearch.DeleteTasksQuery{
		Statuses: []meilisearch.TaskStatus{
			meilisearch.TaskStatusSucceeded,
			meilisearch.TaskStatusFailed,
			meilisearch.TaskStatusCanceled,
		},
		BeforeEnqueuedAt: time.Now().Add(-olderThan),
	})
	if err != nil {
		return &DriverError{
			Op:  "PruneTaskHistory",
			Err: fmt.Errorf("failed to enqueue task deletion: %w", err),
		}
	}

	waitCtx, cancel := context.WithTimeout(ctx, pruneTaskWaitTimeout)
	defer cancel()
	// WaitForTask reports a nil error for every terminal status,
	// TaskStatusFailed included, so a taskDeletion Meilisearch rejected reads
	// as a completed prune unless the status is inspected here -- and a prune
	// that silently never happens is exactly how the task database refills.
	pruned, err := d.client.WaitForTask(waitCtx, task.TaskUID, d.taskPollInterval)
	if err != nil {
		return &DriverError{
			Op:  "PruneTaskHistory",
			Err: fmt.Errorf("failed to wait for task deletion: %w", err),
		}
	}
	if pruned != nil && pruned.Status == meilisearch.TaskStatusFailed {
		return &DriverError{
			Op:  "PruneTaskHistory",
			Err: fmt.Errorf("meilisearch task %d failed: %s (code=%s)", pruned.UID, pruned.Error.Message, pruned.Error.Code),
		}
	}

	return nil
}

// containsCJK checks if text contains CJK characters (Hiragana, Katakana, Han/Kanji).
func containsCJK(text string) bool {
	for _, r := range text {
		if unicode.In(r, unicode.Hiragana, unicode.Katakana, unicode.Han) {
			return true
		}
	}
	return false
}
