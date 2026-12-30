package fetch_article_tags_gateway

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"alt/domain"
	"alt/shared/driver/mqhub_connect"
)

type stubDomainPolicy struct {
	sd  *domain.ScrapingDomain
	err error
	got string
}

func (s *stubDomainPolicy) GetByDomain(_ context.Context, domainName string) (*domain.ScrapingDomain, error) {
	s.got = domainName
	return s.sd, s.err
}

type rawArticleReader struct {
	article *domain.ArticleContent
}

func (r rawArticleReader) FetchArticleByID(_ context.Context, _ string) (*domain.ArticleContent, error) {
	return r.article, nil
}

func autoAIAllowedDomain() *domain.ScrapingDomain {
	status := 200
	now := time.Now()
	robots := "User-agent: *\nAllow: /\n"
	return &domain.ScrapingDomain{
		Domain:              "example.com",
		AIUse:               domain.AIUseFollowSite,
		RobotsTxtLastStatus: &status,
		RobotsTxtFetchedAt:  &now,
		RobotsTxtContent:    &robots,
	}
}

func TestFetchArticleTags_PolicyGate(t *testing.T) {
	article := &domain.ArticleContent{
		ID:      "article-1",
		Title:   "Title",
		Content: "Body",
		URL:     "https://example.com/post/1",
		FeedID:  "feed-1",
	}

	t.Run("accepts automatic AI and generates tags", func(t *testing.T) {
		db := &stubDB{fetchArticle: article}
		tagger := successfulTagger()
		policy := &stubDomainPolicy{sd: autoAIAllowedDomain()}
		quota := &countingQuota{budget: 1}
		gw := NewFetchArticleTagsGateway(db, db, tagger, DefaultConfig(), quota, policy)

		tags, err := gw.FetchArticleTags(t.Context(), "article-1")
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(tags) != 1 || tagger.callCount != 1 {
			t.Fatalf("expected 1 tag and 1 tagger call, got tags=%d calls=%d", len(tags), tagger.callCount)
		}
		if policy.got != "example.com" {
			t.Fatalf("expected policy lookup for example.com, got %q", policy.got)
		}
		if quota.acquires != 1 {
			t.Fatalf("expected 1 quota acquire, got %d", quota.acquires)
		}
	})

	refusedCases := map[string]*domain.ScrapingDomain{
		"nil record":        nil,
		"ai_use on_request": func() *domain.ScrapingDomain { d := autoAIAllowedDomain(); d.AIUse = domain.AIUseOnRequest; return d }(),
		"ai_use off":        func() *domain.ScrapingDomain { d := autoAIAllowedDomain(); d.AIUse = domain.AIUseOff; return d }(),
		"robots blocks AI": func() *domain.ScrapingDomain {
			d := autoAIAllowedDomain()
			c := "Content-Signal: ai-input=no\n"
			d.RobotsTxtContent = &c
			return d
		}(),
	}
	for name, sd := range refusedCases {
		t.Run("skips tagger when "+name, func(t *testing.T) {
			db := &stubDB{fetchArticle: article}
			tagger := successfulTagger()
			quota := &countingQuota{budget: 1}
			gw := NewFetchArticleTagsGateway(db, db, tagger, DefaultConfig(), quota, &stubDomainPolicy{sd: sd})

			tags, err := gw.FetchArticleTags(t.Context(), "article-1")
			if err != nil {
				t.Fatalf("expected nil error, got %v", err)
			}
			if len(tags) != 0 || tagger.callCount != 0 {
				t.Fatalf("expected empty tags and 0 tagger calls, got tags=%d calls=%d", len(tags), tagger.callCount)
			}
			if quota.acquires != 0 {
				t.Fatalf("expected 0 quota acquires, got %d", quota.acquires)
			}
		})
	}

	t.Run("lookup failure logs WARN, skips tagger, returns wrapped error", func(t *testing.T) {
		db := &stubDB{fetchArticle: article}
		tagger := successfulTagger()
		quota := &countingQuota{budget: 1}
		lookupErr := errors.New("lookup down")
		policy := &stubDomainPolicy{err: lookupErr}
		gw := NewFetchArticleTagsGateway(db, db, tagger, DefaultConfig(), quota, policy)

		var tags []*domain.FeedTag
		var err error
		out := captureLoggerOutput(t, func() {
			tags, err = gw.FetchArticleTags(t.Context(), "article-1")
		})
		if !errors.Is(err, lookupErr) {
			t.Fatalf("expected wrapped lookup error, got %v", err)
		}
		if len(tags) != 0 || tagger.callCount != 0 || quota.acquires != 0 {
			t.Fatalf("expected no generation on lookup error, got tags=%d calls=%d quota=%d", len(tags), tagger.callCount, quota.acquires)
		}
		if !strings.Contains(out, `"level":"WARN"`) || !strings.Contains(out, "example.com") || !strings.Contains(out, "article-1") {
			t.Fatalf("expected WARN log with host and article ID, got %s", out)
		}
		policy.err = nil
		policy.sd = autoAIAllowedDomain()
		retryTags, retryErr := gw.FetchArticleTags(t.Context(), "article-1")
		if retryErr != nil || len(retryTags) != 1 {
			t.Fatalf("expected retry after lookup failure to succeed, got tags=%d err=%v", len(retryTags), retryErr)
		}
	})

	t.Run("unusable article URL skips tagger and returns empty tags without error", func(t *testing.T) {
		for _, rawURL := range []string{"", " ", "://bad", "/relative/path"} {
			db := &stubDB{}
			reader := rawArticleReader{article: &domain.ArticleContent{
				ID:      "article-1",
				Title:   "Title",
				Content: "Body",
				URL:     rawURL,
				FeedID:  "feed-1",
			}}
			tagger := successfulTagger()
			quota := &countingQuota{budget: 1}
			policy := &stubDomainPolicy{err: errors.New("must not be called")}
			gw := NewFetchArticleTagsGateway(db, reader, tagger, DefaultConfig(), quota, policy)

			tags, err := gw.FetchArticleTags(t.Context(), "article-1")
			if err != nil {
				t.Fatalf("url %q: expected nil error, got %v", rawURL, err)
			}
			if len(tags) != 0 || tagger.callCount != 0 || quota.acquires != 0 || policy.got != "" {
				t.Fatalf("url %q: unexpected result tags=%d calls=%d quota=%d policy=%q", rawURL, len(tags), tagger.callCount, quota.acquires, policy.got)
			}
		}
	})

	t.Run("stored tags return without checking policy or calling tagger", func(t *testing.T) {
		stored := []*domain.FeedTag{{ID: "t1", TagName: "existing"}}
		db := &stubDB{fetchTagsResult: stored, fetchArticle: article}
		tagger := &stubTagger{enabled: true, responses: []*mqhub_connect.GenerateTagsResponse{{Success: true}}}
		policy := &stubDomainPolicy{err: errors.New("must not be called")}
		gw := NewFetchArticleTagsGateway(db, db, tagger, DefaultConfig(), &countingQuota{}, policy)

		tags, err := gw.FetchArticleTags(t.Context(), "article-1")
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(tags) != 1 || tags[0].TagName != "existing" || tagger.callCount != 0 || policy.got != "" {
			t.Fatalf("unexpected result: tags=%v calls=%d policy=%q", tags, tagger.callCount, policy.got)
		}
	})

	t.Run("constructor panics without domain policy reader", func(t *testing.T) {
		defer func() {
			if recover() == nil {
				t.Fatal("expected panic when domain policy reader is nil")
			}
		}()
		NewFetchArticleTagsGateway(&stubDB{}, &stubDB{}, &stubTagger{}, DefaultConfig(), allowAllQuota{}, nil)
	})
}
