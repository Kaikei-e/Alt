package scraping_policy_gateway

import (
	"alt/domain"
	"alt/orchestrator/port/scraping_policy_port"
	"context"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

func TestScrapingPolicyGateway_CanFetchArticle_Allowed(t *testing.T) {
	// Setup mock repository
	mockRepo := new(MockScrapingDomainPort)

	// Mock: domain policy allows fetching
	mockDomain := &domain.ScrapingDomain{
		ID:                  uuid.New(),
		Domain:              "example.com",
		Scheme:              "https",
		AllowFetchBody:      true,
		AllowMLTraining:     true,
		AllowCacheDays:      7,
		ForceRespectRobots:  false,
		RobotsDisallowPaths: []string{},
		CreatedAt:           time.Now(),
		UpdatedAt:           time.Now(),
	}

	mockRepo.On("GetByDomain", mock.Anything, "example.com").Return(mockDomain, nil)

	// Create gateway with mock
	gateway := &ScrapingPolicyGateway{
		scrapingDomainPort: mockRepo,
		lastRequestTime:    make(map[string]time.Time),
	}

	// Execute
	ctx := context.Background()
	canFetch, err := gateway.CanFetchArticle(ctx, "https://example.com/article/123")

	// Assert
	require.NoError(t, err)
	assert.True(t, canFetch)
	mockRepo.AssertExpectations(t)
}

func TestScrapingPolicyGateway_CanFetchArticle_EncodedDisallowPaths(t *testing.T) {
	tests := map[string]struct {
		rule       string
		articleURL string
		want       bool
	}{
		"octet that is not UTF-8":        {rule: "/caf%E9/", articleURL: "https://example.com/caf%E9/1", want: false},
		"encoded UTF-8":                  {rule: "/caf%C3%A9/", articleURL: "https://example.com/caf%C3%A9/1", want: false},
		"another path":                   {rule: "/caf%E9/", articleURL: "https://example.com/cafe/1", want: true},
		"a percent sign that is no code": {rule: "/100%/", articleURL: "https://example.com/100%25/1", want: false},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			mockRepo := new(MockScrapingDomainPort)
			mockRepo.On("GetByDomain", mock.Anything, "example.com").Return(&domain.ScrapingDomain{
				Domain:              "example.com",
				AllowFetchBody:      true,
				ForceRespectRobots:  true,
				RobotsDisallowPaths: []string{tt.rule},
			}, nil)

			canFetch, err := NewScrapingPolicyGateway(mockRepo).CanFetchArticle(t.Context(), tt.articleURL)

			require.NoError(t, err)
			assert.Equal(t, tt.want, canFetch)
		})
	}
}

func TestScrapingPolicyGateway_CanFetchArticle_NotAllowed(t *testing.T) {
	mockRepo := new(MockScrapingDomainPort)

	mockDomain := &domain.ScrapingDomain{
		ID:                  uuid.New(),
		Domain:              "example.com",
		Scheme:              "https",
		AllowFetchBody:      false, // Not allowed
		AllowMLTraining:     true,
		AllowCacheDays:      7,
		ForceRespectRobots:  false,
		RobotsDisallowPaths: []string{},
		CreatedAt:           time.Now(),
		UpdatedAt:           time.Now(),
	}

	mockRepo.On("GetByDomain", mock.Anything, "example.com").Return(mockDomain, nil)

	gateway := &ScrapingPolicyGateway{
		scrapingDomainPort: mockRepo,
		lastRequestTime:    make(map[string]time.Time),
	}

	ctx := context.Background()
	canFetch, err := gateway.CanFetchArticle(ctx, "https://example.com/article/123")

	require.NoError(t, err)
	assert.False(t, canFetch)
	mockRepo.AssertExpectations(t)
}

func TestScrapingPolicyGateway_CanFetchArticle_DisallowedByRobotsTxt(t *testing.T) {
	mockRepo := new(MockScrapingDomainPort)

	mockDomain := &domain.ScrapingDomain{
		ID:                  uuid.New(),
		Domain:              "example.com",
		Scheme:              "https",
		AllowFetchBody:      true,
		AllowMLTraining:     true,
		AllowCacheDays:      7,
		ForceRespectRobots:  true, // Respect robots.txt
		RobotsDisallowPaths: []string{"/admin/", "/private/"},
		CreatedAt:           time.Now(),
		UpdatedAt:           time.Now(),
	}

	mockRepo.On("GetByDomain", mock.Anything, "example.com").Return(mockDomain, nil)

	gateway := &ScrapingPolicyGateway{
		scrapingDomainPort: mockRepo,
		lastRequestTime:    make(map[string]time.Time),
	}

	ctx := context.Background()
	// Article URL matches disallowed path
	canFetch, err := gateway.CanFetchArticle(ctx, "https://example.com/admin/secret")

	require.NoError(t, err)
	assert.False(t, canFetch)
	mockRepo.AssertExpectations(t)
}

