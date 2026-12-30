package scraping_domain_usecase

import (
	"alt/domain"
	"alt/mocks"
	"alt/utils/logger"
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"
)

// TDD RED PHASE: Write failing tests first

func TestScrapingDomainUsecase_ListScrapingDomains_Success(t *testing.T) {
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	mockPort := mocks.NewMockScrapingDomainPort(ctrl)
	usecase := NewScrapingDomainUsecase(mockPort)

	expectedDomains := []*domain.ScrapingDomain{
		{
			ID:                  uuid.New(),
			Domain:              "example.com",
			Scheme:              "https",
			AllowFetchBody:      true,
			AllowMLTraining:     true,
			AllowCacheDays:      7,
			ForceRespectRobots:  true,
			RobotsDisallowPaths: []string{},
			CreatedAt:           time.Now(),
			UpdatedAt:           time.Now(),
		},
	}

	mockPort.EXPECT().
		List(gomock.Any(), 0, 20).
		Return(expectedDomains, nil).
		Times(1)

	ctx := context.Background()
	result, err := usecase.ListScrapingDomains(ctx, 0, 20)

	require.NoError(t, err)
	assert.Equal(t, expectedDomains, result)
	assert.Len(t, result, 1)
}

func TestScrapingDomainUsecase_GetScrapingDomain_Success(t *testing.T) {
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	mockPort := mocks.NewMockScrapingDomainPort(ctrl)
	usecase := NewScrapingDomainUsecase(mockPort)

	domainID := uuid.New()
	expectedDomain := &domain.ScrapingDomain{
		ID:                  domainID,
		Domain:              "example.com",
		Scheme:              "https",
		AllowFetchBody:      true,
		AllowMLTraining:     true,
		AllowCacheDays:      7,
		ForceRespectRobots:  true,
		RobotsDisallowPaths: []string{},
		CreatedAt:           time.Now(),
		UpdatedAt:           time.Now(),
	}

	mockPort.EXPECT().
		GetByID(gomock.Any(), domainID).
		Return(expectedDomain, nil).
		Times(1)

	ctx := context.Background()
	result, err := usecase.GetScrapingDomain(ctx, domainID)

	require.NoError(t, err)
	assert.Equal(t, expectedDomain, result)
}

func TestScrapingDomainUsecase_UpdateScrapingDomainPolicy_Success(t *testing.T) {
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	mockPort := mocks.NewMockScrapingDomainPort(ctrl)
	usecase := NewScrapingDomainUsecase(mockPort)

	domainID := uuid.New()
	update := &domain.ScrapingPolicyUpdate{
		AllowFetchBody:     boolPtr(false),
		ForceRespectRobots: boolPtr(true),
	}

	mockPort.EXPECT().
		UpdatePolicy(gomock.Any(), domainID, update).
		Return(nil).
		Times(1)

	ctx := context.Background()
	err := usecase.UpdateScrapingDomainPolicy(ctx, domainID, update)

	require.NoError(t, err)
}

func TestScrapingDomainUsecase_RefreshRobotsTxt_Success(t *testing.T) {
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	mockDomainPort := mocks.NewMockScrapingDomainPort(ctrl)
	mockRobotsTxtPort := mocks.NewMockRobotsTxtFetcherPort(ctrl)
	usecase := NewScrapingDomainUsecaseWithRobotsTxt(mockDomainPort, mockRobotsTxtPort)

	domainID := uuid.New()
	existingDomain := &domain.ScrapingDomain{
		ID:                  domainID,
		Domain:              "example.com",
		Scheme:              "https",
		AllowFetchBody:      true,
		AllowMLTraining:     true,
		AllowCacheDays:      7,
		ForceRespectRobots:  true,
		RobotsDisallowPaths: []string{},
		CreatedAt:           time.Now(),
		UpdatedAt:           time.Now(),
	}

	fetchedRobotsTxt := &domain.RobotsTxt{
		URL:           "https://example.com/robots.txt",
		Content:       "User-agent: *\nDisallow: /admin/",
		FetchedAt:     time.Now(),
		StatusCode:    200,
		CrawlDelay:    5,
		DisallowPaths: []string{"/admin/"},
	}

	mockDomainPort.EXPECT().
		GetByID(gomock.Any(), domainID).
		Return(existingDomain, nil).
		Times(1)

	mockRobotsTxtPort.EXPECT().
		FetchRobotsTxt(gomock.Any(), "example.com", "https").
		Return(fetchedRobotsTxt, nil).
		Times(1)

	mockDomainPort.EXPECT().
		Save(gomock.Any(), gomock.Any()).
		DoAndReturn(func(ctx context.Context, sd *domain.ScrapingDomain) error {
			// Verify the saved domain has correct robots.txt data
			if sd.ID != domainID {
				return fmt.Errorf("unexpected domain ID")
			}
			if sd.RobotsTxtContent == nil || *sd.RobotsTxtContent != fetchedRobotsTxt.Content {
				return fmt.Errorf("unexpected robots.txt content")
			}
			if sd.RobotsCrawlDelaySec == nil || *sd.RobotsCrawlDelaySec != 5 {
				return fmt.Errorf("unexpected crawl delay")
			}
			if len(sd.RobotsDisallowPaths) != 1 || sd.RobotsDisallowPaths[0] != "/admin/" {
				return fmt.Errorf("unexpected disallow paths")
			}
			return nil
		}).
		Times(1)

	ctx := context.Background()
	err := usecase.RefreshRobotsTxt(ctx, domainID)

	require.NoError(t, err)
}

