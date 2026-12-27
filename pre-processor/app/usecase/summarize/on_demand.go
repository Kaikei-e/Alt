package summarize

import (
	"context"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"pre-processor/domain"
	"pre-processor/repository"
)

// processingLock holds lock metadata for timeout-based duplicate-request
// dedup, shared by every transport (REST and Connect-RPC) that calls into
// this usecase — previously each transport had (or lacked) its own lock,
// letting a Connect-RPC and a REST request for the same article race.
type processingLock struct {
	startTime time.Time
}

// processingArticles tracks article IDs currently being summarized to
// prevent duplicate concurrent requests for the same article.
var processingArticles sync.Map

// processingLockTimeout bounds how long a lock can be held before it's
// considered stale (e.g. the original request's client disconnected without
// the handler's context ever completing).
const processingLockTimeout = 5 * time.Minute

// TryAcquireLock attempts to acquire the dedup lock for articleID. Returns
// true if acquired, false if another request for the same article is
// already in flight. Stale locks (older than processingLockTimeout) are
// automatically replaced.
func TryAcquireLock(articleID string) bool {
	now := time.Now()
	newLock := &processingLock{startTime: now}

	if actual, loaded := processingArticles.LoadOrStore(articleID, newLock); loaded {
		existingLock := actual.(*processingLock)
		if time.Since(existingLock.startTime) > processingLockTimeout {
			if processingArticles.CompareAndSwap(articleID, existingLock, newLock) {
				return true
			}
			return TryAcquireLock(articleID)
		}
		return false
	}
	return true
}

// ReleaseLock releases the dedup lock for articleID.
func ReleaseLock(articleID string) {
	processingArticles.Delete(articleID)
}

// translatingArticles tracks in-flight translations keyed by articleID:targetLanguage,
// kept separate from processingArticles so summarization and translation never block each other.
var translatingArticles sync.Map

// TryAcquireTranslateLock attempts to acquire the dedup lock for a translation key.
func TryAcquireTranslateLock(key string) bool {
	now := time.Now()
	newLock := &processingLock{startTime: now}

	if actual, loaded := translatingArticles.LoadOrStore(key, newLock); loaded {
		existingLock := actual.(*processingLock)
		if time.Since(existingLock.startTime) > processingLockTimeout {
			if translatingArticles.CompareAndSwap(key, existingLock, newLock) {
				return true
			}
			return TryAcquireTranslateLock(key)
		}
		return false
	}
	return true
}

// ReleaseTranslateLock releases the translation dedup lock for key.
func ReleaseTranslateLock(key string) {
	translatingArticles.Delete(key)
}

// OnDemandService handles on-demand article summarization.
// It consolidates the common flow shared by REST, ConnectRPC, and queue worker:
//   - Fetch article from DB (if needed)
//   - Call API to summarize
//   - Save summary to DB
type OnDemandService struct {
	articleRepo repository.ArticleRepository
	summaryRepo repository.SummaryRepository
	apiRepo     repository.ExternalAPIRepository
	logger      *slog.Logger
}

// NewOnDemandService creates a new on-demand summarization service.
func NewOnDemandService(
	articleRepo repository.ArticleRepository,
	summaryRepo repository.SummaryRepository,
	apiRepo repository.ExternalAPIRepository,
	logger *slog.Logger,
) *OnDemandService {
	return &OnDemandService{
		articleRepo: articleRepo,
		summaryRepo: summaryRepo,
		apiRepo:     apiRepo,
		logger:      logger,
	}
}

// SummarizeRequest represents a request to summarize an article.
type SummarizeRequest struct {
	ArticleID string
	Content   string // If empty, fetched from DB
	Title     string
	Priority  string // "high" (UI) / "low" (batch)
}

// SummarizeResult represents the result of summarization.
type SummarizeResult struct {
	Summary   string
	ArticleID string
}

// ResolvedArticle is the result of resolving an article's content from the request or DB.
type ResolvedArticle struct {
	ArticleID string
	Content   string
	Title     string
	UserID    string
	// PublishedAt is the zero time when the source gave no date.
	PublishedAt time.Time
}

// ResolveArticle fetches the article from DB and resolves content as stored; the driver extracts its text.
// Returns the resolved article data needed for summarization.
func (s *OnDemandService) ResolveArticle(ctx context.Context, req SummarizeRequest) (*ResolvedArticle, error) {
	// Fetch article from DB
	article, err := s.articleRepo.FindByID(ctx, req.ArticleID)
	if err != nil {
		return nil, fmt.Errorf("failed to fetch article: %w", err)
	}
	if article == nil {
		return nil, domain.ErrArticleNotFound
	}

	content := req.Content
	title := req.Title

	// If content is empty, use article content from DB
	if content == "" {
		if article.Content == "" {
			return nil, domain.ErrArticleContentEmpty
		}
		content = article.Content
		s.logger.InfoContext(ctx, "using content from DB", "article_id", req.ArticleID)
	}

	if title == "" {
		title = article.Title
	}

	return &ResolvedArticle{
		ArticleID:   req.ArticleID,
		Content:     content,
		Title:       title,
		UserID:      article.UserID,
		PublishedAt: article.PublishedAt,
	}, nil
}

// Summarize performs the full summarization flow: resolve article, call API, save result.
func (s *OnDemandService) Summarize(ctx context.Context, req SummarizeRequest) (*SummarizeResult, error) {
	resolved, err := s.ResolveArticle(ctx, req)
	if err != nil {
		return nil, err
	}

	// Call summarization API
	article := &domain.Article{
		ID:          resolved.ArticleID,
		Content:     resolved.Content,
		PublishedAt: resolved.PublishedAt,
	}

	summarized, err := s.apiRepo.SummarizeArticle(ctx, article, req.Priority)
	if err != nil {
		return nil, fmt.Errorf("failed to generate summary: %w", err)
	}

	s.logger.InfoContext(ctx, "article summarized successfully", "article_id", resolved.ArticleID)

	// Save summary to DB
	articleTitle := resolved.Title
	if articleTitle == "" {
		articleTitle = "Untitled"
	}

	articleSummary := &domain.ArticleSummary{
		ArticleID:       resolved.ArticleID,
		UserID:          resolved.UserID,
		ArticleTitle:    articleTitle,
		SummaryJapanese: summarized.SummaryJapanese,
	}

	// A save failure must fail the request — matching the queue-worker path
	// (service/summarize_queue_worker.go processJob) — instead of reporting
	// success for a summary that was never persisted: the caller would then
	// never retry, leaving the article permanently unsummarized while the
	// LLM cost has already been spent.
	if err := s.summaryRepo.Create(ctx, articleSummary); err != nil {
		s.logger.ErrorContext(ctx, "failed to save summary to database", "error", err, "article_id", resolved.ArticleID)
		return nil, fmt.Errorf("failed to save summary: %w", err)
	}
	s.logger.InfoContext(ctx, "summary saved to database successfully", "article_id", resolved.ArticleID)

	return &SummarizeResult{
		Summary:   summarized.SummaryJapanese,
		ArticleID: resolved.ArticleID,
	}, nil
}
