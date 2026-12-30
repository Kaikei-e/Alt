package image_proxy_gateway

import (
	"alt/domain"
	"context"
	"testing"
)

// mockDomainLister implements the domain listing interface for tests.
type mockDomainLister struct {
	domains              []domain.FeedLinkDomain
	err                  error
	gotIncludeRecent     bool
	includeRecentHistory []bool
}

func (m *mockDomainLister) ListFeedLinkDomains(_ context.Context, includeRecentContent bool) ([]domain.FeedLinkDomain, error) {
	m.gotIncludeRecent = includeRecentContent
	m.includeRecentHistory = append(m.includeRecentHistory, includeRecentContent)
	return m.domains, m.err
}

func TestDynamicDomainGateway_StaticCDNDomains(t *testing.T) {
	gw := NewDynamicDomainGateway(&mockDomainLister{})

	tests := []struct {
		hostname string
		allowed  bool
	}{
		{"img.youtube.com", true},
		{"i.imgur.com", true},
		{"pbs.twimg.com", true},
		{"images.unsplash.com", true},
		{"cdn-images-1.medium.com", true},
		{"miro.medium.com", true},
		{"d1234.cloudfront.net", true},
		{"res.cloudinary.com", true},
		{"example.imgix.net", true},
		{"user-content.githubusercontent.com", true},
		{"storage.googleapis.com", true},
		{"evil.example.com", false},
		{"localhost", false},
	}

	for _, tt := range tests {
		t.Run(tt.hostname, func(t *testing.T) {
			allowed, err := gw.IsAllowedImageDomain(context.Background(), tt.hostname)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if allowed != tt.allowed {
				t.Errorf("IsAllowedImageDomain(%q) = %v, want %v", tt.hostname, allowed, tt.allowed)
			}
		})
	}
}

func TestDynamicDomainGateway_SubscriptionDomains(t *testing.T) {
	gw := NewDynamicDomainGateway(&mockDomainLister{
		domains: []domain.FeedLinkDomain{
			{Domain: "blog.example.com", Scheme: "https"},
			{Domain: "news.example.org", Scheme: "https"},
		},
	})

	tests := []struct {
		hostname string
		allowed  bool
	}{
		{"blog.example.com", true},
		{"news.example.org", true},
		// Sibling subdomains are allowed (share parent example.com)
		{"other.example.com", true},
		// Completely unrelated domains are not
		{"evil.unrelated.net", false},
	}

	for _, tt := range tests {
		t.Run(tt.hostname, func(t *testing.T) {
			allowed, err := gw.IsAllowedImageDomain(context.Background(), tt.hostname)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if allowed != tt.allowed {
				t.Errorf("IsAllowedImageDomain(%q) = %v, want %v", tt.hostname, allowed, tt.allowed)
			}
		})
	}
}

func TestDynamicDomainGateway_OGPImageDomains(t *testing.T) {
	// OGP image domains differ from feed subscription domains.
	// The domain lister now returns both feed_links and article_heads.og_image_url domains.
	gw := NewDynamicDomainGateway(&mockDomainLister{
		domains: []domain.FeedLinkDomain{
			{Domain: "feed.example.com", Scheme: "https"},   // feed domain
			{Domain: "images.example.com", Scheme: "https"}, // OGP image domain (different from feed)
			{Domain: "rss.example.org", Scheme: "https"},    // feed domain
			{Domain: "cdn.example.org", Scheme: "https"},    // OGP image domain (different from feed)
			{Domain: "ogp.example.net", Scheme: "https"},    // OGP image domain only
		},
	})

	tests := []struct {
		hostname string
		allowed  bool
	}{
		{"feed.example.com", true},
		{"images.example.com", true},
		{"rss.example.org", true},
		{"cdn.example.org", true},
		{"ogp.example.net", true},
		{"evil.attacker.example.invalid", false},
	}

	for _, tt := range tests {
		t.Run(tt.hostname, func(t *testing.T) {
			allowed, err := gw.IsAllowedImageDomain(context.Background(), tt.hostname)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if allowed != tt.allowed {
				t.Errorf("IsAllowedImageDomain(%q) = %v, want %v", tt.hostname, allowed, tt.allowed)
			}
		})
	}
}

func TestDynamicDomainGateway_SubdomainMatching(t *testing.T) {
	// Image CDN subdomains (e.g. media2.dev.to, cdn.hackernoon.com)
	// should be allowed when their parent domain (dev.to, hackernoon.com)
	// is in the subscription list.
	gw := NewDynamicDomainGateway(&mockDomainLister{
		domains: []domain.FeedLinkDomain{
			{Domain: "dev.to", Scheme: "https"},
			{Domain: "hackernoon.com", Scheme: "https"},
			{Domain: "www.wired.com", Scheme: "https"},
			{Domain: "feeds.bbci.co.uk", Scheme: "https"},
		},
	})

	tests := []struct {
		hostname string
		allowed  bool
	}{
		// Exact match
		{"dev.to", true},
		{"hackernoon.com", true},
		// Subdomains of subscription domains
		{"media2.dev.to", true},
		{"cdn.hackernoon.com", true},
		{"media.wired.com", true},
		{"ichef.bbci.co.uk", true},
		// Not a subdomain of any subscription domain
		{"evil.example.com", false},
		{"dev.to.evil.com", false},
		// Bare TLD should not match
		{"com", false},
	}

	for _, tt := range tests {
		t.Run(tt.hostname, func(t *testing.T) {
			allowed, err := gw.IsAllowedImageDomain(context.Background(), tt.hostname)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if allowed != tt.allowed {
				t.Errorf("IsAllowedImageDomain(%q) = %v, want %v", tt.hostname, allowed, tt.allowed)
			}
		})
	}
}