func TestScrapingDomainUsecase_RefreshRobotsTxt_DomainNotFound(t *testing.T) {
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	mockDomainPort := mocks.NewMockScrapingDomainPort(ctrl)
	mockRobotsTxtPort := mocks.NewMockRobotsTxtFetcherPort(ctrl)
	usecase := NewScrapingDomainUsecaseWithRobotsTxt(mockDomainPort, mockRobotsTxtPort)

	domainID := uuid.New()

	mockDomainPort.EXPECT().
		GetByID(gomock.Any(), domainID).
		Return(nil, nil).
		Times(1)

	ctx := context.Background()
	err := usecase.RefreshRobotsTxt(ctx, domainID)

	require.Error(t, err)
	assert.Contains(t, err.Error(), "scraping domain not found")
}

func TestScrapingDomainUsecase_RefreshAllRobotsTxt_Success(t *testing.T) {
	// Initialize logger for tests
	logger.InitLogger()

	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	mockDomainPort := mocks.NewMockScrapingDomainPort(ctrl)
	mockRobotsTxtPort := mocks.NewMockRobotsTxtFetcherPort(ctrl)
	usecase := NewScrapingDomainUsecaseWithRobotsTxt(mockDomainPort, mockRobotsTxtPort)

	domainID1 := uuid.New()
	domainID2 := uuid.New()

	// First batch - only 2 domains, so pagination will stop after first call
	domainsBatch1 := []*domain.ScrapingDomain{
		{
			ID:                  domainID1,
			Domain:              "example.com",
			Scheme:              "https",
			AllowFetchBody:      true,
			AllowMLTraining:     true,
			AllowCacheDays:      7,
			ForceRespectRobots:  true,
			RobotsDisallowPaths: []string{},
			CreatedAt:           time.Now(),
			UpdatedAt:           time.Now(),
		},
		{
			ID:                  domainID2,
			Domain:              "test.com",
			Scheme:              "https",
			AllowFetchBody:      true,
			AllowMLTraining:     true,
			AllowCacheDays:      7,
			ForceRespectRobots:  true,
			RobotsDisallowPaths: []string{},
			CreatedAt:           time.Now(),
			UpdatedAt:           time.Now(),
		},
	}

	// Mock List call - only one call since len(domainsBatch1) < batchSize (2 < 50)
	mockDomainPort.EXPECT().
		List(gomock.Any(), 0, 50).
		Return(domainsBatch1, nil).
		Times(1)

	// Mock GetByID for each domain
	mockDomainPort.EXPECT().
		GetByID(gomock.Any(), domainID1).
		Return(domainsBatch1[0], nil).
		Times(1)

	mockDomainPort.EXPECT().
		GetByID(gomock.Any(), domainID2).
		Return(domainsBatch1[1], nil).
		Times(1)

	// Mock FetchRobotsTxt for each domain
	fetchedRobotsTxt1 := &domain.RobotsTxt{
		URL:           "https://example.com/robots.txt",
		Content:       "User-agent: *\nDisallow: /admin/",
		FetchedAt:     time.Now(),
		StatusCode:    200,
		CrawlDelay:    5,
		DisallowPaths: []string{"/admin/"},
	}

	fetchedRobotsTxt2 := &domain.RobotsTxt{
		URL:           "https://test.com/robots.txt",
		Content:       "User-agent: *\nAllow: /",
		FetchedAt:     time.Now(),
		StatusCode:    200,
		CrawlDelay:    0,
		DisallowPaths: []string{},
	}

	mockRobotsTxtPort.EXPECT().
		FetchRobotsTxt(gomock.Any(), "example.com", "https").
		Return(fetchedRobotsTxt1, nil).
		Times(1)

	mockRobotsTxtPort.EXPECT().
		FetchRobotsTxt(gomock.Any(), "test.com", "https").
		Return(fetchedRobotsTxt2, nil).
		Times(1)

	// Mock Save for each domain
	mockDomainPort.EXPECT().
		Save(gomock.Any(), gomock.Any()).
		Return(nil).
		Times(2)

	ctx := context.Background()
	err := usecase.RefreshAllRobotsTxt(ctx)

	require.NoError(t, err)
}

