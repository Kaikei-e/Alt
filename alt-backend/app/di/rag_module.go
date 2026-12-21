package di

import (
	"alt/config"
	"context"
	"log/slog"
	"net/http"
	"os"
	"strings"

	"alt/adapter/augur_adapter"
	"alt/domain"
	"alt/orchestrator/gateway/morning_gateway"
	"alt/orchestrator/gateway/morning_letter_connect_gateway"
	"alt/orchestrator/gateway/rag_connect_gateway"
	"alt/orchestrator/gateway/rag_gateway"
	"alt/orchestrator/gateway/user_feed_gateway"
	"alt/orchestrator/port/morning_letter_port"
	"alt/orchestrator/usecase/answer_chat_usecase"
	"alt/orchestrator/usecase/morning_usecase"
	"alt/orchestrator/usecase/retrieve_context_usecase"
	"alt/tlsutil"
	"alt/utils/authcontext"
)

// RAGModule holds all RAG-domain components.
type RAGModule struct {
	// Adapter (shared across article and RAG modules)
	RagAdapter *augur_adapter.AugurAdapter

	// Usecases
	RetrieveContextUsecase retrieve_context_usecase.RetrieveContextUsecase
	AnswerChatUsecase      answer_chat_usecase.AnswerChatUsecase
	MorningUsecase         morning_letter_port.MorningUsecase
	MorningLetterUsecase   morning_letter_port.MorningLetterUsecase

	// Clients / Ports
	RagConnectClient *rag_connect_gateway.Client
	StreamChatPort   morning_letter_port.StreamChatPort
}

// newRagConnectHTTPClient builds the HTTP client for the rag-orchestrator
// Connect-RPC hop. https scheme => mTLS with the leaf cert from MTLS_CERT_FILE
// / MTLS_KEY_FILE / MTLS_CA_FILE (same files the :9443 listener uses); any
// failure panics so a missing cert can never degrade to plaintext. http
// scheme keeps the historical plaintext client. Both branches log loudly.
func newRagConnectHTTPClient(connectURL string) *http.Client {
	var client *http.Client
	if strings.HasPrefix(connectURL, "https://") {
		var err error
		client, err = tlsutil.NewMTLSClient(
			os.Getenv("MTLS_CERT_FILE"),
			os.Getenv("MTLS_KEY_FILE"),
			os.Getenv("MTLS_CA_FILE"),
		)
		if err != nil {
			slog.Default().Error("rag_connect_mtls_client_failed", "error", err, "url", connectURL)
			panic("rag-orchestrator Connect URL is https but mTLS client construction failed: " + err.Error())
		}
		slog.Default().Info("rag_connect_mtls_enabled", "url", connectURL)
	} else {
		slog.Default().Warn("rag_connect_plaintext", "url", connectURL,
			"reason", "RAG_ORCHESTRATOR_CONNECT_URL is http; X-Alt-User-Id hop is protected by network policy only")
		client = &http.Client{}
	}

	client.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		return http.ErrUseLastResponse
	}
	return client
}

// newRagClientOptions builds the rag-orchestrator REST client options shared by
// every gateway that calls it: bearer token, per-request identity headers and
// the mTLS-aware HTTP client.
func newRagClientOptions(cfg *config.Config) []rag_gateway.ClientOption {
	ragOpts := make([]rag_gateway.ClientOption, 0, 2)
	if cfg.Rag.APIToken != "" {
		ragOpts = append(ragOpts, rag_gateway.WithBearerToken(cfg.Rag.APIToken))
	}
	ragOpts = append(ragOpts, rag_gateway.WithRequestEditorFn(func(ctx context.Context, req *http.Request) error {
		if jwtToken, ok := authcontext.JWTFromContext(ctx); ok && jwtToken != "" {
			req.Header.Set("X-Alt-Backend-Token", jwtToken)
		}
		if user, err := domain.GetUserFromContext(ctx); err == nil && user != nil {
			if user.UserID.String() != "" && user.UserID.String() != "00000000-0000-0000-0000-000000000000" {
				req.Header.Set("X-Alt-User-Id", user.UserID.String())
			}
			if user.TenantID.String() != "" && user.TenantID.String() != "00000000-0000-0000-0000-000000000000" {
				req.Header.Set("X-Alt-Tenant-Id", user.TenantID.String())
			}
		}
		return nil
	}))
	ragRESTHTTPClient := newRagConnectHTTPClient(cfg.Rag.OrchestratorURL)
	ragOpts = append(ragOpts, rag_gateway.WithHTTPClient(ragRESTHTTPClient))

	return ragOpts
}

