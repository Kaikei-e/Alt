package fetch_article_usecase

import (
	"alt/domain"
	"alt/orchestrator/port/fetch_article_port"
	"alt/orchestrator/port/robots_txt_port"
	"alt/orchestrator/port/scraping_policy_port"
	"alt/utils/html_parser"
	"alt/utils/logger"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"golang.org/x/sync/singleflight"
)

// ArticleUsecase defines the business logic for fetching articles
type ArticleUsecase interface {
	FetchCompliantArticle(ctx context.Context, articleURL *url.URL, userContext domain.UserContext) (content string, articleID string, ogImageURL string, err error)
	FetchCompliantArticleWithRefresh(ctx context.Context, articleURL *url.URL, userContext domain.UserContext, forceRefresh bool) (content string, articleID string, ogImageURL string, err error)
}

// ArticleRepository defines the data access interface needed by this usecase
type ArticleRepository interface {
	FetchArticleByURL(ctx context.Context, articleURL string) (*domain.ArticleContent, error)
	IsDomainDeclined(ctx context.Context, userID, domain string) (bool, error)
	SaveDeclinedDomain(ctx context.Context, userID, domain string) error
	SaveArticle(ctx context.Context, url, title, content string) (string, error)
	SaveArticleHead(ctx context.Context, articleID, headHTML, ogImageURL string) error
	FetchArticleHeadByArticleID(ctx context.Context, articleID string) (*domain.ArticleHead, error)
	FetchOgImageURLByArticleID(ctx context.Context, articleID string) (string, error)
}

// fetchResult holds the result of a singleflight web fetch.
type fetchResult struct {
	title      string
	content    string
	headHTML   string
	ogImageURL string
}

// defaultExternalFetchTimeout caps the external article fetch (origin HTTP GET +
// HTML extraction) so a single slow origin cannot stall the user-visible request
// path beyond this budget. Set to 8s based on the BFF tail observation that
// origins regularly take 5-19s; tail beyond 8s is rejected and the cache miss
// state is preserved for the next attempt.
const defaultExternalFetchTimeout = 8 * time.Second

// defaultCrawlDelayRetryAfter is the backoff advertised when the policy gate
// reports a crawl-delay miss without saying how much of it is left.
const defaultCrawlDelayRetryAfter = 10 * time.Second

// minCachedContentLength is the byte floor for treating saved article content
// as a valid cache hit. Saved content shorter than this is presumed to be an
// extractor error, an empty body, or a placeholder, so we re-fetch.
// NOT the Inoreader Tier1 (500+ byte) ingestion criterion — that gate lives
// upstream in pre-processor and does not belong on this read path.
const minCachedContentLength = 100

// shouldUseCachedArticle checks whether the cached article content meets the minimum length floor.
func shouldUseCachedArticle(existingArticle *domain.ArticleContent) bool {
	if existingArticle == nil {
		return false
	}
	return len(strings.TrimSpace(existingArticle.Content)) >= minCachedContentLength
}

type ArticleUsecaseImpl struct {
	articleFetcher       fetch_article_port.FetchArticlePort
	robotsTxt            robots_txt_port.RobotsTxtPolicyPort
	repo                 ArticleRepository
	scrapingPolicyPort   scraping_policy_port.ScrapingPolicyPort // optional, nil = fallback to robotsTxt
	fetchGroup           singleflight.Group                      // deduplicates concurrent fetches for the same URL
	externalFetchTimeout time.Duration                           // zero = defaultExternalFetchTimeout
}

func NewArticleUsecase(
	articleFetcher fetch_article_port.FetchArticlePort,
	robotsTxt robots_txt_port.RobotsTxtPolicyPort,
	repo ArticleRepository,
) ArticleUsecase {
	return &ArticleUsecaseImpl{
		articleFetcher:       articleFetcher,
		robotsTxt:            robotsTxt,
		repo:                 repo,
		externalFetchTimeout: defaultExternalFetchTimeout,
	}
}

// NewArticleUsecaseWithScrapingPolicy creates an ArticleUsecase with ScrapingPolicyPort integration.
// When scrapingPolicyPort is set, it is used instead of direct robots.txt HTTP fetching,
// providing cached robots.txt checks and crawl-delay enforcement.
func NewArticleUsecaseWithScrapingPolicy(
	articleFetcher fetch_article_port.FetchArticlePort,
	robotsTxt robots_txt_port.RobotsTxtPolicyPort,
	repo ArticleRepository,
	scrapingPolicyPort scraping_policy_port.ScrapingPolicyPort,
) ArticleUsecase {
	return &ArticleUsecaseImpl{
		articleFetcher:       articleFetcher,
		robotsTxt:            robotsTxt,
		repo:                 repo,
		scrapingPolicyPort:   scrapingPolicyPort,
		externalFetchTimeout: defaultExternalFetchTimeout,
	}
}

