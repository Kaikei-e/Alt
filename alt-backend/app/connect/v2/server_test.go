package v2

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"

	"alt/config"
	"alt/connect/v2/middleware"
	"alt/di"
	"alt/domain"
	"alt/gen/proto/services/datahub/v1/datahubv1connect"
	"alt/orchestrator/usecase/feed_inflow_stats_usecase"
	"alt/orchestrator/usecase/reading_curation_usecase"
	"alt/orchestrator/usecase/reading_queue_usecase"
	"alt/orchestrator/usecase/reading_theme_usecase"
	"alt/orchestrator/usecase/record_reading_events_usecase"
	"alt/orchestrator/usecase/resolve_article_usecase"
	"alt/orchestrator/usecase/search_feed_usecase"
	"alt/orchestrator/usecase/subscription_usecase"
	"alt/shared/gateway/datahub_gateway"
)

const (
	testBackendTokenIssuer   = "auth-hub"
	testBackendTokenAudience = "alt-backend"
)

var testServerVerifyPubKey, testServerSigningPrivKey = func() (ed25519.PublicKey, ed25519.PrivateKey) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		panic(err)
	}
	return pub, priv
}()

// dataHubServicePaths are the service-to-service surfaces. They carry no
// user-JWT interceptor and now live on their own binary behind mTLS.
var dataHubServicePaths = []string{
	"/services.datahub.v1.DataHubService/CreateArticle",
}

// operatorServicePaths are the admin surfaces. They carry no user-JWT
// interceptor either, but their control is the backend's loopback bind, not a
// client certificate — so they must not share a mux with the data-hub ones.
var operatorServicePaths = []string{
	"/alt.knowledge_home.v1.KnowledgeHomeAdminService/GetProjectionHealth",
}

// publicServicePaths are the user-facing surfaces guarded by the JWT auth
// interceptor.
var publicServicePaths = []string{
	"/alt.feeds.v2.FeedService/GetFeedStats",
	"/alt.feeds.v2.FeedService/SetSubscriptionDailyCap",
	"/alt.feeds.v2.FeedService/GetFeedInflowStats",
	"/alt.articles.v2.ArticleService/FetchArticleContent",
	"/alt.rss.v2.RSSService/ListRSSFeedLinks",
	"/alt.augur.v2.AugurService/RetrieveContext",
	"/alt.morning_letter.v2.MorningLetterReadService/GetLatestLetter",
	"/alt.recap.v2.RecapService/GetThreeDayRecap",
	"/alt.knowledge_home.v1.KnowledgeHomeService/GetKnowledgeHome",
	"/alt.knowledge_trail.v1.KnowledgeTrailService/GetTrail",
	"/alt.push.v1.PushService/GetPushConfig",
	"/alt.reading.v1.ReadingService/RecordReadingEvents",
	"/alt.reading.v1.ReadingService/QueueArticle",
	"/alt.reading.v1.ReadingService/UnqueueArticle",
	"/alt.reading.v1.ReadingService/GetReadTodayQueue",
	"/alt.reading.v1.ReadingService/ListThemes",
	"/alt.reading.v1.ReadingService/GetTheme",
	"/alt.reading.v1.ReadingService/RecordThemeOpened",
	"/alt.search.v2.GlobalSearchService/SearchEverything",
}

// testDeps returns the smallest container SetupConnectHandlers accepts.
//
// Infra must be non-nil: the article handler takes its OG image lookup from
// there since ADR-000954 Wave 3 moved article_heads to alt-data-hub, and these
// tests assert routing rather than behaviour, so a zero-valued module is
// enough.
// PushSubscriptionGateway and VAPID_PUBLIC_KEY are the exception to that: both
// are refused at construction, because a nil port or an empty key produces a
// push surface that answers on the wire and fails only in the browser. They are
// wired to a client pointed at an address nothing resolves, which is enough for
// routing assertions and would fail loudly if one of these tests ever made a
// call.
type fakeReadingTestPorts struct{}