func TestScrapingDomainUsecase_RefreshAllRobotsTxt_NoRobotsTxtPort(t *testing.T) {
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	mockDomainPort := mocks.NewMockScrapingDomainPort(ctrl)
	usecase := NewScrapingDomainUsecase(mockDomainPort) // Without robots.txt port

	ctx := context.Background()
	err := usecase.RefreshAllRobotsTxt(ctx)

	require.Error(t, err)
	assert.Contains(t, err.Error(), "robots.txt port not available")
}

func TestScrapingDomainUsecase_RefreshAllRobotsTxt_PartialFailure(t *testing.T) {
	// Initialize logger for tests
	logger.InitLogger()

	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	mockDomainPort := mocks.NewMockScrapingDomainPort(ctrl)
	mockRobotsTxtPort := mocks.NewMockRobotsTxtFetcherPort(ctrl)
	usecase := NewScrapingDomainUsecaseWithRobotsTxt(mockDomainPort, mockRobotsTxtPort)

	domainID1 := uuid.New()
	domainID2 := uuid.New()

	domainsBatch1 := []*domain.ScrapingDomain{
		{
			ID:                  domainID1,
			Domain:              "example.com",
			Scheme:              "https",
			AllowFetchBody:      true,
			AllowMLTraining:     true,
			AllowCacheDays:      7,
			ForceRespectRobots:  true,
			RobotsDisallowPaths: []string{},
			CreatedAt:           time.Now(),
			UpdatedAt:           time.Now(),
		},
		{
			ID:                  domainID2,
			Domain:              "test.com",
			Scheme:              "https",
			AllowFetchBody:      true,
			AllowMLTraining:     true,
			AllowCacheDays:      7,
			ForceRespectRobots:  true,
			RobotsDisallowPaths: []string{},
			CreatedAt:           time.Now(),
			UpdatedAt:           time.Now(),
		},
	}

	// Mock List call - only one call since len(domainsBatch1) < batchSize (2 < 50)
	mockDomainPort.EXPECT().
		List(gomock.Any(), 0, 50).
		Return(domainsBatch1, nil).
		Times(1)

	// First domain succeeds
	mockDomainPort.EXPECT().
		GetByID(gomock.Any(), domainID1).
		Return(domainsBatch1[0], nil).
		Times(1)

	fetchedRobotsTxt1 := &domain.RobotsTxt{
		URL:           "https://example.com/robots.txt",
		Content:       "User-agent: *\nDisallow: /admin/",
		FetchedAt:     time.Now(),
		StatusCode:    200,
		CrawlDelay:    5,
		DisallowPaths: []string{"/admin/"},
	}

	mockRobotsTxtPort.EXPECT().
		FetchRobotsTxt(gomock.Any(), "example.com", "https").
		Return(fetchedRobotsTxt1, nil).
		Times(1)

	mockDomainPort.EXPECT().
		Save(gomock.Any(), gomock.Any()).
		Return(nil).
		Times(1)

	// Second domain fails
	mockDomainPort.EXPECT().
		GetByID(gomock.Any(), domainID2).
		Return(domainsBatch1[1], nil).
		Times(1)

	mockRobotsTxtPort.EXPECT().
		FetchRobotsTxt(gomock.Any(), "test.com", "https").
		Return(nil, fmt.Errorf("network error")).
		Times(1)

	ctx := context.Background()
	err := usecase.RefreshAllRobotsTxt(ctx)

	// Should not return error if at least one domain succeeded
	require.NoError(t, err)
}

