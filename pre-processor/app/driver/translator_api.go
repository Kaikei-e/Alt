package driver

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"unicode/utf8"

	"pre-processor/config"
	"pre-processor/utils"
	"pre-processor/utils/html_parser"
)

const (
	translateAPIPath         = "/api/v1/translate"
	minTranslateContentRunes = 10
)

// TranslateRequest represents the payload sent to news-creator /api/v1/translate.
type TranslateRequest struct {
	ArticleID      string                  `json:"article_id"`
	Content        html_parser.ArticleText `json:"content"`
	TargetLanguage string                  `json:"target_language"`
	Stream         bool                    `json:"stream"`
	Priority       string                  `json:"priority,omitempty"`
	ForceRefresh   bool                    `json:"force_refresh,omitempty"`
}

func prepareTranslateContent(ctx context.Context, article ArticlePayload, logger *slog.Logger) (html_parser.ArticleText, error) {
	originalLength := len(article.Content)
	extractedContent := html_parser.ExtractArticleTextOrdered(article.Content)

	runeCount := utf8.RuneCountInString(string(extractedContent))
	if runeCount < minTranslateContentRunes {
		logger.InfoContext(ctx, "skipping translation: content too short after extraction",
			"article_id", article.ID,
			"original_length", originalLength,
			"extracted_length_chars", runeCount,
			"min_required", minTranslateContentRunes)
		return "", ErrContentTooShort
	}
	if runeCount > maxContentRunes {
		logger.InfoContext(ctx, "skipping translation: content too long after extraction",
			"article_id", article.ID,
			"original_length", originalLength,
			"extracted_length_chars", runeCount,
			"max_allowed", maxContentRunes)
		return "", ErrContentTooLong
	}

	return extractedContent, nil
}

// StreamArticleTranslatorAPIClient streams article translation from news-creator /api/v1/translate.
func StreamArticleTranslatorAPIClient(
	ctx context.Context,
	article ArticlePayload,
	targetLanguage string,
	forceRefresh bool,
	cfg *config.Config,
	logger *slog.Logger,
	priority string,
	client *http.Client,
) (io.ReadCloser, error) {
	extractedContent, err := prepareTranslateContent(ctx, article, logger)
	if err != nil {
		return nil, err
	}

	if targetLanguage == "" {
		targetLanguage = "ja"
	}

	apiURL := strings.TrimRight(cfg.NewsCreator.Host, "/") + translateAPIPath

	if err := utils.NewsCreatorRateLimiter().Wait(ctx, cfg.NewsCreator.Host); err != nil {
		return nil, fmt.Errorf("rate limiter: %w", err)
	}

	payload := TranslateRequest{
		ArticleID:      article.ID,
		Content:        extractedContent,
		TargetLanguage: targetLanguage,
		Stream:         true,
		Priority:       priority,
		ForceRefresh:   forceRefresh,
	}

	jsonData, err := json.Marshal(payload)
	if err != nil {
		logger.ErrorContext(ctx, "failed to marshal translate payload", "error", err, "article_id", article.ID)
		return nil, fmt.Errorf("failed to marshal translate payload: %w", err)
	}

	streamClient := &http.Client{
		Timeout:       0,
		Transport:     client.Transport,
		CheckRedirect: client.CheckRedirect,
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, apiURL, strings.NewReader(string(jsonData)))
	if err != nil {
		logger.ErrorContext(ctx, "failed to create streaming translate request", "error", err, "api_url", apiURL, "article_id", article.ID)
		return nil, fmt.Errorf("failed to create translate request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")

	logger.InfoContext(ctx, "making streaming translate request to news-creator",
		"api_url", apiURL,
		"article_id", article.ID,
		"target_language", targetLanguage,
		"force_refresh", forceRefresh,
		"content_length", len(extractedContent))

	resp, err := streamClient.Do(req)
	if err != nil {
		logger.ErrorContext(ctx, "failed to send streaming translate request", "error", err, "api_url", apiURL, "article_id", article.ID)
		if isTransportBusyError(err) {
			return nil, fmt.Errorf("send translate request: %w", fmt.Errorf("%w: %w", ErrUpstreamBusy, err))
		}
		return nil, fmt.Errorf("failed to send translate request: %w", err)
	}

	if resp.StatusCode != http.StatusOK {
		bodyBytes, readErr := io.ReadAll(resp.Body)
		if closeErr := resp.Body.Close(); closeErr != nil {
			logger.WarnContext(ctx, "failed to close streaming translate response body", "error", closeErr, "article_id", article.ID)
		}
		errorBody := string(bodyBytes)
		if readErr != nil {
			errorBody = fmt.Sprintf("(failed to read error body: %v)", readErr)
		}

		if statusErr := classifyBusyOrErrorStatus(resp, errorBody, article, logger, true); statusErr != nil {
			return nil, statusErr
		}
		if resp.StatusCode == http.StatusBadRequest {
			if isContentTooShortResponse(errorBody) {
				return nil, ErrContentTooShort
			}
			return nil, fmt.Errorf("translate API request failed with status %s: %w", resp.Status, ErrInvalidRequest)
		}

		logger.ErrorContext(ctx, "news-creator returned non-200 status for streaming translate",
			"status", resp.Status,
			"code", resp.StatusCode,
			"body", errorBody,
			"article_id", article.ID,
			"api_url", apiURL)
		return nil, fmt.Errorf("translate API request failed with status: %s", resp.Status)
	}

	return resp.Body, nil
}
