package resolve_article_usecase

import (
	"context"
	"fmt"
	"net/url"

	"alt/domain"
	"alt/orchestrator/port/article_content_extractor_port"
	"alt/orchestrator/port/scraping_policy_port"
	"alt/orchestrator/port/source_use_port"
	"alt/orchestrator/usecase/fetch_article_usecase"
)

// ArticleRepository defines the storage interface needed for article resolution.
type ArticleRepository interface {
	FetchArticleByID(ctx context.Context, articleID string) (*domain.ArticleContent, error)
	FetchArticleByURL(ctx context.Context, articleURL string) (*domain.ArticleContent, error)
	SaveArticle(ctx context.Context, url, title, content string) (string, error)
}

// ResolveArticleUsecase orchestrates article resolution via cache, fallback, or extractor.
type ResolveArticleUsecase interface {
	ResolveArticle(ctx context.Context, feedURL, articleID, content, title string) (string, string, string, error)
}

type SummaryArticleResolver interface {
	ResolveArticleForSummary(ctx context.Context, feedURL, articleID, content, title string) (string, string, string, error)
}

type Usecase struct {
	repo           ArticleRepository
	extractor      article_content_extractor_port.ArticleContentExtractorPort
	scrapingPolicy scraping_policy_port.ScrapingPolicyPort
	sourceUse      source_use_port.SourceUsePort
}

func New(repo ArticleRepository, extractor article_content_extractor_port.ArticleContentExtractorPort) *Usecase {
	return &Usecase{
		repo:      repo,
		extractor: extractor,
	}
}

func NewWithPolicies(
	repo ArticleRepository,
	extractor article_content_extractor_port.ArticleContentExtractorPort,
	scrapingPolicy scraping_policy_port.ScrapingPolicyPort,
	sourceUse source_use_port.SourceUsePort,
) *Usecase {
	if scrapingPolicy == nil {
		panic("resolve_article_usecase: scraping policy port is required")
	}
	if sourceUse == nil {
		panic("resolve_article_usecase: source use port is required")
	}
	return &Usecase{
		repo:           repo,
		extractor:      extractor,
		scrapingPolicy: scrapingPolicy,
		sourceUse:      sourceUse,
	}
}

func (u *Usecase) ResolveArticle(ctx context.Context, feedURL, articleID, content, title string) (string, string, string, error) {
	return u.resolve(ctx, feedURL, articleID, content, title, false)
}

func (u *Usecase) ResolveArticleForSummary(ctx context.Context, feedURL, articleID, content, title string) (string, string, string, error) {
	return u.resolve(ctx, feedURL, articleID, content, title, true)
}

func (u *Usecase) resolve(ctx context.Context, feedURL, articleID, content, title string, checkSummary bool) (string, string, string, error) {
	if articleID != "" {
		article, err := u.repo.FetchArticleByID(ctx, articleID)
		if err != nil {
			return "", "", "", fmt.Errorf("failed to fetch article by ID: %w", err)
		}
		if article == nil {
			return "", "", "", domain.ErrArticleNotFound
		}
		if checkSummary {
			if err := u.checkSummaryAllowed(ctx, article.URL); err != nil {
				return "", "", "", err
			}
		}
		if article.Content != "" {
			if title == "" {
				title = article.Title
			}
			return articleID, title, article.Content, nil
		}
		if content != "" {
			if title == "" {
				title = article.Title
			}
			return articleID, title, content, nil
		}
		return "", "", "", fmt.Errorf("article content is empty")
	}

	if feedURL == "" {
		return "", "", "", fmt.Errorf("feed_url or article_id is required")
	}

	existingArticle, err := u.repo.FetchArticleByURL(ctx, feedURL)
	if err != nil {
		return "", "", "", fmt.Errorf("failed to fetch article by URL: %w", err)
	}

	if checkSummary {
		targetURL := feedURL
		if existingArticle != nil && existingArticle.URL != "" {
			targetURL = existingArticle.URL
		}
		if err := u.checkSummaryAllowed(ctx, targetURL); err != nil {
			return "", "", "", err
		}
	}

	if existingArticle != nil {
		resolvedTitle := title
		if resolvedTitle == "" {
			resolvedTitle = existingArticle.Title
		}
		resolvedContent := content
		if resolvedContent == "" {
			resolvedContent = existingArticle.Content
		}
		return existingArticle.ID, resolvedTitle, resolvedContent, nil
	}

	if content != "" {
		if title == "" {
			title = "No Title"
		}
		newArticleID, err := u.repo.SaveArticle(ctx, feedURL, title, content)
		if err != nil {
			return "", "", "", fmt.Errorf("failed to save article: %w", err)
		}
		return newArticleID, title, content, nil
	}

	parsedURL, err := url.Parse(feedURL)
	if err != nil {
		return "", "", "", fmt.Errorf("invalid article URL: %w", err)
	}
	if u.scrapingPolicy == nil {
		panic("resolve_article_usecase: scraping policy port is required")
	}
	if err := fetch_article_usecase.CheckCanFetch(ctx, u.scrapingPolicy, parsedURL); err != nil {
		return "", "", "", err
	}

	fetchedContent, fetchedTitle, err := u.extractor.ExtractArticleContent(ctx, feedURL)
	if err != nil {
		return "", "", "", fmt.Errorf("failed to fetch article content: %w", err)
	}

	if title == "" {
		title = fetchedTitle
	}
	if fetchedContent == "" {
		return "", title, "", nil
	}

	newArticleID, err := u.repo.SaveArticle(ctx, feedURL, title, fetchedContent)
	if err != nil {
		return "", "", "", fmt.Errorf("failed to save article: %w", err)
	}

	return newArticleID, title, fetchedContent, nil
}

func (u *Usecase) checkSummaryAllowed(ctx context.Context, rawURL string) error {
	if u.sourceUse == nil {
		panic("resolve_article_usecase: source use port is required")
	}
	return u.sourceUse.CheckRequestedSummary(ctx, rawURL)
}
