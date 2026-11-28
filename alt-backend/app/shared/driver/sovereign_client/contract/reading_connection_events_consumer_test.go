//go:build contract

package contract

import (
	"context"
	"encoding/base64"
	"encoding/json"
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
	connectionOriginID = "66666666-6666-6666-6666-666666666666"
	connectionTargetID = "33333333-3333-3333-3333-333333333333"
)

func assertAppendConnectionEventContract(t *testing.T, eventType, state, dedupeKey string, payload map[string]any) {
	t.Helper()
	mockProvider := newSovereignPact(t)

	const eventID = "019a0000-0009-7000-8000-000000000009"
	occurredAt := time.Date(2026, 11, 28, 9, 0, 0, 0, time.UTC)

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
					"aggregateType": matchers.String("reading_connection"),
					"aggregateId":   matchers.Like(connectionOriginID),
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
				"eventSeq": matchers.Like("125"),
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
					AggregateType: "reading_connection",
					AggregateId:   connectionOriginID,
					DedupeKey:     dedupeKey,
					Payload:       raw,
				},
			}))
			return err
		})
	assert.NoError(t, err)
}

func TestAppendKnowledgeEvent_ReadingConnectionProposed(t *testing.T) {
	assertAppendConnectionEventContract(t,
		"reading.connection_proposed.v1",
		"alt-backend may append connection proposed events",
		"reading.connection_proposed:"+takeawayUserID+":"+connectionOriginID+":"+connectionTargetID+":1",
		map[string]any{
			"origin_article_id": connectionOriginID,
			"target_article_id": connectionTargetID,
			"threshold_version": 1,
			"similarity":        0.82,
			"representation":    "first_chunk",
			"rank":              1,
			"proposed_at":       "2026-11-28T09:00:00Z",
		},
	)
}

func TestAppendKnowledgeEvent_ReadingConnectionsEvaluated(t *testing.T) {
	assertAppendConnectionEventContract(t,
		"reading.connections_evaluated.v1",
		"alt-backend may append connections evaluated events",
		"reading.connections_evaluated:"+takeawayUserID+":"+connectionOriginID+":1",
		map[string]any{
			"origin_article_id":            connectionOriginID,
			"threshold_version":            1,
			"representation":               "first_chunk",
			"min_similarity":               0.7,
			"candidate_count":              120,
			"truncated":                    false,
			"proposed_count":               1,
			"candidates_without_embedding": 3,
			"target_article_ids":           []string{connectionTargetID},
			"evaluated_at":                 "2026-11-28T09:00:00Z",
		},
	)
}

func TestAppendKnowledgeEvent_ReadingConnectionJudged(t *testing.T) {
	assertAppendConnectionEventContract(t,
		"reading.connection_judged.v1",
		"alt-backend may append connection judged events",
		"reading.connection_judged:019a0000-000a-7000-8000-00000000000a",
		map[string]any{
			"origin_article_id": connectionOriginID,
			"target_article_id": connectionTargetID,
			"threshold_version": 1,
			"judgment":          "connected",
			"judged_at":         "2026-11-28T09:00:00Z",
		},
	)
}
