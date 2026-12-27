package register_feed_usecase

import (
	"alt/domain"
	"alt/mocks"
	register_feed_port "alt/orchestrator/port/register_feed_port"
	"alt/orchestrator/usecase/testutil"
	"alt/shared/port/event_publisher_port"
	"alt/utils/logger"
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"
)

// helper: build a ParsedFeed from mock feed items
func mockParsedFeed(feedLink string, items []*domain.FeedItem) *domain.ParsedFeed {
	return &domain.ParsedFeed{
		FeedLink: feedLink,
		Items:    items,
	}
}

func mockRegisterFeedResults(ids ...string) []register_feed_port.RegisterFeedResult {
	results := make([]register_feed_port.RegisterFeedResult, 0, len(ids))
	for _, id := range ids {
		results = append(results, register_feed_port.RegisterFeedResult{
			FeedID:  id,
			Created: true,
		})
	}
	return results
}

type stubURLValidator struct {
	err error
}

func (s *stubURLValidator) ValidateRSSURL(rawURL string) error {
	return s.err
}

// TestRegisterFeedPath_HasNoEventPublisherDependency pins the decision that feed
// registration publishes no article events. This path inserts feeds rows; the
// only identifier it can produce is a feeds.id. ArticleCreated / ArticleUpdated
// are published by the internal CreateArticle RPC, at the moment an articles row
// is actually written and a real articles.id exists.
//
// Wiring a publisher back in here would reintroduce the ADR-000953 defect: the
// event would once again carry a feeds.id in a field consumers dereference as an
// article id.
func TestRegisterFeedPath_HasNoEventPublisherDependency(t *testing.T) {
	publisherType := reflect.TypeOf((*event_publisher_port.EventPublisherPort)(nil)).Elem()

	tests := []struct {
		name string
		typ  reflect.Type
	}{
		{name: "RegisterFeedsOpts", typ: reflect.TypeOf(RegisterFeedsOpts{})},
		{name: "RegisterFeedsUsecase", typ: reflect.TypeOf(RegisterFeedsUsecase{})},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for i := range tt.typ.NumField() {
				field := tt.typ.Field(i)
				require.False(t, field.Type.Implements(publisherType),
					"%s.%s wires an event publisher into the feed-registration path, "+
						"which has no articles.id to publish", tt.name, field.Name)
			}
		})
	}
}

