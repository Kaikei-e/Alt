package robots_txt_gateway

import (
	"alt/domain"
	"alt/orchestrator/port/robots_txt_port"
	"alt/utils/rate_limiter"
	"alt/utils/security"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/temoto/robotstxt"
)

// RobotsTxtGateway handles fetching and parsing robots.txt files
// Implements robots_txt_port.RobotsTxtFetcherPort and robots_txt_port.RobotsTxtPolicyPort
const maxRobotsTxtBytes = 512 * 1024

type RobotsTxtGateway struct {
	rateLimiter   *rate_limiter.HostRateLimiter
	httpClient    *http.Client
	ssrfValidator *security.SSRFValidator
}

var (
	_ robots_txt_port.RobotsTxtFetcherPort = (*RobotsTxtGateway)(nil)
	_ robots_txt_port.RobotsTxtPolicyPort  = (*RobotsTxtGateway)(nil)
)

// NewRobotsTxtGateway creates a new RobotsTxtGateway
func NewRobotsTxtGateway(rateLimiter *rate_limiter.HostRateLimiter, httpClient *http.Client) *RobotsTxtGateway {
	ssrfValidator := security.NewSSRFValidator()
	var secureClient *http.Client
	if httpClient != nil {
		timeout := httpClient.Timeout
		if timeout == 0 {
			timeout = 10 * time.Second
		}
		secureClient = ssrfValidator.CreateSecureHTTPClient(timeout)
		// Preserve custom Transport if provided (for testing)
		if httpClient.Transport != nil {
			secureClient.Transport = httpClient.Transport
		}
	} else {
		secureClient = ssrfValidator.CreateSecureHTTPClient(10 * time.Second)
	}

	return NewRobotsTxtGatewayWithDeps(rateLimiter, secureClient, ssrfValidator)
}

// NewRobotsTxtGatewayWithDeps creates a new RobotsTxtGateway with explicit dependencies (for testing)
func NewRobotsTxtGatewayWithDeps(rateLimiter *rate_limiter.HostRateLimiter, httpClient *http.Client, ssrfValidator *security.SSRFValidator) *RobotsTxtGateway {
	if rateLimiter == nil {
		panic("robots_txt_gateway: a host rate limiter is required; robots.txt shares the per-host interval with every other fetch")
	}
	return &RobotsTxtGateway{
		rateLimiter:   rateLimiter,
		httpClient:    httpClient,
		ssrfValidator: ssrfValidator,
	}
}

// FetchRobotsTxt fetches and parses robots.txt for a given domain
func (g *RobotsTxtGateway) FetchRobotsTxt(ctx context.Context, domainName, scheme string) (*domain.RobotsTxt, error) {
	robotsURL := fmt.Sprintf("%s://%s/robots.txt", scheme, domainName)
	parsedURL, err := url.Parse(robotsURL)
	if err != nil {
		return nil, fmt.Errorf("invalid robots.txt URL: %w", err)
	}

	// SSRF protection: validate + reconstruct so the request URL is policy-gated.
	safeURL, err := g.ssrfValidator.CanonicalRequestURL(ctx, parsedURL)
	if err != nil {
		return nil, asUpstreamError(robotsURL, fmt.Errorf("ssrf validation failed: %w", err))
	}

	if err := g.rateLimiter.WaitForHost(ctx, safeURL); err != nil {
		return nil, fmt.Errorf("robots.txt host slot: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, safeURL, nil)
	if err != nil {
		return nil, fmt.Errorf("failed to create request: %w", err)
	}

	req.Header.Set("User-Agent", "Alt-RSS-Reader/1.0 (+https://alt.example.com)")
	req.Header.Set("Accept", "text/plain")

	// SSRF: CanonicalRequestURL + CreateSecureHTTPClient (connection-time IP checks).
	// codeql[go/request-forgery] - URL reconstructed by SSRFValidator.CanonicalRequestURL
	resp, err := g.httpClient.Do(req)
	if err != nil {
		return nil, asUpstreamError(robotsURL, fmt.Errorf("failed to fetch robots.txt: %w", err))
	}
	defer func() {
		if closeErr := resp.Body.Close(); closeErr != nil {
			// Log but don't fail - response has been processed
			_ = closeErr
		}
	}()

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxRobotsTxtBytes))
	if err != nil {
		return nil, asUpstreamError(robotsURL, fmt.Errorf("failed to read robots.txt body: %w", err))
	}

	content := string(body)
	return buildRobotsTxt(robotsURL, content, resp.StatusCode, time.Now()), nil
}

// asUpstreamError marks err as the site's failure, unless our own SSRF policy or something unknown caused it.
func asUpstreamError(robotsURL string, err error) error {
	var refused *security.ValidationError
	var connErr *net.OpError
	var netErr net.Error
	siteFailed := false
	switch {
	case errors.As(err, &refused):
		siteFailed = refused.Type == "DNS_RESOLUTION_ERROR"
	case errors.As(err, &connErr):
		siteFailed = true
	case errors.As(err, &netErr):
		siteFailed = netErr.Timeout()
	}
	if !siteFailed {
		return err
	}
	return &domain.UpstreamFetchError{URL: robotsURL, Cause: err}
}

// storableText replaces what a protobuf string (invalid UTF-8) or PostgreSQL text (NUL) refuses.
func storableText(s string) string {
	return strings.ReplaceAll(strings.ToValidUTF8(s, "\uFFFD"), "\x00", "\uFFFD")
}

// storablePath percent-encodes the octets storableText would replace, so the rule keeps its meaning (RFC 9309, 2.2.2).
func storablePath(path string) string {
	var b strings.Builder
	for i := 0; i < len(path); {
		r, size := utf8.DecodeRuneInString(path[i:])
		if r == 0 || (r == utf8.RuneError && size == 1) {
			fmt.Fprintf(&b, "%%%02X", path[i])
		} else {
			b.WriteString(path[i : i+size])
		}
		i += size
	}
	return b.String()
}

