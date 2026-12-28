//go:build contract

package contract

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/google/uuid"
	"github.com/pact-foundation/pact-go/v2/message"
	"github.com/pact-foundation/pact-go/v2/models"
	"github.com/pact-foundation/pact-go/v2/provider"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/trace"

	"alt/dataplane/connect/datahubapi"
	"alt/domain"
	datahubv1 "alt/gen/proto/services/datahub/v1"
	mqhubv1 "alt/gen/proto/services/mqhub/v1"
	"alt/gen/proto/services/mqhub/v1/mqhubv1connect"
	"alt/shared/driver/mqhub_connect"
	"alt/shared/gateway/event_publisher_gateway"
)

type mqHubRecorder struct {
	mqhubv1connect.UnimplementedMQHubServiceHandler
	published []*mqhubv1.PublishRequest
}

func (r *mqHubRecorder) Publish(_ context.Context, req *connect.Request[mqhubv1.PublishRequest]) (*connect.Response[mqhubv1.PublishResponse], error) {
	r.published = append(r.published, req.Msg)
	return connect.NewResponse(&mqhubv1.PublishResponse{MessageId: "1-0", Success: true}), nil
}

type savedArticle struct {
	pactArticleWritePort
	created bool
}

func (s savedArticle) Archive(context.Context, string, string, string, uuid.UUID) (domain.SavedArticle, error) {
	return domain.SavedArticle{ID: "22222222-2222-4222-8222-222222222222", FeedID: "33333333-3333-4333-8333-333333333333", Created: s.created}, nil
}

// eventFromSave saves an article through the production handler and returns its event in mq-hub's stream format.
func eventFromSave(created bool) message.Handler {
	return func([]models.ProviderState) (message.Body, message.Metadata, error) {
		mqHub := &mqHubRecorder{}
		mux := http.NewServeMux()
		mux.Handle(mqhubv1connect.NewMQHubServiceHandler(mqHub))
		srv := httptest.NewServer(mux)
		defer srv.Close()

		log := slog.New(slog.DiscardHandler)
		publisher := event_publisher_gateway.NewEventPublisherGateway(mqhub_connect.NewClient(srv.URL, true), log)
		h := datahubapi.NewHandler(nil, nil, nil, nil, nil,
			pactSystemUser{}, pactRecentArticles{}, log,
			datahubapi.WithArticleCapabilities(savedArticle{created: created}, pactArticleStore, pactKnowledgeBackfillPort{}),
			datahubapi.WithEventPublisher(publisher),
		)
		traced := trace.ContextWithSpanContext(context.Background(), trace.NewSpanContext(trace.SpanContextConfig{
			TraceID: trace.TraceID{1}, SpanID: trace.SpanID{1},
		}))
		if _, err := h.ArchiveArticle(traced, connect.NewRequest(&datahubv1.ArchiveArticleRequest{
			Url:     "https://example.com/post",
			Title:   "Example",
			Content: "body text",
			UserId:  "11111111-1111-4111-8111-111111111111",
		})); err != nil {
			return nil, nil, err
		}
		if len(mqHub.published) != 1 || mqHub.published[0].GetStream() != mqhub_connect.StreamKeyArticles {
			return nil, nil, errors.New("saving an article must publish exactly one event to " + mqhub_connect.StreamKeyArticles)
		}

		event := mqHub.published[0].GetEvent()
		return map[string]any{
			"event_id":   event.GetEventId(),
			"event_type": event.GetEventType(),
			"source":     event.GetSource(),
			"created_at": event.GetCreatedAt().AsTime().Format(time.RFC3339Nano),
			"payload":    json.RawMessage(event.GetPayload()),
			"metadata":   event.GetMetadata(),
		}, message.Metadata{"contentType": "application/json"}, nil
	}
}

// mq-hub's own verification replays hand-written events, so only this one notices a save that publishes nothing.
func TestSavedArticleEventDataHubContract(t *testing.T) {
	t.Setenv("PACT_URL", "")
	for _, consumer := range []string{"pre-processor", "search-indexer"} {
		t.Run(consumer, func(t *testing.T) {
			require.NoError(t, provider.NewVerifier().VerifyProvider(t, provider.VerifyRequest{
				Provider:          "mq-hub",
				PactFiles:         []string{filepath.Join(pactDir, consumer+"-mq-hub.json")},
				FilterDescription: "an Article(Created|Updated)",
				StateHandlers: noopStates(
					"the articles stream exists",
					"the articles stream exists and an article was updated",
				),
				MessageHandlers: message.Handlers{
					"an ArticleCreated event on alt:events:articles":                  eventFromSave(true),
					"an ArticleCreated fat event with content on alt:events:articles": eventFromSave(true),
					"an ArticleUpdated fat event on alt:events:articles":              eventFromSave(false),
				},
			}))
		})
	}
}