func TestRegisterFeedUsecase_Execute(t *testing.T) {
	logger.InitLogger()

	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	mockValidateFetch := mocks.NewMockValidateAndFetchRSSPort(ctrl)
	mockRegisterFeedLinkPort := mocks.NewMockRegisterFeedLinkPort(ctrl)
	mockRegisterFeedsPort := mocks.NewMockRegisterFeedsPort(ctrl)
	mockData := testutil.CreateMockFeedItems()

	tests := []struct {
		name      string
		ctx       context.Context
		link      string
		mockSetup func()
		wantErr   bool
	}{
		{
			name: "successful registration with feeds",
			ctx:  context.Background(),
			link: "https://example.com/rss/news",
			mockSetup: func() {
				pf := mockParsedFeed("https://example.com/rss/news", mockData)
				mockValidateFetch.EXPECT().ValidateAndFetch(gomock.Any(), "https://example.com/rss/news").Return(pf, nil).Times(1)
				mockRegisterFeedLinkPort.EXPECT().RegisterFeedLink(gomock.Any(), "https://example.com/rss/news").Return(nil).Times(1)
				mockRegisterFeedsPort.EXPECT().RegisterFeeds(gomock.Any(), gomock.Any()).Return(mockRegisterFeedResults("id-1", "id-2"), nil).Times(1)
			},
			wantErr: false,
		},
		{
			name: "successful registration with empty feeds",
			ctx:  context.Background(),
			link: "https://example.com/rss/empty",
			mockSetup: func() {
				emptyFeeds := testutil.CreateEmptyFeedItems()
				pf := mockParsedFeed("https://example.com/rss/empty", emptyFeeds)
				mockValidateFetch.EXPECT().ValidateAndFetch(gomock.Any(), "https://example.com/rss/empty").Return(pf, nil).Times(1)
				mockRegisterFeedLinkPort.EXPECT().RegisterFeedLink(gomock.Any(), "https://example.com/rss/empty").Return(nil).Times(1)
				mockRegisterFeedsPort.EXPECT().RegisterFeeds(gomock.Any(), gomock.Any()).Return([]register_feed_port.RegisterFeedResult{}, nil).Times(1)
			},
			wantErr: false,
		},
		{
			name: "error validating and fetching RSS feed",
			ctx:  context.Background(),
			link: "https://example.com/rss/error",
			mockSetup: func() {
				mockValidateFetch.EXPECT().ValidateAndFetch(gomock.Any(), "https://example.com/rss/error").Return(nil, testutil.ErrMockNetwork).Times(1)
				// Should not call other methods if validate+fetch fails
			},
			wantErr: true,
		},
		{
			name: "error registering feed link in DB",
			ctx:  context.Background(),
			link: "https://example.com/rss/db-error",
			mockSetup: func() {
				pf := mockParsedFeed("https://example.com/rss/db-error", mockData)
				mockValidateFetch.EXPECT().ValidateAndFetch(gomock.Any(), "https://example.com/rss/db-error").Return(pf, nil).Times(1)
				mockRegisterFeedLinkPort.EXPECT().RegisterFeedLink(gomock.Any(), "https://example.com/rss/db-error").Return(testutil.ErrMockDatabase).Times(1)
				// Should not call register feeds if feed link registration fails
			},
			wantErr: true,
		},
		{
			name: "error registering feeds",
			ctx:  context.Background(),
			link: "https://example.com/rss/register-error",
			mockSetup: func() {
				pf := mockParsedFeed("https://example.com/rss/register-error", mockData)
				mockValidateFetch.EXPECT().ValidateAndFetch(gomock.Any(), "https://example.com/rss/register-error").Return(pf, nil).Times(1)
				mockRegisterFeedLinkPort.EXPECT().RegisterFeedLink(gomock.Any(), "https://example.com/rss/register-error").Return(nil).Times(1)
				mockRegisterFeedsPort.EXPECT().RegisterFeeds(gomock.Any(), gomock.Any()).Return(nil, testutil.ErrMockDatabase).Times(1)
			},
			wantErr: true,
		},
		{
			name: "context cancellation",
			ctx:  testutil.CreateCancelledContext(),
			link: "https://example.com/rss/cancelled",
			mockSetup: func() {
				mockValidateFetch.EXPECT().ValidateAndFetch(gomock.Any(), "https://example.com/rss/cancelled").Return(nil, context.Canceled).Times(1)
			},
			wantErr: true,
		},
		{
			name: "invalid URL format",
			ctx:  context.Background(),
			link: "not-a-valid-url",
			mockSetup: func() {
				mockValidateFetch.EXPECT().ValidateAndFetch(gomock.Any(), "not-a-valid-url").Return(nil, testutil.ErrMockValidation).Times(1)
			},
			wantErr: true,
		},
		{
			name: "empty URL",
			ctx:  context.Background(),
			link: "",
			mockSetup: func() {
				mockValidateFetch.EXPECT().ValidateAndFetch(gomock.Any(), "").Return(nil, testutil.ErrMockValidation).Times(1)
			},
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tt.mockSetup()
			r := NewRegisterFeedsUsecase(mockValidateFetch, mockRegisterFeedLinkPort, mockRegisterFeedsPort, &RegisterFeedsOpts{
				URLValidator: &stubURLValidator{},
			})
			err := r.Execute(tt.ctx, tt.link)
			if (err != nil) != tt.wantErr {
				t.Errorf("RegisterFeedUsecase.Execute() error = %v, wantErr %v", err, tt.wantErr)
			}
		})
	}
}