func (fakeReadingTestPorts) AppendKnowledgeEvent(context.Context, domain.KnowledgeEvent) (int64, error) {
	return 1, nil
}
func (fakeReadingTestPorts) LookupArticleSource(context.Context, string, uuid.UUID) (domain.ArticleSource, error) {
	return domain.ArticleSource{}, nil
}
func (fakeReadingTestPorts) MarkArticleAsRead(context.Context, url.URL, uuid.UUID) error {
	return nil
}
func (fakeReadingTestPorts) GetReadingQueue(context.Context, uuid.UUID, time.Time) ([]domain.ReadingQueueEntry, error) {
	return nil, nil
}
func (fakeReadingTestPorts) CountReadingSourcesSince(context.Context, uuid.UUID, time.Time) (int, error) {
	return 0, nil
}
func (fakeReadingTestPorts) FetchArticlesByIDs(context.Context, []uuid.UUID) ([]*domain.Article, error) {
	return nil, nil
}
func (fakeReadingTestPorts) GetOgImageURLsByArticleIDs(context.Context, []string) (map[string]string, error) {
	return nil, nil
}
func (fakeReadingTestPorts) ListReadingThemes(context.Context, uuid.UUID, int32) ([]domain.ReadingThemeSummary, error) {
	return nil, nil
}
func (fakeReadingTestPorts) GetTheme(context.Context, uuid.UUID, uuid.UUID, *int32) (*domain.ReadingThemePage, error) {
	return nil, nil
}
func (fakeReadingTestPorts) ListArticleAnnotations(context.Context, uuid.UUID, []uuid.UUID, int32) ([]domain.ArticleAnnotation, error) {
	return nil, nil
}
func (fakeReadingTestPorts) ListThemeCurations(context.Context, uuid.UUID, uuid.UUID, int32) ([]domain.ThemeCuration, error) {
	return nil, nil
}

type fakeSubscriptionTestPort struct{}

func (fakeSubscriptionTestPort) ListSubscriptions(context.Context, uuid.UUID) ([]*domain.FeedSource, error) {
	return nil, nil
}
func (fakeSubscriptionTestPort) Subscribe(context.Context, uuid.UUID, uuid.UUID) error   { return nil }
func (fakeSubscriptionTestPort) Unsubscribe(context.Context, uuid.UUID, uuid.UUID) error { return nil }
func (fakeSubscriptionTestPort) SetSubscriptionDailyCap(context.Context, uuid.UUID, uuid.UUID, *int) error {
	return nil
}

type fakeFeedInflowTestPorts struct{}

func (fakeFeedInflowTestPorts) GetFeedInflowByUser(context.Context, uuid.UUID, time.Time, time.Time) ([]domain.FeedInflow, error) {
	return nil, nil
}
func (fakeFeedInflowTestPorts) BatchGetFeedLinkIDsByArticleIDs(context.Context, uuid.UUID, []uuid.UUID) (map[uuid.UUID]uuid.UUID, error) {
	return nil, nil
}
func (fakeFeedInflowTestPorts) ListReadingSourcesInWindow(context.Context, uuid.UUID, time.Time, time.Time) ([]domain.ReadingSourceEntry, error) {
	return nil, nil
}
func (fakeFeedInflowTestPorts) CanFetchArticle(context.Context, string) (bool, error) {
	return true, nil
}
func (fakeFeedInflowTestPorts) CheckRequestedSummary(context.Context, string) error { return nil }
func (fakeFeedInflowTestPorts) IsSummaryUnavailable(context.Context, string) (bool, error) {
	return false, nil
}