func newRAGModule(infra *InfraModule, feed *FeedModule) *RAGModule {
	cfg := infra.Config

	ragOpts := newRagClientOptions(cfg)
	ragClient, err := rag_gateway.NewClientWithResponses(cfg.Rag.OrchestratorURL, ragOpts...)
	if err != nil {
		panic("Failed to create RAG client: " + err.Error())
	}
	ragAdapter := augur_adapter.NewAugurAdapter(ragClient)

	ragRetrieveContextUC := retrieve_context_usecase.NewRetrieveContextUsecase(feed.SearchFeedMeilisearchGateway, ragAdapter)
	answerChatUC := answer_chat_usecase.NewAnswerChatUsecase(ragAdapter)

	// RAG Connect-RPC transport. An https:// RAG_ORCHESTRATOR_CONNECT_URL
	// means rag-orchestrator's listener runs PEER_IDENTITY_MODE=mtls and this
	// service must present its pki-agent leaf cert; failing to build that
	// transport is a startup error, never a plaintext fallback.
	ragConnectHTTPClient := newRagConnectHTTPClient(cfg.Rag.OrchestratorConnectURL)

	// RAG Connect-RPC client (for direct Connect-RPC communication with rag-orchestrator)
	ragConnectClient := rag_connect_gateway.NewClient(ragConnectHTTPClient, cfg.Rag.OrchestratorConnectURL, slog.Default())

	// MorningLetter Connect-RPC gateway (calls rag-orchestrator)
	morningLetterConnectGw := morning_letter_connect_gateway.NewGateway(ragConnectHTTPClient, cfg.Rag.OrchestratorConnectURL, slog.Default())

	// Morning letter usecase
	userFeedGw := user_feed_gateway.NewGateway(infra.StatsGateway)
	morningGw := morning_gateway.NewMorningGatewayWithConfig(infra.ArticleBatchGateway, infra.RecapWorkerHTTPClient, cfg.Recap.WorkerURL)
	morningUC := morning_usecase.NewMorningUsecase(morningGw, userFeedGw)

	// Morning Letter v2 read usecase + v3 enrichment ports.
	//
	// The article batch read is alt-data-hub's since ADR-000954 Wave 3 batch 2
	// (catalog §2.C W3-C5) and the feed-title batch from the feed gateway
	// (catalog §2.H W3-H12). The two enrichment ports come from different
	// gateways rather than from the one repository that used to satisfy both
	// by method promotion — which is the point: each names the capability it
	// uses. SearchIndexerDriver provides the related-articles fan-out.
	morningLetterGw := morning_gateway.NewMorningLetterGatewayWithConfig(infra.ArticleBatchGateway, infra.RecapWorkerHTTPClient, cfg.Recap.WorkerURL)
	morningLetterUC := morning_usecase.NewMorningLetterUsecaseWithEnrichment(
		morningLetterGw,
		userFeedGw,
		infra.ArticleBatchGateway,
		infra.FeedGateway,
		infra.SearchIndexerDriver,
	)

	return &RAGModule{
		RagAdapter:             ragAdapter,
		RetrieveContextUsecase: ragRetrieveContextUC,
		AnswerChatUsecase:      answerChatUC,
		MorningUsecase:         morningUC,
		MorningLetterUsecase:   morningLetterUC,
		RagConnectClient:       ragConnectClient,
		StreamChatPort:         morningLetterConnectGw,
	}
}