// Test that ParsedFeed.FeedLink (not the input URL) is used for DB registration
func TestRegisterFeedUsecase_UsesResolvedFeedLink(t *testing.T) {
	logger.InitLogger()

	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	mockValidateFetch := mocks.NewMockValidateAndFetchRSSPort(ctrl)
	mockRegisterFeedLinkPort := mocks.NewMockRegisterFeedLinkPort(ctrl)
	mockRegisterFeedsPort := mocks.NewMockRegisterFeedsPort(ctrl)

	// The feed's own FeedLink differs from the input URL
	pf := mockParsedFeed("https://example.com/feed.xml", testutil.CreateMockFeedItems())
	mockValidateFetch.EXPECT().ValidateAndFetch(gomock.Any(), "https://example.com/rss").Return(pf, nil).Times(1)
	// DB registration should use the resolved FeedLink, not the input URL
	mockRegisterFeedLinkPort.EXPECT().RegisterFeedLink(gomock.Any(), "https://example.com/feed.xml").Return(nil).Times(1)
	mockRegisterFeedsPort.EXPECT().RegisterFeeds(gomock.Any(), gomock.Any()).Return(mockRegisterFeedResults("id-1", "id-2"), nil).Times(1)

	r := NewRegisterFeedsUsecase(mockValidateFetch, mockRegisterFeedLinkPort, mockRegisterFeedsPort, &RegisterFeedsOpts{
		URLValidator: &stubURLValidator{},
	})
	err := r.Execute(context.Background(), "https://example.com/rss")
	if err != nil {
		t.Errorf("Expected no error, got %v", err)
	}
}

func TestRegisterFeedUsecase_SingleFetchOnly(t *testing.T) {
	// Verify that only ONE external fetch occurs (no duplicate fetch)
	logger.InitLogger()

	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	mockValidateFetch := mocks.NewMockValidateAndFetchRSSPort(ctrl)
	mockRegisterFeedLinkPort := mocks.NewMockRegisterFeedLinkPort(ctrl)
	mockRegisterFeedsPort := mocks.NewMockRegisterFeedsPort(ctrl)

	pf := mockParsedFeed("https://example.com/rss", testutil.CreateMockFeedItems())
	// ValidateAndFetch should be called exactly ONCE
	mockValidateFetch.EXPECT().ValidateAndFetch(gomock.Any(), "https://example.com/rss").Return(pf, nil).Times(1)
	mockRegisterFeedLinkPort.EXPECT().RegisterFeedLink(gomock.Any(), gomock.Any()).Return(nil).Times(1)
	mockRegisterFeedsPort.EXPECT().RegisterFeeds(gomock.Any(), gomock.Any()).Return(mockRegisterFeedResults("id-1", "id-2"), nil).Times(1)

	r := NewRegisterFeedsUsecase(mockValidateFetch, mockRegisterFeedLinkPort, mockRegisterFeedsPort, &RegisterFeedsOpts{
		URLValidator: &stubURLValidator{},
	})
	err := r.Execute(context.Background(), "https://example.com/rss")
	if err != nil {
		t.Errorf("Expected no error, got %v", err)
	}
}

func createUserContext(userID uuid.UUID) context.Context {
	user := &domain.UserContext{
		UserID:    userID,
		Email:     "test@example.com",
		Role:      domain.UserRoleUser,
		TenantID:  uuid.New(),
		SessionID: "test-session",
		LoginAt:   time.Now(),
		ExpiresAt: time.Now().Add(1 * time.Hour),
	}
	return domain.SetUserContext(context.Background(), user)
}

