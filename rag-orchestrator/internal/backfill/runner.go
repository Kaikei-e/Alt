package backfill

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"rag-orchestrator/internal/infra/config"
	"rag-orchestrator/internal/usecase"

	"github.com/google/uuid"
	"golang.org/x/time/rate"
)

// Article represents an article to be indexed.
type Article struct {
	ID        string    `json:"id"`
	Title     string    `json:"title"`
	Body      string    `json:"body"`
	URL       string    `json:"url"`
	UserID    string    `json:"user_id"`
	CreatedAt time.Time `json:"created_at"`
	AsOf      time.Time `json:"as_of"`
}

// as_of is a minute old because a save that took its time earlier may not have committed when the row is read.
const articleColumns = `id, title, content, url, user_id, created_at, now() - interval '1 minute' AS as_of`

// Config holds the runner configuration.
type Config struct {
	DatabaseURL         string
	OrchestratorURL     string
	CursorFile          string
	FromDate            time.Time
	ToDate              time.Time
	Concurrency         int
	BatchSize           int
	DryRun              bool
	RequestTimeout      time.Duration
	EmbedderOverrideURL string // hyper-boost: override embedder URL via X-Embedder-URL header
	APIToken            string // Bearer token for authenticating to orchestrator :9010

	// Direct mode: bypass HTTP, index via usecase directly.
	Direct        bool
	DirectIndexer *DirectIndexer
}

// DefaultConfig returns a Config with sensible defaults.
func DefaultConfig() Config {
	return Config{
		OrchestratorURL: "http://localhost:9010",
		CursorFile:      "cursor.json",
		Concurrency:     8,
		BatchSize:       40,
		RequestTimeout:  100 * time.Second,
	}
}

// Stats holds runtime statistics.
type Stats struct {
	Processed int64
	Dropped   int64
	Failed    int64
	Skipped   int64
	StartTime time.Time
}

// Rate returns the processing rate per second.
func (s *Stats) Rate() float64 {
	elapsed := time.Since(s.StartTime).Seconds()
	if elapsed == 0 {
		return 0
	}
	return float64(atomic.LoadInt64(&s.Processed)) / elapsed
}

// Runner executes the backfill process.
type Runner struct {
	cfg           Config
	db            *sql.DB
	client        *http.Client
	cursorManager *CursorManager
	logger        *slog.Logger
	stats         *Stats
	limiter       *rate.Limiter
}

// NewRunner creates a new backfill runner.
func NewRunner(cfg Config, logger *slog.Logger) (*Runner, error) {
	db, err := sql.Open("pgx", cfg.DatabaseURL)
	if err != nil {
		return nil, fmt.Errorf("open database: %w", err)
	}

	transport := &http.Transport{
		Proxy: http.ProxyFromEnvironment,
		DialContext: (&net.Dialer{
			Timeout:   30 * time.Second,
			KeepAlive: 30 * time.Second,
		}).DialContext,
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          cfg.Concurrency * 2,
		IdleConnTimeout:       90 * time.Second,
		TLSHandshakeTimeout:   10 * time.Second,
		ExpectContinueTimeout: 1 * time.Second,
		ResponseHeaderTimeout: cfg.RequestTimeout,
	}

	client := &http.Client{
		Transport: transport,
		Timeout:   cfg.RequestTimeout + 10*time.Second,
	}

	// Rate limit: concurrency requests per 100ms
	limiter := rate.NewLimiter(rate.Every(100*time.Millisecond), cfg.Concurrency)

	return &Runner{
		cfg:           cfg,
		db:            db,
		client:        client,
		cursorManager: NewCursorManager(cfg.CursorFile),
		logger:        logger,
		stats:         &Stats{StartTime: time.Now()},
		limiter:       limiter,
	}, nil
}

// Close releases resources.
func (r *Runner) Close() error {
	return r.db.Close()
}

