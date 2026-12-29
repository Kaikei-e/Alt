package fetch_article_tags_gateway

import (
	"alt/domain"
	"alt/orchestrator/port/article_tags_quota_port"
	"alt/shared/driver/mqhub_connect"
	"alt/utils/logger"
	"context"
	"errors"
	"fmt"
	"net/url"
	"runtime/debug"
	"strings"
	"time"

	"golang.org/x/sync/singleflight"
)

// tagGenerator abstracts the mq-hub client for testability.
type tagGenerator interface {
	GenerateTagsForArticle(ctx context.Context, req mqhub_connect.GenerateTagsRequest) (*mqhub_connect.GenerateTagsResponse, error)
	IsEnabled() bool
}

// tagStore is the tag read and the tag write-back (catalog §2.J W3-J1 and
// W2-13), both served by alt-data-hub since ADR-000954 Wave 3 batch 4.
//
// The seam batch 2 left here is closed: the article body, the tag read and the
// tag write used to arrive by two different routes — one over Connect, one
// through a database pool this process owned — and a gateway with two routes
// to one story is a place where only one of them gets a timeout, a retry or a
// metric.
type tagStore interface {
	FetchArticleTags(ctx context.Context, articleID string) ([]*domain.FeedTag, error)
	UpsertArticleTags(ctx context.Context, articleID string, feedID string, tags []domain.TagUpsert) (int32, error)
}

// articleReader is catalog §2.C W3-C3.
type articleReader interface {
	FetchArticleByID(ctx context.Context, articleID string) (*domain.ArticleContent, error)
}

type domainPolicyReader interface {
	GetByDomain(ctx context.Context, domain string) (*domain.ScrapingDomain, error)
}

// Config holds configuration for the gateway.
type Config struct {
	// OnTheFlyEnabled enables on-the-fly tag generation when no tags exist.
	OnTheFlyEnabled bool
	// TagGenerationTimeoutMs is the timeout for tag generation in milliseconds.
	TagGenerationTimeoutMs int32
	// MaxRetries is the number of retry attempts for tag generation (0 = no retry).
	MaxRetries int
	// RetryBackoff is the base backoff duration between retries.
	RetryBackoff time.Duration
}

// DefaultConfig returns the default configuration.
func DefaultConfig() Config {
	return Config{
		OnTheFlyEnabled:        true,
		TagGenerationTimeoutMs: 60000, // 60 seconds
		MaxRetries:             1,     // 1 retry = 2 total attempts
		RetryBackoff:           500 * time.Millisecond,
	}
}

// FetchArticleTagsGateway implements the port for fetching article tags.
type FetchArticleTagsGateway struct {
	db      tagStore
	article articleReader
	tagger  tagGenerator
	domains domainPolicyReader
	config  Config
	quota   article_tags_quota_port.ArticleTagsQuotaPort
	sfGroup singleflight.Group // deduplicates concurrent on-the-fly generation for the same articleID
}

// NewFetchArticleTagsGatewayWithMQHub creates a new gateway with mq-hub client for on-the-fly tag generation.
//
// It panics on a nil article reader: the on-the-fly generation path reads the
// article body through it, and a nil there would surface as a panic on the
// first article with no tags rather than at boot (CLAUDE.md rule 8).
func NewFetchArticleTagsGatewayWithMQHub(
	tags tagStore,
	article articleReader,
	mqhubClient *mqhub_connect.Client,
	config Config,
	quota article_tags_quota_port.ArticleTagsQuotaPort,
	domains domainPolicyReader,
) *FetchArticleTagsGateway {
	switch {
	case tags == nil:
		panic("fetch_article_tags_gateway: a tag store is required — a nil one makes every article look untagged and turns each view into an mq-hub request")
	case article == nil:
		panic("fetch_article_tags_gateway: an article reader is required — the article body read moved to alt-data-hub in ADR-000954 Wave 3")
	}
	return NewFetchArticleTagsGateway(tags, article, mqhubClient, config, quota, domains)
}

// NewFetchArticleTagsGateway builds the gateway over any tag generator. Every
// on-the-fly generation is charged to quota, so a nil quota panics: it would
// leave generation unbounded without saying so.
func NewFetchArticleTagsGateway(
	db tagStore,
	article articleReader,
	tagger tagGenerator,
	config Config,
	quota article_tags_quota_port.ArticleTagsQuotaPort,
	domains domainPolicyReader,
) *FetchArticleTagsGateway {
	if quota == nil {
		panic("fetch_article_tags_gateway: a tag generation quota port is required")
	}
	if domains == nil {
		panic("fetch_article_tags_gateway: a domain policy reader is required")
	}
	return &FetchArticleTagsGateway{
		db:      db,
		article: article,
		tagger:  tagger,
		domains: domains,
		config:  config,
		quota:   quota,
	}
}

type flightPanicError struct {
	value any
}

func (e *flightPanicError) Error() string { return "panic in singleflight tag generation" }