func TestRegisterFeedUsecase_AutoSubscribe_Success(t *testing.T) {
	logger.InitLogger()
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	mockValidateFetch := mocks.NewMockValidateAndFetchRSSPort(ctrl)
	mockRegisterFeedLinkPort := mocks.NewMockRegisterFeedLinkPort(ctrl)
	mockRegisterFeedsPort := mocks.NewMockRegisterFeedsPort(ctrl)
	mockSubscriptionPort := mocks.NewMockSubscriptionPort(ctrl)
	mockData := testutil.CreateMockFeedItems()

	feedLinkID := uuid.New()
	feedLinkIDStr := feedLinkID.String()
	userID := uuid.New()
	ctx, cancel := context.WithCancel(createUserContext(userID))
	defer cancel()

	pf := mockParsedFeed("https://example.com/rss/news", mockData)
	mockValidateFetch.EXPECT().ValidateAndFetch(gomock.Any(), "https://example.com/rss/news").Return(pf, nil).Times(1)
	mockRegisterFeedLinkPort.EXPECT().RegisterFeedLink(gomock.Any(), "https://example.com/rss/news").Return(nil).Times(1)
	mockRegisterFeedsPort.EXPECT().RegisterFeeds(gomock.Any(), gomock.Any()).Return(mockRegisterFeedResults("id-1", "id-2"), nil).Times(1)

	subscribed := false
	mockSubscriptionPort.EXPECT().Subscribe(gomock.Any(), userID, feedLinkID).
		DoAndReturn(func(gotCtx context.Context, _ uuid.UUID, _ uuid.UUID) error {
			require.NotNil(t, gotCtx.Done(), "subscribe must inherit caller cancellation")
			subscribed = true
			return nil
		}).Times(1)

	mockResolver := mocks.NewMockFeedLinkIDResolver(ctrl)
	mockResolver.EXPECT().FetchFeedLinkIDByURL(gomock.Any(), "https://example.com/rss/news").Return(&feedLinkIDStr, nil).Times(1)

	r := NewRegisterFeedsUsecase(mockValidateFetch, mockRegisterFeedLinkPort, mockRegisterFeedsPort, &RegisterFeedsOpts{
		FeedLinkIDResolver: mockResolver,
		SubscriptionPort:   mockSubscriptionPort,
		URLValidator:       &stubURLValidator{},
	})

	err := r.Execute(ctx, "https://example.com/rss/news")
	require.NoError(t, err)
	require.True(t, subscribed, "subscribe must complete before Execute returns")
}

func TestRegisterFeedUsecase_AutoSubscribe_NoUserContext(t *testing.T) {
	logger.InitLogger()
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	mockValidateFetch := mocks.NewMockValidateAndFetchRSSPort(ctrl)
	mockRegisterFeedLinkPort := mocks.NewMockRegisterFeedLinkPort(ctrl)
	mockRegisterFeedsPort := mocks.NewMockRegisterFeedsPort(ctrl)
	mockSubscriptionPort := mocks.NewMockSubscriptionPort(ctrl)
	mockData := testutil.CreateMockFeedItems()

	feedLinkID := uuid.New()
	feedLinkIDStr := feedLinkID.String()

	pf := mockParsedFeed("https://example.com/rss/news", mockData)
	mockValidateFetch.EXPECT().ValidateAndFetch(gomock.Any(), "https://example.com/rss/news").Return(pf, nil).Times(1)
	mockRegisterFeedLinkPort.EXPECT().RegisterFeedLink(gomock.Any(), "https://example.com/rss/news").Return(nil).Times(1)
	mockRegisterFeedsPort.EXPECT().RegisterFeeds(gomock.Any(), gomock.Any()).Return(mockRegisterFeedResults("id-1", "id-2"), nil).Times(1)

	mockResolver := mocks.NewMockFeedLinkIDResolver(ctrl)
	mockResolver.EXPECT().FetchFeedLinkIDByURL(gomock.Any(), "https://example.com/rss/news").Return(&feedLinkIDStr, nil).Times(1)

	r := NewRegisterFeedsUsecase(mockValidateFetch, mockRegisterFeedLinkPort, mockRegisterFeedsPort, &RegisterFeedsOpts{
		FeedLinkIDResolver: mockResolver,
		SubscriptionPort:   mockSubscriptionPort,
		URLValidator:       &stubURLValidator{},
	})

	err := r.Execute(context.Background(), "https://example.com/rss/news")
	require.NoError(t, err)
}

