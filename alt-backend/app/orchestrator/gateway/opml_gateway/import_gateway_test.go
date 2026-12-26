package opml_gateway

import (
	"alt/domain"
	"alt/utils/logger"
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The previous tests here asserted that a nil *AltDBRepository produced
// "database connection not available". With the bulk registration served by
// alt-data-hub there is no repository to be nil, and the behaviour worth
// pinning is what this gateway still owns: the SSRF check, the tracking
// parameter strip, batch-level dedupe, and forwarding the signed-in reader.

type bulkStoreStub struct {
	gotURLs []string
	gotUser *domain.UserContext
	calls   int
	result  *domain.OPMLImportResult
}

func (s *bulkStoreStub) RegisterFeedLinkBulk(ctx context.Context, urls []string) (*domain.OPMLImportResult, error) {
	s.calls++
	s.gotURLs = urls
	if u, err := domain.GetUserFromContext(ctx); err == nil {
		s.gotUser = u
	}
	if s.result != nil {
		return s.result, nil
	}
	return &domain.OPMLImportResult{Total: len(urls), Imported: len(urls)}, nil
}

func authedImportContext(userID uuid.UUID) context.Context {
	return domain.SetUserContext(context.Background(), &domain.UserContext{
		UserID:    userID,
		Email:     "reader@example.com",
		Role:      domain.UserRoleUser,
		TenantID:  userID,
		ExpiresAt: time.Now().Add(time.Hour),
	})
}

func TestImportGateway_RejectsEmptyURLBeforeTheDataPlane(t *testing.T) {
	logger.InitLogger()
	store := &bulkStoreStub{}
	gateway := NewImportGateway(store)

	result, err := gateway.RegisterFeedLinkBulk(context.Background(), []string{""})

	require.NoError(t, err)
	assert.Equal(t, 1, result.Failed)
	assert.Empty(t, store.gotURLs, "an empty outline must never reach the data plane")
	assert.Zero(t, store.calls)
}

// Two URLs differing only in tracking parameters are one subscription. The
// strip happens here — it is a pure function over the string (ADR-000954 D4) —
// and the dedupe is only possible after it, which is why both stay on this
// side rather than being pushed into the batch procedure.
func TestImportGateway_DedupesAfterStrippingTrackingParams(t *testing.T) {
	logger.InitLogger()
	t.Setenv("FEED_ALLOWED_HOSTS", "example.com")
	store := &bulkStoreStub{}
	gateway := NewImportGateway(store)

	result, err := gateway.RegisterFeedLinkBulk(authedImportContext(uuid.New()), []string{
		"https://example.com/feed?utm_source=rss",
		"https://example.com/feed?utm_source=chatgpt",
	})

	require.NoError(t, err)
	assert.Equal(t, 2, result.Total, "Total counts the outlines the user submitted")
	require.Len(t, store.gotURLs, 1, "the two UTM variants collapse to one subscription")
	assert.Equal(t, 1, result.Skipped, "the collapsed duplicate is reported as skipped, not imported")
	assert.Equal(t, 1, store.calls)
}

// The provider's counts are merged into the ones this gateway produced rather
// than replacing them: outlines rejected here never reach the data plane, so
// its response knows nothing about them.
func TestImportGateway_MergesProviderCountsWithLocalRejections(t *testing.T) {
	logger.InitLogger()
	t.Setenv("FEED_ALLOWED_HOSTS", "example.com")
	userID := uuid.MustParse("11111111-1111-4111-8111-111111111111")
	store := &bulkStoreStub{result: &domain.OPMLImportResult{
		Imported:   1,
		Skipped:    1,
		Failed:     1,
		FailedURLs: []string{"https://example.com/c.xml"},
	}}
	gateway := NewImportGateway(store)

	result, err := gateway.RegisterFeedLinkBulk(authedImportContext(userID), []string{
		"",
		"https://example.com/a.xml",
		"https://example.com/b.xml",
		"https://example.com/c.xml",
	})

	require.NoError(t, err)
	assert.Equal(t, 4, result.Total)
	assert.Equal(t, 1, result.Imported)
	assert.Equal(t, 1, result.Skipped)
	assert.Equal(t, 2, result.Failed, "one rejected locally plus one rejected by the provider")
	assert.Contains(t, result.FailedURLs, "https://example.com/c.xml")
	assert.Equal(t, 1, store.calls)
	require.NotNil(t, store.gotUser)
	assert.Equal(t, userID, store.gotUser.UserID)
}

func TestNewImportGateway_RefusesNilStore(t *testing.T) {
	assert.Panics(t, func() { NewImportGateway(nil) })
}

func TestImportGateway_RejectsDisallowedURLsAndContinues(t *testing.T) {
	logger.InitLogger()
	t.Setenv("FEED_ALLOWED_HOSTS", "example.com")

	store := &bulkStoreStub{}
	gateway := NewImportGateway(store)

	urls := []string{
		"http://10.0.0.1/feed.xml",              // private IP
		"http://user:pass@example.com/feed.xml", // userinfo
		"http://untrusted.test:8080/feed.xml",   // disallowed port
		"https://example.com/valid.xml",         // valid
	}

	result, err := gateway.RegisterFeedLinkBulk(authedImportContext(uuid.New()), urls)
	require.NoError(t, err)

	assert.Equal(t, 4, result.Total)
	assert.Equal(t, 1, result.Imported)
	assert.Equal(t, 0, result.Skipped, "policy rejections are failed not skipped")
	assert.Equal(t, 3, result.Failed, "3 disallowed entries should fail with FailedURLs populated")
	assert.ElementsMatch(t, []string{
		"http://10.0.0.1/feed.xml",
		"http://user:pass@example.com/feed.xml",
		"http://untrusted.test:8080/feed.xml",
	}, result.FailedURLs)
	require.Len(t, store.gotURLs, 1, "only valid URL must reach the store")
	assert.Equal(t, "https://example.com/valid.xml", store.gotURLs[0])
	assert.Equal(t, 1, store.calls)
}

func TestFilterAndSanitizeImportURLs(t *testing.T) {
	t.Setenv("FEED_ALLOWED_HOSTS", "example.com")
	urls := []string{
		"  ",
		"https://example.com/feed?utm_source=test",
		"https://example.com/feed?utm_medium=email",
	}

	accepted, result := filterAndSanitizeImportURLs(context.Background(), urls)
	assert.Equal(t, 3, result.Total)
	assert.Equal(t, 1, result.Failed)
	assert.Equal(t, 1, result.Skipped)
	require.Len(t, accepted, 1)
	assert.Equal(t, "https://example.com/feed", accepted[0])
}

func TestMergeImportResults(t *testing.T) {
	initial := &domain.OPMLImportResult{
		Total:      3,
		Failed:     1,
		Skipped:    1,
		FailedURLs: []string{"bad"},
	}
	registered := &domain.OPMLImportResult{
		Imported:   1,
		Skipped:    0,
		Failed:     0,
		FailedURLs: nil,
	}

	merged := mergeImportResults(initial, registered)
	assert.Equal(t, 3, merged.Total)
	assert.Equal(t, 1, merged.Imported)
	assert.Equal(t, 1, merged.Failed)
	assert.Equal(t, 1, merged.Skipped)
	assert.Equal(t, []string{"bad"}, merged.FailedURLs)
}

func TestImportGateway_RequiresUserContextForAcceptedURLs(t *testing.T) {
	logger.InitLogger()
	t.Setenv("FEED_ALLOWED_HOSTS", "example.com")
	store := &bulkStoreStub{}
	gateway := NewImportGateway(store)

	_, err := gateway.RegisterFeedLinkBulk(context.Background(), []string{"https://example.com/feed.xml"})
	require.Error(t, err)
	assert.Empty(t, store.gotURLs)
	assert.Zero(t, store.calls)
}

func TestFillMissingExportTitles(t *testing.T) {
	links := []*domain.FeedLinkForExport{
		{URL: "https://example.com/rss", Title: ""},
		{URL: "https://example.org/rss", Title: "Custom Title"},
		{URL: "not-a-url", Title: ""},
	}

	res := fillMissingExportTitles(links)
	assert.Equal(t, "example.com", res[0].Title)
	assert.Equal(t, "Custom Title", res[1].Title)
	assert.Empty(t, res[2].Title)
}