const (
	// articleReadTimeout and tagStoreTimeout match datahub_client's 30s unary call timeout.
	articleReadTimeout = 30 * time.Second
	tagStoreTimeout    = 30 * time.Second
)

func (g *FetchArticleTagsGateway) generationTimeout() time.Duration {
	timeoutMs := g.config.TagGenerationTimeoutMs
	if timeoutMs <= 0 {
		timeoutMs = DefaultConfig().TagGenerationTimeoutMs
	}
	maxRetries := g.config.MaxRetries
	if maxRetries < 0 {
		maxRetries = 0
	}
	backoff := g.config.RetryBackoff
	if backoff < 0 {
		backoff = 0
	}
	attempts := 1 + maxRetries
	attemptTimeout := mqhub_connect.TagGenerationCallTimeout(timeoutMs)
	return articleReadTimeout +
		time.Duration(attempts)*attemptTimeout +
		time.Duration(maxRetries)*backoff +
		tagStoreTimeout
}

// FetchArticleTags retrieves tags associated with a specific article.
// If no tags exist and on-the-fly generation is enabled, generates tags via mq-hub
// and persists them to the database. Each generation costs one quota token and
// holds one in-flight slot until it ends; a refused generation returns the
// quota error. Stored tags are never charged.
// A failed generation returns its error: an empty result never means that making tags failed.
func (g *FetchArticleTagsGateway) FetchArticleTags(ctx context.Context, articleID string) ([]*domain.FeedTag, error) {
	// 1. Try to fetch existing tags from DB
	tags, err := g.db.FetchArticleTags(ctx, articleID)
	if err != nil {
		return nil, err
	}

	// Return tags if found
	if len(tags) > 0 {
		return tags, nil
	}

	// 2. No tags exist - check if on-the-fly generation is enabled
	if !g.config.OnTheFlyEnabled || g.tagger == nil || !g.tagger.IsEnabled() {
		logger.Logger.DebugContext(ctx, "no tags found and on-the-fly generation disabled",
			"articleID", articleID)
		return []*domain.FeedTag{}, nil
	}

	if err := ctx.Err(); err != nil {
		return nil, err
	}

	// Detach the shared generation from caller 1's cancellation and charge quota once inside DoChan.
	ch := g.sfGroup.DoChan(singleflightKey(ctx, articleID), func() (res interface{}, err error) {
		sfCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), g.generationTimeout())
		defer cancel()

		var release func()
		defer func() {
			if r := recover(); r != nil {
				logger.Logger.ErrorContext(sfCtx, "panic in singleflight tag generation",
					"articleID", articleID,
					"panic", r,
					"stack", string(debug.Stack()))
				err = &flightPanicError{value: r}
			}
			if release != nil {
				release()
			}
		}()

		article, readErr := g.readArticleForTagging(sfCtx, articleID)
		if readErr != nil {
			return nil, readErr
		}
		allowed, allowErr := g.allowsAutomaticAI(sfCtx, articleID, article.URL)
		if allowErr != nil {
			return nil, allowErr
		}
		if !allowed {
			return []*domain.FeedTag{}, nil
		}

		release, err = g.quota.AcquireGeneration(sfCtx)
		if err != nil {
			return nil, err
		}

		return g.generateAndPersistTags(sfCtx, articleID, article)
	})

	var res singleflight.Result
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case res = <-ch:
	}
	if res.Err != nil {
		var p *flightPanicError
		if errors.As(res.Err, &p) {
			panic(p.value)
		}
		return nil, res.Err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	return res.Val.([]*domain.FeedTag), nil
}

func singleflightKey(ctx context.Context, articleID string) string {
	if user, err := domain.GetUserFromContext(ctx); err == nil {
		return user.UserID.String() + ":" + articleID
	}
	return articleID
}

func (g *FetchArticleTagsGateway) readArticleForTagging(ctx context.Context, articleID string) (*domain.ArticleContent, error) {
	// 3. Fetch article content for tag generation
	article, err := g.article.FetchArticleByID(ctx, articleID)
	if err != nil {
		logger.Logger.WarnContext(ctx, "failed to fetch article for on-the-fly tag generation",
			"articleID", articleID, "error", err)
		return nil, fmt.Errorf("read article for tag generation: %w", err)
	}
	if article == nil {
		logger.Logger.WarnContext(ctx, "article not found for on-the-fly tag generation",
			"articleID", articleID)
		return nil, fmt.Errorf("generate tags for %s: %w", articleID, domain.ErrArticleNotFound)
	}
	return article, nil
}

func (g *FetchArticleTagsGateway) allowsAutomaticAI(ctx context.Context, articleID, rawURL string) (bool, error) {
	var host string
	if parsedURL, err := url.Parse(strings.TrimSpace(rawURL)); err == nil {
		host = strings.ToLower(strings.TrimSpace(parsedURL.Hostname()))
	}
	if host == "" {
		logger.Logger.WarnContext(ctx, "skipping on-the-fly tag generation: invalid article URL",
			"articleID", articleID, "url", rawURL)
		return false, nil
	}
	sd, err := g.domains.GetByDomain(ctx, host)
	if err != nil {
		logger.Logger.WarnContext(ctx, "source policy lookup failed, skipping on-the-fly tag generation",
			"articleID", articleID, "domain", host, "error", err)
		return false, fmt.Errorf("lookup source policy for %s: %w", host, err)
	}
	if !sd.AcceptsAutomaticAI() {
		logger.Logger.DebugContext(ctx, "skipping on-the-fly tag generation: source policy does not accept automatic AI",
			"articleID", articleID, "domain", host)
		return false, nil
	}
	return true, nil
}

