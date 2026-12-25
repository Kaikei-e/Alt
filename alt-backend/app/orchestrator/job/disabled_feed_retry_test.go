package job

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"alt/domain"
	"alt/orchestrator/driver/models"
	"alt/utils/logger"
	"alt/utils/rate_limiter"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	activePath   = "/active.xml"
	disabledPath = "/disabled.xml"
)

// publisher answers each path with a canned response and records what it was asked for.
type publisher struct {
	*httptest.Server
	mu       sync.Mutex
	requests []string
}

type cannedResponse struct {
	status int
	body   string
}

func newPublisher(t *testing.T, responses map[string]cannedResponse) *publisher {
	t.Helper()
	allowLoopbackFeedHost(t)

	p := &publisher{}
	p.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p.mu.Lock()
		p.requests = append(p.requests, r.URL.Path)
		p.mu.Unlock()
		w.WriteHeader(responses[r.URL.Path].status)
		_, _ = io.WriteString(w, responses[r.URL.Path].body)
	}))
	t.Cleanup(p.Close)
	return p
}

func (p *publisher) received() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]string(nil), p.requests...)
}

// feedStore stands in for alt-data-hub. Like the real one, it hands a due link out once.
type feedStore struct {
	active   []string
	due      []string
	claimErr error
	resetErr error

	retryAfter []time.Duration
	registered []string
	failed     []string
	reset      []string
}

func (s *feedStore) FetchRSSFeedURLs(context.Context) ([]domain.FeedLink, error) {
	return feedLinksFor(s.active), nil
}

func (s *feedStore) RegisterMultipleFeeds(_ context.Context, feeds []models.Feed) ([]string, error) {
	for _, f := range feeds {
		s.registered = append(s.registered, f.WebsiteURL)
	}
	return nil, nil
}

func (s *feedStore) RecordFeedLinkFailure(_ context.Context, feedURL, _ string) (*domain.FeedLinkAvailability, bool, error) {
	s.failed = append(s.failed, feedURL)
	return &domain.FeedLinkAvailability{}, false, nil
}

func (s *feedStore) ResetFeedLinkFailures(_ context.Context, feedURL string) error {
	if s.resetErr != nil {
		return s.resetErr
	}
	s.reset = append(s.reset, feedURL)
	return nil
}

func (s *feedStore) ClaimDisabledFeedLinksForRetry(_ context.Context, retryAfter time.Duration) ([]domain.FeedLink, error) {
	s.retryAfter = append(s.retryAfter, retryAfter)
	if s.claimErr != nil {
		return nil, s.claimErr
	}
	links := feedLinksFor(s.due)
	s.due = nil
	return links, nil
}

func feedLinksFor(urls []string) []domain.FeedLink {
	links := make([]domain.FeedLink, 0, len(urls))
	for _, u := range urls {
		links = append(links, domain.FeedLink{ID: uuid.New(), URL: u})
	}
	return links
}

func fastLimiter(slots *recordingSlotStore) *rate_limiter.HostRateLimiter {
	return rate_limiter.NewCoordinatedHostRateLimiter(time.Millisecond, 1, rate_limiter.Coordination{
		Store:     slots,
		Namespace: rate_limiter.NamespaceExternalAPI,
		Owner:     "alt-harvester/test",
	})
}

func captureLogs(t *testing.T) *bytes.Buffer {
	t.Helper()
	logger.InitLogger()
	previous := logger.Logger
	t.Cleanup(func() { logger.Logger = previous })

	var buf bytes.Buffer
	logger.Logger = slog.New(slog.NewJSONHandler(&buf, nil))
	return &buf
}

func logLine(t *testing.T, logs *bytes.Buffer, msg string) map[string]any {
	t.Helper()
	for line := range bytes.Lines(logs.Bytes()) {
		var entry map[string]any
		require.NoError(t, json.Unmarshal(line, &entry))
		if entry["msg"] == msg {
			return entry
		}
	}
	t.Fatalf("no log line %q in:\n%s", msg, logs)
	return nil
}

