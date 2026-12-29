// Package summarize_article_usecase orchestrates the "resolve an article,
// then get its AI summary" flow shared by the legacy single-URL summarize
// endpoints (POST /v1/feeds/summarize, /summarize/queue, /summarize/stream,
// GET /summarize/status/:job_id). It replaces handler code that called
// container.AltDBRepository (a driver) and the pre-processor HTTP API
// directly.
package summarize_article_usecase

import (
	"alt/domain"
	"alt/orchestrator/port/fetch_article_port"
	"alt/orchestrator/port/preprocessor_summarize_port"
	"alt/orchestrator/port/scraping_policy_port"
	"alt/orchestrator/port/source_use_port"
	"alt/orchestrator/usecase/fetch_article_usecase"
	"alt/utils/html_parser"
	"alt/utils/logger"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"strings"
	"time"
)

// ArticleRepository is the narrow slice of the article/summary tables this
// usecase needs. It is satisfied structurally by *alt_db.AltDBRepository.
type ArticleRepository interface {
	FetchArticleByURL(ctx context.Context, articleURL string) (*domain.ArticleContent, error)
	FetchArticleByID(ctx context.Context, articleID string) (*domain.ArticleContent, error)
	SaveArticle(ctx context.Context, url, title, content string) (string, error)
	FetchArticleSummaryByArticleID(ctx context.Context, articleID string) (*domain.FeedSummary, error)
	SaveArticleSummary(ctx context.Context, articleID, userID, articleTitle, summary string) error
}

// summarizeDelay guards against reading the article back from the
// pre-processor's DB connection before the SaveArticle transaction that
// created it has become visible (pull-model summarization). Preserves the
// existing bandaid behavior; not fixed here (tracked separately).
const summarizeDelay = 100 * time.Millisecond

// Usecase resolves articles by URL and generates/queues their AI summaries.
type Usecase struct {
	repo           ArticleRepository
	preprocessor   preprocessor_summarize_port.PreProcessorSummarizePort
	fetcher        fetch_article_port.FetchArticlePort
	scrapingPolicy scraping_policy_port.ScrapingPolicyPort
	sourceUse      source_use_port.SourceUsePort
}

// NewUsecase creates a Usecase. repo may be nil to simulate a database
// outage in tests; preprocessor and fetcher are expected to always be wired
// by the composition root.
func NewUsecase(
	repo ArticleRepository,
	preprocessor preprocessor_summarize_port.PreProcessorSummarizePort,
	fetcher fetch_article_port.FetchArticlePort,
	scrapingPolicy scraping_policy_port.ScrapingPolicyPort,
	sourceUse source_use_port.SourceUsePort,
) *Usecase {
	if scrapingPolicy == nil {
		panic("summarize_article_usecase: scraping policy port is required")
	}
	if sourceUse == nil {
		panic("summarize_article_usecase: source use port is required")
	}
	return &Usecase{
		repo:           repo,
		preprocessor:   preprocessor,
		fetcher:        fetcher,
		scrapingPolicy: scrapingPolicy,
		sourceUse:      sourceUse,
	}
}

// EnsureArticle resolves feedURL to an article ID and title, fetching the
// page from the web and persisting it when it is not already in the
// database. A page without an article is an error: there is no ID to return.
func (u *Usecase) EnsureArticle(ctx context.Context, feedURL string) (articleID string, title string, existed bool, err error) {
	if u.repo == nil {
		return "", "", false, fmt.Errorf("article repository not available")
	}

	existing, err := u.repo.FetchArticleByURL(ctx, feedURL)
	if err != nil {
		return "", "", false, fmt.Errorf("fetch article by url: %w", err)
	}
	targetURL := feedURL
	if existing != nil && existing.URL != "" {
		targetURL = existing.URL
	}
	if err := u.sourceUse.CheckRequestedSummary(ctx, targetURL); err != nil {
		return "", "", false, err
	}
	if existing != nil {
		return existing.ID, existing.Title, true, nil
	}

	content, fetchedTitle, err := u.fetchAndExtract(ctx, feedURL)
	if err != nil {
		return "", "", false, fmt.Errorf("fetch article content: %w", err)
	}
	if content == "" {
		return "", "", false, errors.New("article content is empty")
	}

	id, err := u.repo.SaveArticle(ctx, feedURL, fetchedTitle, content)
	if err != nil {
		return "", "", false, fmt.Errorf("save article: %w", err)
	}

	return id, fetchedTitle, false, nil
}

