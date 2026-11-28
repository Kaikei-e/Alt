//go:build contract

package contract

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/pact-foundation/pact-go/v2/consumer"
	"github.com/pact-foundation/pact-go/v2/matchers"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/types/known/timestamppb"

	sovereignv1 "alt/gen/proto/services/sovereign/v1"
)

const (
	takeawayUserID    = "22222222-2222-2222-2222-222222222222"
	takeawayTenantID  = "11111111-1111-1111-1111-111111111111"
	takeawayArticleID = "33333333-3333-3333-3333-333333333333"
	takeawayAnnID     = "55555555-5555-5555-5555-555555555555"
)

func TestListReadingAnnotationsContract_CursorAndHiddenFields(t *testing.T) {
	mockProvider := newSovereignPact(t)

	err := mockProvider.
		AddInteraction().
		Given("a user has takeaways including a hidden and a resolved one").
		UponReceiving("a ListReadingAnnotations request with keyset cursor").
		WithCompleteRequest(consumer.Request{
			Method:  "POST",
			Path:    matchers.String("/services.sovereign.v1.KnowledgeSovereignService/ListReadingAnnotations"),
			Headers: sovereignHeaders(),
			Body: matchers.MapMatcher{
				"userId":             matchers.Like(takeawayUserID),
				"limit":              matchers.Integer(31),
				"cursorCreatedAt":    matchers.Like("2026-11-20T08:00:00Z"),
				"cursorAnnotationId": matchers.Like(takeawayAnnID),
			},
		}).
		WithCompleteResponse(consumer.Response{
			Status: 200,
			Headers: matchers.MapMatcher{
				"Content-Type": matchers.String("application/json"),
			},
			Body: matchers.MapMatcher{
				"annotations": matchers.EachLike(matchers.MapMatcher{
					"annotationId":   matchers.Like(takeawayAnnID),
					"articleId":      matchers.Like(takeawayArticleID),
					"stance":         matchers.Like("question"),
					"excerpt":        matchers.Like("excerpt"),
					"note":           matchers.Like("note"),
					"createdAt":      matchers.Like("2026-11-19T08:00:00Z"),
					"hiddenAt":       matchers.Like("2026-11-21T08:00:00Z"),
					"resolvedAt":     matchers.Like("2026-11-22T08:00:00Z"),
					"resolutionNote": matchers.Like("answered"),
				}, 1),
			},
		}).
		ExecuteTest(t, func(config consumer.MockServerConfig) error {
			client := newSovereignClient(config)
			resp, err := client.ListReadingAnnotations(context.Background(), connect.NewRequest(&sovereignv1.ListReadingAnnotationsRequest{
				UserId:             takeawayUserID,
				Limit:              31,
				CursorCreatedAt:    timestamppb.New(time.Date(2026, 11, 20, 8, 0, 0, 0, time.UTC)),
				CursorAnnotationId: takeawayAnnID,
			}))
			if err != nil {
				return fmt.Errorf("ListReadingAnnotations failed: %w", err)
			}
			require.NotEmpty(t, resp.Msg.Annotations)
			a := resp.Msg.Annotations[0]
			assert.NotNil(t, a.HiddenAt)
			assert.NotNil(t, a.ResolvedAt)
			assert.Equal(t, "answered", a.ResolutionNote)
			return nil
		})
	require.NoError(t, err)
}