func TestScrapingPolicyGateway_CanFetchArticle_DefaultPolicy(t *testing.T) {
	mockRepo := new(MockScrapingDomainPort)

	// Mock: no policy exists, should create default
	mockRepo.On("GetByDomain", mock.Anything, "example.com").Return(nil, nil)
	mockRepo.On("Save", mock.Anything, mock.MatchedBy(func(sd *domain.ScrapingDomain) bool {
		return sd.Domain == "example.com" &&
			sd.AllowFetchBody == true &&
			sd.ForceRespectRobots == true &&
			sd.AIUse == domain.AIUseFollowSite
	})).Return(nil)

	gateway := &ScrapingPolicyGateway{
		scrapingDomainPort: mockRepo,
		lastRequestTime:    make(map[string]time.Time),
	}

	ctx := context.Background()
	canFetch, err := gateway.CanFetchArticle(ctx, "https://example.com/article/123")

	require.NoError(t, err)
	assert.True(t, canFetch) // Default allows fetching
	mockRepo.AssertExpectations(t)
}

func TestScrapingPolicyGateway_CanFetchArticle_EmptyHostname(t *testing.T) {
	// Test case for URL that parses successfully but has empty hostname
	t.Run("file:// URL", func(t *testing.T) {
		mockRepo := new(MockScrapingDomainPort)
		// GetByDomain should not be called for empty hostname
		// (validation happens before the call)

		gateway := &ScrapingPolicyGateway{
			scrapingDomainPort: mockRepo,
			lastRequestTime:    make(map[string]time.Time),
		}

		ctx := context.Background()
		canFetch, err := gateway.CanFetchArticle(ctx, "file:///path/to/file")

		// Empty hostname should return error and false
		require.Error(t, err)
		assert.Contains(t, err.Error(), "no hostname")
		assert.False(t, canFetch)
		// Verify GetByDomain was not called
		mockRepo.AssertNotCalled(t, "GetByDomain")
	})

	// Test cases for URLs that fail to parse (these are caught earlier)
	testCases := []struct {
		name string
		url  string
	}{
		{
			name: "URL with only port",
			url:  ":80",
		},
		{
			name: "invalid URL without host",
			url:  "://path",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			mockRepo := new(MockScrapingDomainPort)
			gateway := &ScrapingPolicyGateway{
				scrapingDomainPort: mockRepo,
				lastRequestTime:    make(map[string]time.Time),
			}

			ctx := context.Background()
			canFetch, err := gateway.CanFetchArticle(ctx, tc.url)

			// Invalid URL should return error and false
			require.Error(t, err)
			assert.Contains(t, err.Error(), "invalid article URL")
			assert.False(t, canFetch)
			// Verify GetByDomain was not called
			mockRepo.AssertNotCalled(t, "GetByDomain")
		})
	}
}

func TestScrapingPolicyGateway_CanFetchArticle_CrawlDelay(t *testing.T) {
	mockRepo := new(MockScrapingDomainPort)

	crawlDelay := 2
	mockDomain := &domain.ScrapingDomain{
		ID:                  uuid.New(),
		Domain:              "example.com",
		Scheme:              "https",
		AllowFetchBody:      true,
		ForceRespectRobots:  false,
		RobotsCrawlDelaySec: &crawlDelay,
		RobotsDisallowPaths: []string{},
		CreatedAt:           time.Now(),
		UpdatedAt:           time.Now(),
	}

	mockRepo.On("GetByDomain", mock.Anything, "example.com").Return(mockDomain, nil)

	gateway := NewScrapingPolicyGateway(mockRepo)

	ctx := context.Background()

	// First request should succeed
	canFetch, err := gateway.CanFetchArticle(ctx, "https://example.com/article/1")
	require.NoError(t, err)
	assert.True(t, canFetch)

	// Second request immediately is denied — but as a *transient* refusal.
	// Reporting it as a bare (false, nil) made it indistinguishable from a
	// robots.txt disallow, and the caller recorded the domain as declined by
	// the user, permanently. It has to carry ErrCrawlDelayNotElapsed.
	canFetch, err = gateway.CanFetchArticle(ctx, "https://example.com/article/2")
	assert.False(t, canFetch, "should be denied due to crawl delay")
	require.ErrorIs(t, err, scraping_policy_port.ErrCrawlDelayNotElapsed,
		"a crawl-delay denial must be distinguishable from a policy disallow")
}