// Run executes the backfill process.
func (r *Runner) Run(ctx context.Context) error {
	// Acquire lock
	if err := r.cursorManager.Lock(); err != nil {
		return fmt.Errorf("acquire cursor lock: %w", err)
	}
	defer func() { _ = r.cursorManager.Unlock() }()

	// Load cursor
	cursor, err := r.cursorManager.Load()
	if err != nil {
		return fmt.Errorf("load cursor: %w", err)
	}

	from, to, err := r.dateRange()
	if err != nil {
		return err
	}
	if cursor.IsEmpty() {
		cursor.From, cursor.To, cursor.CurrentDate = from, to, to
	} else {
		if cursor.From != from || cursor.To != to {
			return r.skippedRangeError("belongs to another run (" + describeRange(cursor.From, cursor.To) + ")")
		}
		if cursor.CurrentDate < from {
			return r.skippedRangeError("says that " + describeRange(from, to) + " is done")
		}
		r.logger.Info("resuming from cursor",
			slog.String("current_date", cursor.CurrentDate),
			slog.Time("last_created_at", cursor.LastCreatedAt),
			slog.String("last_id", cursor.LastID),
			slog.Int("processed_count", cursor.ProcessedCount),
		)
	}

	// Start progress reporter
	progressCtx, cancelProgress := context.WithCancel(ctx)
	defer cancelProgress()
	go r.reportProgress(progressCtx)

	// Process by date if date range specified
	if !r.cfg.FromDate.IsZero() {
		return r.runByDateRange(ctx, cursor)
	}

	// Otherwise, process all with cursor resume
	return r.runAll(ctx, cursor)
}

// dateRange returns the first and last UTC day of the run, or empty strings for the whole table.
func (r *Runner) dateRange() (from, to string, err error) {
	if r.cfg.FromDate.IsZero() {
		return "", "", nil
	}
	last := r.cfg.ToDate
	if last.IsZero() {
		last = time.Now().UTC()
	}
	from, to = r.cfg.FromDate.Format(time.DateOnly), last.Format(time.DateOnly)
	if from > to {
		return "", "", fmt.Errorf("--from %s is after --to %s", from, to)
	}
	return from, to, nil
}

func describeRange(from, to string) string {
	if from == "" {
		return "the whole table"
	}
	return "--from " + from + " --to " + to
}

func (r *Runner) skippedRangeError(reason string) error {
	file := r.cursorManager.FilePath()
	return fmt.Errorf("nothing was processed: cursor file %s %s; run \"backfill reset-cursor --cursor-file %s\" or pass a new --cursor-file",
		file, reason, file)
}

func (r *Runner) saveCursor(cursor Cursor) {
	if r.cfg.DryRun {
		return
	}
	if err := r.cursorManager.Save(cursor); err != nil {
		r.logger.Warn("failed to save cursor", slog.String("error", err.Error()))
	}
}

// complete logs the totals and fails the run if an article is not indexed.
func (r *Runner) complete(cursorHeld bool) error {
	r.logger.Info("backfill completed",
		slog.Int64("total_processed", atomic.LoadInt64(&r.stats.Processed)),
		slog.Int64("total_dropped", atomic.LoadInt64(&r.stats.Dropped)),
		slog.Int64("total_failed", atomic.LoadInt64(&r.stats.Failed)),
		slog.Int64("total_skipped", atomic.LoadInt64(&r.stats.Skipped)),
		slog.Bool("cursor_held", cursorHeld),
	)
	if failed := atomic.LoadInt64(&r.stats.Failed); failed > 0 {
		return fmt.Errorf("%d article(s) not indexed; the cursor stays in front of them, so the same command retries them", failed)
	}
	return nil
}