func TestRegisterFeedUsecase_AutoSubscribe_SubscribeError(t *testing.T) {
	logger.InitLogger()
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	mockValidateFetch := mocks.NewMockValidateAndFetchRSSPort(ctrl)
	mockRegisterFeedLinkPort := mocks.NewMockRegisterFeedLinkPort(ctrl)
	mockRegisterFeedsPort := mocks.NewMockRegisterFeedsPort(ctrl)
	mockSubscriptionPort := mocks.NewMockSubscriptionPort(ctrl)
	mockData := testutil.CreateMockFeedItems()

	feedLinkID := uuid.New()
	feedLinkIDStr := feedLinkID.String()
	userID := uuid.New()
	ctx := createUserContext(userID)
	subErr := errors.New("subscription error")

	pf := mockParsedFeed("https://example.com/rss/news", mockData)
	mockValidateFetch.EXPECT().ValidateAndFetch(gomock.Any(), "https://example.com/rss/news").Return(pf, nil).Times(1)
	mockRegisterFeedLinkPort.EXPECT().RegisterFeedLink(gomock.Any(), "https://example.com/rss/news").Return(nil).Times(1)
	mockRegisterFeedsPort.EXPECT().RegisterFeeds(gomock.Any(), gomock.Any()).Return(mockRegisterFeedResults("id-1", "id-2"), nil).Times(1)

	called := false
	mockSubscriptionPort.EXPECT().Subscribe(gomock.Any(), userID, feedLinkID).
		DoAndReturn(func(_ context.Context, _ uuid.UUID, _ uuid.UUID) error {
			called = true
			return subErr
		}).Times(1)

	mockResolver := mocks.NewMockFeedLinkIDResolver(ctrl)
	mockResolver.EXPECT().FetchFeedLinkIDByURL(gomock.Any(), "https://example.com/rss/news").Return(&feedLinkIDStr, nil).Times(1)

	r := NewRegisterFeedsUsecase(mockValidateFetch, mockRegisterFeedLinkPort, mockRegisterFeedsPort, &RegisterFeedsOpts{
		FeedLinkIDResolver: mockResolver,
		SubscriptionPort:   mockSubscriptionPort,
		URLValidator:       &stubURLValidator{},
	})

	err := r.Execute(ctx, "https://example.com/rss/news")
	require.True(t, called, "subscribe must run before Execute returns")
	require.Error(t, err)
	require.ErrorContains(t, err, "subscribe")
	require.ErrorIs(t, err, subErr)
}

func TestRegisterFeedUsecase_AutoSubscribe_RetrySucceeds(t *testing.T) {
	logger.InitLogger()
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	mockValidateFetch := mocks.NewMockValidateAndFetchRSSPort(ctrl)
	mockRegisterFeedLinkPort := mocks.NewMockRegisterFeedLinkPort(ctrl)
	mockRegisterFeedsPort := mocks.NewMockRegisterFeedsPort(ctrl)
	mockSubscriptionPort := mocks.NewMockSubscriptionPort(ctrl)
	mockResolver := mocks.NewMockFeedLinkIDResolver(ctrl)
	mockData := testutil.CreateMockFeedItems()

	feedURL := "https://example.com/rss/news"
	feedLinkID := uuid.New()
	feedLinkIDStr := feedLinkID.String()
	userID := uuid.New()
	ctx := createUserContext(userID)
	subErr := errors.New("temporary subscribe failure")

	pf := mockParsedFeed(feedURL, mockData)
	mockValidateFetch.EXPECT().ValidateAndFetch(gomock.Any(), feedURL).Return(pf, nil).Times(2)
	mockRegisterFeedLinkPort.EXPECT().RegisterFeedLink(gomock.Any(), feedURL).Return(nil).Times(2)
	mockResolver.EXPECT().FetchFeedLinkIDByURL(gomock.Any(), feedURL).Return(&feedLinkIDStr, nil).Times(2)
	mockRegisterFeedsPort.EXPECT().RegisterFeeds(gomock.Any(), gomock.Any()).Return(mockRegisterFeedResults("id-1", "id-2"), nil).Times(2)
	gomock.InOrder(
		mockSubscriptionPort.EXPECT().Subscribe(gomock.Any(), userID, feedLinkID).Return(subErr).Times(1),
		mockSubscriptionPort.EXPECT().Subscribe(gomock.Any(), userID, feedLinkID).Return(nil).Times(1),
	)

	r := NewRegisterFeedsUsecase(mockValidateFetch, mockRegisterFeedLinkPort, mockRegisterFeedsPort, &RegisterFeedsOpts{
		FeedLinkIDResolver: mockResolver,
		SubscriptionPort:   mockSubscriptionPort,
		URLValidator:       &stubURLValidator{},
	})

	err := r.Execute(ctx, feedURL)
	require.ErrorIs(t, err, subErr)

	err = r.Execute(ctx, feedURL)
	require.NoError(t, err)
}