// EnsureSummary returns a cached summary for articleID if one exists,
// otherwise it generates one via the pre-processor and persists it.
// A save failure after generation is logged but not returned: the caller
// still receives a usable summary even if persistence fails.
func (u *Usecase) EnsureSummary(ctx context.Context, articleID, userID, title string) (summary string, fromCache bool, err error) {
	if cached, ok := u.GetCachedSummary(ctx, articleID); ok {
		return cached, true, nil
	}

	// Small delay to ensure the DB transaction that created/updated the
	// article is visible to the pre-processor's read (pull model reads
	// content from DB).
	time.Sleep(summarizeDelay)

	summary, err = u.preprocessor.Summarize(ctx, "", articleID, title)
	if err != nil {
		return "", false, fmt.Errorf("summarize article: %w", err)
	}

	if saveErr := u.repo.SaveArticleSummary(ctx, articleID, userID, title, summary); saveErr != nil {
		logger.Logger.ErrorContext(ctx, "failed to save article summary", "error", saveErr, "article_id", articleID)
	} else {
		logger.Logger.InfoContext(ctx, "article summary saved", "article_id", articleID)
	}

	return summary, false, nil
}

// ResolveStreamArticle resolves the article targeted by a streaming
// summarize request, preferring caller-provided title/content over stored
// values. With an articleID it backfills missing content from the database
// (a missing article is not an error — the caller validates content
// afterwards). With only a feedURL it reuses the stored article, or persists
// the caller-provided content, or fetches the page from the web and persists
// that. A fetched page without an article is not persisted and comes back with neither ID nor content.
func (u *Usecase) ResolveStreamArticle(ctx context.Context, articleID, feedURL, title, content string) (resolvedID, resolvedTitle, resolvedContent string, err error) {
	if u.repo == nil {
		return "", "", "", fmt.Errorf("article repository not available")
	}

	if articleID != "" {
		article, err := u.repo.FetchArticleByID(ctx, articleID)
		if err != nil {
			return "", "", "", fmt.Errorf("fetch article by id: %w", err)
		}
		if article == nil {
			logger.Logger.WarnContext(ctx, "Article ID provided but not found in DB", "article_id", articleID)
			return "", "", "", domain.ErrArticleNotFound
		}
		if err := u.sourceUse.CheckRequestedSummary(ctx, article.URL); err != nil {
			return "", "", "", err
		}
		if content == "" {
			logger.Logger.InfoContext(ctx, "Fetched article content from DB", "article_id", articleID, "content_length", len(article.Content))
			content = article.Content
		}
		if title == "" {
			title = article.Title
		}
		return articleID, title, content, nil
	}

	existing, err := u.repo.FetchArticleByURL(ctx, feedURL)
	if err != nil {
		return "", "", "", fmt.Errorf("fetch article by url: %w", err)
	}
	targetURL := feedURL
	if existing != nil && existing.URL != "" {
		targetURL = existing.URL
	}
	if err := u.sourceUse.CheckRequestedSummary(ctx, targetURL); err != nil {
		return "", "", "", err
	}
	if existing != nil {
		if title == "" {
			title = existing.Title
		}
		if content == "" {
			content = existing.Content
		}
		return existing.ID, title, content, nil
	}

	if content != "" {
		if title == "" {
			title = "No Title"
		}
		id, err := u.repo.SaveArticle(ctx, feedURL, title, content)
		if err != nil {
			return "", "", "", fmt.Errorf("save article: %w", err)
		}
		return id, title, content, nil
	}

	fetchedContent, fetchedTitle, err := u.fetchAndExtract(ctx, feedURL)
	if err != nil {
		return "", "", "", fmt.Errorf("fetch article content: %w", err)
	}
	if fetchedContent == "" {
		return "", fetchedTitle, "", nil
	}
	id, err := u.repo.SaveArticle(ctx, feedURL, fetchedTitle, fetchedContent)
	if err != nil {
		return "", "", "", fmt.Errorf("save article: %w", err)
	}
	return id, fetchedTitle, fetchedContent, nil
}