func testDeps() (*di.ApplicationComponents, *config.Config, *slog.Logger) {
	pushGateway := datahub_gateway.NewPushSubscriptionGateway(
		datahubv1connect.NewDataHubServiceClient(http.DefaultClient, "http://datahub.invalid"))

	cfg := &config.Config{}
	cfg.WebPush.PublicKey = "a-vapid-public-key-value"
	cfg.Auth.BackendTokenPublicKey = testServerVerifyPubKey
	cfg.Auth.BackendTokenIssuer = testBackendTokenIssuer
	cfg.Auth.BackendTokenAudience = testBackendTokenAudience

	limiter, err := middleware.NewUserQuotaLimiter(config.DefaultUserQuotaConfig(), time.Now, slog.New(slog.DiscardHandler))
	if err != nil {
		panic(err)
	}

	fixedNow := func() time.Time { return time.Date(2026, 11, 18, 0, 5, 0, 0, time.UTC) }
	readingPorts := fakeReadingTestPorts{}
	readingUsecase := record_reading_events_usecase.NewRecordReadingEventsUsecase(
		readingPorts,
		readingPorts,
		readingPorts,
		fixedNow,
	)
	queueUsecase := reading_queue_usecase.NewQueueArticleUsecase(readingPorts, readingPorts, readingPorts, readingPorts, readingPorts, 7, 48, fixedNow)
	unqueueUsecase := reading_queue_usecase.NewUnqueueArticleUsecase(readingPorts, fixedNow)
	getQueueUsecase := reading_queue_usecase.NewGetReadTodayQueueUsecase(readingPorts, readingPorts, readingPorts, readingPorts, 7, fixedNow)
	listThemesUsecase := reading_theme_usecase.NewListThemesUsecase(readingPorts)
	getThemeUsecase := reading_theme_usecase.NewGetThemeUsecase(readingPorts)
	recordThemeOpenedUsecase := reading_theme_usecase.NewRecordThemeOpenedUsecase(readingPorts, fixedNow)
	saveAnnotationUsecase := reading_curation_usecase.NewSaveArticleAnnotationUsecase(readingPorts, fixedNow)
	deleteAnnotationUsecase := reading_curation_usecase.NewDeleteArticleAnnotationUsecase(readingPorts, fixedNow)
	listAnnotationsUsecase := reading_curation_usecase.NewListArticleAnnotationsUsecase(readingPorts)
	curateThemeUsecase := reading_curation_usecase.NewCurateThemeItemUsecase(readingPorts, fixedNow)
	removeThemeCurationUsecase := reading_curation_usecase.NewRemoveThemeCurationUsecase(readingPorts, fixedNow)
	listThemeCurationsUsecase := reading_curation_usecase.NewListThemeCurationsUsecase(readingPorts)
	takeawayPorts := fakeTakeawayTestPorts{}
	listRevisitUsecase := reading_curation_usecase.NewListRevisitTakeawaysUsecase(reading_curation_usecase.RevisitDeps{
		Takeaways: takeawayPorts, Themes: takeawayPorts, Articles: takeawayPorts, Now: fixedNow,
	})
	listTakeawaysUsecase := reading_curation_usecase.NewListTakeawaysUsecase(takeawayPorts, takeawayPorts, takeawayPorts)
	hideTakeawayUsecase := reading_curation_usecase.NewHideTakeawayUsecase(readingPorts, takeawayPorts, fixedNow)
	resolveTakeawayUsecase := reading_curation_usecase.NewResolveTakeawayQuestionUsecase(readingPorts, takeawayPorts, fixedNow)
	connectionDeps := reading_curation_usecase.ConnectionsDeps{Now: fixedNow} // gate disabled: no ports needed
	listConnectionsUsecase := reading_curation_usecase.NewListArticleConnectionsUsecase(connectionDeps)
	judgeConnectionUsecase := reading_curation_usecase.NewJudgeArticleConnectionUsecase(connectionDeps)
	setCapUsecase := subscription_usecase.NewSetSubscriptionDailyCapUsecase(fakeSubscriptionTestPort{})
	inflowUsecase := feed_inflow_stats_usecase.NewFeedInflowStatsUsecase(fakeFeedInflowTestPorts{}, fakeFeedInflowTestPorts{})

	return &di.ApplicationComponents{
			Infra:                          &di.InfraModule{PushSubscriptionGateway: pushGateway},
			ResolveArticleUsecase:          resolve_article_usecase.New(nil, nil, fakeFeedInflowTestPorts{}, fakeFeedInflowTestPorts{}), // satisfies the feeds handler fail-loud wiring check
			RecordReadingEventsUsecase:     readingUsecase,
			QueueArticleUsecase:            queueUsecase,
			UnqueueArticleUsecase:          unqueueUsecase,
			GetReadTodayQueueUsecase:       getQueueUsecase,
			ListThemesUsecase:              listThemesUsecase,
			GetThemeUsecase:                getThemeUsecase,
			RecordThemeOpenedUsecase:       recordThemeOpenedUsecase,
			SaveArticleAnnotationUsecase:   saveAnnotationUsecase,
			DeleteArticleAnnotationUsecase: deleteAnnotationUsecase,
			ListArticleAnnotationsUsecase:  listAnnotationsUsecase,
			CurateThemeItemUsecase:         curateThemeUsecase,
			RemoveThemeCurationUsecase:     removeThemeCurationUsecase,
			ListThemeCurationsUsecase:      listThemeCurationsUsecase,
			ListRevisitTakeawaysUsecase:    listRevisitUsecase,
			ListTakeawaysUsecase:           listTakeawaysUsecase,
			HideTakeawayUsecase:            hideTakeawayUsecase,
			ResolveTakeawayQuestionUsecase: resolveTakeawayUsecase,
			ListArticleConnectionsUsecase:  listConnectionsUsecase,
			JudgeArticleConnectionUsecase:  judgeConnectionUsecase,
			SetSubscriptionDailyCapUsecase: setCapUsecase,
			FeedInflowStatsUsecase:         inflowUsecase,
			Search:                         &di.SearchModule{},
			UserQuotaLimiter:               limiter,
		},
		cfg,
		slog.New(slog.NewTextHandler(io_Discard{}, nil))
}