func TestCollectFeedsJob_DisabledFeedThatAnswersIsActiveAgain(t *testing.T) {
	logs := captureLogs(t)
	site := newPublisher(t, map[string]cannedResponse{
		activePath:   {http.StatusOK, testRSSFeedBody},
		disabledPath: {http.StatusOK, testRSSFeedBody},
	})
	store := &feedStore{active: []string{site.URL + activePath}, due: []string{site.URL + disabledPath}}
	slots := &recordingSlotStore{}

	require.NoError(t, CollectFeedsJob(store, fastLimiter(slots))(context.Background()))

	assert.Equal(t, []string{activePath, disabledPath}, site.received(),
		"the active feed is polled first and once, then the disabled feed gets one request")
	assert.Len(t, slots.recorded(), 2, "both requests take a host slot")
	assert.Equal(t, []string{site.URL + activePath, site.URL + disabledPath}, store.reset)
	assert.Equal(t, []time.Duration{24 * time.Hour}, store.retryAfter)

	logLine(t, logs, "Auto-disabled feed answered and is active again")
	summary := logLine(t, logs, "Auto-disabled feed retry summary")
	assert.EqualValues(t, 1, summary["due"])
	assert.EqualValues(t, 1, summary["reactivated"])
	assert.EqualValues(t, 0, summary["still_disabled"])
}

func TestCollectFeedsJob_DisabledFeedThatStillFailsGetsOneRequestAndStaysDisabled(t *testing.T) {
	tests := []struct {
		name        string
		response    cannedResponse
		wantCounted bool
	}{
		{"403", cannedResponse{status: http.StatusForbidden}, true},
		{"404", cannedResponse{status: http.StatusNotFound}, true},
		{"200 with a page that is not a feed", cannedResponse{http.StatusOK, "<html><body>Just a moment</body></html>"}, true},
		{"429", cannedResponse{status: http.StatusTooManyRequests}, false},
		{"503", cannedResponse{status: http.StatusServiceUnavailable}, false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			logs := captureLogs(t)
			site := newPublisher(t, map[string]cannedResponse{disabledPath: tt.response})
			store := &feedStore{due: []string{site.URL + disabledPath}}

			require.NoError(t, CollectFeedsJob(store, fastLimiter(&recordingSlotStore{}))(context.Background()))

			assert.Equal(t, []string{disabledPath}, site.received())
			assert.Empty(t, store.reset)
			if tt.wantCounted {
				assert.Equal(t, []string{site.URL + disabledPath}, store.failed)
			} else {
				assert.Empty(t, store.failed)
			}

			logLine(t, logs, "Auto-disabled feed is still failing")
			summary := logLine(t, logs, "Auto-disabled feed retry summary")
			assert.EqualValues(t, 0, summary["reactivated"])
			assert.EqualValues(t, 1, summary["still_disabled"])
		})
	}
}

func TestCollectFeedsJob_FeedThatCouldNotBeReactivatedIsNotCountedAsRecovered(t *testing.T) {
	logs := captureLogs(t)
	site := newPublisher(t, map[string]cannedResponse{disabledPath: {http.StatusOK, testRSSFeedBody}})
	store := &feedStore{due: []string{site.URL + disabledPath}, resetErr: errors.New("data hub is restarting")}

	require.NoError(t, CollectFeedsJob(store, fastLimiter(&recordingSlotStore{}))(context.Background()))

	assert.Equal(t, "ERROR", logLine(t, logs, "Auto-disabled feed answered but could not be re-activated")["level"])
	summary := logLine(t, logs, "Auto-disabled feed retry summary")
	assert.EqualValues(t, 0, summary["reactivated"])
	assert.EqualValues(t, 1, summary["still_disabled"])
}

func TestCollectFeedsJob_FailingActiveFeedDoesNotKeepDisabledFeedsDisabled(t *testing.T) {
	captureLogs(t)
	site := newPublisher(t, map[string]cannedResponse{
		activePath:   {status: http.StatusServiceUnavailable},
		disabledPath: {http.StatusOK, testRSSFeedBody},
	})
	store := &feedStore{active: []string{site.URL + activePath}, due: []string{site.URL + disabledPath}}

	err := CollectFeedsJob(store, fastLimiter(&recordingSlotStore{}))(context.Background())

	require.Error(t, err, "the active feed's failure still fails the job")
	assert.Equal(t, []string{site.URL + disabledPath}, store.reset)
}

func TestCollectFeedsJob_FailedClaimIsReportedAfterTheActiveFeedsAreSaved(t *testing.T) {
	captureLogs(t)
	site := newPublisher(t, map[string]cannedResponse{activePath: {http.StatusOK, testRSSFeedBody}})
	store := &feedStore{active: []string{site.URL + activePath}, claimErr: errors.New("permission denied")}

	err := CollectFeedsJob(store, fastLimiter(&recordingSlotStore{}))(context.Background())

	require.ErrorIs(t, err, store.claimErr)
	assert.Equal(t, []string{"https://example.com/1"}, store.registered)
}
