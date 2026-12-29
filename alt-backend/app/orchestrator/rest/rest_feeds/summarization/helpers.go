package summarization

import (
	stderrors "errors"
	"math"
	"net/http"
	"strconv"

	"alt/domain"
	"alt/orchestrator/port/source_use_port"
	"alt/utils/errors"
	"alt/utils/logger"

	"github.com/labstack/echo/v5"
)

func respondWithSummary(c *echo.Context, summary, articleID, feedURL string) error {
	return c.JSON(http.StatusOK, map[string]interface{}{
		"success":    true,
		"summary":    summary,
		"article_id": articleID,
		"feed_url":   feedURL,
	})
}

func isKnownPolicyError(err error) bool {
	if stderrors.Is(err, source_use_port.ErrReadingOnly) || stderrors.Is(err, source_use_port.ErrPolicyUnavailable) {
		return true
	}
	var rateErr *domain.RateLimitedError
	var complianceErr *domain.ComplianceError
	return stderrors.As(err, &rateErr) || stderrors.As(err, &complianceErr)
}

func handleError(c *echo.Context, err error, operation string) error {
	ctx := c.Request().Context()
	if stderrors.Is(err, source_use_port.ErrReadingOnly) {
		c.Response().Header().Set(source_use_port.RefusalHeader, source_use_port.RefusalReadOnly)
		logger.Logger.InfoContext(ctx, "summarization refused for reading-only source", "operation", operation, "path", c.Request().URL.Path)
		return c.JSON(http.StatusForbidden, map[string]interface{}{
			"error": map[string]interface{}{
				"code":    "READING_ONLY",
				"message": source_use_port.ReadingOnlyMsg,
			},
		})
	}
	if stderrors.Is(err, source_use_port.ErrPolicyUnavailable) {
		logger.Logger.ErrorContext(ctx, "source policy lookup failed for summarization", "error", err, "operation", operation, "path", c.Request().URL.Path)
		return c.JSON(http.StatusServiceUnavailable, map[string]interface{}{
			"error": map[string]interface{}{
				"code":    "POLICY_UNAVAILABLE",
				"message": "source policy lookup unavailable",
			},
		})
	}
	var rateErr *domain.RateLimitedError
	if stderrors.As(err, &rateErr) {
		if rateErr.RetryAfter > 0 {
			c.Response().Header().Set("Retry-After", strconv.Itoa(int(math.Ceil(rateErr.RetryAfter.Seconds()))))
		}
		logger.Logger.InfoContext(ctx, "fetch rate limited during summarization", "operation", operation, "path", c.Request().URL.Path)
		return c.JSON(http.StatusTooManyRequests, map[string]interface{}{
			"error": map[string]interface{}{
				"code":    "RATE_LIMIT_ERROR",
				"message": rateErr.Message,
			},
		})
	}
	var complianceErr *domain.ComplianceError
	if stderrors.As(err, &complianceErr) {
		logger.Logger.InfoContext(ctx, "fetch declined by scraping policy during summarization", "operation", operation, "path", c.Request().URL.Path)
		return c.JSON(complianceErr.Code, map[string]interface{}{
			"error": map[string]interface{}{
				"code":    "COMPLIANCE_ERROR",
				"message": complianceErr.Message,
			},
		})
	}

	var enrichedErr *errors.AppContextError

	var appContextErr *errors.AppContextError
	var appErr *errors.AppError
	if stderrors.As(err, &appContextErr) {
		enrichedErr = errors.EnrichWithContext(appContextErr, "summarization", "RESTHandler", operation, map[string]interface{}{
			"path":        c.Request().URL.Path,
			"method":      c.Request().Method,
			"remote_addr": c.Request().RemoteAddr,
			"user_agent":  c.Request().UserAgent(),
			"request_id":  c.Response().Header().Get("X-Request-ID"),
		})
	} else if stderrors.As(err, &appErr) {
		enrichedErr = errors.NewAppContextError(
			string(appErr.Code),
			appErr.Message,
			"summarization",
			"RESTHandler",
			operation,
			appErr.Cause,
			map[string]interface{}{
				"path":           c.Request().URL.Path,
				"method":         c.Request().Method,
				"remote_addr":    c.Request().RemoteAddr,
				"user_agent":     c.Request().UserAgent(),
				"request_id":     c.Response().Header().Get("X-Request-ID"),
				"legacy_context": appErr.Context,
			},
		)
	} else if stderrors.Is(err, domain.ErrArticleNotFound) {
		enrichedErr = errors.NewAppContextError(
			"ARTICLE_NOT_FOUND",
			"article not found",
			"summarization",
			"RESTHandler",
			operation,
			err,
			map[string]interface{}{
				"path":        c.Request().URL.Path,
				"method":      c.Request().Method,
				"remote_addr": c.Request().RemoteAddr,
				"user_agent":  c.Request().UserAgent(),
				"request_id":  c.Response().Header().Get("X-Request-ID"),
			},
		)
	} else {
		enrichedErr = errors.NewUnknownContextError(
			"internal server error",
			"summarization",
			"RESTHandler",
			operation,
			err,
			map[string]interface{}{
				"path":        c.Request().URL.Path,
				"method":      c.Request().Method,
				"remote_addr": c.Request().RemoteAddr,
				"user_agent":  c.Request().UserAgent(),
				"request_id":  c.Response().Header().Get("X-Request-ID"),
			},
		)
	}

	logger.Logger.ErrorContext(ctx, "REST API Error", "error", enrichedErr.Error(), "code", enrichedErr.Code, "operation", operation, "path", c.Request().URL.Path)

	return c.JSON(enrichedErr.HTTPStatusCode(), map[string]interface{}{
		"error": map[string]interface{}{
			"code":    enrichedErr.Code,
			"message": enrichedErr.Message,
		},
	})
}

func handleValidationError(c *echo.Context, message, field string, value interface{}) error {
	ctx := c.Request().Context()
	logger.Logger.WarnContext(ctx, "Validation error", "message", message, "field", field, "value", value)
	return c.JSON(http.StatusBadRequest, map[string]interface{}{
		"error": message,
		"field": field,
		"value": value,
		"code":  "VALIDATION_ERROR",
	})
}