func TestScrapingPolicyGateway_CanFetchArticle_DisallowIsNotCrawlDelay(t *testing.T) {
	mockRepo := new(MockScrapingDomainPort)

	mockDomain := &domain.ScrapingDomain{
		ID:                  uuid.New(),
		Domain:              "example.com",
		Scheme:              "https",
		AllowFetchBody:      false,
		ForceRespectRobots:  false,
		RobotsDisallowPaths: []string{},
		CreatedAt:           time.Now(),
		UpdatedAt:           time.Now(),
	}

	mockRepo.On("GetByDomain", mock.Anything, "example.com").Return(mockDomain, nil)

	gateway := NewScrapingPolicyGateway(mockRepo)

	canFetch, err := gateway.CanFetchArticle(context.Background(), "https://example.com/article/1")
	assert.False(t, canFetch)
	require.NotErrorIs(t, err, scraping_policy_port.ErrCrawlDelayNotElapsed,
		"a permanent policy refusal must not be reported as a transient one")
}

func TestScrapingPolicyGateway_ConcurrentAccess(t *testing.T) {
	mockRepo := new(MockScrapingDomainPort)

	mockDomain := &domain.ScrapingDomain{
		ID:                  uuid.New(),
		Domain:              "example.com",
		Scheme:              "https",
		AllowFetchBody:      true,
		ForceRespectRobots:  false,
		RobotsDisallowPaths: []string{},
		CreatedAt:           time.Now(),
		UpdatedAt:           time.Now(),
	}

	mockRepo.On("GetByDomain", mock.Anything, "example.com").Return(mockDomain, nil)

	gateway := NewScrapingPolicyGateway(mockRepo)

	ctx := context.Background()

	// Run concurrent requests: should not panic or race (run with -race),
	// and every goroutine must observe the same policy decision since they
	// all query the same mocked domain - a regression that lets concurrent
	// access corrupt the gateway's internal state (e.g. the crawl-delay
	// mutex/map) could make some calls return an inconsistent result even
	// without an outright race-detector hit.
	const n = 50
	allowed := make([]bool, n)
	errs := make([]error, n)
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			allowed[i], errs[i] = gateway.CanFetchArticle(ctx, "https://example.com/article/test")
		}(i)
	}
	wg.Wait()

	for i := 0; i < n; i++ {
		if errs[i] != nil {
			t.Errorf("call %d: unexpected error: %v", i, errs[i])
		}
		if !allowed[i] {
			t.Errorf("call %d: expected fetch to be allowed (AllowFetchBody=true, ForceRespectRobots=false), got false", i)
		}
	}
}

func TestScrapingPolicyGateway_CacheExpired_StillAllows(t *testing.T) {
	mockRepo := new(MockScrapingDomainPort)

	// Cache expired (fetched 10 days ago, cache valid for 7 days)
	fetchedAt := time.Now().Add(-10 * 24 * time.Hour)
	mockDomain := &domain.ScrapingDomain{
		ID:                  uuid.New(),
		Domain:              "example.com",
		Scheme:              "https",
		AllowFetchBody:      true,
		AllowCacheDays:      7,
		ForceRespectRobots:  true,
		RobotsTxtFetchedAt:  &fetchedAt,
		RobotsDisallowPaths: []string{"/secret/"},
		CreatedAt:           time.Now(),
		UpdatedAt:           time.Now(),
	}

	mockRepo.On("GetByDomain", mock.Anything, "example.com").Return(mockDomain, nil)

	gateway := NewScrapingPolicyGateway(mockRepo)

	ctx := context.Background()
	// Even with expired cache, should still allow (non-disallowed path) but log staleness
	canFetch, err := gateway.CanFetchArticle(ctx, "https://example.com/article/ok")
	require.NoError(t, err)
	assert.True(t, canFetch)
}