// runByDateRange processes the cursor's date range, day by day.
func (r *Runner) runByDateRange(ctx context.Context, cursor Cursor) error {
	fromDate, err := time.Parse(time.DateOnly, cursor.From)
	if err != nil {
		return fmt.Errorf("first day of the range: %w", err)
	}
	toDate, err := time.Parse(time.DateOnly, cursor.To)
	if err != nil {
		return fmt.Errorf("last day of the range: %w", err)
	}

	// Once an article fails the cursor is pinned in front of it, so the
	// remaining days must not move the resume point either.
	cursorHeld := false

	// Process newest first (DESC order)
	for day := toDate; !day.Before(fromDate); day = day.AddDate(0, 0, -1) {
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
		}

		dayStr := day.Format("2006-01-02")

		// Skip if cursor indicates we've passed this date
		if dayStr > cursor.CurrentDate {
			r.logger.Info("skipping already processed date", slog.String("date", dayStr))
			continue
		}

		r.logger.Info("processing date", slog.String("date", dayStr))

		count, held, err := r.processDay(ctx, day, &cursor, cursorHeld)
		if err != nil {
			return fmt.Errorf("process day %s: %w", dayStr, err)
		}

		r.logger.Info("date completed",
			slog.String("date", dayStr),
			slog.Int("articles", count),
		)

		if held {
			if !cursorHeld {
				// This day still owns a failed article: keep it as the resume
				// point instead of marking it done, otherwise the retry is
				// skipped forever. Older days are still processed below.
				cursor.CurrentDate = dayStr
				r.saveCursor(cursor)
				cursorHeld = true
			}
			continue
		}

		// Update cursor to next day
		cursor.CurrentDate = day.AddDate(0, 0, -1).Format("2006-01-02")
		cursor.LastCreatedAt = time.Time{}
		cursor.LastID = ""
		r.saveCursor(cursor)
	}

	return r.complete(cursorHeld)
}

// processDay processes all articles for a single day.
// cursorHeld carries over the "a failed article pinned the cursor" state from
// earlier days; the updated state is returned to the caller.
func (r *Runner) processDay(ctx context.Context, day time.Time, cursor *Cursor, cursorHeld bool) (int, bool, error) {
	dayStart := day
	dayEnd := day.AddDate(0, 0, 1)

	query := `
		SELECT ` + articleColumns + `
		FROM articles
		WHERE content IS NOT NULL AND content != ''
		  AND deleted_at IS NULL
		  AND created_at >= $1
		  AND created_at < $2
	`
	args := []interface{}{dayStart, dayEnd}

	// Apply cursor within the day
	if !cursor.LastCreatedAt.IsZero() && cursor.CurrentDate == day.Format("2006-01-02") {
		query += ` AND (created_at, id) < ($3, $4)`
		args = append(args, cursor.LastCreatedAt, cursor.LastID)
	}

	query += ` ORDER BY created_at DESC, id DESC`

	return r.processBatches(ctx, query, args, cursor, cursorHeld)
}

// runAll processes all articles using cursor-based pagination.
func (r *Runner) runAll(ctx context.Context, cursor Cursor) error {
	query := `
		SELECT ` + articleColumns + `
		FROM articles
		WHERE content IS NOT NULL AND content != ''
		  AND deleted_at IS NULL
	`
	args := []interface{}{}

	resuming := !cursor.LastCreatedAt.IsZero()
	if resuming {
		query += ` AND (created_at, id) < ($1, $2)`
		args = append(args, cursor.LastCreatedAt, cursor.LastID)
	}

	query += ` ORDER BY created_at DESC, id DESC`

	count, cursorHeld, err := r.processBatches(ctx, query, args, &cursor, false)
	if err != nil {
		return err
	}
	if resuming && count == 0 {
		return r.skippedRangeError("says that the whole table is done")
	}

	return r.complete(cursorHeld)
}

