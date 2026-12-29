package rss

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"net"
	"net/url"
	"testing"

	"alt/di"
	"alt/domain"
	rssv2 "alt/gen/proto/alt/rss/v2"
	"alt/orchestrator/gateway/validate_fetch_rss_gateway"
	"alt/orchestrator/port/register_feed_port"
	"alt/orchestrator/usecase/register_feed_usecase"
	"alt/utils/logger"
	"alt/utils/security"

	"connectrpc.com/connect"
	"github.com/mmcdole/gofeed"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type failingFetcher struct{ err error }

func (f failingFetcher) FetchRSSFeed(context.Context, string) (*gofeed.Feed, error) {
	return nil, f.err
}

type unreachedStore struct{ t *testing.T }

func (s unreachedStore) RegisterFeedLink(context.Context, string) error {
	s.t.Fatal("a feed that could not be fetched must not be registered")
	return nil
}

func (s unreachedStore) RegisterFeeds(context.Context, []*domain.FeedItem) ([]register_feed_port.RegisterFeedResult, error) {
	s.t.Fatal("a feed that could not be fetched must not be registered")
	return nil, nil
}

type brokenStore struct{}

func (brokenStore) RegisterFeedLink(context.Context, string) error {
	return errors.New("dial 10.0.0.1: refused")
}

type emptyFeedFetcher struct{}

func (emptyFeedFetcher) FetchRSSFeed(context.Context, string) (*gofeed.Feed, error) {
	return &gofeed.Feed{}, nil
}

func malformedFeed(t *testing.T) error {
	t.Helper()
	_, err := gofeed.NewParser().ParseString(`<rss version="2.0"><channel><title>cut`)
	require.Error(t, err)
	return err
}

func registerWith(t *testing.T, fetchErr error, feedURL string) *connect.Error {
	t.Helper()
	logger.InitLogger()
	t.Setenv("FEED_ALLOWED_HOSTS", "example.com")

	uc := register_feed_usecase.NewRegisterFeedsUsecase(
		validate_fetch_rss_gateway.NewValidateAndFetchRSSGatewayWithFetcher(failingFetcher{fetchErr}),
		unreachedStore{t}, unreachedStore{t},
		&register_feed_usecase.RegisterFeedsOpts{URLValidator: security.NewURLSecurityValidator()})
	h := newTestHandler(t, &di.ApplicationComponents{RegisterFeedsUsecase: uc})

	_, err := h.RegisterRSSFeed(createAuthContext(), connect.NewRequest(&rssv2.RegisterRSSFeedRequest{Url: feedURL}))
	require.Error(t, err)
	var connectErr *connect.Error
	require.ErrorAs(t, err, &connectErr)
	return connectErr
}

