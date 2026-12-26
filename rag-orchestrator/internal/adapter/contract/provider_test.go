//go:build contract

// Package contract contains Provider Verification tests for rag-orchestrator.
// It verifies that rag-orchestrator's HTTP endpoints satisfy consumer contracts,
// notably alt-backend's contract for article upsert, document owner backfill,
// and retrieve context scoping.
package contract

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"sync/atomic"
	"testing"
	"time"

	"rag-orchestrator/internal/adapter/rag_http"
	"rag-orchestrator/internal/adapter/rag_http/openapi"
	"rag-orchestrator/internal/domain"
	"rag-orchestrator/internal/indextest"
	"rag-orchestrator/internal/middleware"
	"rag-orchestrator/internal/usecase"

	"rag-orchestrator/internal/httpserver"

	"github.com/google/uuid"
	"github.com/labstack/echo/v5"
	"github.com/pact-foundation/pact-go/v2/models"
	"github.com/pact-foundation/pact-go/v2/provider"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// providerIndexUsecase runs the real Upsert, because the contract depends on which text stays in the index.
type providerIndexUsecase struct {
	usecase.IndexArticleUsecase
}

func (providerIndexUsecase) BackfillOwners(_ context.Context, items []usecase.OwnerBackfillItem) (usecase.OwnerBackfillResult, error) {
	return usecase.OwnerBackfillResult{
		Updated:    int64(len(items)),
		AlreadySet: 0,
		NotFound:   0,
	}, nil
}

type providerFakeRetrieveUsecase struct{}

func (f *providerFakeRetrieveUsecase) Execute(_ context.Context, _ usecase.RetrieveContextInput) (*usecase.RetrieveContextOutput, error) {
	return &usecase.RetrieveContextOutput{
		Contexts: []usecase.ContextItem{
			{
				ChunkID:         uuid.MustParse("11111111-2222-3333-4444-555555555555"),
				ChunkText:       "sample chunk text",
				URL:             "https://example.com/article",
				Title:           "Test Article",
				PublishedAt:     "2026-09-20T10:00:00Z",
				Score:           0.95,
				DocumentVersion: 1,
			},
		},
	}, nil
}

// providerFakeCandidateSimilarityUsecase answers by provider state: seedIndexed
// is flipped by the state handlers before each interaction replays.
type providerFakeCandidateSimilarityUsecase struct {
	seedIndexed atomic.Bool
}

func (f *providerFakeCandidateSimilarityUsecase) Execute(_ context.Context, in usecase.CandidateSimilarityInput) (*usecase.CandidateSimilarityOutput, error) {
	if !f.seedIndexed.Load() {
		return &usecase.CandidateSimilarityOutput{SeedIndexed: false, Results: []domain.CandidateSimilarityItem{}}, nil
	}
	return &usecase.CandidateSimilarityOutput{
		SeedIndexed:                true,
		CandidatesWithoutEmbedding: 1,
		Results: []domain.CandidateSimilarityItem{
			{ArticleID: in.CandidateArticleIDs[0], Similarity: 0.91},
		},
	}, nil
}

const providerContractToken = "test-rag-api-token-minimum-24-characters-long"

func startRagProviderServer(t *testing.T, index *indextest.Index, similarityUC usecase.CandidateSimilarityUsecase) int {
	t.Helper()

	e := echo.New()
	logger := slog.New(slog.NewJSONHandler(io.Discard, nil))

	apiAuthMW := middleware.NewAPIAuthMiddleware(providerContractToken, true, logger)
	e.Use(apiAuthMW.EchoMiddleware())

	indexUC := providerIndexUsecase{index.Usecase(nil, logger)}
	retrieveUC := &providerFakeRetrieveUsecase{}

	handler := rag_http.NewHandler(retrieveUC, nil, indexUC, nil, nil, logger, rag_http.WithCandidateSimilarity(similarityUC))
	openapi.RegisterHandlers(e, handler)

	l, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)

	port := l.Addr().(*net.TCPAddr).Port

	server := httpserver.New(httpserver.Config{
		Handler: e,
	})

	go func() {
		_ = server.Serve(l)
	}()

	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = server.Shutdown(ctx)
		_ = l.Close()
	})

	return port
}