func TestListReadingAnnotationsContract_ByAnnotationIDs(t *testing.T) {
	mockProvider := newSovereignPact(t)

	err := mockProvider.
		AddInteraction().
		Given("a user has takeaways including a hidden and a resolved one").
		UponReceiving("a ListReadingAnnotations request filtered by annotation ids").
		WithCompleteRequest(consumer.Request{
			Method:  "POST",
			Path:    matchers.String("/services.sovereign.v1.KnowledgeSovereignService/ListReadingAnnotations"),
			Headers: sovereignHeaders(),
			Body: matchers.MapMatcher{
				"userId":        matchers.Like(takeawayUserID),
				"annotationIds": matchers.EachLike(matchers.Like(takeawayAnnID), 1),
			},
		}).
		WithCompleteResponse(consumer.Response{
			Status: 200,
			Headers: matchers.MapMatcher{
				"Content-Type": matchers.String("application/json"),
			},
			Body: matchers.MapMatcher{
				"annotations": matchers.EachLike(matchers.MapMatcher{
					"annotationId": matchers.Like(takeawayAnnID),
					"articleId":    matchers.Like(takeawayArticleID),
					"stance":       matchers.Like("question"),
					"createdAt":    matchers.Like("2026-11-19T08:00:00Z"),
				}, 1),
			},
		}).
		ExecuteTest(t, func(config consumer.MockServerConfig) error {
			client := newSovereignClient(config)
			resp, err := client.ListReadingAnnotations(context.Background(), connect.NewRequest(&sovereignv1.ListReadingAnnotationsRequest{
				UserId:        takeawayUserID,
				AnnotationIds: []string{takeawayAnnID},
			}))
			if err != nil {
				return fmt.Errorf("ListReadingAnnotations failed: %w", err)
			}
			require.Len(t, resp.Msg.Annotations, 1)
			return nil
		})
	require.NoError(t, err)
}

func TestListReadingSourcesInWindowContract_LimitNewestFirst(t *testing.T) {
	mockProvider := newSovereignPact(t)

	from := time.Date(2026, 11, 26, 0, 0, 0, 0, time.UTC)
	to := time.Date(2026, 11, 28, 0, 0, 0, 0, time.UTC)

	err := mockProvider.
		AddInteraction().
		Given("a user has reading sources recorded within a 30-day window").
		UponReceiving("a ListReadingSourcesInWindow request with limit and newest_first").
		WithCompleteRequest(consumer.Request{
			Method:  "POST",
			Path:    matchers.String("/services.sovereign.v1.KnowledgeSovereignService/ListReadingSourcesInWindow"),
			Headers: sovereignHeaders(),
			Body: matchers.MapMatcher{
				"userId":      matchers.Like(takeawayUserID),
				"from":        matchers.Like("2026-11-26T00:00:00Z"),
				"to":          matchers.Like("2026-11-28T00:00:00Z"),
				"limit":       matchers.Integer(50),
				"newestFirst": matchers.Like(true),
			},
		}).
		WithCompleteResponse(consumer.Response{
			Status: 200,
			Headers: matchers.MapMatcher{
				"Content-Type": matchers.String("application/json"),
			},
			Body: matchers.MapMatcher{
				"entries": matchers.EachLike(matchers.MapMatcher{
					"articleId":       matchers.Like(takeawayArticleID),
					"firstReadAt":     matchers.Like("2026-11-27T08:00:00Z"),
					"readRuleVersion": matchers.Integer(1),
				}, 1),
			},
		}).
		ExecuteTest(t, func(config consumer.MockServerConfig) error {
			client := newSovereignClient(config)
			resp, err := client.ListReadingSourcesInWindow(context.Background(), connect.NewRequest(&sovereignv1.ListReadingSourcesInWindowRequest{
				UserId:      takeawayUserID,
				From:        timestamppb.New(from),
				To:          timestamppb.New(to),
				Limit:       50,
				NewestFirst: true,
			}))
			if err != nil {
				return fmt.Errorf("ListReadingSourcesInWindow failed: %w", err)
			}
			require.NotEmpty(t, resp.Msg.Entries)
			return nil
		})
	require.NoError(t, err)
}

