package robots_txt_gateway

import (
	"alt/domain"
	"alt/orchestrator/port/robots_txt_port"
	"alt/utils"
	"alt/utils/rate_limiter"
	"alt/utils/security"
	"context"
	"crypto/tls"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// unhurried is a limiter that never makes a test wait.
func unhurried() *rate_limiter.HostRateLimiter {
	return rate_limiter.NewHostRateLimiter(time.Nanosecond)
}

func TestRobotsTxtGateway_FetchRobotsTxt_WaitsForTheHostSlot(t *testing.T) {
	requested := map[string]int{}
	client := &http.Client{Transport: roundTripperFunc(func(req *http.Request) (*http.Response, error) {
		requested[req.URL.Host]++
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader("")), Header: make(http.Header)}, nil
	})}
	limiter := rate_limiter.NewHostRateLimiter(time.Hour)
	gateway := NewRobotsTxtGateway(limiter, client)
	require.NoError(t, limiter.WaitForHost(t.Context(), "https://93.184.216.34/feed.xml"))

	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	_, err := gateway.FetchRobotsTxt(ctx, "93.184.216.34", "https")
	assert.Zero(t, requested["93.184.216.34"], "robots.txt was requested right after the feed")
	require.Error(t, err, "the feed request has just taken this host's turn")

	_, err = gateway.FetchRobotsTxt(ctx, "93.184.216.35", "https")
	require.NoError(t, err, "another host has its own turn")
	assert.Equal(t, 1, requested["93.184.216.35"])
}

func TestNewRobotsTxtGateway_RequiresARateLimiter(t *testing.T) {
	assert.Panics(t, func() { NewRobotsTxtGateway(nil, &http.Client{}) })
}

func TestRobotsTxtGateway_FetchRobotsTxt_InvalidBytes(t *testing.T) {
	longLine := "User-agent: *\nDisallow: /private/\n#"
	tests := map[string]struct {
		body        string
		wantContent string
		wantPaths   []string
	}{
		"valid UTF-8 is kept as it is": {
			body:        "# caf\u00e9\nUser-agent: *\nDisallow: /caf\u00e9/\n",
			wantContent: "# caf\u00e9\nUser-agent: *\nDisallow: /caf\u00e9/\n",
			wantPaths:   []string{"/caf\u00e9/"},
		},
		"Latin-1 comment": {
			body:        "# caf\xe9\nUser-agent: *\nDisallow: /private/\n",
			wantContent: "# caf\ufffd\nUser-agent: *\nDisallow: /private/\n",
			wantPaths:   []string{"/private/"},
		},
		"Latin-1 path": {
			body:        "User-agent: *\nDisallow: /caf\xe9/\nDisallow: /private/\n",
			wantContent: "User-agent: *\nDisallow: /caf\ufffd/\nDisallow: /private/\n",
			wantPaths:   []string{"/caf%E9/", "/private/"},
		},
		"an image instead of a text file": {
			body:        "GIF89a\x01\x00\x80\xff;",
			wantContent: "GIF89a\x01\ufffd\ufffd;",
			wantPaths:   []string{},
		},
		"the size limit cuts a character in half": {
			body:        longLine + strings.Repeat("a", maxRobotsTxtBytes-len(longLine)-1) + "\u00e9",
			wantContent: longLine + strings.Repeat("a", maxRobotsTxtBytes-len(longLine)-1) + "\ufffd",
			wantPaths:   []string{"/private/"},
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			client := &http.Client{Transport: roundTripperFunc(func(*http.Request) (*http.Response, error) {
				return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(tt.body)), Header: make(http.Header)}, nil
			})}

			got, err := NewRobotsTxtGateway(unhurried(), client).FetchRobotsTxt(t.Context(), "93.184.216.34", "https")

			require.NoError(t, err)
			for _, stored := range append([]string{got.Content}, got.DisallowPaths...) {
				assert.True(t, utf8.ValidString(stored), "protobuf refuses invalid UTF-8")
				assert.NotContains(t, stored, "\x00", "PostgreSQL text refuses NUL")
			}
			assert.Equal(t, tt.wantContent, got.Content)
			assert.Equal(t, tt.wantPaths, got.DisallowPaths)
		})
	}
}