// processBatches processes articles in batches from the given query.
// It returns whether the cursor is held: the keyset predicate is
// `(created_at, id) < cursor`, so any row the cursor passes over is never
// selected again. A per-article failure therefore pins the cursor in front of
// that row for the rest of the run.
func (r *Runner) processBatches(ctx context.Context, query string, args []interface{}, cursor *Cursor, cursorHeld bool) (int, bool, error) {
	rows, err := r.db.QueryContext(ctx, query, args...)
	if err != nil {
		return 0, cursorHeld, fmt.Errorf("query articles: %w", err)
	}
	defer func() { _ = rows.Close() }()

	totalCount := 0
	sem := make(chan struct{}, r.cfg.Concurrency)

	for {
		batch := make([]Article, 0, r.cfg.BatchSize)
		failed := make([]bool, 0, r.cfg.BatchSize)

		// Fetch batch
		for i := 0; i < r.cfg.BatchSize && rows.Next(); i++ {
			var a Article
			var rawUserID sql.NullString
			if err := rows.Scan(&a.ID, &a.Title, &a.Body, &a.URL, &rawUserID, &a.CreatedAt, &a.AsOf); err != nil {
				r.logger.Warn("failed to scan article", slog.String("error", err.Error()))
				atomic.AddInt64(&r.stats.Failed, 1)
				batch, failed = append(batch, a), append(failed, true)
				continue
			}
			if rawUserID.Valid {
				a.UserID = strings.TrimSpace(rawUserID.String)
			}
			batch, failed = append(batch, a), append(failed, false)
		}

		if len(batch) == 0 {
			break
		}

		// Process batch concurrently
		var wg sync.WaitGroup
		for i, a := range batch {
			if failed[i] {
				continue
			}

			// Rate limit
			if err := r.limiter.Wait(ctx); err != nil {
				wg.Wait()
				return totalCount, cursorHeld, err
			}

			wg.Add(1)
			sem <- struct{}{}
			go func(idx int, article Article) {
				defer wg.Done()
				defer func() { <-sem }()

				if r.cfg.DryRun {
					r.logger.Info("dry-run: would process",
						slog.String("id", article.ID),
						slog.String("title", truncate(article.Title, 50)),
					)
					atomic.AddInt64(&r.stats.Skipped, 1)
					return
				}

				trimmedUserID := strings.TrimSpace(article.UserID)
				if trimmedUserID == "" {
					r.logger.Warn("skipping article with missing owner", slog.String("id", article.ID))
					atomic.AddInt64(&r.stats.Skipped, 1)
					return
				}
				parsedUserID, err := uuid.Parse(trimmedUserID)
				if err != nil || parsedUserID == uuid.Nil {
					r.logger.Warn("skipping article with invalid owner", slog.String("id", article.ID), slog.String("user_id", article.UserID))
					atomic.AddInt64(&r.stats.Skipped, 1)
					return
				}
				article.UserID = parsedUserID.String()

				outcome, err := r.indexArticle(ctx, article)
				switch {
				case err != nil:
					r.logger.Warn("failed to send article",
						slog.String("id", article.ID),
						slog.String("error", err.Error()),
					)
					failed[idx] = true
					atomic.AddInt64(&r.stats.Failed, 1)
				case outcome == usecase.UpsertDropped:
					atomic.AddInt64(&r.stats.Dropped, 1)
				default:
					atomic.AddInt64(&r.stats.Processed, 1)
				}
			}(i, a)
		}
		wg.Wait()

		// Advance the cursor over the leading run of successes only. Stopping
		// in front of the first failure is what makes the next run pick that
		// article up again instead of losing it to the keyset predicate.
		if !cursorHeld {
			indexed := 0
			for indexed < len(batch) && !failed[indexed] {
				indexed++
			}

			if indexed < len(batch) {
				cursorHeld = true
				r.logger.Warn("cursor held in front of failed article",
					slog.String("article_id", batch[indexed].ID),
					slog.Time("article_created_at", batch[indexed].CreatedAt),
					slog.Int("advanced", indexed),
				)
			}

			if indexed > 0 {
				lastArticle := batch[indexed-1]
				cursor.LastCreatedAt = lastArticle.CreatedAt
				cursor.LastID = lastArticle.ID
				cursor.ProcessedCount += indexed
				r.saveCursor(*cursor)
			}
		}

		totalCount += len(batch)
	}

	if err := rows.Err(); err != nil {
		return totalCount, cursorHeld, fmt.Errorf("iterate rows: %w", err)
	}

	return totalCount, cursorHeld, nil
}