func TestScrapingDomainUsecase_RefreshRobotsTxt_ServerErrorKeepsStoredRules(t *testing.T) {
	readAt := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	tests := map[string]struct {
		status    int
		wantRules []string
		wantDelay int
	}{
		"503 is unreachable": {status: http.StatusServiceUnavailable, wantRules: []string{"/private/"}, wantDelay: 20},
		"404 is no file":     {status: http.StatusNotFound, wantRules: []string{}, wantDelay: 0},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			ctrl := gomock.NewController(t)
			domainPort := mocks.NewMockScrapingDomainPort(ctrl)
			robotsPort := mocks.NewMockRobotsTxtFetcherPort(ctrl)
			content, delay, readStatus, fetchedAt := "User-agent: *\nDisallow: /private/", 20, http.StatusOK, readAt
			stored := &domain.ScrapingDomain{
				ID: uuid.New(), Domain: "example.com", Scheme: "https",
				RobotsTxtContent: &content, RobotsTxtFetchedAt: &fetchedAt, RobotsTxtLastStatus: &readStatus,
				RobotsCrawlDelaySec: &delay, RobotsDisallowPaths: []string{"/private/"},
			}
			domainPort.EXPECT().GetByID(gomock.Any(), stored.ID).Return(stored, nil)
			robotsPort.EXPECT().FetchRobotsTxt(gomock.Any(), "example.com", "https").
				Return(&domain.RobotsTxt{Content: "error page", StatusCode: tt.status, DisallowPaths: []string{}}, nil)
			var saved domain.ScrapingDomain
			domainPort.EXPECT().Save(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, sd *domain.ScrapingDomain) error {
				saved = *sd
				return nil
			})

			require.NoError(t, NewScrapingDomainUsecaseWithRobotsTxt(domainPort, robotsPort).RefreshRobotsTxt(t.Context(), stored.ID))

			assert.Equal(t, tt.wantRules, saved.RobotsDisallowPaths)
			assert.Equal(t, tt.wantDelay, *saved.RobotsCrawlDelaySec)
			assert.Equal(t, tt.status, *saved.RobotsTxtLastStatus)
			assert.Equal(t, tt.status == http.StatusServiceUnavailable, saved.RobotsTxtFetchedAt.Equal(readAt), "fetched_at tells how old the rules are")
		})
	}
}

// refreshTwo refreshes two domains and returns what was logged; the first one succeeds, the second one ends in fetchErr or saveErr.
func refreshTwo(t *testing.T, ctx context.Context, fetchSecond func() error, saveErr error) (string, error) {
	t.Helper()
	var logged bytes.Buffer
	previous := logger.Logger
	logger.Logger = slog.New(slog.NewTextHandler(&logged, nil))
	t.Cleanup(func() { logger.Logger = previous })

	ctrl := gomock.NewController(t)
	domainPort := mocks.NewMockScrapingDomainPort(ctrl)
	robotsPort := mocks.NewMockRobotsTxtFetcherPort(ctrl)
	good := &domain.ScrapingDomain{ID: uuid.New(), Domain: "good.example.com", Scheme: "https"}
	bad := &domain.ScrapingDomain{ID: uuid.New(), Domain: "bad.example.com", Scheme: "https"}
	read := &domain.RobotsTxt{StatusCode: http.StatusOK, DisallowPaths: []string{}}
	domainPort.EXPECT().List(gomock.Any(), 0, 50).Return([]*domain.ScrapingDomain{good, bad}, nil)
	domainPort.EXPECT().GetByID(gomock.Any(), good.ID).Return(good, nil)
	domainPort.EXPECT().GetByID(gomock.Any(), bad.ID).Return(bad, nil)
	robotsPort.EXPECT().FetchRobotsTxt(gomock.Any(), good.Domain, "https").Return(read, nil)
	robotsPort.EXPECT().FetchRobotsTxt(gomock.Any(), bad.Domain, "https").
		DoAndReturn(func(context.Context, string, string) (*domain.RobotsTxt, error) { return read, fetchSecond() })
	domainPort.EXPECT().Save(gomock.Any(), good).Return(nil)
	domainPort.EXPECT().Save(gomock.Any(), bad).Return(saveErr).MaxTimes(1)

	err := NewScrapingDomainUsecaseWithRobotsTxt(domainPort, robotsPort).RefreshAllRobotsTxt(ctx)
	return logged.String(), err
}

func TestScrapingDomainUsecase_RefreshAllRobotsTxt_OnlyOurOwnFailuresAreErrors(t *testing.T) {
	noSuchName := &domain.UpstreamFetchError{URL: "https://bad.example.com/robots.txt", Cause: errors.New("no such host")}

	logged, err := refreshTwo(t, t.Context(), func() error { return noSuchName }, nil)
	require.NoError(t, err)
	assert.Contains(t, logged, "level=WARN")
	assert.Contains(t, logged, "bad.example.com")
	assert.NotContains(t, logged, "level=ERROR", "a site that does not answer is not a fault of ours")

	logged, err = refreshTwo(t, t.Context(), func() error { return nil }, errors.New("data-hub refused the row"))
	require.NoError(t, err)
	assert.Contains(t, logged, "level=ERROR")
}