// NewPrefetchArticleUsecase is reader with another fetch class, for articles nobody has opened yet.
func NewPrefetchArticleUsecase(reader ArticleUsecase, articleFetcher fetch_article_port.FetchArticlePort) ArticleUsecase {
	base, ok := reader.(*ArticleUsecaseImpl)
	if !ok {
		panic(fmt.Sprintf("fetch_article_usecase: prefetch needs the reader's own usecase, got %T", reader))
	}
	return &ArticleUsecaseImpl{
		articleFetcher:       articleFetcher,
		robotsTxt:            base.robotsTxt,
		repo:                 base.repo,
		scrapingPolicyPort:   base.scrapingPolicyPort,
		externalFetchTimeout: base.externalFetchTimeout,
	}
}

func (u *ArticleUsecaseImpl) FetchCompliantArticle(ctx context.Context, targetURL *url.URL, userContext domain.UserContext) (content string, articleID string, ogImageURL string, err error) {
	return u.FetchCompliantArticleWithRefresh(ctx, targetURL, userContext, false)
}

func (u *ArticleUsecaseImpl) FetchCompliantArticleWithRefresh(ctx context.Context, targetURL *url.URL, userContext domain.UserContext, forceRefresh bool) (content string, articleID string, ogImageURL string, err error) {
	urlStr := targetURL.String()
	domainStr := targetURL.Hostname()

	// 1. Check if article already exists in DB (skip when force refresh)
	if !forceRefresh {
		existingArticle, err := u.repo.FetchArticleByURL(ctx, urlStr)
		if err != nil {
			// Log error but generally fail if DB is down.
			// Note via driver: returns nil, nil if Not Found.
			return "", "", "", fmt.Errorf("failed to check existing article: %w", err)
		}

		if shouldUseCachedArticle(existingArticle) {
			logger.Logger.InfoContext(ctx, "Article found in database", "url", urlStr, "id", existingArticle.ID)
			// Try to retrieve cached og:image (lightweight query, no head_html)
			cachedOgImage, ogErr := u.repo.FetchOgImageURLByArticleID(ctx, existingArticle.ID)
			if ogErr != nil {
				logger.Logger.WarnContext(ctx, "Failed to fetch og_image_url", "error", ogErr, "article_id", existingArticle.ID)
			}
			return existingArticle.Content, existingArticle.ID, cachedOgImage, nil
		}

		if existingArticle != nil {
			logger.Logger.InfoContext(ctx, "Cached article content too short, fetching from web",
				"url", urlStr, "cached_length", len(existingArticle.Content), "min_required", minCachedContentLength)
		}
	} else {
		logger.Logger.InfoContext(ctx, "Force refresh: skipping DB cache", "url", urlStr)
	}

	// 2. Check if the domain is in the declined_domains table for this user
	isDeclined, err := u.repo.IsDomainDeclined(ctx, userContext.UserID.String(), domainStr)
	if err != nil {
		logger.Logger.ErrorContext(ctx, "Failed to check if domain is declined", "error", err, "domain", domainStr, "user_id", userContext.UserID)
		return "", "", "", fmt.Errorf("failed to check declined status: %w", err)
	}

	if isDeclined {
		logger.Logger.InfoContext(ctx, "Domain is in declined list for user", "domain", domainStr, "user_id", userContext.UserID)
		return "", "", "", &domain.ComplianceError{Code: http.StatusForbidden, Message: "The request was declined. Please visit the site."}
	}

	// 3. Robots.txt Compliance Check
	// Use ScrapingPolicyPort (cached) if available, otherwise fall back to direct robots.txt fetch
	var isAllowed bool
	if u.scrapingPolicyPort != nil {
		allowed, policyErr := u.scrapingPolicyPort.CanFetchArticle(ctx, urlStr)
		switch {
		case errors.Is(policyErr, scraping_policy_port.ErrCrawlDelayNotElapsed):
			// Transient. Returning here — rather than falling into the
			// !isAllowed branch below — is what keeps the domain out of
			// declined_domains, which has no expiry and would 403 this
			// publisher for this user permanently.
			retryAfter := defaultCrawlDelayRetryAfter
			var crawlErr *scraping_policy_port.CrawlDelayError
			if errors.As(policyErr, &crawlErr) && crawlErr.RetryAfter > 0 {
				retryAfter = crawlErr.RetryAfter
			}
			logger.Logger.InfoContext(ctx, "Crawl delay not elapsed, asking the client to retry",
				"url", urlStr, "domain", domainStr, "retry_after", retryAfter)
			return "", "", "", &domain.RateLimitedError{
				Message:    "This site asks us to wait between requests. Please try again shortly.",
				RetryAfter: retryAfter,
			}
		case policyErr != nil:
			logger.Logger.WarnContext(ctx, "ScrapingPolicy check failed, defaulting to ALLOWED", "error", policyErr, "url", urlStr)
			isAllowed = true
		default:
			isAllowed = allowed
		}
	} else {
		// Fallback: direct robots.txt HTTP fetch (no cache)
		userAgent := "Alt-RSS-Reader/1.0 (+https://alt.example.com)"
		allowed, robotsErr := u.robotsTxt.IsPathAllowed(ctx, targetURL, userAgent)
		if robotsErr != nil {
			logger.Logger.WarnContext(ctx, "Failed to check robots.txt, defaulting to ALLOWED", "error", robotsErr, "url", urlStr)
			isAllowed = true
		} else {
			isAllowed = allowed
		}
	}

	if !isAllowed {
		logger.Logger.InfoContext(ctx, "Access denied by scraping policy", "url", urlStr)
		if err := u.repo.SaveDeclinedDomain(ctx, userContext.UserID.String(), domainStr); err != nil {
			logger.Logger.ErrorContext(ctx, "Failed to save declined domain", "error", err, "domain", domainStr)
		}
		return "", "", "", &domain.ComplianceError{Code: http.StatusForbidden, Message: "The request was declined. Please visit the site."}
	}

	// 4-6. Fetch from Web and extract HTML — deduplicated via singleflight
	// Concurrent requests for the same URL share a single in-flight fetch.
	// Use separate singleflight key for force refresh to avoid sharing with normal fetches.
	sfKey := urlStr
	if forceRefresh {
		sfKey = urlStr + ":refresh"
	}
	timeout := u.externalFetchTimeout
	if timeout <= 0 {
		timeout = defaultExternalFetchTimeout
	}
	logger.Logger.InfoContext(ctx, "Fetching article from Web", "url", urlStr, "force_refresh", forceRefresh, "timeout", timeout)
	// Detach from the first caller's cancellation so one caller aborting does not cancel the shared fetch for waiting callers.
	ch := u.fetchGroup.DoChan(sfKey, func() (interface{}, error) {
		fetchCtx, fetchCancel := context.WithTimeout(context.WithoutCancel(ctx), timeout)
		defer fetchCancel()
		contentPtr, fetchErr := u.articleFetcher.FetchArticleContents(fetchCtx, urlStr)
		if fetchErr != nil {
			// Neither a publisher that never answered nor our own host slot
			// being busy is a fault of ours; keeping both out of the error log
			// is what lets the lines left in there still mean something.
			var upstreamErr *domain.UpstreamFetchError
			var rateErr *domain.RateLimitedError
			switch {
			case errors.As(fetchErr, &upstreamErr):
				logger.Logger.WarnContext(fetchCtx, "Upstream site did not complete the fetch", "error", fetchErr, "url", urlStr)
			case errors.As(fetchErr, &rateErr):
				logger.Logger.InfoContext(fetchCtx, "Host slot busy, asking the client to retry",
					"url", urlStr, "retry_after", rateErr.RetryAfter)
			default:
				logger.Logger.ErrorContext(fetchCtx, "Failed to fetch article content", "error", fetchErr, "url", urlStr)
			}
			return nil, fmt.Errorf("fetch failed: %w", fetchErr)
		}
		if contentPtr == nil || *contentPtr == "" {
			return nil, fmt.Errorf("fetched content is empty")
		}
		htmlContent := *contentPtr

		// 5. Extract <head> and og:image from raw HTML (before sanitization removes them)
		headHTML := html_parser.ExtractHead(htmlContent)
		extractedOgImage := html_parser.ExtractOgImageURL(htmlContent, urlStr)

		// 6. Extract Title and Rich HTML Content
		fetchedTitle := html_parser.ExtractTitle(htmlContent)
		contentStr := html_parser.ExtractArticleHTML(htmlContent)

		if contentStr == "" {
			logger.Logger.WarnContext(fetchCtx, "failed to extract article HTML from content, falling back to sanitized HTML",
				"url", urlStr, "html_size_bytes", len(htmlContent))
			contentStr = html_parser.SanitizeHTML(htmlContent)
		}

		return &fetchResult{
			title:      fetchedTitle,
			content:    contentStr,
			headHTML:   headHTML,
			ogImageURL: extractedOgImage,
		}, nil
	})

	var res singleflight.Result
	select {
	case <-ctx.Done():
		return "", "", "", ctx.Err()
	case res = <-ch:
	}
	if res.Err != nil {
		return "", "", "", res.Err
	}
	if err := ctx.Err(); err != nil {
		return "", "", "", err
	}
	result := res.Val.(*fetchResult)

	// 7. Save to Database per caller so each user gets their own article row and outbox event.
	newID, saveErr := u.repo.SaveArticle(ctx, urlStr, result.title, result.content)
	if saveErr != nil {
		logger.Logger.ErrorContext(ctx, "Failed to save article to database", "error", saveErr, "url", urlStr)
	} else {
		logger.Logger.InfoContext(ctx, "Article content saved", "url", urlStr, "new_id", newID)

		// 7a. Save article head (best-effort, don't fail the request)
		if result.headHTML != "" {
			if headErr := u.repo.SaveArticleHead(ctx, newID, result.headHTML, result.ogImageURL); headErr != nil {
				logger.Logger.ErrorContext(ctx, "Failed to save article head", "error", headErr, "article_id", newID)
			}
		}

		// 8. RAG upsert is handled by the outbox worker via ARTICLE_UPSERT
		// enqueued inside SaveArticle — no fire-and-forget goroutine here.
	}

	return result.content, newID, result.ogImageURL, nil
}