func TestRegisterFeedUsecase_AutoSubscribe_InvalidFeedLinkID(t *testing.T) {
	logger.InitLogger()
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	mockValidateFetch := mocks.NewMockValidateAndFetchRSSPort(ctrl)
	mockRegisterFeedLinkPort := mocks.NewMockRegisterFeedLinkPort(ctrl)
	mockRegisterFeedsPort := mocks.NewMockRegisterFeedsPort(ctrl)
	mockSubscriptionPort := mocks.NewMockSubscriptionPort(ctrl)
	mockResolver := mocks.NewMockFeedLinkIDResolver(ctrl)
	mockData := testutil.CreateMockFeedItems()

	badID := "not-a-uuid"
	userID := uuid.New()
	ctx := createUserContext(userID)

	pf := mockParsedFeed("https://example.com/rss/news", mockData)
	mockValidateFetch.EXPECT().ValidateAndFetch(gomock.Any(), "https://example.com/rss/news").Return(pf, nil).Times(1)
	mockRegisterFeedLinkPort.EXPECT().RegisterFeedLink(gomock.Any(), "https://example.com/rss/news").Return(nil).Times(1)
	mockResolver.EXPECT().FetchFeedLinkIDByURL(gomock.Any(), "https://example.com/rss/news").Return(&badID, nil).Times(1)
	mockRegisterFeedsPort.EXPECT().RegisterFeeds(gomock.Any(), gomock.Any()).Return(mockRegisterFeedResults("id-1", "id-2"), nil).Times(1)

	r := NewRegisterFeedsUsecase(mockValidateFetch, mockRegisterFeedLinkPort, mockRegisterFeedsPort, &RegisterFeedsOpts{
		FeedLinkIDResolver: mockResolver,
		SubscriptionPort:   mockSubscriptionPort,
		URLValidator:       &stubURLValidator{},
	})

	err := r.Execute(ctx, "https://example.com/rss/news")
	require.Error(t, err)
	require.ErrorContains(t, err, "subscribe")
}

func TestRegisterFeedUsecase_FailsWhenFeedLinkIDLookupFails(t *testing.T) {
	logger.InitLogger()
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	mockValidateFetch := mocks.NewMockValidateAndFetchRSSPort(ctrl)
	mockRegisterFeedLinkPort := mocks.NewMockRegisterFeedLinkPort(ctrl)
	mockRegisterFeedsPort := mocks.NewMockRegisterFeedsPort(ctrl)
	mockSubscriptionPort := mocks.NewMockSubscriptionPort(ctrl)
	mockResolver := mocks.NewMockFeedLinkIDResolver(ctrl)
	mockData := testutil.CreateMockFeedItems()

	pf := mockParsedFeed("https://example.com/rss/news", mockData)
	mockValidateFetch.EXPECT().ValidateAndFetch(gomock.Any(), "https://example.com/rss/news").Return(pf, nil).Times(1)
	mockRegisterFeedLinkPort.EXPECT().RegisterFeedLink(gomock.Any(), "https://example.com/rss/news").Return(nil).Times(1)
	mockResolver.EXPECT().FetchFeedLinkIDByURL(gomock.Any(), "https://example.com/rss/news").Return(nil, errors.New("conn busy")).Times(1)

	r := NewRegisterFeedsUsecase(mockValidateFetch, mockRegisterFeedLinkPort, mockRegisterFeedsPort, &RegisterFeedsOpts{
		FeedLinkIDResolver: mockResolver,
		SubscriptionPort:   mockSubscriptionPort,
		URLValidator:       &stubURLValidator{},
	})

	err := r.Execute(context.Background(), "https://example.com/rss/news")
	require.Error(t, err)
}