func TestScrapingDomainUsecase_RefreshAllRobotsTxt_RunningOutOfTimeIsNotSuccess(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	_, err := refreshTwo(t, ctx, func() error { cancel(); return ctx.Err() }, nil)

	require.ErrorIs(t, err, context.Canceled)
}

func TestScrapingDomainUsecase_EnsureDomainsFromFeedLinks_NoRepository(t *testing.T) {
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	mockDomainPort := mocks.NewMockScrapingDomainPort(ctrl)
	mockRobotsTxtPort := mocks.NewMockRobotsTxtFetcherPort(ctrl)
	usecase := NewScrapingDomainUsecaseWithRobotsTxt(mockDomainPort, mockRobotsTxtPort) // Without feed link domain port

	ctx := context.Background()
	err := usecase.EnsureDomainsFromFeedLinks(ctx)

	require.Error(t, err)
	assert.Contains(t, err.Error(), "feedLinkDomainPort not available")
}

type recordingFeedLinkDomainPort struct {
	domains       []domain.FeedLinkDomain
	includeRecent []bool
}

func (r *recordingFeedLinkDomainPort) ListFeedLinkDomains(_ context.Context, includeRecentContent bool) ([]domain.FeedLinkDomain, error) {
	r.includeRecent = append(r.includeRecent, includeRecentContent)
	return r.domains, nil
}

func TestScrapingDomainUsecase_EnsureDomainsFromFeedLinks_SetsDefaultAIUse(t *testing.T) {
	logger.InitLogger()
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	mockDomainPort := mocks.NewMockScrapingDomainPort(ctrl)
	feedLinkPort := &recordingFeedLinkDomainPort{
		domains: []domain.FeedLinkDomain{{Domain: "example.com", Scheme: "https"}},
	}
	uc := NewScrapingDomainUsecaseWithFeedLinkDomain(mockDomainPort, nil, feedLinkPort)

	mockDomainPort.EXPECT().GetByDomain(gomock.Any(), "example.com").Return(nil, nil)
	var saved *domain.ScrapingDomain
	mockDomainPort.EXPECT().Save(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, sd *domain.ScrapingDomain) error {
		saved = sd
		return nil
	})

	require.NoError(t, uc.EnsureDomainsFromFeedLinks(t.Context()))
	require.NotNil(t, saved)
	assert.Equal(t, domain.AIUseFollowSite, saved.AIUse)
	assert.Equal(t, []bool{true}, feedLinkPort.includeRecent)
}

// Helper function
func boolPtr(b bool) *bool {
	return &b
}

func TestRefreshAllRobotsTxt_ReadsTheOldestFirst(t *testing.T) {
	logger.InitLogger()
	ctrl := gomock.NewController(t)
	domainPort := mocks.NewMockScrapingDomainPort(ctrl)
	robotsPort := mocks.NewMockRobotsTxtFetcherPort(ctrl)

	now := time.Now()
	older := now.Add(-48 * time.Hour)
	site := func(name string, fetchedAt *time.Time) *domain.ScrapingDomain {
		return &domain.ScrapingDomain{ID: uuid.New(), Domain: name, Scheme: "https", RobotsTxtFetchedAt: fetchedAt}
	}
	sites := []*domain.ScrapingDomain{site("a.example", &now), site("b.example", &older), site("c.example", nil)}
	byID := map[uuid.UUID]*domain.ScrapingDomain{}
	for _, s := range sites {
		byID[s.ID] = s
	}
	domainPort.EXPECT().List(gomock.Any(), 0, 50).Return(sites, nil)
	domainPort.EXPECT().GetByID(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, id uuid.UUID) (*domain.ScrapingDomain, error) {
		return byID[id], nil
	}).Times(3)
	domainPort.EXPECT().Save(gomock.Any(), gomock.Any()).Return(nil).Times(3)

	var order []string
	robotsPort.EXPECT().FetchRobotsTxt(gomock.Any(), gomock.Any(), "https").DoAndReturn(func(_ context.Context, host, _ string) (*domain.RobotsTxt, error) {
		order = append(order, host)
		return &domain.RobotsTxt{StatusCode: 200}, nil
	}).Times(3)

	if err := NewScrapingDomainUsecaseWithRobotsTxt(domainPort, robotsPort).RefreshAllRobotsTxt(t.Context()); err != nil {
		t.Fatal(err)
	}
	if want := []string{"c.example", "b.example", "a.example"}; !slices.Equal(order, want) {
		t.Fatalf("read order = %v, want %v", order, want)
	}
}