type io_Discard struct{}

func (io_Discard) Write(p []byte) (int, error) { return len(p), nil }

func mounted(t *testing.T, mux *http.ServeMux, path string) bool {
	t.Helper()
	_, pattern := mux.Handler(httptest.NewRequestWithContext(t.Context(), http.MethodPost, path, nil))
	return pattern != ""
}

func TestSetupConnectHandlers_ExcludesInternalAndAdminServices(t *testing.T) {
	container, cfg, logger := testDeps()
	mux := http.NewServeMux()
	SetupConnectHandlers(mux, container, cfg, logger)

	for _, path := range append(append([]string{}, dataHubServicePaths...), operatorServicePaths...) {
		if mounted(t, mux, path) {
			t.Errorf("%s must not be reachable on the browser-facing mux", path)
		}
	}
	for _, path := range publicServicePaths {
		if !mounted(t, mux, path) {
			t.Errorf("%s must stay reachable on the browser-facing mux", path)
		}
	}
}

// The pre-split internal mux carried the admin surfaces and the data-plane
// service together, which meant one listener answered to two
// different access controls. They are separate muxes on separate binaries now,
// and neither may re-acquire the other's services.
func TestSetupOperatorConnectHandlers_ServesOnlyTheAdminSurfaces(t *testing.T) {
	container, cfg, logger := testDeps()
	mux := http.NewServeMux()
	SetupOperatorConnectHandlers(mux, container, cfg, logger, "test-operator-token", true)

	for _, path := range operatorServicePaths {
		if !mounted(t, mux, path) {
			t.Errorf("%s must be reachable on the operator mux", path)
		}
	}
	for _, path := range append(append([]string{}, dataHubServicePaths...), publicServicePaths...) {
		if mounted(t, mux, path) {
			t.Errorf("%s must not be mounted on the operator mux", path)
		}
	}
}

// The mixed-surface mTLS server was the direct motivation for splitting the
// binary: one listener served the user API, the admin API and the
// service-to-service API at once. Neither mux this package builds may carry
// the other's services, nor the data-hub ones — whose handler lives in
// alt/connect/v2/datahub and is not even linked into this package.
func TestConnectServers_NeverShareSurfaces(t *testing.T) {
	container, cfg, logger := testDeps()

	userMux := http.NewServeMux()
	SetupConnectHandlers(userMux, container, cfg, logger)
	operatorMux := http.NewServeMux()
	SetupOperatorConnectHandlers(operatorMux, container, cfg, logger, "test-operator-token", true)

	surfaces := []struct {
		name  string
		mux   *http.ServeMux
		owns  []string
		alien []string
	}{
		{name: "user", mux: userMux, owns: publicServicePaths,
			alien: append(append([]string{}, operatorServicePaths...), dataHubServicePaths...)},
		{name: "operator", mux: operatorMux, owns: operatorServicePaths,
			alien: append(append([]string{}, publicServicePaths...), dataHubServicePaths...)},
	}

	for _, s := range surfaces {
		t.Run(s.name, func(t *testing.T) {
			for _, p := range s.owns {
				if !mounted(t, s.mux, p) {
					t.Errorf("%s mux lost %s", s.name, p)
				}
			}
			for _, p := range s.alien {
				if mounted(t, s.mux, p) {
					t.Errorf("%s mux must not serve %s", s.name, p)
				}
			}
		})
	}
}

// TestSetupOperatorConnectHandlers_RejectsUnauthenticatedRequests proves the
// operator auth interceptor is actually wired onto the admin handlers, not
// merely unit-tested in isolation (CLAUDE.md rule 8: check the interceptor
// reaches the handler chain, not just that it exists). Both cases reject
// before the handler runs, so they are safe to exercise even though testDeps
// wires every admin usecase to nil — a request that passed auth would panic
// on the nil usecase, which is exactly why this test only covers the reject
// path; the accept path is covered at the interceptor unit level in
// connect/v2/middleware.
func TestSetupOperatorConnectHandlers_RejectsUnauthenticatedRequests(t *testing.T) {
	container, cfg, logger := testDeps()
	mux := http.NewServeMux()
	SetupOperatorConnectHandlers(mux, container, cfg, logger, "correct-operator-token", true)

	path := "/alt.knowledge_home.v1.KnowledgeHomeAdminService/GetProjectionHealth"

	t.Run("missing Authorization header", func(t *testing.T) {
		req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, path, strings.NewReader("{}"))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		if rec.Code != http.StatusUnauthorized {
			t.Errorf("status = %d, want %d", rec.Code, http.StatusUnauthorized)
		}
	})

	t.Run("wrong bearer token", func(t *testing.T) {
		req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, path, strings.NewReader("{}"))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer wrong-token")
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		if rec.Code != http.StatusUnauthorized {
			t.Errorf("status = %d, want %d", rec.Code, http.StatusUnauthorized)
		}
	})
}