// A reader told "registered" while nothing was subscribed has no way to notice, let alone retry.
func TestRegisterFeedUsecase_FailsWhenTheRegisteredLinkCannotBeFound(t *testing.T) {
	logger.InitLogger()
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	const feedURL = "https://example.com/rss/news/"
	mockValidateFetch := mocks.NewMockValidateAndFetchRSSPort(ctrl)
	mockRegisterFeedLinkPort := mocks.NewMockRegisterFeedLinkPort(ctrl)
	mockResolver := mocks.NewMockFeedLinkIDResolver(ctrl)
	mockValidateFetch.EXPECT().ValidateAndFetch(gomock.Any(), feedURL).Return(mockParsedFeed(feedURL, testutil.CreateMockFeedItems()), nil)
	mockRegisterFeedLinkPort.EXPECT().RegisterFeedLink(gomock.Any(), feedURL).Return(nil)
	mockResolver.EXPECT().FetchFeedLinkIDByURL(gomock.Any(), feedURL).Return(nil, nil)

	r := NewRegisterFeedsUsecase(mockValidateFetch, mockRegisterFeedLinkPort, mocks.NewMockRegisterFeedsPort(ctrl), &RegisterFeedsOpts{
		FeedLinkIDResolver: mockResolver,
		SubscriptionPort:   mocks.NewMockSubscriptionPort(ctrl),
		URLValidator:       &stubURLValidator{},
	})

	require.Error(t, r.Execute(createUserContext(uuid.New()), feedURL))
}

func TestRegisterFeedUsecase_InitializesAvailabilityOnSuccessfulRegistration(t *testing.T) {
	logger.InitLogger()
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	mockValidateFetch := mocks.NewMockValidateAndFetchRSSPort(ctrl)
	mockRegisterFeedLinkPort := mocks.NewMockRegisterFeedLinkPort(ctrl)
	mockRegisterFeedsPort := mocks.NewMockRegisterFeedsPort(ctrl)
	mockAvailabilityPort := mocks.NewMockFeedLinkAvailabilityPort(ctrl)
	mockData := testutil.CreateMockFeedItems()

	pf := mockParsedFeed("https://example.com/rss/news", mockData)
	mockValidateFetch.EXPECT().ValidateAndFetch(gomock.Any(), "https://example.com/rss/news").Return(pf, nil).Times(1)
	mockRegisterFeedLinkPort.EXPECT().RegisterFeedLink(gomock.Any(), "https://example.com/rss/news").Return(nil).Times(1)
	mockRegisterFeedsPort.EXPECT().RegisterFeeds(gomock.Any(), gomock.Any()).Return(mockRegisterFeedResults("id-1", "id-2"), nil).Times(1)
	mockAvailabilityPort.EXPECT().ResetFeedLinkFailures(gomock.Any(), "https://example.com/rss/news").Return(nil).Times(1)

	r := NewRegisterFeedsUsecase(mockValidateFetch, mockRegisterFeedLinkPort, mockRegisterFeedsPort, &RegisterFeedsOpts{
		FeedLinkAvailability: mockAvailabilityPort,
		URLValidator:         &stubURLValidator{},
	})

	err := r.Execute(context.Background(), "https://example.com/rss/news")
	if err != nil {
		t.Errorf("Expected no error, got %v", err)
	}
}

func TestRegisterFeedUsecase_FailsWhenAvailabilityInitializationFails(t *testing.T) {
	logger.InitLogger()
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	mockValidateFetch := mocks.NewMockValidateAndFetchRSSPort(ctrl)
	mockRegisterFeedLinkPort := mocks.NewMockRegisterFeedLinkPort(ctrl)
	mockRegisterFeedsPort := mocks.NewMockRegisterFeedsPort(ctrl)
	mockAvailabilityPort := mocks.NewMockFeedLinkAvailabilityPort(ctrl)
	mockData := testutil.CreateMockFeedItems()

	pf := mockParsedFeed("https://example.com/rss/news", mockData)
	mockValidateFetch.EXPECT().ValidateAndFetch(gomock.Any(), "https://example.com/rss/news").Return(pf, nil).Times(1)
	mockRegisterFeedLinkPort.EXPECT().RegisterFeedLink(gomock.Any(), "https://example.com/rss/news").Return(nil).Times(1)
	mockRegisterFeedsPort.EXPECT().RegisterFeeds(gomock.Any(), gomock.Any()).Return(mockRegisterFeedResults("id-1", "id-2"), nil).Times(1)
	mockAvailabilityPort.EXPECT().ResetFeedLinkFailures(gomock.Any(), "https://example.com/rss/news").Return(errors.New("availability init failed")).Times(1)

	r := NewRegisterFeedsUsecase(mockValidateFetch, mockRegisterFeedLinkPort, mockRegisterFeedsPort, &RegisterFeedsOpts{
		FeedLinkAvailability: mockAvailabilityPort,
		URLValidator:         &stubURLValidator{},
	})

	err := r.Execute(context.Background(), "https://example.com/rss/news")
	if err == nil {
		t.Fatal("Expected error, got nil")
	}
}