func TestRobotsTxtGateway_FetchRobotsTxt_TellsASilentSiteFromOurOwnRefusal(t *testing.T) {
	site := httptest.NewUnstartedServer(http.NotFoundHandler())
	site.TLS = &tls.Config{MinVersion: tls.VersionTLS13, GetConfigForClient: func(*tls.ClientHelloInfo) (*tls.Config, error) {
		return nil, errors.New("refused")
	}}
	site.StartTLS()
	defer site.Close()

	tests := map[string]struct {
		host     string
		upstream bool
	}{
		"the name does not exist":          {host: "robots.invalid", upstream: true},
		"the site refuses the TLS session": {host: strings.TrimPrefix(site.URL, "https://"), upstream: true},
		"our SSRF policy refuses the host": {host: "192.168.1.1", upstream: false},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			validator := security.NewSSRFValidator()
			validator.SetTestingMode(true)

			_, err := NewRobotsTxtGatewayWithDeps(unhurried(), &http.Client{}, validator).FetchRobotsTxt(t.Context(), tt.host, "https")

			require.Error(t, err)
			var upstream *domain.UpstreamFetchError
			assert.Equal(t, tt.upstream, errors.As(err, &upstream), "error: %v", err)
		})
	}
}

func TestRobotsTxtGateway_FetchRobotsTxt_Success(t *testing.T) {
	// Use RoundTripper to mock HTTP responses and avoid SSRF validation issues
	robotsTxtContent := `User-agent: *
Disallow: /admin/
Disallow: /private/
Crawl-delay: 5

User-agent: Alt-RSS-Reader
Disallow: /api/
Crawl-delay: 10`

	rt := roundTripperFunc(func(req *http.Request) (*http.Response, error) {
		resp := &http.Response{
			StatusCode: http.StatusOK,
			Body:       io.NopCloser(strings.NewReader(robotsTxtContent)),
			Header:     make(http.Header),
		}
		resp.Header.Set("Content-Type", "text/plain")
		return resp, nil
	})

	httpClient := &http.Client{
		Timeout:   5 * time.Second,
		Transport: rt,
	}
	// Use test-friendly constructor that preserves Transport
	ssrfValidator := security.NewSSRFValidator()
	gateway := NewRobotsTxtGatewayWithDeps(unhurried(), httpClient, ssrfValidator)

	// Execute with a valid public IP (SSRF validation will pass without DNS)
	ctx := context.Background()
	result, err := gateway.FetchRobotsTxt(ctx, "93.184.216.34", "https")

	// Assert
	require.NoError(t, err)
	require.NotNil(t, result)
	assert.Equal(t, http.StatusOK, result.StatusCode)
	assert.Contains(t, result.Content, "User-agent")
	assert.Contains(t, result.DisallowPaths, "/admin/")
	assert.Contains(t, result.DisallowPaths, "/private/")
	assert.Contains(t, result.DisallowPaths, "/api/")
	assert.Equal(t, 10, result.CrawlDelay) // Should use the higher crawl delay
	assert.False(t, result.FetchedAt.IsZero())
}

func TestRobotsTxtGateway_FetchRobotsTxt_NotFound(t *testing.T) {
	rt := roundTripperFunc(func(req *http.Request) (*http.Response, error) {
		resp := &http.Response{
			StatusCode: http.StatusNotFound,
			Body:       io.NopCloser(strings.NewReader("")),
			Header:     make(http.Header),
		}
		return resp, nil
	})

	httpClient := &http.Client{Timeout: 5 * time.Second, Transport: rt}
	gateway := NewRobotsTxtGateway(unhurried(), httpClient)

	ctx := context.Background()
	result, err := gateway.FetchRobotsTxt(ctx, "93.184.216.34", "https")

	// Should not error, but return robots.txt with 404 status
	require.NoError(t, err)
	require.NotNil(t, result)
	assert.Equal(t, http.StatusNotFound, result.StatusCode)
	assert.Empty(t, result.DisallowPaths)
	assert.Equal(t, 0, result.CrawlDelay)
}

