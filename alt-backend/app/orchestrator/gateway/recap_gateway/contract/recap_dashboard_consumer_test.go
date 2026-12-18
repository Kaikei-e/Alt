//go:build contract

// Pact CDC: alt-backend -> recap-worker dashboard & generate endpoints.
package contract

import (
	"context"
	"fmt"
	"net/http"
	"testing"

	"alt/orchestrator/gateway/dashboard_gateway"

	"github.com/pact-foundation/pact-go/v2/consumer"
	"github.com/pact-foundation/pact-go/v2/matchers"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGetJobProgressContract(t *testing.T) {
	mockProvider := newRecapWorkerPact(t)
	const userID = "11111111-2222-3333-4444-555555555555"

	err := mockProvider.
		AddInteraction().
		Given("recap job progress exists for a user").
		UponReceiving("a request for dashboard job progress").
		WithCompleteRequest(consumer.Request{
			Method: "GET",
			Path:   matchers.String("/v1/dashboard/job-progress"),
			Query: matchers.MapMatcher{
				"user_id": matchers.Regex(userID, uuidLikePattern),
				"window":  matchers.String("3600"),
				"limit":   matchers.String("50"),
			},
		}).
		WithCompleteResponse(consumer.Response{
			Status:  200,
			Headers: jsonResponseHeaders(),
			Body: map[string]interface{}{
				"active_job": nil,
				"recent_jobs": matchers.EachLike(map[string]interface{}{
					"job_id":         matchers.Regex("22222222-3333-4444-5555-666666666666", uuidLikePattern),
					"status":         matchers.Like("completed"),
					"last_stage":     matchers.Like("persist"),
					"kicked_at":      matchers.Like("2026-12-18T10:00:00Z"),
					"updated_at":     matchers.Like("2026-12-18T10:05:00Z"),
					"duration_secs":  matchers.Like(300),
					"trigger_source": matchers.Like("user"),
					"user_id":        matchers.Regex(userID, uuidLikePattern),
					"status_history": matchers.Like([]interface{}{}),
				}, 1),
				"stats": map[string]interface{}{
					"success_rate_24h":  matchers.Like(0.95),
					"avg_duration_secs": matchers.Like(240),
					"total_jobs_24h":    matchers.Like(10),
					"running_jobs":      matchers.Like(0),
					"failed_jobs_24h":   matchers.Like(1),
				},
				"user_context": map[string]interface{}{
					"user_article_count": matchers.Like(0),
					"user_jobs_count":    matchers.Like(2),
					"user_feed_ids":      matchers.Like([]interface{}{}),
				},
			},
		}).
		ExecuteTest(t, func(config consumer.MockServerConfig) error {
			gw := dashboard_gateway.NewDashboardGatewayWithConfig(&http.Client{}, fmt.Sprintf("http://%s:%d", config.Host, config.Port))
			body, err := gw.GetJobProgress(context.Background(), userID, 3600, 50)
			if err != nil {
				return fmt.Errorf("GetJobProgress failed: %w", err)
			}
			assert.NotEmpty(t, body)
			return nil
		})
	require.NoError(t, err)
}

func TestGetJobStatsContract(t *testing.T) {
	mockProvider := newRecapWorkerPact(t)

	err := mockProvider.
		AddInteraction().
		Given("recap job statistics exist").
		UponReceiving("a request for dashboard job stats").
		WithCompleteRequest(consumer.Request{
			Method: "GET",
			Path:   matchers.String("/v1/dashboard/job-stats"),
		}).
		WithCompleteResponse(consumer.Response{
			Status:  200,
			Headers: jsonResponseHeaders(),
			Body: map[string]interface{}{
				"success_rate_24h":  matchers.Like(0.95),
				"avg_duration_secs": matchers.Like(240),
				"total_jobs_24h":    matchers.Like(10),
				"running_jobs":      matchers.Like(0),
				"failed_jobs_24h":   matchers.Like(1),
			},
		}).
		ExecuteTest(t, func(config consumer.MockServerConfig) error {
			gw := dashboard_gateway.NewDashboardGatewayWithConfig(&http.Client{}, fmt.Sprintf("http://%s:%d", config.Host, config.Port))
			body, err := gw.GetJobStats(context.Background())
			if err != nil {
				return fmt.Errorf("GetJobStats failed: %w", err)
			}
			assert.NotEmpty(t, body)
			return nil
		})
	require.NoError(t, err)
}

func TestTriggerThreeDaysRecapContract(t *testing.T) {
	mockProvider := newRecapWorkerPact(t)

	err := mockProvider.
		AddInteraction().
		Given("no recap pipeline run is in progress").
		UponReceiving("a request to trigger 3-day recap generation").
		WithCompleteRequest(consumer.Request{
			Method: "POST",
			Path:   matchers.String("/v1/generate/recaps/3days"),
			Headers: matchers.MapMatcher{
				"Content-Type": matchers.Regex("application/json", `^application/json.*`),
			},
			Body: map[string]interface{}{
				"genres": matchers.EachLike("technology", 1),
			},
		}).
		WithCompleteResponse(consumer.Response{
			Status:  202,
			Headers: jsonResponseHeaders(),
			Body: map[string]interface{}{
				"job_id": matchers.Regex("33333333-4444-5555-6666-777777777777", uuidLikePattern),
				"genres": matchers.EachLike("technology", 1),
				"status": matchers.String("accepted"),
			},
		}).
		ExecuteTest(t, func(config consumer.MockServerConfig) error {
			gw := dashboard_gateway.NewDashboardGatewayWithConfig(&http.Client{}, fmt.Sprintf("http://%s:%d", config.Host, config.Port))
			body, status, err := gw.TriggerThreeDaysRecap(context.Background(), []byte(`{"genres":["technology"]}`))
			if err != nil {
				return fmt.Errorf("TriggerThreeDaysRecap failed: %w", err)
			}
			assert.Equal(t, 202, status)
			assert.NotEmpty(t, body)
			return nil
		})
	require.NoError(t, err)
}

func TestTriggerTopicCardsContract(t *testing.T) {
	mockProvider := newRecapWorkerPact(t)

	err := mockProvider.
		AddInteraction().
		Given("cards trigger is configured and idle").
		UponReceiving("a request to trigger topic cards generation").
		WithCompleteRequest(consumer.Request{
			Method: "POST",
			Path:   matchers.String("/v1/generate/topic-cards"),
			Headers: matchers.MapMatcher{
				"Content-Type": matchers.Regex("application/json", `^application/json.*`),
			},
			Body: map[string]interface{}{},
		}).
		WithCompleteResponse(consumer.Response{
			Status:  202,
			Headers: jsonResponseHeaders(),
			Body: map[string]interface{}{
				"job_id": matchers.Regex("44444444-5555-6666-7777-888888888888", uuidLikePattern),
				"genres": matchers.Like([]interface{}{}),
				"status": matchers.String("accepted"),
			},
		}).
		ExecuteTest(t, func(config consumer.MockServerConfig) error {
			gw := dashboard_gateway.NewDashboardGatewayWithConfig(&http.Client{}, fmt.Sprintf("http://%s:%d", config.Host, config.Port))
			body, status, err := gw.TriggerTopicCards(context.Background(), []byte(`{}`))
			if err != nil {
				return fmt.Errorf("TriggerTopicCards failed: %w", err)
			}
			assert.Equal(t, 202, status)
			assert.NotEmpty(t, body)
			return nil
		})
	require.NoError(t, err)
}