const (
	altBackendRagPactCandidate1 = "../../../../alt-backend/pacts/alt-backend-rag-orchestrator.json"
	altBackendRagPactCandidate2 = "../../../../pacts/alt-backend-rag-orchestrator.json"
)

func resolveRagProviderPact() string {
	for _, path := range []string{altBackendRagPactCandidate1, altBackendRagPactCandidate2} {
		if _, err := os.Stat(path); err == nil {
			return path
		}
	}
	return ""
}

func TestVerifyAltBackendRagProviderContracts(t *testing.T) {
	brokerURL := os.Getenv("PACT_BROKER_BASE_URL")
	pactFile := resolveRagProviderPact()

	if brokerURL == "" && pactFile == "" {
		t.Fatalf("no broker URL set and local pact not found at %s or %s", altBackendRagPactCandidate1, altBackendRagPactCandidate2)
	}

	similarityUC := &providerFakeCandidateSimilarityUsecase{}
	index := &indextest.Index{}
	port := startRagProviderServer(t, index, similarityUC)
	const newerText = "A text of the same article that was saved a microsecond after the one in the request."
	owner := uuid.MustParse("11111111-2222-3333-4444-555555555555")
	olderTextAnswered := false

	stateHandlers := models.StateHandlers{
		"rag-orchestrator accepts article upserts with owner": func(setup bool, s models.ProviderState) (models.ProviderStateResponse, error) {
			return nil, nil
		},
		"rag-orchestrator holds a newer text of the article": func(setup bool, s models.ProviderState) (models.ProviderStateResponse, error) {
			if setup {
				index.Seed(owner, "Test Article Title", "https://example.com/article", newerText, domain.NewChunker().Version(),
					time.Date(2026, 9, 20, 10, 0, 0, 123457000, time.UTC))
				return nil, nil
			}
			olderTextAnswered = true
			assert.Equal(t, newerText, index.Text(), "the older text of the request must not replace it")
			return nil, nil
		},
		"rag-orchestrator accepts document owner backfill": func(setup bool, s models.ProviderState) (models.ProviderStateResponse, error) {
			return nil, nil
		},
		"rag-orchestrator retrieves context for query with owner": func(setup bool, s models.ProviderState) (models.ProviderStateResponse, error) {
			return nil, nil
		},
		"rag-orchestrator scores candidates for an indexed seed article": func(setup bool, s models.ProviderState) (models.ProviderStateResponse, error) {
			similarityUC.seedIndexed.Store(true)
			return nil, nil
		},
		"rag-orchestrator has no embedding for the seed article": func(setup bool, s models.ProviderState) (models.ProviderStateResponse, error) {
			similarityUC.seedIndexed.Store(false)
			return nil, nil
		},
		"rag-orchestrator rejects a malformed candidate similarity request": func(setup bool, s models.ProviderState) (models.ProviderStateResponse, error) {
			return nil, nil
		},
	}

	verifyRequest := provider.VerifyRequest{
		Provider:           "rag-orchestrator",
		ProviderBaseURL:    fmt.Sprintf("http://127.0.0.1:%d", port),
		StateHandlers:      stateHandlers,
		FailIfNoPactsFound: true,
	}

	if brokerURL != "" {
		verifyRequest.BrokerURL = brokerURL
		verifyRequest.BrokerUsername = os.Getenv("PACT_BROKER_USERNAME")
		verifyRequest.BrokerPassword = os.Getenv("PACT_BROKER_PASSWORD")
		verifyRequest.ConsumerVersionSelectors = []provider.Selector{
			&provider.ConsumerVersionSelector{Consumer: "alt-backend", MainBranch: true},
			&provider.ConsumerVersionSelector{Consumer: "alt-backend", DeployedOrReleased: true},
		}
		if ver := os.Getenv("PACT_PROVIDER_VERSION"); ver != "" {
			verifyRequest.ProviderVersion = ver
			verifyRequest.PublishVerificationResults = true
		}
		if branch := os.Getenv("PACT_PROVIDER_BRANCH"); branch != "" {
			verifyRequest.ProviderBranch = branch
		}
	} else {
		verifyRequest.PactFiles = []string{pactFile}
	}

	verifier := provider.NewVerifier()
	err := verifier.VerifyProvider(t, verifyRequest)
	require.NoError(t, err)
	if brokerURL == "" {
		require.True(t, olderTextAnswered, "the contract about the older text was not replayed")
	}
}