func TestRobotsTxtGateway_FetchRobotsTxt_EmptyRobotsTxt(t *testing.T) {
	rt := roundTripperFunc(func(req *http.Request) (*http.Response, error) {
		resp := &http.Response{
			StatusCode: http.StatusOK,
			Body:       io.NopCloser(strings.NewReader("")),
			Header:     make(http.Header),
		}
		return resp, nil
	})

	httpClient := &http.Client{Timeout: 5 * time.Second, Transport: rt}
	gateway := NewRobotsTxtGateway(unhurried(), httpClient)

	ctx := context.Background()
	result, err := gateway.FetchRobotsTxt(ctx, "93.184.216.34", "https")

	require.NoError(t, err)
	require.NotNil(t, result)
	assert.Equal(t, http.StatusOK, result.StatusCode)
	assert.Empty(t, result.Content)
	assert.Empty(t, result.DisallowPaths)
	assert.Equal(t, 0, result.CrawlDelay)
}

func TestRobotsTxtGateway_FetchRobotsTxt_InvalidDomain(t *testing.T) {
	httpClient := &http.Client{Timeout: 5 * time.Second}
	gateway := NewRobotsTxtGateway(unhurried(), httpClient)

	ctx := context.Background()
	// Invalid domain that should fail SSRF validation
	result, err := gateway.FetchRobotsTxt(ctx, "192.168.1.1", "http")

	// Should error due to SSRF protection
	require.Error(t, err)
	assert.Nil(t, result)
}

func TestRobotsTxtGateway_ImplementsPort(t *testing.T) {
	// Verify that RobotsTxtGateway implements RobotsTxtFetcherPort and RobotsTxtPolicyPort interfaces
	var _ robots_txt_port.RobotsTxtFetcherPort = (*RobotsTxtGateway)(nil)
	var _ robots_txt_port.RobotsTxtPolicyPort = (*RobotsTxtGateway)(nil)
}

// roundTripperFunc is a helper to stub http.RoundTripper
type roundTripperFunc func(*http.Request) (*http.Response, error)

func (f roundTripperFunc) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}

func TestRobotsTxtGateway_ReusesFactoryTransportAndGuardedDialer(t *testing.T) {
	testHost := "rebinding.example.com"

	fakeResolver := utils.IPResolverFunc(func(ctx context.Context, host string) ([]net.IPAddr, error) {
		if host == testHost {
			// Resolve to a private IP so dial-time validation triggers
			return []net.IPAddr{{IP: net.ParseIP("10.0.0.1")}}, nil
		}
		return nil, errors.New("unknown host")
	})

	factoryClient := utils.NewHTTPClientFactory().WithResolver(fakeResolver).CreateHTTPClient()
	gateway := NewRobotsTxtGateway(unhurried(), factoryClient)

	// 1. Verify gateway reuses factoryClient's transport and does not use http.DefaultTransport
	require.NotNil(t, gateway.httpClient.Transport)
	assert.NotEqual(t, http.DefaultTransport, gateway.httpClient.Transport)
	assert.Equal(t, factoryClient.Transport, gateway.httpClient.Transport)

	// 2. Verify that gateway's httpClient dials through the guarded dialer and blocks rebinding
	req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, "http://"+testHost+"/robots.txt", nil)
	require.NoError(t, err)

	resp, err := gateway.httpClient.Do(req)
	if resp != nil {
		defer func() { _ = resp.Body.Close() }()
	}
	require.Error(t, err)
	assert.Contains(t, err.Error(), "destination not allowed", "must be blocked by factory's guarded dialer")
	assert.NotContains(t, err.Error(), "10.0.0.1", "must not leak private IP")
}