// parseResult holds parsed robots.txt information
type parseResult struct {
	CrawlDelay    int
	DisallowPaths []string
}

// ownProductTokens are the names Alt sends in its User-Agent headers.
var ownProductTokens = []string{"alt-article-fetcher", "alt-rss-reader", "altbot"}

// addressesUs reports whether a User-agent line speaks to everybody or to Alt.
func addressesUs(agent string) bool {
	agent, _, _ = strings.Cut(strings.ToLower(strings.TrimSpace(agent)), " ")
	token, _, _ := strings.Cut(agent, "/")
	return token == "*" || slices.Contains(ownProductTokens, token)
}

// parseRobotsTxt parses robots.txt content and extracts relevant information.
func parseRobotsTxt(content string) *parseResult {
	result := &parseResult{
		CrawlDelay:    0,
		DisallowPaths: []string{},
	}

	lines := strings.Split(content, "\n")
	var inUserAgentBlock bool
	var maxCrawlDelay int

	for _, line := range lines {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}

		// Parse User-agent directive
		if strings.HasPrefix(strings.ToLower(line), "user-agent:") {
			parts := strings.SplitN(line, ":", 2)
			if len(parts) == 2 {
				inUserAgentBlock = addressesUs(parts[1])
			} else {
				inUserAgentBlock = false
			}
			continue
		}

		// Only process directives for our user agent or wildcard
		if !inUserAgentBlock {
			continue
		}

		// Parse Crawl-delay directive
		if strings.HasPrefix(strings.ToLower(line), "crawl-delay:") {
			parts := strings.SplitN(line, ":", 2)
			if len(parts) == 2 {
				var delay int
				if _, err := fmt.Sscanf(strings.TrimSpace(parts[1]), "%d", &delay); err == nil {
					if delay > maxCrawlDelay {
						maxCrawlDelay = delay
					}
				}
			}
			continue
		}

		// Parse Disallow directive
		if strings.HasPrefix(strings.ToLower(line), "disallow:") {
			parts := strings.SplitN(line, ":", 2)
			if len(parts) == 2 {
				path := strings.TrimSpace(parts[1])
				if path != "" {
					result.DisallowPaths = append(result.DisallowPaths, storablePath(path))
				}
			}
			continue
		}

		// Allow directives do not reset the current user-agent block.
	}

	result.CrawlDelay = maxCrawlDelay
	return result
}

// IsPathAllowed checks if a specific path is allowed for a given user agent
func (g *RobotsTxtGateway) IsPathAllowed(ctx context.Context, targetURL *url.URL, userAgent string) (bool, error) {
	robots, err := g.FetchRobotsTxt(ctx, targetURL.Hostname(), targetURL.Scheme)
	if err != nil {
		// If we can't fetch robots.txt, we should default to ALLOW (standard convention) or DISALLOW based on strictness.
		// For this implementation, we'll log the error and allow, unless it's a specific error that warrants blocking.
		// However, failing to fetch could mean the site is down or blocks robots.txt.
		// Let's assume ALLOW effectively if robots.txt is missing/erroring for now,
		// but typically we might want to be careful.
		// The requirements imply we MUST check. If check fails, what then?
		// Temoto's library handles parsing. If we use it directly, we can parse the content we fetched.

		// Note: The caching/logic in FetchRobotsTxt returns a domain.RobotsTxt struct.
		// We need to parse that content with temoto/robotstxt.

		// If fetch fails (e.g. 404), it usually means allowed.
		// If 5xx, it might mean temporary issues.
		// Let's rely on the fact that if FetchRobotsTxt returns error, it's likely a fetch failure.
		// If robots.txt doesn't exist (404), FetchRobotsTxt currently returns struct with 404 status.
		// We need to check that status.
		slog.WarnContext(ctx, "robots_txt_gateway: fetch failed, allowing by default", "host", targetURL.Hostname(), "error", err)
		return true, nil //nolint:nilerr // fail-open (allow) when robots.txt cannot be fetched, as documented above
	}

	return evaluateRobotsAccess(robots.StatusCode, robots.Content, targetURL.Path, userAgent), nil
}

// buildRobotsTxt builds a domain.RobotsTxt instance from fetched content and status.
func buildRobotsTxt(robotsURL, content string, statusCode int, fetchedAt time.Time) *domain.RobotsTxt {
	robotsTxt := &domain.RobotsTxt{
		URL:           robotsURL,
		Content:       storableText(content),
		FetchedAt:     fetchedAt,
		StatusCode:    statusCode,
		DisallowPaths: []string{},
	}

	// Parse robots.txt content
	if statusCode == 200 {
		parsed := parseRobotsTxt(content)
		robotsTxt.CrawlDelay = parsed.CrawlDelay
		robotsTxt.DisallowPaths = parsed.DisallowPaths
	}

	return robotsTxt
}

// evaluateRobotsAccess evaluates whether access is allowed based on robots status and content.
func evaluateRobotsAccess(statusCode int, content, path, userAgent string) bool {
	if statusCode >= 400 && statusCode < 500 {
		// 4xx implies no robots.txt, so everything is allowed
		return true
	}

	if statusCode >= 500 {
		// 5xx implies server error, usually full allowance is assumed after retries,
		// but strictly speaking validation fails. Here we allow to avoid blocking on server fluff.
		return true
	}

	// Use temoto/robotstxt to parse
	data, err := robotstxt.FromBytes([]byte(content))
	if err != nil {
		// If parsing fails, maybe content is malformed. Assume Allowed.
		return true
	}

	return data.TestAgent(path, userAgent)
}
