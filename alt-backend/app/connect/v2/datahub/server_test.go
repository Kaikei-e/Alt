package datahub

import (
	"bytes"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"alt/config"
	"alt/dataplane/driver/kratos_client"
	"alt/dataplane/gateway/datahub_capability_gateway"
	"alt/dataplane/gateway/fetch_articles_by_tag_gateway"
	"alt/dataplane/gateway/fetch_recent_articles_gateway"
	"alt/dataplane/usecase/create_tag_set_version_usecase"
	"alt/dataplane/usecase/outbox_usecase"
	"alt/dataplane/usecase/push_delivery_usecase"
	"alt/dataplane/usecase/source_use_usecase"
	datahubdi "alt/di/datahub"
	"alt/orchestrator/usecase/fetch_recent_articles_usecase"
	"alt/shared/driver/sovereign_client"
)

func mounted(t *testing.T, mux *http.ServeMux, path string) bool {
	t.Helper()
	_, pattern := mux.Handler(httptest.NewRequestWithContext(t.Context(), http.MethodPost, path, nil))
	return pattern != ""
}

// components returns the smallest container SetupConnectHandlers accepts.
//
// The two absorbed /v1/internal capabilities are required rather than
// optional, so unlike the rest of the container they cannot be left nil here:
// a nil there is a composition-root bug, and the setup panics on it by design
// (ADR-000954 D6, CLAUDE.md rule 8). They are wired to zero-valued instances
// because these tests assert routing, not behaviour.
func components() *datahubdi.DataHubComponents {
	sovereignCli := sovereign_client.NewClient("", false)
	tagSetVersionGw := datahub_capability_gateway.NewTagSetVersionGateway(nil)

	return &datahubdi.DataHubComponents{
		KratosClient:               kratos_client.NewKratosClient("https://auth-hub.internal", "", &http.Client{}),
		FetchRecentArticlesUsecase: fetch_recent_articles_usecase.NewFetchRecentArticlesUsecase(nil),
		FetchRecentArticlesGateway: fetch_recent_articles_gateway.NewFetchRecentArticlesGateway(nil),
		FetchArticlesByTagGateway:  fetch_articles_by_tag_gateway.NewFetchArticlesByTagGateway(nil),

		// Required for the same reason and by the same rule: CreateArticle is
		// a Knowledge Home ArticleCreated producer, and a data hub that writes
		// articles without appending the event fills Home with blank-title
		// rows. Disabled here rather than nil — these tests assert routing,
		// and a disabled client rejects appends loudly instead of no-op'ing.
		SovereignClient: sovereignCli,
		CreateTagSetVersionUsecase: create_tag_set_version_usecase.NewCreateTagSetVersionUsecase(
			tagSetVersionGw, sovereignCli, tagSetVersionGw,
		),

		// The required capabilities panic on a nil one,
		// because alt-backend and alt-harvester have no other route to these
		// tables once their own pools are gone.
		OutboxUsecase:          outbox_usecase.NewOutboxUsecase(datahub_capability_gateway.NewOutboxGateway(nil)),
		OgImageGateway:         datahub_capability_gateway.NewOgImageGateway(nil),
		ImageProxyCacheGateway: datahub_capability_gateway.NewImageProxyCacheGateway(nil),
		ScrapingPolicyGateway:  datahub_capability_gateway.NewScrapingPolicyGateway(nil),
		AutoFulltextGateway:    datahub_capability_gateway.NewAutoFulltextGateway(nil),

		// Article capabilities, same rule.
		ArticleWriteGateway:      datahub_capability_gateway.NewArticleWriteGateway(nil),
		ArticleReadGateway:       datahub_capability_gateway.NewArticleReadGateway(nil),
		KnowledgeBackfillGateway: datahub_capability_gateway.NewKnowledgeBackfillGateway(nil),

		// Feed capabilities, same rule.
		FeedLinkGateway:             datahub_capability_gateway.NewFeedLinkGateway(nil),
		FeedLinkAvailabilityGateway: datahub_capability_gateway.NewFeedLinkAvailabilityGateway(nil),
		FeedGateway:                 datahub_capability_gateway.NewFeedGateway(nil),

		// Read-state and tag-read capabilities, same rule.
		ReadStateGateway: datahub_capability_gateway.NewReadStateGateway(nil),
		TagReadGateway:   datahub_capability_gateway.NewTagReadGateway(nil),

		// Versioned artifact and stats capabilities, same rule.
		SummaryVersionCapabilityGateway: datahub_capability_gateway.NewSummaryVersionGateway(nil),
		TagSetVersionCapabilityGateway:  datahub_capability_gateway.NewTagSetVersionGateway(nil),
		StatsGateway:                    datahub_capability_gateway.NewStatsGateway(nil),

		// Tag Trail and article reference capabilities, same rule, and these two are the last: after them
		// alt-backend has no pool at all, so an unwired one here is the only
		// thing standing between the Tag Trail / recall rail and nothing.
		TagTrailGateway:   datahub_capability_gateway.NewTagTrailGateway(nil),
		ArticleRefGateway: datahub_capability_gateway.NewArticleRefGateway(nil),

		// Web Push storage, same rule: push_subscriptions is the only route
		// alt.push.v1.PushService has, and an unwired delivery queue answers a
		// dispatcher's claim exactly the way a drained one does.
		PushSubscriptionGateway: datahub_capability_gateway.NewPushSubscriptionGateway(nil),
		PushDeliveryUsecase: push_delivery_usecase.NewPushDeliveryUsecase(
			datahub_capability_gateway.NewPushDeliveryGateway(nil)),
		SourceUseUsecase: source_use_usecase.NewSourceUseUsecase(
			datahub_capability_gateway.NewScrapingPolicyGateway(nil)),
	}
}

