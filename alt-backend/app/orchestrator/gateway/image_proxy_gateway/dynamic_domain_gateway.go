package image_proxy_gateway

import (
	"alt/domain"
	"context"
	"strings"
	"sync"
	"time"

	"golang.org/x/net/publicsuffix"
)

// DomainLister is the interface for listing feed link domains.
type DomainLister interface {
	ListFeedLinkDomains(ctx context.Context, includeRecentContent bool) ([]domain.FeedLinkDomain, error)
}

// majorCDNDomains is the static list of well-known CDN/image hosting domains.
var majorCDNDomains = []string{
	"cdn.mos.cms.futurecdn.net",
	"images.unsplash.com",
	"img.youtube.com",
	"i.ytimg.com",
	"i.imgur.com",
	"pbs.twimg.com",
	"cdn.pixabay.com",
	"images.pexels.com",
	"cdn-images-1.medium.com",
	"miro.medium.com",
}

// majorCDNSuffixes are domain suffixes for CDN providers.
var majorCDNSuffixes = []string{
	"cloudfront.net",
	"cloudinary.com",
	"imgix.net",
	"fastly.net",
	"akamaized.net",
	"githubusercontent.com",
	"googleapis.com",
	"wp.com",
}

const domainCacheTTL = 5 * time.Minute

// DynamicDomainGateway implements DynamicDomainPort with subscription + CDN domains.
type DynamicDomainGateway struct {
	lister DomainLister

	mu            sync.RWMutex
	cachedDomains map[string]bool
	cacheExpiry   time.Time
}

// NewDynamicDomainGateway creates a new DynamicDomainGateway.
func NewDynamicDomainGateway(lister DomainLister) *DynamicDomainGateway {
	return &DynamicDomainGateway{
		lister: lister,
	}
}

// IsAllowedImageDomain checks if the hostname is in the dynamic allowlist.
// The allowlist is: subscription domains + CDN domains + static domain list.
func (g *DynamicDomainGateway) IsAllowedImageDomain(ctx context.Context, hostname string) (bool, error) {
	hostname = strings.ToLower(hostname)

	// Check static CDN domains and suffixes
	if isStaticAllowedDomain(hostname) {
		return true, nil
	}

	// Check subscription domains (cached) — exact match and subdomain match.
	subscriptionDomains, err := g.getSubscriptionDomains(ctx)
	if err != nil {
		return false, err
	}

	return matchesSubscriptionDomain(hostname, subscriptionDomains), nil
}

// getSubscriptionDomains returns cached subscription domains, refreshing if expired.
func (g *DynamicDomainGateway) getSubscriptionDomains(ctx context.Context) (map[string]bool, error) {
	g.mu.RLock()
	if g.cachedDomains != nil && time.Now().Before(g.cacheExpiry) {
		domains := g.cachedDomains
		g.mu.RUnlock()
		return domains, nil
	}
	g.mu.RUnlock()

	// Refresh cache
	g.mu.Lock()
	defer g.mu.Unlock()

	// Double-check after acquiring write lock
	if g.cachedDomains != nil && time.Now().Before(g.cacheExpiry) {
		return g.cachedDomains, nil
	}

	feedDomains, err := g.lister.ListFeedLinkDomains(ctx, false)
	if err != nil {
		// If we have stale cache, use it
		if g.cachedDomains != nil {
			return g.cachedDomains, nil
		}
		return nil, err
	}

	domainSet := buildDomainSet(feedDomains)
	g.cachedDomains = domainSet
	g.cacheExpiry = time.Now().Add(domainCacheTTL)
	return domainSet, nil
}

// isStaticAllowedDomain checks whether the hostname matches static CDN domains or CDN suffixes.
func isStaticAllowedDomain(hostname string) bool {
	for _, cdn := range majorCDNDomains {
		if hostname == cdn {
			return true
		}
	}
	for _, suffix := range majorCDNSuffixes {
		if hostname == suffix || strings.HasSuffix(hostname, "."+suffix) {
			return true
		}
	}
	return false
}

// matchesSubscriptionDomain checks if hostname or any parent domain is present in subscription domains.
func matchesSubscriptionDomain(hostname string, subscriptionDomains map[string]bool) bool {
	if subscriptionDomains[hostname] {
		return true
	}

	for h := hostname; ; {
		dot := strings.Index(h, ".")
		if dot < 0 {
			break
		}
		parent := h[dot+1:]
		if parent == "" {
			break
		}
		if subscriptionDomains[parent] {
			return true
		}
		h = parent
	}
	return false
}

// buildDomainSet indexes feed link domains and their registrable parent domains (up to eTLD+1) into an allowlist set.
func buildDomainSet(feedDomains []domain.FeedLinkDomain) map[string]bool {
	domainSet := make(map[string]bool, len(feedDomains)*2)
	for _, d := range feedDomains {
		domain := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(d.Domain), "."))
		if domain == "" {
			continue
		}
		etldPlusOne, err := publicsuffix.EffectiveTLDPlusOne(domain)
		if err != nil {
			domainSet[domain] = true
			continue
		}
		domainSet[domain] = true
		domainSet[etldPlusOne] = true

		for h := domain; h != etldPlusOne; {
			dot := strings.Index(h, ".")
			if dot < 0 {
				break
			}
			parent := h[dot+1:]
			domainSet[parent] = true
			if parent == etldPlusOne {
				break
			}
			h = parent
		}
	}
	return domainSet
}