func TestListReadingThemeIdsForArticlesContract(t *testing.T) {
	mockProvider := newSovereignPact(t)

	const themeID = "44444444-4444-4444-4444-444444444444"

	err := mockProvider.
		AddInteraction().
		Given("reading themes exist for the user").
		UponReceiving("a ListReadingThemeIdsForArticles request").
		WithCompleteRequest(consumer.Request{
			Method:  "POST",
			Path:    matchers.String("/services.sovereign.v1.KnowledgeSovereignService/ListReadingThemeIdsForArticles"),
			Headers: sovereignHeaders(),
			Body: matchers.MapMatcher{
				"userId":     matchers.Like(takeawayUserID),
				"articleIds": matchers.EachLike(matchers.Like(takeawayArticleID), 1),
			},
		}).
		WithCompleteResponse(consumer.Response{
			Status: 200,
			Headers: matchers.MapMatcher{
				"Content-Type": matchers.String("application/json"),
			},
			Body: matchers.MapMatcher{
				"entries": matchers.EachLike(matchers.MapMatcher{
					"articleId": matchers.Like(takeawayArticleID),
					"themeIds":  matchers.EachLike(matchers.Like(themeID), 1),
				}, 1),
			},
		}).
		ExecuteTest(t, func(config consumer.MockServerConfig) error {
			client := newSovereignClient(config)
			resp, err := client.ListReadingThemeIdsForArticles(context.Background(), connect.NewRequest(&sovereignv1.ListReadingThemeIdsForArticlesRequest{
				UserId:     takeawayUserID,
				ArticleIds: []string{takeawayArticleID},
			}))
			if err != nil {
				return fmt.Errorf("ListReadingThemeIdsForArticles failed: %w", err)
			}
			require.Len(t, resp.Msg.Entries, 1)
			assert.Equal(t, []string{themeID}, resp.Msg.Entries[0].ThemeIds)
			return nil
		})
	require.NoError(t, err)
}

func TestListReadingConnectionsContract(t *testing.T) {
	mockProvider := newSovereignPact(t)

	const originID = "66666666-6666-6666-6666-666666666666"

	err := mockProvider.
		AddInteraction().
		Given("a user has proposed reading connections at threshold version 1").
		UponReceiving("a ListReadingConnections request").
		WithCompleteRequest(consumer.Request{
			Method:  "POST",
			Path:    matchers.String("/services.sovereign.v1.KnowledgeSovereignService/ListReadingConnections"),
			Headers: sovereignHeaders(),
			Body: matchers.MapMatcher{
				"userId":           matchers.Like(takeawayUserID),
				"originArticleIds": matchers.EachLike(matchers.Like(originID), 1),
				"thresholdVersion": matchers.Integer(1),
			},
		}).
		WithCompleteResponse(consumer.Response{
			Status: 200,
			Headers: matchers.MapMatcher{
				"Content-Type": matchers.String("application/json"),
			},
			Body: matchers.MapMatcher{
				"connections": matchers.EachLike(matchers.MapMatcher{
					"originArticleId":  matchers.Like(originID),
					"targetArticleId":  matchers.Like(takeawayArticleID),
					"thresholdVersion": matchers.Integer(1),
					"similarity":       matchers.Decimal(0.82),
					"representation":   matchers.Like("first_chunk"),
					"rank":             matchers.Integer(1),
					"proposedAt":       matchers.Like("2026-11-27T08:00:00Z"),
					"judgment":         matchers.Like("connected"),
					"judgedAt":         matchers.Like("2026-11-27T09:00:00Z"),
				}, 1),
				"evaluatedOriginArticleIds": matchers.EachLike(matchers.Like(originID), 1),
			},
		}).
		ExecuteTest(t, func(config consumer.MockServerConfig) error {
			client := newSovereignClient(config)
			resp, err := client.ListReadingConnections(context.Background(), connect.NewRequest(&sovereignv1.ListReadingConnectionsRequest{
				UserId:           takeawayUserID,
				OriginArticleIds: []string{originID},
				ThresholdVersion: 1,
			}))
			if err != nil {
				return fmt.Errorf("ListReadingConnections failed: %w", err)
			}
			require.Len(t, resp.Msg.Connections, 1)
			assert.Equal(t, "connected", resp.Msg.Connections[0].Judgment)
			assert.Equal(t, []string{originID}, resp.Msg.EvaluatedOriginArticleIds)
			return nil
		})
	require.NoError(t, err)
}