// StreamSummary opens a streaming summarization for articleID via the
// pre-processor. The caller must close the returned stream.
func (u *Usecase) StreamSummary(ctx context.Context, content, articleID, title string) (io.ReadCloser, error) {
	stream, err := u.preprocessor.StreamSummarize(ctx, content, articleID, title)
	if err != nil {
		return nil, fmt.Errorf("stream summarize: %w", err)
	}
	return stream, nil
}

// SaveStreamedSummary persists a summary captured from a completed stream.
func (u *Usecase) SaveStreamedSummary(ctx context.Context, articleID, userID, title, summary string) error {
	if u.repo == nil {
		return fmt.Errorf("article repository not available")
	}
	if err := u.repo.SaveArticleSummary(ctx, articleID, userID, title, summary); err != nil {
		return fmt.Errorf("save article summary: %w", err)
	}
	return nil
}

type sseErrorPayload struct {
	Error string `json:"error"`
}

func isErrorJSONObject(s string) bool {
	if !strings.HasPrefix(s, "{") {
		return false
	}
	var payload sseErrorPayload
	return json.Unmarshal([]byte(s), &payload) == nil && payload.Error != ""
}

// IsErrorPayloadSummary reports whether raw is a persisted upstream error payload.
func IsErrorPayloadSummary(raw string) bool {
	trimmed := strings.TrimSpace(raw)
	if isErrorJSONObject(trimmed) {
		return true
	}
	for _, line := range strings.Split(trimmed, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "event:") && strings.TrimSpace(strings.TrimPrefix(line, "event:")) == "error" {
			return true
		}
		if strings.HasPrefix(line, "data:") && isErrorJSONObject(strings.TrimSpace(strings.TrimPrefix(line, "data:"))) {
			return true
		}
	}
	return false
}

// GetCachedSummary returns a previously generated, non-empty summary for
// articleID, if any. A lookup error is treated the same as "not found" —
// matches the legacy handlers' behavior of falling back to generation.
func (u *Usecase) GetCachedSummary(ctx context.Context, articleID string) (string, bool) {
	if u.repo == nil {
		return "", false
	}
	existing, err := u.repo.FetchArticleSummaryByArticleID(ctx, articleID)
	if err != nil || existing == nil || existing.Summary == "" || IsErrorPayloadSummary(existing.Summary) {
		return "", false
	}
	return existing.Summary, true
}

// QueueSummary submits articleID for asynchronous summarization. Callers
// should check GetCachedSummary first — this always queues a new job.
func (u *Usecase) QueueSummary(ctx context.Context, articleID, title string) (string, error) {
	// Small delay to ensure the DB transaction that created/updated the
	// article is visible to the pre-processor's read (pull model reads
	// content from DB).
	time.Sleep(summarizeDelay)

	jobID, err := u.preprocessor.QueueSummarize(ctx, articleID, title, domain.SummarizeOriginUser)
	if err != nil {
		return "", fmt.Errorf("queue summarize: %w", err)
	}
	return jobID, nil
}

// SummaryStatus checks the status of a previously queued summarization job.
func (u *Usecase) SummaryStatus(ctx context.Context, jobID string) (*preprocessor_summarize_port.SummarizeStatus, error) {
	status, err := u.preprocessor.GetSummarizeStatus(ctx, jobID)
	if err != nil {
		return nil, fmt.Errorf("get summarize status: %w", err)
	}
	return status, nil
}

// fetchAndExtract fetches urlStr via the SSRF-safe article fetch port and
// extracts its title and readable text, which is empty when the page has no article.
func (u *Usecase) fetchAndExtract(ctx context.Context, urlStr string) (content string, title string, err error) {
	parsedURL, err := url.Parse(urlStr)
	if err != nil {
		return "", "", fmt.Errorf("invalid article URL: %w", err)
	}
	if err := fetch_article_usecase.CheckCanFetch(ctx, u.scrapingPolicy, parsedURL); err != nil {
		return "", "", err
	}
	contentPtr, err := u.fetcher.FetchArticleContents(ctx, urlStr)
	if err != nil {
		return "", "", err
	}

	htmlContent := ""
	if contentPtr != nil {
		htmlContent = *contentPtr
	}

	extractedTitle := html_parser.ExtractTitle(htmlContent)
	extractedText := html_parser.ExtractArticleText(htmlContent)
	if extractedText == "" {
		logger.Logger.WarnContext(ctx, "no article text found in the page, nothing to summarize",
			"url", urlStr, "html_size_bytes", len(htmlContent))
	}

	return extractedText, extractedTitle, nil
}