// indexArticle dispatches to direct indexer or HTTP depending on mode.
func (r *Runner) indexArticle(ctx context.Context, a Article) (usecase.UpsertOutcome, error) {
	if r.cfg.Direct && r.cfg.DirectIndexer != nil {
		return r.cfg.DirectIndexer.IndexArticle(ctx, a)
	}
	return r.sendArticle(ctx, a)
}

// sendArticle sends an article to the orchestrator for indexing via HTTP.
func (r *Runner) sendArticle(ctx context.Context, a Article) (usecase.UpsertOutcome, error) {
	payload := map[string]interface{}{
		"article_id":   a.ID,
		"user_id":      a.UserID,
		"title":        a.Title,
		"body":         a.Body,
		"url":          a.URL,
		"published_at": a.CreatedAt.Format(time.RFC3339),
		"updated_at":   a.AsOf.Format(time.RFC3339Nano),
	}
	data, err := json.Marshal(payload)
	if err != nil {
		return "", fmt.Errorf("marshal payload: %w", err)
	}

	ctx, cancel := context.WithTimeout(ctx, r.cfg.RequestTimeout)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, "POST",
		r.cfg.OrchestratorURL+"/internal/rag/index/upsert",
		bytes.NewReader(data))
	if err != nil {
		return "", fmt.Errorf("create request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	if r.cfg.APIToken != "" {
		req.Header.Set("Authorization", "Bearer "+r.cfg.APIToken)
	}
	if r.cfg.EmbedderOverrideURL != "" {
		req.Header.Set("X-Embedder-URL", r.cfg.EmbedderOverrideURL)
	}

	resp, err := r.client.Do(req)
	if err != nil {
		if os.IsTimeout(err) || errors.Is(err, context.DeadlineExceeded) {
			return "", fmt.Errorf("timeout: %w", err)
		}
		return "", fmt.Errorf("send request: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	bodyBytes, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))

	if resp.StatusCode == http.StatusOK {
		var answer struct {
			Status usecase.UpsertOutcome `json:"status"`
		}
		if err := json.Unmarshal(bodyBytes, &answer); err == nil &&
			(answer.Status == usecase.UpsertIndexed || answer.Status == usecase.UpsertDropped) {
			return answer.Status, nil
		}
	}

	if resp.StatusCode == http.StatusConflict {
		var conflict struct {
			Code string `json:"code"`
		}
		if err := json.Unmarshal(bodyBytes, &conflict); err == nil && conflict.Code == "duplicate_key" {
			return usecase.UpsertIndexed, nil
		}
	}

	return "", fmt.Errorf("status %d: %s", resp.StatusCode, string(bodyBytes))
}

// reportProgress logs progress periodically.
func (r *Runner) reportProgress(ctx context.Context) {
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			r.logger.Info("progress",
				slog.Int64("processed", atomic.LoadInt64(&r.stats.Processed)),
				slog.Int64("dropped", atomic.LoadInt64(&r.stats.Dropped)),
				slog.Int64("failed", atomic.LoadInt64(&r.stats.Failed)),
				slog.Int64("skipped", atomic.LoadInt64(&r.stats.Skipped)),
				slog.Float64("rate_per_sec", r.stats.Rate()),
			)
		}
	}
}

// ResetCursor clears the cursor file.
func (r *Runner) ResetCursor() error {
	return r.cursorManager.Reset()
}

// GetCursor returns the current cursor state.
func (r *Runner) GetCursor() (Cursor, error) {
	return r.cursorManager.Load()
}

func truncate(s string, maxLen int) string {
	if len(s) <= maxLen {
		return s
	}
	return s[:maxLen] + "..."
}

// LoadAPIToken loads the bearer token for authenticating to the orchestrator.
// It reuses the server config resolver to ensure consistent auth semantics.
func LoadAPIToken() (string, error) {
	auth, err := config.ResolveAPIAuth()
	if err != nil {
		return "", err
	}
	return auth.Token, nil
}