func TestBuildRobotsTxt(t *testing.T) {
	now := time.Now()
	content := "User-agent: *\nDisallow: /admin/\nCrawl-delay: 3"
	res := buildRobotsTxt("https://example.com/robots.txt", content, 200, now)

	assert.Equal(t, "https://example.com/robots.txt", res.URL)
	assert.Equal(t, content, res.Content)
	assert.Equal(t, 200, res.StatusCode)
	assert.Equal(t, now, res.FetchedAt)
	assert.Equal(t, 3, res.CrawlDelay)
	assert.Contains(t, res.DisallowPaths, "/admin/")

	res404 := buildRobotsTxt("https://example.com/robots.txt", "", 404, now)
	assert.Equal(t, 404, res404.StatusCode)
	assert.Empty(t, res404.DisallowPaths)
}

func TestParseRobotsTxt(t *testing.T) {
	content := `User-agent: *
Disallow: /secret/
Crawl-delay: 5

User-agent: Alt-RSS-Reader
Disallow: /api/
Crawl-delay: 15
`
	res := parseRobotsTxt(content)
	assert.Equal(t, 15, res.CrawlDelay)
	assert.Contains(t, res.DisallowPaths, "/secret/")
	assert.Contains(t, res.DisallowPaths, "/api/")
}

func TestParseRobotsTxt_FollowsOnlyTheRulesWrittenForUs(t *testing.T) {
	tests := []struct {
		name string
		ours bool
	}{
		{"*", true},
		{"Alt-RSS-Reader", true},
		{"alt-article-fetcher/1.0", true},
		{"AltBot", true},
		{"BaltimoreBot", false},
		{"SaltyCrawler", false},
		{"RSSingBot", false},
		{"Example-RSS", false},
	}
	for _, tt := range tests {
		res := parseRobotsTxt("User-agent: " + tt.name + "\nDisallow: /\nCrawl-delay: 30\n")
		assert.Equal(t, tt.ours, len(res.DisallowPaths) == 1, tt.name)
		assert.Equal(t, tt.ours, res.CrawlDelay == 30, tt.name)
	}
}

func TestEvaluateRobotsAccess(t *testing.T) {
	content := "User-agent: *\nDisallow: /admin/"
	assert.True(t, evaluateRobotsAccess(404, "", "/admin/", "Alt-Agent"))
	assert.True(t, evaluateRobotsAccess(500, "", "/admin/", "Alt-Agent"))
	assert.False(t, evaluateRobotsAccess(200, content, "/admin/", "Alt-Agent"))
	assert.True(t, evaluateRobotsAccess(200, content, "/public/", "Alt-Agent"))
	assert.True(t, evaluateRobotsAccess(200, "invalid robots content", "/admin/", "Alt-Agent"))
}

func TestRobotsTxtGateway_FetchRobotsTxt_CapsResponseSizeAt512KB(t *testing.T) {
	oversized := "User-agent: *\nDisallow: /private/\n#" + strings.Repeat("A", 1024*1024)
	rt := roundTripperFunc(func(req *http.Request) (*http.Response, error) {
		return &http.Response{
			StatusCode: http.StatusOK,
			Body:       io.NopCloser(strings.NewReader(oversized)),
			Header:     make(http.Header),
		}, nil
	})

	httpClient := &http.Client{Timeout: 5 * time.Second, Transport: rt}
	gateway := NewRobotsTxtGatewayWithDeps(unhurried(), httpClient, security.NewSSRFValidator())

	result, err := gateway.FetchRobotsTxt(context.Background(), "93.184.216.34", "https")
	require.NoError(t, err)
	require.NotNil(t, result)
	assert.Len(t, result.Content, maxRobotsTxtBytes)
	assert.Contains(t, result.DisallowPaths, "/private/")
}