// generateAndPersistTags fetches article content, generates tags via mq-hub, and persists them.
func (g *FetchArticleTagsGateway) generateAndPersistTags(ctx context.Context, articleID string, article *domain.ArticleContent) ([]*domain.FeedTag, error) {
	// 4. Generate tags via mq-hub with retry
	resp, err := g.generateTagsWithRetry(ctx, articleID, article)
	if err != nil {
		logger.Logger.WarnContext(ctx, "failed to generate tags on-the-fly after retries",
			"articleID", articleID, "error", err)
		return nil, fmt.Errorf("generate tags for %s: %w", articleID, err)
	}

	if !resp.Success {
		logger.Logger.WarnContext(ctx, "on-the-fly tag generation was unsuccessful",
			"articleID", articleID, "error", resp.ErrorMessage)
		return nil, fmt.Errorf("generate tags for %s: %s", articleID, resp.ErrorMessage)
	}

	// 5. Convert generated tags to domain tags
	now := time.Now()
	domainTags := mapGeneratedTagsToDomain(resp.Tags, now)

	logger.Logger.InfoContext(ctx, "generated tags on-the-fly successfully",
		"articleID", articleID,
		"tagCount", len(domainTags),
		"inferenceMs", resp.InferenceMs)

	// 6. Persist generated tags to DB (fail-open: return tags even if upsert fails)
	if article.FeedID != "" {
		upsertItems := mapTagsToUpsertItems(resp.Tags)

		_, upsertErr := g.db.UpsertArticleTags(ctx, articleID, article.FeedID, upsertItems)
		if upsertErr != nil {
			logger.Logger.WarnContext(ctx, "failed to persist generated tags, returning tags anyway",
				"articleID", articleID, "feedID", article.FeedID, "error", upsertErr)
		} else {
			logger.Logger.InfoContext(ctx, "persisted generated tags to DB",
				"articleID", articleID, "feedID", article.FeedID, "tagCount", len(upsertItems))
		}
	} else {
		logger.Logger.WarnContext(ctx, "skipping tag persistence: empty FeedID",
			"articleID", articleID)
	}

	return domainTags, nil
}

// generateTagsWithRetry calls the tag generator with retry logic.
func (g *FetchArticleTagsGateway) generateTagsWithRetry(
	ctx context.Context,
	articleID string,
	article *domain.ArticleContent,
) (*mqhub_connect.GenerateTagsResponse, error) {
	req := buildGenerateTagsRequest(articleID, article, g.config.TagGenerationTimeoutMs)

	maxAttempts := 1 + g.config.MaxRetries
	var lastErr error

	for attempt := 0; attempt < maxAttempts; attempt++ {
		if attempt > 0 {
			logger.Logger.InfoContext(ctx, "retrying tag generation",
				"articleID", articleID, "attempt", attempt+1)

			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(g.config.RetryBackoff):
			}
		}

		logger.Logger.InfoContext(ctx, "generating tags on-the-fly",
			"articleID", articleID,
			"attempt", attempt+1,
			"titleLen", len(article.Title),
			"contentLen", len(article.Content))

		resp, err := g.tagger.GenerateTagsForArticle(ctx, req)
		if err != nil {
			lastErr = err
			continue
		}

		return resp, nil
	}

	return nil, lastErr
}

func mapGeneratedTagsToDomain(tags []mqhub_connect.GeneratedTag, createdAt time.Time) []*domain.FeedTag {
	domainTags := make([]*domain.FeedTag, len(tags))
	for i, tag := range tags {
		domainTags[i] = &domain.FeedTag{
			ID:         tag.ID,
			TagName:    tag.Name,
			Confidence: float64(tag.Confidence),
			CreatedAt:  createdAt,
		}
	}
	return domainTags
}

func mapTagsToUpsertItems(tags []mqhub_connect.GeneratedTag) []domain.TagUpsert {
	upsertItems := make([]domain.TagUpsert, len(tags))
	for i, tag := range tags {
		upsertItems[i] = domain.TagUpsert{
			Name:       tag.Name,
			Confidence: tag.Confidence,
		}
	}
	return upsertItems
}

func buildGenerateTagsRequest(articleID string, article *domain.ArticleContent, timeoutMs int32) mqhub_connect.GenerateTagsRequest {
	return mqhub_connect.GenerateTagsRequest{
		ArticleID: articleID,
		Title:     article.Title,
		Content:   article.Content,
		FeedID:    article.FeedID,
		TimeoutMs: timeoutMs,
	}
}