func TestRegisterRSSFeed_TellsTheReaderWhyItFailed(t *testing.T) {
	const feedURL = "https://example.com/feed.xml"
	tests := []struct {
		name     string
		fetchErr error
		code     connect.Code
		scope    string
		message  string
	}{
		{"not found", gofeed.HTTPError{StatusCode: 404, Status: "404 Not Found"}, connect.CodeNotFound, "host", "No feed was found at this URL (404)."},
		{"gone", gofeed.HTTPError{StatusCode: 410, Status: "410 Gone"}, connect.CodeNotFound, "host", "No feed was found at this URL (410)."},
		{"refused", gofeed.HTTPError{StatusCode: 403, Status: "403 Forbidden"}, connect.CodePermissionDenied, "host", "The site refused access to this feed (403)."},
		{"limited by the site", gofeed.HTTPError{StatusCode: 429, Status: "429"}, connect.CodeResourceExhausted, "host", "The site is limiting requests (429). Please try again later."},
		{"site error", gofeed.HTTPError{StatusCode: 502, Status: "502 Bad Gateway"}, connect.CodeUnavailable, "host", "The site answered with an error (502). Please try again later."},
		{"not a feed", gofeed.ErrFeedTypeNotDetected, connect.CodeInvalidArgument, "", "No RSS or Atom feed was found at this URL."},
		{"broken feed", malformedFeed(t), connect.CodeInvalidArgument, "", "No RSS or Atom feed was found at this URL."},
		{"oversized feed", gofeed.ErrResponseTooLarge, connect.CodeInvalidArgument, "", "This feed is too large to read."},
		{"redirect to a private address", &url.Error{Op: "Get", URL: feedURL, Err: &security.ValidationError{Type: "PRIVATE_IP_BLOCKED"}}, connect.CodeInvalidArgument, "", "This URL leads to an address Alt does not visit."},
		{"no answer in time", &url.Error{Op: "Get", URL: feedURL, Err: context.DeadlineExceeded}, connect.CodeUnavailable, "host", "The site could not be reached. Check the URL, or try again later."},
		{"unknown host", &net.DNSError{Err: "no such host", Name: "example.com", IsNotFound: true}, connect.CodeUnavailable, "host", "The site could not be reached. Check the URL, or try again later."},
		{"connection refused", &net.OpError{Op: "dial", Err: errors.New("connection refused")}, connect.CodeUnavailable, "host", "The site could not be reached. Check the URL, or try again later."},
		{"certificate", &url.Error{Op: "Get", URL: feedURL, Err: &tls.CertificateVerificationError{Err: x509.UnknownAuthorityError{}}}, connect.CodeFailedPrecondition, "host", "The site's certificate is not valid."},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := registerWith(t, tt.fetchErr, feedURL)
			assert.Equal(t, tt.code, err.Code())
			assert.Equal(t, tt.message, err.Message())
			assert.Equal(t, tt.scope, err.Meta().Get("X-Alt-Failure-Scope"))
		})
	}
}

// The fetch decides whether a URL is a feed, so the shape of the URL must not.
func TestRegisterRSSFeed_AsksTheSiteWhateverTheURLLooksLike(t *testing.T) {
	for _, feedURL := range []string{
		"https://example.com/project/releases.atom",
		"https://example.com/?feed=rss2",
		"https://example.com/index.rdf",
		"https://example.com/newest?points=100",
	} {
		err := registerWith(t, gofeed.ErrFeedTypeNotDetected, feedURL)
		assert.Equal(t, "No RSS or Atom feed was found at this URL.", err.Message(), feedURL)
	}
}

func TestRegisterRSSFeed_AFailureOfOurOwnStaysInternal(t *testing.T) {
	logger.InitLogger()
	t.Setenv("FEED_ALLOWED_HOSTS", "example.com")
	uc := register_feed_usecase.NewRegisterFeedsUsecase(
		validate_fetch_rss_gateway.NewValidateAndFetchRSSGatewayWithFetcher(emptyFeedFetcher{}),
		brokenStore{}, unreachedStore{t},
		&register_feed_usecase.RegisterFeedsOpts{URLValidator: security.NewURLSecurityValidator()})
	h := newTestHandler(t, &di.ApplicationComponents{RegisterFeedsUsecase: uc})

	_, err := h.RegisterRSSFeed(createAuthContext(), connect.NewRequest(&rssv2.RegisterRSSFeedRequest{Url: "https://example.com/feed.xml"}))

	require.Equal(t, connect.CodeInternal, connect.CodeOf(err))
	assert.NotContains(t, err.Error(), "10.0.0.1")
}

func TestRegisterRSSFeed_UnresolvableHostIsNotCalledPrivateOnly(t *testing.T) {
	t.Setenv("FEED_ALLOWED_HOSTS", "")
	h := newTestHandler(t, &di.ApplicationComponents{})
	_, err := h.RegisterRSSFeed(createAuthContext(), connect.NewRequest(&rssv2.RegisterRSSFeedRequest{Url: "https://no-such-host.invalid/feed"}))
	require.Equal(t, connect.CodeInvalidArgument, connect.CodeOf(err))
	require.ErrorContains(t, err, "could not be found")
}