func withoutSovereignClient() *datahubdi.DataHubComponents {
	c := components()
	c.SovereignClient = nil
	return c
}

func withoutCreateTagSetVersionUsecase() *datahubdi.DataHubComponents {
	c := components()
	c.CreateTagSetVersionUsecase = nil
	return c
}

func withoutSourceUseUsecase() *datahubdi.DataHubComponents {
	c := components()
	c.SourceUseUsecase = nil
	return c
}

// data-hub's mux carries the service-to-service surface and nothing else. The
// admin services it used to share a listener with are guarded by a loopback
// bind rather than a client certificate, and the user services are guarded by
// a JWT; mixing any of them onto one socket makes "who may call this" a
// question with three different answers.
//
// Exactly one service-to-service namespace is mounted. ADR-000954 D7 kept
// services.backend.v1 alive through Wave 2-B while the peers moved onto
// services.datahub.v1 one PR at a time; Wave 2-C removed it, so a call on the old
// path must now find nothing rather than a second door onto the same data.
func TestSetupConnectHandlers_ServesOnlyTheDataHubNamespace(t *testing.T) {
	logger := slog.New(slog.DiscardHandler)
	mux := http.NewServeMux()

	SetupConnectHandlers(mux, components(), &config.Config{}, logger)

	tests := []struct {
		name        string
		path        string
		wantMounted bool
	}{
		{name: "datahub service", path: "/services.datahub.v1.DataHubService/CreateArticle", wantMounted: true},
		{name: "datahub service absorbs the internal REST reads", path: "/services.datahub.v1.DataHubService/ListRecentArticles", wantMounted: true},
		{name: "retired backend internal service", path: "/services.backend.v1.BackendInternalService/CreateArticle"},
		{name: "admin surface belongs to the backend operator listener", path: "/alt.knowledge_home.v1.KnowledgeHomeAdminService/GetProjectionHealth"},
		{name: "user feed service", path: "/alt.feeds.v2.FeedService/GetFeedStats"},
		{name: "user knowledge home service", path: "/alt.knowledge_home.v1.KnowledgeHomeService/GetKnowledgeHome"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := mounted(t, mux, tt.path); got != tt.wantMounted {
				t.Errorf("%s mounted = %v, want %v", tt.path, got, tt.wantMounted)
			}
		})
	}
}

// An unwired absorbed capability must stop the process, not answer requests.
// Returning Unimplemented instead would be indistinguishable from a procedure
// that was deliberately retired — the ADR-000928 failure mode CLAUDE.md rule 8
// names directly.
func TestSetupConnectHandlers_RefusesToMountWithoutTheAbsorbedRESTCapabilities(t *testing.T) {
	tests := []struct {
		name      string
		container *datahubdi.DataHubComponents
	}{
		{
			name: "no kratos client",
			container: &datahubdi.DataHubComponents{
				FetchRecentArticlesUsecase: fetch_recent_articles_usecase.NewFetchRecentArticlesUsecase(nil),
				FetchRecentArticlesGateway: fetch_recent_articles_gateway.NewFetchRecentArticlesGateway(nil),
				FetchArticlesByTagGateway:  fetch_articles_by_tag_gateway.NewFetchArticlesByTagGateway(nil),
			},
		},
		{
			name: "no recent articles usecase",
			container: &datahubdi.DataHubComponents{
				KratosClient: kratos_client.NewKratosClient("https://auth-hub.internal", "", &http.Client{}),
			},
		},
		{
			// Everything else wired, so the panic can only come from this
			// field. A nil *sovereign_client.Client is not nil once it is
			// stored in the handler's interface field, so the handler's own
			// guard cannot see it — the same typed-nil trap the recent-articles
			// usecase has, and the reason both are checked on the concrete
			// field here.
			name:      "no sovereign client",
			container: withoutSovereignClient(),
		},
		{
			name:      "no create tag set version usecase",
			container: withoutCreateTagSetVersionUsecase(),
		},
		{
			name:      "no source use usecase",
			container: withoutSourceUseUsecase(),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			defer func() {
				if recover() == nil {
					t.Fatal("SetupConnectHandlers returned instead of panicking on an unwired dependency")
				}
			}()
			SetupConnectHandlers(http.NewServeMux(), tt.container, &config.Config{},
				slog.New(slog.DiscardHandler))
		})
	}
}

// Rule 8's other half: the wiring state has to be readable from the boot log,
// or "the producer is off" and "someone forgot the option" are still the same
// observation from outside the process.
func TestSetupConnectHandlers_LogsTheArticleCreatedProducerWiring(t *testing.T) {
	var log bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&log, nil))

	SetupConnectHandlers(http.NewServeMux(), components(), &config.Config{}, logger)

	if !strings.Contains(log.String(), "datahub.article_created_producer_enabled") {
		t.Errorf("startup log does not name the ArticleCreated producer's wiring state:\n%s", log.String())
	}
}

// CreateServer is the only constructor this package offers, and it adds only
// the health endpoint on top of SetupConnectHandlers.
func TestCreateServer_AddsHealthAndNothingElse(t *testing.T) {
	logger := slog.New(slog.DiscardHandler)
	h := CreateServer(components(), &config.Config{}, logger)

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/health", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("/health = %d, want 200", rec.Code)
	}
}
