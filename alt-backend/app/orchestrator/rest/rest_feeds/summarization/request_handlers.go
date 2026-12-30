package summarization

import (
	"alt/config"
	"alt/di"
	"alt/domain"
	"alt/utils/logger"
	"fmt"
	"net/http"
	"net/url"

	"github.com/labstack/echo/v5"
)

// RestHandleSummarizeFeed proxies a request to the pre-processor and persists the result.
func RestHandleSummarizeFeed(container *di.ApplicationComponents, cfg *config.Config) echo.HandlerFunc {
	return func(c *echo.Context) error {
		ctx := c.Request().Context()

		// Get user context for saving summary
		userCtx, err := domain.GetUserFromContext(ctx)
		if err != nil {
			logger.Logger.ErrorContext(ctx, "Failed to get user context for summarization", "error", err)
			return echo.NewHTTPError(http.StatusUnauthorized, "authentication required")
		}

		var req struct {
			FeedURL string `json:"feed_url" validate:"required"`
		}

		if err := c.Bind(&req); err != nil {
			logger.Logger.ErrorContext(ctx, "Failed to bind summarize request", "error", err)
			return echo.NewHTTPError(http.StatusBadRequest, "Invalid request format")
		}

		if req.FeedURL == "" {
			logger.Logger.WarnContext(ctx, "Empty feed_url provided for summarization")
			return echo.NewHTTPError(http.StatusBadRequest, "feed_url is required")
		}

		if _, err := url.Parse(req.FeedURL); err != nil {
			logger.Logger.ErrorContext(ctx, "Invalid feed_url format", "error", err, "url", req.FeedURL)
			return echo.NewHTTPError(http.StatusBadRequest, "Invalid feed_url format")
		}

		logger.Logger.InfoContext(ctx, "Processing summarization request", "feed_url", req.FeedURL)

		articleID, articleTitle, existed, err := container.SummarizeArticleUsecase.EnsureArticle(ctx, req.FeedURL)
		if err != nil {
			if isKnownPolicyError(err) {
				return handleError(c, err, "ensure_article")
			}
			logger.Logger.ErrorContext(ctx, "Failed to resolve article before summarization", "error", err, "url", req.FeedURL)
			return echo.NewHTTPError(http.StatusInternalServerError, "Failed to check article existence")
		}

		if existed {
			logger.Logger.InfoContext(ctx, "Article found in database", "article_id", articleID, "url", req.FeedURL)
		} else {
			logger.Logger.InfoContext(ctx, "Article not found in database, fetched and saved", "article_id", articleID, "url", req.FeedURL)
		}

		summary, fromCache, err := container.SummarizeArticleUsecase.EnsureSummary(ctx, articleID, userCtx.UserID.String(), articleTitle)
		if err != nil {
			logger.Logger.ErrorContext(ctx, "Failed to summarize article", "error", err, "url", req.FeedURL, "article_id", articleID)
			return echo.NewHTTPError(http.StatusInternalServerError, "Failed to generate summary")
		}
		if fromCache {
			summary = parseSSESummary(summary)
		}

		logger.Logger.InfoContext(ctx, "Article summarized successfully", "feed_url", req.FeedURL, "from_cache", fromCache)

		return c.JSON(http.StatusOK, map[string]interface{}{
			"success":    true,
			"summary":    summary,
			"article_id": articleID,
			"feed_url":   req.FeedURL,
		})
	}
}

// RestHandleSummarizeFeedQueue enqueues a summarization job when no cached summary exists.
func RestHandleSummarizeFeedQueue(container *di.ApplicationComponents, cfg *config.Config) echo.HandlerFunc {
	return func(c *echo.Context) error {
		ctx := c.Request().Context()
		var req struct {
			FeedURL string `json:"feed_url" validate:"required"`
		}

		if err := c.Bind(&req); err != nil {
			logger.Logger.ErrorContext(ctx, "Failed to bind summarize queue request", "error", err)
			return echo.NewHTTPError(http.StatusBadRequest, "Invalid request format")
		}

		if req.FeedURL == "" {
			logger.Logger.WarnContext(ctx, "Empty feed_url provided for summarization")
			return echo.NewHTTPError(http.StatusBadRequest, "feed_url is required")
		}

		if _, err := url.Parse(req.FeedURL); err != nil {
			logger.Logger.ErrorContext(ctx, "Invalid feed_url format", "error", err, "url", req.FeedURL)
			return echo.NewHTTPError(http.StatusBadRequest, "Invalid feed_url format")
		}

		logger.Logger.InfoContext(ctx, "Queueing summarization request", "feed_url", req.FeedURL)

		articleID, articleTitle, existed, err := container.SummarizeArticleUsecase.EnsureArticle(ctx, req.FeedURL)
		if err != nil {
			if isKnownPolicyError(err) {
				return handleError(c, err, "ensure_article")
			}
			logger.Logger.ErrorContext(ctx, "Failed to resolve article before queueing", "error", err, "url", req.FeedURL)
			return echo.NewHTTPError(http.StatusInternalServerError, "Failed to check article existence")
		}

		if existed {
			logger.Logger.InfoContext(ctx, "Article found in database", "article_id", articleID, "url", req.FeedURL)
		} else {
			logger.Logger.InfoContext(ctx, "Article not found in database, fetched and saved", "article_id", articleID, "url", req.FeedURL)
		}

		if cached, ok := container.SummarizeArticleUsecase.GetCachedSummary(ctx, articleID); ok {
			logger.Logger.InfoContext(ctx, "Found existing summary in database", "article_id", articleID, "feed_url", req.FeedURL)
			return respondWithSummary(c, parseSSESummary(cached), articleID, req.FeedURL)
		}

		logger.Logger.InfoContext(ctx, "No existing summary found, queueing summarization job", "article_id", articleID, "feed_url", req.FeedURL)

		jobID, err := container.SummarizeArticleUsecase.QueueSummary(ctx, articleID, articleTitle)
		if err != nil {
			logger.Logger.ErrorContext(ctx, "Failed to queue summarization job", "error", err, "url", req.FeedURL, "article_id", articleID)
			return echo.NewHTTPError(http.StatusInternalServerError, "Failed to queue summarization job")
		}

		logger.Logger.InfoContext(ctx, "Summarization job queued successfully", "job_id", jobID, "article_id", articleID, "feed_url", req.FeedURL)

		return c.JSON(http.StatusAccepted, map[string]interface{}{
			"job_id":     jobID,
			"status":     "pending",
			"status_url": fmt.Sprintf("/v1/feeds/summarize/status/%s", jobID),
			"article_id": articleID,
			"feed_url":   req.FeedURL,
		})
	}
}