// TestSetupOperatorConnectHandlers_Disabled_SkipsAuthCheck proves
// OPERATOR_AUTH=disabled reaches the interceptor as enabled=false rather than
// silently defaulting to it. It cannot assert a 200 for the reason described
// above (nil usecase), so it asserts the request was not rejected for lack of
// auth — an unauthenticated 401 here would mean "disabled" failed to travel
// from config to the interceptor.
func TestSetupOperatorConnectHandlers_Disabled_SkipsAuthCheck(t *testing.T) {
	container, cfg, logger := testDeps()
	mux := http.NewServeMux()
	SetupOperatorConnectHandlers(mux, container, cfg, logger, "", false)

	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost,
		"/alt.knowledge_home.v1.KnowledgeHomeAdminService/GetProjectionHealth",
		strings.NewReader("{}"))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()

	defer func() {
		// A panic here means the request reached the nil usecase, i.e. auth
		// was correctly skipped; that is this test passing, not failing.
		if r := recover(); r != nil {
			return
		}
	}()
	mux.ServeHTTP(rec, req)
	if rec.Code == http.StatusUnauthorized {
		t.Errorf("status = %d, want anything but 401 when OPERATOR_AUTH=disabled", rec.Code)
	}
}

func issueTestBackendToken(t *testing.T) string {
	t.Helper()
	uid := uuid.MustParse("3f2504e0-4f89-11d3-9a0c-0305e82c3301")
	claims := &middleware.BackendClaims{
		Email:    "user@example.com",
		Role:     "user",
		Sid:      "session-1",
		TenantID: uid.String(),
		RegisteredClaims: jwt.RegisteredClaims{
			Subject:   uid.String(),
			Issuer:    testBackendTokenIssuer,
			Audience:  jwt.ClaimStrings{testBackendTokenAudience},
			ExpiresAt: jwt.NewNumericDate(time.Now().Add(time.Hour)),
			IssuedAt:  jwt.NewNumericDate(time.Now()),
		},
	}
	token := jwt.NewWithClaims(jwt.SigningMethodEdDSA, claims)
	signed, err := token.SignedString(testServerSigningPrivKey)
	if err != nil {
		t.Fatalf("failed to sign test JWT: %v", err)
	}
	return signed
}

func TestSetupConnectHandlers_RequiresUserJWTOnAllPublicServices(t *testing.T) {
	container, cfg, logger := testDeps()
	mux := http.NewServeMux()
	SetupConnectHandlers(mux, container, cfg, logger)
	validToken := issueTestBackendToken(t)

	for _, path := range publicServicePaths {
		t.Run(path+"/unauthenticated", func(t *testing.T) {
			req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, path, strings.NewReader("{}"))
			req.Header.Set("Content-Type", "application/json")
			rec := httptest.NewRecorder()
			mux.ServeHTTP(rec, req)
			if rec.Code != http.StatusUnauthorized {
				t.Errorf("%s unauthenticated: status = %d, want %d", path, rec.Code, http.StatusUnauthorized)
			}
		})

		t.Run(path+"/authenticated_passes_auth_interceptor", func(t *testing.T) {
			req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, path, strings.NewReader("{}"))
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("X-Alt-Backend-Token", validToken)
			rec := httptest.NewRecorder()

			defer func() {
				// Reaching a nil usecase in testDeps means the JWT auth
				// interceptor accepted the token and invoked the handler.
				if r := recover(); r != nil {
					return
				}
			}()
			mux.ServeHTTP(rec, req)
			if rec.Code == http.StatusUnauthorized {
				t.Errorf("%s authenticated: status = %d, want non-401 (auth interceptor should pass)", path, rec.Code)
			}
		})
	}
}

type stubSearchFeedPort struct{}

