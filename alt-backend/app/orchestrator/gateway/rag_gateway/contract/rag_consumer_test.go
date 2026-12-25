//go:build contract

// Pact CDC: alt-backend → rag-orchestrator.
//
// Pins the document ownership requirement on cross-service RAG indexing:
// POST /internal/rag/index/upsert requires user_id on every article upsert.
// POST /v1/documents/owners accepts batch owner backfills.
package contract

import (
	"context"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"alt/adapter/augur_adapter"
	"alt/orchestrator/gateway/rag_gateway"
	"alt/orchestrator/port/rag_integration_port"
	"alt/orchestrator/port/reading_connection_port"

	"github.com/pact-foundation/pact-go/v2/consumer"
	"github.com/pact-foundation/pact-go/v2/matchers"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const pactDir = "../../../../../pacts"

const (
	consumerBackend = "alt-backend"
	providerRag     = "rag-orchestrator"
	uuidLikePattern = `^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`
	testRagAPIToken = "test-rag-api-token-minimum-24-characters-long"
)

func newRagOrchestratorPact(t *testing.T) *consumer.V3HTTPMockProvider {
	t.Helper()
	mockProvider, err := consumer.NewV3Pact(consumer.MockHTTPProviderConfig{
		Consumer: consumerBackend,
		Provider: providerRag,
		PactDir:  filepath.Join(pactDir),
	})
	require.NoError(t, err)
	return mockProvider
}

func jsonRequestHeaders() matchers.MapMatcher {
	return matchers.MapMatcher{
		"Content-Type":  matchers.String("application/json"),
		"Authorization": matchers.Regex("Bearer "+testRagAPIToken, `^Bearer .+$`),
	}
}

func jsonResponseHeaders() matchers.MapMatcher {
	return matchers.MapMatcher{"Content-Type": matchers.Regex("application/json; charset=UTF-8", `^application/json.*`)}
}

// rag-orchestrator orders two texts of one article by updated_at, so the request must carry it to the microsecond.
func TestUpsertIndexContract(t *testing.T) {
	for _, tt := range []struct {
		state, request, answer string
	}{
		{"rag-orchestrator accepts article upserts with owner", "an UpsertIndex request from alt-backend", "indexed"},
		{"rag-orchestrator holds a newer text of the article", "an UpsertIndex request from alt-backend with an older text", "dropped"},
	} {
		t.Run(tt.answer, func(t *testing.T) {
			err := newRagOrchestratorPact(t).
				AddInteraction().
				Given(tt.state).
				UponReceiving(tt.request).
				WithCompleteRequest(consumer.Request{
					Method:  "POST",
					Path:    matchers.String("/internal/rag/index/upsert"),
					Headers: jsonRequestHeaders(),
					Body: matchers.MapMatcher{
						"article_id":   matchers.Regex("6f1a2f7e-1f1e-4c2a-9a3e-5b6c7d8e9f01", uuidLikePattern),
						"user_id":      matchers.Regex("11111111-2222-3333-4444-555555555555", uuidLikePattern),
						"title":        matchers.Like("Test Article Title"),
						"url":          matchers.Like("https://example.com/article"),
						"body":         matchers.Like("Full text content of the article to be indexed for RAG retrieval."),
						"published_at": matchers.Like("2026-09-20T10:00:00Z"),
						"updated_at":   matchers.String("2026-09-20T10:00:00.123456Z"),
					},
				}).
				WithCompleteResponse(consumer.Response{
					Status:  200,
					Headers: jsonResponseHeaders(),
					Body: matchers.MapMatcher{
						"status": matchers.Like(tt.answer),
					},
				}).
				ExecuteTest(t, func(config consumer.MockServerConfig) error {
					client, err := rag_gateway.NewClientWithResponses(
						fmt.Sprintf("http://%s:%d", config.Host, config.Port),
						rag_gateway.WithBearerToken(testRagAPIToken),
					)
					if err != nil {
						return fmt.Errorf("create rag client: %w", err)
					}
					adapter := augur_adapter.NewAugurAdapter(client)
					pubAt := time.Date(2026, 9, 20, 10, 0, 0, 0, time.UTC)
					savedAt := time.Date(2026, 9, 20, 10, 0, 0, 123456000, time.UTC)
					return adapter.UpsertArticle(context.Background(), rag_integration_port.UpsertArticleInput{
						ArticleID:   "6f1a2f7e-1f1e-4c2a-9a3e-5b6c7d8e9f01",
						UserID:      "11111111-2222-3333-4444-555555555555",
						Title:       "Test Article Title",
						URL:         "https://example.com/article",
						Body:        "Full text content of the article to be indexed for RAG retrieval.",
						PublishedAt: &pubAt,
						UpdatedAt:   &savedAt,
					})
				})
			require.NoError(t, err)
		})
	}
}

func TestBackfillDocumentOwnersContract(t *testing.T) {
	mockProvider := newRagOrchestratorPact(t)

	err := mockProvider.
		AddInteraction().
		Given("rag-orchestrator accepts document owner backfill").
		UponReceiving("a BackfillDocumentOwners request from alt-backend").
		WithCompleteRequest(consumer.Request{
			Method:  "POST",
			Path:    matchers.String("/v1/documents/owners"),
			Headers: jsonRequestHeaders(),
			Body: matchers.MapMatcher{
				"items": matchers.EachLike(map[string]interface{}{
					"article_id": matchers.Regex("6f1a2f7e-1f1e-4c2a-9a3e-5b6c7d8e9f01", uuidLikePattern),
					"user_id":    matchers.Regex("11111111-2222-3333-4444-555555555555", uuidLikePattern),
				}, 1),
			},
		}).
		WithCompleteResponse(consumer.Response{
			Status:  200,
			Headers: jsonResponseHeaders(),
			Body: matchers.MapMatcher{
				"updated":     matchers.Like(1),
				"already_set": matchers.Like(0),
				"not_found":   matchers.Like(0),
			},
		}).
		ExecuteTest(t, func(config consumer.MockServerConfig) error {
			client, err := rag_gateway.NewClientWithResponses(
				fmt.Sprintf("http://%s:%d", config.Host, config.Port),
				rag_gateway.WithBearerToken(testRagAPIToken),
			)
			if err != nil {
				return fmt.Errorf("create rag client: %w", err)
			}
			resp, err := client.BackfillDocumentOwnersWithResponse(context.Background(), rag_gateway.BackfillDocumentOwnersJSONRequestBody{
				Items: []rag_gateway.OwnerBackfillItem{
					{
						ArticleId: "6f1a2f7e-1f1e-4c2a-9a3e-5b6c7d8e9f01",
						UserId:    "11111111-2222-3333-4444-555555555555",
					},
				},
			})
			if err != nil {
				return fmt.Errorf("call BackfillDocumentOwners: %w", err)
			}
			require.NotNil(t, resp)
			assert.Equal(t, 200, resp.StatusCode())
			require.NotNil(t, resp.JSON200)
			assert.Equal(t, int64(1), resp.JSON200.Updated)
			return nil
		})
	require.NoError(t, err)
}

func TestRetrieveContextContract(t *testing.T) {
	mockProvider := newRagOrchestratorPact(t)

	err := mockProvider.
		AddInteraction().
		Given("rag-orchestrator retrieves context for query with owner").
		UponReceiving("a RetrieveContext request from alt-backend").
		WithCompleteRequest(consumer.Request{
			Method:  "POST",
			Path:    matchers.String("/v1/rag/retrieve"),
			Headers: jsonRequestHeaders(),
			Body: matchers.MapMatcher{
				"query":                 matchers.Like("test search query"),
				"user_id":               matchers.Regex("11111111-2222-3333-4444-555555555555", uuidLikePattern),
				"candidate_article_ids": matchers.EachLike(matchers.String("6f1a2f7e-1f1e-4c2a-9a3e-5b6c7d8e9f01"), 1),
			},
		}).
		WithCompleteResponse(consumer.Response{
			Status:  200,
			Headers: jsonResponseHeaders(),
			Body: matchers.MapMatcher{
				"contexts": matchers.EachLike(map[string]interface{}{
					"chunk_id":         matchers.Like("chunk-1"),
					"chunk_text":       matchers.Like("sample chunk text"),
					"url":              matchers.Like("https://example.com/article"),
					"title":            matchers.Like("Test Article"),
					"published_at":     matchers.Like("2026-09-20T10:00:00Z"),
					"score":            matchers.Like(0.95),
					"document_version": matchers.Like(1),
				}, 1),
			},
		}).
		ExecuteTest(t, func(config consumer.MockServerConfig) error {
			client, err := rag_gateway.NewClientWithResponses(
				fmt.Sprintf("http://%s:%d", config.Host, config.Port),
				rag_gateway.WithBearerToken(testRagAPIToken),
			)
			if err != nil {
				return fmt.Errorf("create rag client: %w", err)
			}
			adapter := augur_adapter.NewAugurAdapter(client)
			contexts, err := adapter.RetrieveContext(context.Background(), "test search query", []string{"6f1a2f7e-1f1e-4c2a-9a3e-5b6c7d8e9f01"}, "11111111-2222-3333-4444-555555555555")
			if err != nil {
				return fmt.Errorf("call RetrieveContext: %w", err)
			}
			require.Len(t, contexts, 1)
			assert.Equal(t, "sample chunk text", contexts[0].ChunkText)
			assert.Equal(t, "https://example.com/article", contexts[0].URL)
			assert.Equal(t, "Test Article", contexts[0].Title)
			assert.InDelta(t, float32(0.95), contexts[0].Score, 0.01)
			assert.Equal(t, int64(1), contexts[0].DocumentVersion)
			return nil
		})
	require.NoError(t, err)
}

const (
	similaritySeedID  = "6f1a2f7e-1f1e-4c2a-9a3e-5b6c7d8e9f01"
	similarityCandID  = "7a2b3c4d-1f1e-4c2a-9a3e-5b6c7d8e9f02"
	similarityUserID  = "11111111-2222-3333-4444-555555555555"
	similarityPath    = "/internal/rag/candidate-similarity"
	similarityRepFull = "chunk_mean"
)

func similarityRequest(userID string) consumer.Request {
	return consumer.Request{
		Method:  "POST",
		Path:    matchers.String(similarityPath),
		Headers: jsonRequestHeaders(),
		Body: matchers.MapMatcher{
			"seed_article_id":       matchers.Regex(similaritySeedID, uuidLikePattern),
			"candidate_article_ids": matchers.EachLike(matchers.String(similarityCandID), 1),
			"representation":        matchers.String(similarityRepFull),
			"user_id":               matchers.String(userID),
		},
	}
}

func newSimilarityGateway(config consumer.MockServerConfig) (*rag_gateway.CandidateSimilarityGateway, error) {
	return rag_gateway.NewCandidateSimilarityGateway(
		fmt.Sprintf("http://%s:%d", config.Host, config.Port),
		rag_gateway.WithBearerToken(testRagAPIToken),
	)
}

func TestCandidateSimilarityContract_Scored(t *testing.T) {
	mockProvider := newRagOrchestratorPact(t)

	err := mockProvider.
		AddInteraction().
		Given("rag-orchestrator scores candidates for an indexed seed article").
		UponReceiving("a CandidateSimilarity request from alt-backend for an indexed seed").
		WithCompleteRequest(similarityRequest(similarityUserID)).
		WithCompleteResponse(consumer.Response{
			Status:  200,
			Headers: jsonResponseHeaders(),
			Body: matchers.MapMatcher{
				"seed_indexed":                 matchers.Like(true),
				"candidates_without_embedding": matchers.Like(1),
				"results": matchers.EachLike(map[string]interface{}{
					"article_id": matchers.Like(similarityCandID),
					"similarity": matchers.Like(0.91),
				}, 1),
			},
		}).
		ExecuteTest(t, func(config consumer.MockServerConfig) error {
			gw, err := newSimilarityGateway(config)
			if err != nil {
				return err
			}
			got, err := gw.FindSimilarAmong(context.Background(), similarityUserID, similaritySeedID, []string{similarityCandID}, similarityRepFull)
			if err != nil {
				return err
			}
			assert.True(t, got.SeedIndexed)
			assert.Equal(t, 1, got.CandidatesWithoutEmbedding)
			require.Len(t, got.Results, 1)
			assert.NotEmpty(t, got.Results[0].ArticleID)
			assert.InDelta(t, 0.91, got.Results[0].Similarity, 0.5)
			return nil
		})
	require.NoError(t, err)
}

func TestCandidateSimilarityContract_SeedNotIndexed(t *testing.T) {
	mockProvider := newRagOrchestratorPact(t)

	err := mockProvider.
		AddInteraction().
		Given("rag-orchestrator has no embedding for the seed article").
		UponReceiving("a CandidateSimilarity request from alt-backend for an unindexed seed").
		WithCompleteRequest(similarityRequest(similarityUserID)).
		WithCompleteResponse(consumer.Response{
			Status:  200,
			Headers: jsonResponseHeaders(),
			Body: map[string]interface{}{
				"seed_indexed":                 matchers.Like(false),
				"candidates_without_embedding": matchers.Like(0),
				"results":                      []interface{}{},
			},
		}).
		ExecuteTest(t, func(config consumer.MockServerConfig) error {
			gw, err := newSimilarityGateway(config)
			if err != nil {
				return err
			}
			got, err := gw.FindSimilarAmong(context.Background(), similarityUserID, similaritySeedID, []string{similarityCandID}, similarityRepFull)
			if err != nil {
				return err
			}
			assert.False(t, got.SeedIndexed)
			assert.Empty(t, got.Results)
			return nil
		})
	require.NoError(t, err)
}

func TestCandidateSimilarityContract_BadRequest(t *testing.T) {
	mockProvider := newRagOrchestratorPact(t)

	// The gateway only rejects blank ids, so a non-UUID user_id reaches the
	// provider, which answers 400.
	err := mockProvider.
		AddInteraction().
		Given("rag-orchestrator rejects a malformed candidate similarity request").
		UponReceiving("a CandidateSimilarity request from alt-backend with an invalid user_id").
		WithCompleteRequest(similarityRequest("not-a-uuid")).
		WithCompleteResponse(consumer.Response{
			Status:  400,
			Headers: jsonResponseHeaders(),
			Body:    matchers.MapMatcher{"error": matchers.Like("invalid user_id")},
		}).
		ExecuteTest(t, func(config consumer.MockServerConfig) error {
			gw, err := newSimilarityGateway(config)
			if err != nil {
				return err
			}
			_, err = gw.FindSimilarAmong(context.Background(), "not-a-uuid", similaritySeedID, []string{similarityCandID}, similarityRepFull)
			assert.ErrorIs(t, err, reading_connection_port.ErrInvalidRequest)
			return nil
		})
	require.NoError(t, err)
}

// Empty and oversized candidate sets are rejected before any HTTP call, so
// there is no interaction to pin; the gateway is pointed at a closed port and
// must neither dial it nor report a transport error.
func TestCandidateSimilarityContract_NoCallCases(t *testing.T) {
	gw, err := rag_gateway.NewCandidateSimilarityGateway("http://127.0.0.1:1")
	require.NoError(t, err)

	got, err := gw.FindSimilarAmong(context.Background(), similarityUserID, similaritySeedID, nil, similarityRepFull)
	require.NoError(t, err)
	assert.Empty(t, got.Results)

	tooMany := make([]string, reading_connection_port.MaxCandidates+1)
	_, err = gw.FindSimilarAmong(context.Background(), similarityUserID, similaritySeedID, tooMany, similarityRepFull)
	assert.ErrorIs(t, err, reading_connection_port.ErrTooManyCandidates)
}