func TestScrapingPolicyGateway_CacheFresh_Allowed(t *testing.T) {
	mockRepo := new(MockScrapingDomainPort)

	// Cache is fresh (fetched 1 day ago, cache valid for 7 days)
	fetchedAt := time.Now().Add(-1 * 24 * time.Hour)
	mockDomain := &domain.ScrapingDomain{
		ID:                  uuid.New(),
		Domain:              "example.com",
		Scheme:              "https",
		AllowFetchBody:      true,
		AllowCacheDays:      7,
		ForceRespectRobots:  true,
		RobotsTxtFetchedAt:  &fetchedAt,
		RobotsDisallowPaths: []string{},
		CreatedAt:           time.Now(),
		UpdatedAt:           time.Now(),
	}

	mockRepo.On("GetByDomain", mock.Anything, "example.com").Return(mockDomain, nil)

	gateway := NewScrapingPolicyGateway(mockRepo)

	ctx := context.Background()
	canFetch, err := gateway.CanFetchArticle(ctx, "https://example.com/article/ok")
	require.NoError(t, err)
	assert.True(t, canFetch)
}

func TestScrapingPolicyGateway_NeverFetched_StillAllows(t *testing.T) {
	mockRepo := new(MockScrapingDomainPort)

	// RobotsTxtFetchedAt is nil (never fetched)
	mockDomain := &domain.ScrapingDomain{
		ID:                  uuid.New(),
		Domain:              "example.com",
		Scheme:              "https",
		AllowFetchBody:      true,
		AllowCacheDays:      7,
		ForceRespectRobots:  true,
		RobotsTxtFetchedAt:  nil,
		RobotsDisallowPaths: []string{},
		CreatedAt:           time.Now(),
		UpdatedAt:           time.Now(),
	}

	mockRepo.On("GetByDomain", mock.Anything, "example.com").Return(mockDomain, nil)

	gateway := NewScrapingPolicyGateway(mockRepo)

	ctx := context.Background()
	canFetch, err := gateway.CanFetchArticle(ctx, "https://example.com/article/ok")
	require.NoError(t, err)
	assert.True(t, canFetch)
}

func TestScrapingPolicyGateway_IsCacheStale(t *testing.T) {
	gateway := NewScrapingPolicyGateway(nil)

	t.Run("nil fetched_at is stale", func(t *testing.T) {
		assert.True(t, gateway.IsCacheStale(nil, 7))
	})

	t.Run("recent fetch is fresh", func(t *testing.T) {
		recent := time.Now().Add(-1 * 24 * time.Hour)
		assert.False(t, gateway.IsCacheStale(&recent, 7))
	})

	t.Run("old fetch is stale", func(t *testing.T) {
		old := time.Now().Add(-10 * 24 * time.Hour)
		assert.True(t, gateway.IsCacheStale(&old, 7))
	})

	t.Run("zero cache days means always stale", func(t *testing.T) {
		recent := time.Now().Add(-1 * time.Hour)
		assert.True(t, gateway.IsCacheStale(&recent, 0))
	})
}

func TestScrapingPolicyGateway_ImplementsPort(t *testing.T) {
	// Verify that ScrapingPolicyGateway implements ScrapingPolicyPort interface
	var _ scraping_policy_port.ScrapingPolicyPort = (*ScrapingPolicyGateway)(nil)
}

// MockScrapingDomainPort is a mock implementation for testing
type MockScrapingDomainPort struct {
	mock.Mock
}

func (m *MockScrapingDomainPort) GetByDomain(ctx context.Context, domainName string) (*domain.ScrapingDomain, error) {
	args := m.Called(ctx, domainName)
	if args.Get(0) == nil {
		return nil, args.Error(1)
	}
	return args.Get(0).(*domain.ScrapingDomain), args.Error(1)
}

func (m *MockScrapingDomainPort) GetByID(ctx context.Context, id uuid.UUID) (*domain.ScrapingDomain, error) {
	args := m.Called(ctx, id)
	if args.Get(0) == nil {
		return nil, args.Error(1)
	}
	return args.Get(0).(*domain.ScrapingDomain), args.Error(1)
}

func (m *MockScrapingDomainPort) Save(ctx context.Context, sd *domain.ScrapingDomain) error {
	args := m.Called(ctx, sd)
	return args.Error(0)
}

func (m *MockScrapingDomainPort) List(ctx context.Context, offset, limit int) ([]*domain.ScrapingDomain, error) {
	args := m.Called(ctx, offset, limit)
	if args.Get(0) == nil {
		return nil, args.Error(1)
	}
	return args.Get(0).([]*domain.ScrapingDomain), args.Error(1)
}

func (m *MockScrapingDomainPort) UpdatePolicy(ctx context.Context, id uuid.UUID, update *domain.ScrapingPolicyUpdate) error {
	args := m.Called(ctx, id, update)
	return args.Error(0)
}