func (stubSearchFeedPort) SearchFeeds(context.Context, string) ([]domain.SearchArticleHit, error) {
	return nil, nil
}

func (stubSearchFeedPort) SearchFeedsWithPagination(context.Context, string, int, int) ([]domain.SearchArticleHit, int, error) {
	return nil, 0, nil
}

type stubFeedURLLinkPort struct{}

func (stubFeedURLLinkPort) GetFeedURLsByArticleIDs(context.Context, []string) ([]domain.FeedAndArticle, error) {
	return nil, nil
}

func TestCreateConnectServer_RejectsOversizedRequestMessage(t *testing.T) {
	container, cfg, logger := testDeps()
	container.FeedSearchUsecase = search_feed_usecase.NewSearchFeedMeilisearchUsecase(stubSearchFeedPort{}, stubFeedURLLinkPort{})
	srv := CreateConnectServer(container, cfg, logger)
	validToken := issueTestBackendToken(t)

	oversized := `{"content":"` + strings.Repeat("a", 3*1024*1024) + `"}`

	t.Run("streaming RPC rejects oversized message with resource_exhausted", func(t *testing.T) {
		payload := []byte(oversized)
		frame := make([]byte, 5+len(payload))
		frame[1] = byte((len(payload) >> 24) & 0xff)
		frame[2] = byte((len(payload) >> 16) & 0xff)
		frame[3] = byte((len(payload) >> 8) & 0xff)
		frame[4] = byte(len(payload) & 0xff)
		copy(frame[5:], payload)

		req := httptest.NewRequestWithContext(t.Context(),
			http.MethodPost,
			"/alt.feeds.v2.FeedService/StreamSummarize",
			strings.NewReader(string(frame)),
		)
		req.Header.Set("Content-Type", "application/connect+json")
		req.Header.Set("X-Alt-Backend-Token", validToken)
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, req)

		if !strings.Contains(rec.Body.String(), "resource_exhausted") {
			t.Fatalf("expected resource_exhausted in streaming error response, got status=%d body=%q", rec.Code, rec.Body.String())
		}
	})

	t.Run("unary RPC rejects oversized message with resource_exhausted", func(t *testing.T) {
		body := `{"query":"` + strings.Repeat("q", 3*1024*1024) + `"}`
		req := httptest.NewRequestWithContext(t.Context(),
			http.MethodPost,
			"/alt.feeds.v2.FeedService/SearchFeeds",
			strings.NewReader(body),
		)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Alt-Backend-Token", validToken)
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, req)

		if !strings.Contains(rec.Body.String(), "resource_exhausted") {
			t.Fatalf("expected resource_exhausted in unary error response, got status=%d body=%q", rec.Code, rec.Body.String())
		}
	})
}

func TestCreateOperatorConnectServer_RejectsOversizedRequestMessage(t *testing.T) {
	container, cfg, logger := testDeps()
	srv := CreateOperatorConnectServer(container, cfg, logger, "test-operator-token", true)

	body := "{" + strings.Repeat(" ", 3*1024*1024) + "}"
	req := httptest.NewRequestWithContext(t.Context(),
		http.MethodPost,
		"/alt.knowledge_home.v1.KnowledgeHomeAdminService/GetFeatureFlags",
		strings.NewReader(body),
	)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer test-operator-token")
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)

	if !strings.Contains(rec.Body.String(), "resource_exhausted") {
		t.Fatalf("expected resource_exhausted from operator Connect server, got status=%d body=%q", rec.Code, rec.Body.String())
	}
}

func TestSetupConnectHandlers_PanicsWhenFeedInflowOrDailyCapUnwired(t *testing.T) {
	t.Run("panics when SetSubscriptionDailyCapUsecase is nil", func(t *testing.T) {
		container, cfg, logger := testDeps()
		container.SetSubscriptionDailyCapUsecase = nil
		defer func() {
			if r := recover(); r == nil {
				t.Fatal("expected panic when SetSubscriptionDailyCapUsecase is nil")
			}
		}()
		SetupConnectHandlers(http.NewServeMux(), container, cfg, logger)
	})

	t.Run("panics when FeedInflowStatsUsecase is nil", func(t *testing.T) {
		container, cfg, logger := testDeps()
		container.FeedInflowStatsUsecase = nil
		defer func() {
			if r := recover(); r == nil {
				t.Fatal("expected panic when FeedInflowStatsUsecase is nil")
			}
		}()
		SetupConnectHandlers(http.NewServeMux(), container, cfg, logger)
	})
}