func TestDynamicDomainGateway_CachesResult(t *testing.T) {
	callCount := 0
	lister := &mockDomainLister{
		domains: []domain.FeedLinkDomain{
			{Domain: "cached.example.com", Scheme: "https"},
		},
	}

	gw := NewDynamicDomainGateway(lister)

	// First call loads cache
	allowed, err := gw.IsAllowedImageDomain(context.Background(), "cached.example.com")
	if err != nil || !allowed {
		t.Fatalf("first call failed: allowed=%v, err=%v", allowed, err)
	}

	// Mutate the lister to return empty (simulating change)
	lister.domains = nil
	_ = callCount

	// Second call should still use cached result (within TTL)
	allowed, err = gw.IsAllowedImageDomain(context.Background(), "cached.example.com")
	if err != nil || !allowed {
		t.Fatalf("cached call failed: allowed=%v, err=%v", allowed, err)
	}
}

func TestIsStaticAllowedDomain(t *testing.T) {
	assert := func(host string, want bool) {
		t.Helper()
		if got := isStaticAllowedDomain(host); got != want {
			t.Errorf("isStaticAllowedDomain(%q) = %v, want %v", host, got, want)
		}
	}

	assert("img.youtube.com", true)
	assert("d123.cloudfront.net", true)
	assert("sub.cloudinary.com", true)
	assert("random.org", false)
	assert("evil.com", false)
}

func TestMatchesSubscriptionDomain(t *testing.T) {
	subDomains := map[string]bool{
		"example.com": true,
		"wired.co.uk": true,
	}

	if !matchesSubscriptionDomain("example.com", subDomains) {
		t.Error("expected exact match")
	}
	if !matchesSubscriptionDomain("media.example.com", subDomains) {
		t.Error("expected subdomain match")
	}
	if !matchesSubscriptionDomain("cdn.sub.wired.co.uk", subDomains) {
		t.Error("expected multi-level subdomain match")
	}
	if matchesSubscriptionDomain("notexample.com", subDomains) {
		t.Error("expected false for unrelated domain")
	}
}

func TestBuildDomainSet(t *testing.T) {
	feeds := []domain.FeedLinkDomain{
		{Domain: "www.wired.com"},
		{Domain: "blog.bbc.co.uk"},
	}

	set := buildDomainSet(feeds)
	if !set["www.wired.com"] || !set["wired.com"] {
		t.Errorf("expected wired.com and www.wired.com in set: %+v", set)
	}
	if !set["blog.bbc.co.uk"] || !set["bbc.co.uk"] {
		t.Errorf("expected bbc.co.uk and blog.bbc.co.uk in set: %+v", set)
	}
	// Neither single-label TLDs nor multi-label public suffixes (eTLD) may be added.
	for _, forbidden := range []string{"com", "uk", "co.uk", "co.jp", "com.au"} {
		if set[forbidden] {
			t.Errorf("set must not contain public suffix %q", forbidden)
		}
	}
}

func TestDynamicDomainGateway_PublicSuffixIsolation(t *testing.T) {
	gw := NewDynamicDomainGateway(&mockDomainLister{
		domains: []domain.FeedLinkDomain{
			{Domain: "feeds.bbci.co.uk", Scheme: "https"},
			{Domain: "news.yahoo.co.jp", Scheme: "https"},
			{Domain: "abc.net.au", Scheme: "https"},
		},
	})

	tests := []struct {
		hostname string
		allowed  bool
	}{
		{"ichef.bbci.co.uk", true},
		{"s.yimg.yahoo.co.jp", true},
		{"cdn.abc.net.au", true},
		{"evil.co.uk", false},
		{"attacker.co.jp", false},
		{"malicious.net.au", false},
		{"co.uk", false},
	}

	for _, tt := range tests {
		t.Run(tt.hostname, func(t *testing.T) {
			allowed, err := gw.IsAllowedImageDomain(context.Background(), tt.hostname)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if allowed != tt.allowed {
				t.Errorf("IsAllowedImageDomain(%q) = %v, want %v", tt.hostname, allowed, tt.allowed)
			}
		})
	}
}

func TestDynamicDomainGateway_AlwaysRequestsIncludeRecentContentFalse(t *testing.T) {
	lister := &mockDomainLister{
		domains: []domain.FeedLinkDomain{{Domain: "example.com", Scheme: "https"}},
	}
	gw := NewDynamicDomainGateway(lister)

	allowed, err := gw.IsAllowedImageDomain(t.Context(), "example.com")
	if err != nil || !allowed {
		t.Fatalf("unexpected result: allowed=%v err=%v", allowed, err)
	}
	if len(lister.includeRecentHistory) != 1 || lister.includeRecentHistory[0] {
		t.Fatalf("expected single call with includeRecentContent=false, got %v", lister.includeRecentHistory)
	}
}