func assertAppendAnnotationEventContract(t *testing.T, eventType, state, dedupePrefix string, payload map[string]any) {
	t.Helper()
	mockProvider := newSovereignPact(t)

	const eventID = "019a0000-0008-7000-8000-000000000008"
	occurredAt := time.Date(2026, 11, 28, 9, 0, 0, 0, time.UTC)
	dedupeKey := dedupePrefix + takeawayAnnID

	raw, err := json.Marshal(payload)
	require.NoError(t, err)
	encoded := base64.StdEncoding.EncodeToString(raw)

	err = mockProvider.
		AddInteraction().
		Given(state).
		UponReceiving("an AppendKnowledgeEvent request for "+eventType).
		WithCompleteRequest(consumer.Request{
			Method:  "POST",
			Path:    matchers.String("/services.sovereign.v1.KnowledgeSovereignService/AppendKnowledgeEvent"),
			Headers: sovereignHeaders(),
			Body: matchers.MapMatcher{
				"event": matchers.StructMatcher{
					"eventId":       matchers.Like(eventID),
					"occurredAt":    matchers.Like("2026-11-28T09:00:00Z"),
					"tenantId":      matchers.Like(takeawayTenantID),
					"userId":        matchers.Like(takeawayUserID),
					"actorType":     matchers.String("user"),
					"actorId":       matchers.Like(takeawayUserID),
					"eventType":     matchers.String(eventType),
					"aggregateType": matchers.String("reading_annotation"),
					"aggregateId":   matchers.Like(takeawayAnnID),
					"dedupeKey":     matchers.Like(dedupeKey),
					"payload":       matchers.Like(encoded),
				},
			},
		}).
		WithCompleteResponse(consumer.Response{
			Status: 200,
			Headers: matchers.MapMatcher{
				"Content-Type": matchers.String("application/json"),
			},
			Body: matchers.MapMatcher{
				"eventSeq": matchers.Like("124"),
			},
		}).
		ExecuteTest(t, func(config consumer.MockServerConfig) error {
			client := newSovereignClient(config)
			_, err := client.AppendKnowledgeEvent(context.Background(), connect.NewRequest(&sovereignv1.AppendKnowledgeEventRequest{
				Event: &sovereignv1.KnowledgeEvent{
					EventId:       eventID,
					OccurredAt:    timestamppb.New(occurredAt),
					TenantId:      takeawayTenantID,
					UserId:        takeawayUserID,
					ActorType:     "user",
					ActorId:       takeawayUserID,
					EventType:     eventType,
					AggregateType: "reading_annotation",
					AggregateId:   takeawayAnnID,
					DedupeKey:     dedupeKey,
					Payload:       raw,
				},
			}))
			return err
		})
	assert.NoError(t, err)
}

func TestAppendKnowledgeEvent_ReadingAnnotationHidden(t *testing.T) {
	assertAppendAnnotationEventContract(t,
		"reading.annotation_hidden.v1",
		"alt-backend may append annotation hidden events",
		"reading.annotation_hidden:",
		map[string]any{"annotation_id": takeawayAnnID, "hidden_at": "2026-11-28T09:00:00Z"},
	)
}

func TestAppendKnowledgeEvent_ReadingAnnotationResolved(t *testing.T) {
	assertAppendAnnotationEventContract(t,
		"reading.annotation_resolved.v1",
		"alt-backend may append annotation resolved events",
		"reading.annotation_resolved:",
		map[string]any{"annotation_id": takeawayAnnID, "resolved_at": "2026-11-28T09:00:00Z", "resolution_note": "answered"},
	)
}