func TestRegisterFeedUsecase_SelfLinkValidation_PrivateSelfLinkKeepsOriginalURL(t *testing.T) {
	logger.InitLogger()
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	mockValidateFetch := mocks.NewMockValidateAndFetchRSSPort(ctrl)
	mockRegisterFeedLinkPort := mocks.NewMockRegisterFeedLinkPort(ctrl)
	mockRegisterFeedsPort := mocks.NewMockRegisterFeedsPort(ctrl)
	mockData := testutil.CreateMockFeedItems()

	originalLink := "https://example.com/rss/feed.xml"
	maliciousSelfLink := "http://10.0.0.1/internal-feed.xml"

	// ValidateAndFetch returns feed with private rel=self link
	pf := mockParsedFeed(maliciousSelfLink, mockData)
	mockValidateFetch.EXPECT().ValidateAndFetch(gomock.Any(), originalLink).Return(pf, nil).Times(1)

	// Must register the original registered URL, NOT the malicious rel=self link
	mockRegisterFeedLinkPort.EXPECT().RegisterFeedLink(gomock.Any(), originalLink).Return(nil).Times(1)
	mockRegisterFeedsPort.EXPECT().RegisterFeeds(gomock.Any(), gomock.Any()).Return(mockRegisterFeedResults("id-1"), nil).Times(1)

	r := NewRegisterFeedsUsecase(mockValidateFetch, mockRegisterFeedLinkPort, mockRegisterFeedsPort, &RegisterFeedsOpts{
		URLValidator: &stubURLValidator{err: errors.New("private IP not allowed")},
	})

	err := r.Execute(context.Background(), originalLink)
	require.NoError(t, err, "validation failure of rel=self must not fail the whole feed fetch")
}

func TestRegisterFeedUsecase_SelfLinkValidation_ValidSelfLinkPersisted(t *testing.T) {
	logger.InitLogger()
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	mockValidateFetch := mocks.NewMockValidateAndFetchRSSPort(ctrl)
	mockRegisterFeedLinkPort := mocks.NewMockRegisterFeedLinkPort(ctrl)
	mockRegisterFeedsPort := mocks.NewMockRegisterFeedsPort(ctrl)
	mockData := testutil.CreateMockFeedItems()

	originalLink := "https://example.com/rss/feed"
	validSelfLink := "https://example.com/rss/canonical.xml"

	pf := mockParsedFeed(validSelfLink, mockData)
	mockValidateFetch.EXPECT().ValidateAndFetch(gomock.Any(), originalLink).Return(pf, nil).Times(1)

	// Valid rel=self link should be registered
	mockRegisterFeedLinkPort.EXPECT().RegisterFeedLink(gomock.Any(), validSelfLink).Return(nil).Times(1)
	mockRegisterFeedsPort.EXPECT().RegisterFeeds(gomock.Any(), gomock.Any()).Return(mockRegisterFeedResults("id-1"), nil).Times(1)

	r := NewRegisterFeedsUsecase(mockValidateFetch, mockRegisterFeedLinkPort, mockRegisterFeedsPort, &RegisterFeedsOpts{
		URLValidator: &stubURLValidator{err: nil},
	})

	err := r.Execute(context.Background(), originalLink)
	require.NoError(t, err)
}

func TestNewRegisterFeedsUsecase_PanicsOnNilURLValidator(t *testing.T) {
	require.Panics(t, func() {
		NewRegisterFeedsUsecase(nil, nil, nil, nil)
	}, "must panic when opts is nil")

	require.Panics(t, func() {
		NewRegisterFeedsUsecase(nil, nil, nil, &RegisterFeedsOpts{URLValidator: nil})
	}, "must panic when opts.URLValidator is nil")
}
