package archive_article_usecase

import (
	"alt/orchestrator/port/archive_article_port"
	"alt/orchestrator/port/fetch_article_port"
	"alt/orchestrator/port/scraping_policy_port"
	"alt/orchestrator/usecase/fetch_article_usecase"
	"alt/utils/html_parser"
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"
)

// ArchiveArticleInput captures the parameters required to persist article content.
type ArchiveArticleInput struct {
	URL   string
	Title string
}

// ArchiveArticleUsecase coordinates fetching article content and storing it for later retrieval.
type ArchiveArticleUsecase struct {
	fetcher        fetch_article_port.FetchArticlePort
	saver          archive_article_port.ArchiveArticlePort
	scrapingPolicy scraping_policy_port.ScrapingPolicyPort
}

// NewArchiveArticleUsecase wires dependencies for archiving articles.
func NewArchiveArticleUsecase(
	fetcher fetch_article_port.FetchArticlePort,
	saver archive_article_port.ArchiveArticlePort,
	scrapingPolicy scraping_policy_port.ScrapingPolicyPort,
) *ArchiveArticleUsecase {
	if scrapingPolicy == nil {
		panic("archive_article_usecase: scraping policy port is required")
	}
	return &ArchiveArticleUsecase{fetcher: fetcher, saver: saver, scrapingPolicy: scrapingPolicy}
}

// Execute performs the archive workflow by fetching article contents and persisting them.
func (u *ArchiveArticleUsecase) Execute(ctx context.Context, input ArchiveArticleInput) error {
	if u == nil {
		return errors.New("archive usecase is not initialized")
	}
	if u.fetcher == nil {
		return errors.New("article fetcher dependency is nil")
	}
	if u.saver == nil {
		return errors.New("article saver dependency is nil")
	}

	cleanURL := strings.TrimSpace(input.URL)
	if cleanURL == "" {
		return errors.New("article URL cannot be empty")
	}
	parsedURL, err := url.Parse(cleanURL)
	if err != nil {
		return fmt.Errorf("invalid article URL: %w", err)
	}
	if err := fetch_article_usecase.CheckCanFetch(ctx, u.scrapingPolicy, parsedURL); err != nil {
		return err
	}

	content, err := u.fetcher.FetchArticleContents(ctx, cleanURL)
	if err != nil {
		return fmt.Errorf("fetch article content: %w", err)
	}
	if content == nil || strings.TrimSpace(*content) == "" {
		return errors.New("fetched article content is empty")
	}

	rawHTML := *content

	// Extract title from HTML if not provided
	title := strings.TrimSpace(input.Title)
	if title == "" {
		// Try to extract title from HTML
		extractedTitle := html_parser.ExtractTitle(rawHTML)
		if extractedTitle != "" && !strings.HasPrefix(extractedTitle, "http://") && !strings.HasPrefix(extractedTitle, "https://") {
			title = extractedTitle
		} else {
			// Fallback to URL if title extraction failed or title is a URL
			title = cleanURL
		}
	}

	textOnly := html_parser.ExtractArticleText(rawHTML)
	if textOnly == "" {
		return errors.New("extracted article text is empty")
	}

	record := archive_article_port.ArticleRecord{
		URL:     cleanURL,
		Title:   title,
		Content: textOnly,
	}

	if err := u.saver.SaveArticle(ctx, record); err != nil {
		return fmt.Errorf("save article content: %w", err)
	}

	return nil
}
