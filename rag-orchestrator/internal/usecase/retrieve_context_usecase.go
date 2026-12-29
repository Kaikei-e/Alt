package usecase

import (
	"context"
	"errors"
	"log/slog"
	"strings"

	"rag-orchestrator/internal/domain"
	"rag-orchestrator/internal/usecase/retrieval"

	"github.com/google/uuid"
)

var (
	// ErrEmptyUserID is returned when RetrieveContextInput.UserID is empty.
	// Scoped retrieval requires an acting user to prevent cross-user data leakage.
	ErrEmptyUserID = errors.New("retrieveContextUsecase: user_id is required")
	// ErrInvalidUserID is returned when RetrieveContextInput.UserID is not a valid UUID.
	ErrInvalidUserID = errors.New("retrieveContextUsecase: user_id must be a valid UUID")
)

// RetrieveContextInput defines the input parameters for RetrieveContext.
type RetrieveContextInput struct {
	Query               string
	UserID              string // Required acting user ID (UUID)
	CandidateArticleIDs []string
	OpenedArticleID     string
	ConversationHistory []domain.Message // Recent turns for query rewriting
	SearchQueries       []string         // Pre-filtered queries from query planner (bypass expand-query)
	Period              *domain.Period   // Publication time the question is limited to; nil means any
}

// RetrieveContextOutput defines the output for RetrieveContext.
type RetrieveContextOutput struct {
	Contexts          []ContextItem
	ExpandedQueries   []string
	SupplementaryInfo []string // Additional context from tools (recaps, tag clouds, etc.)
	ToolsUsed         []string // Names of tools executed during retrieval
	BM25HitCount      int      // Number of BM25 keyword search results (0 = lexical retrieval failed)
	// AgenticDegraded is true when a tool-calling strategy fell back to plain
	// retrieval because the tool chat itself failed. The answer still gets
	// produced, so nothing downstream errors — which is exactly why the flag
	// has to travel with the result instead of only being logged.
	AgenticDegraded bool
	// PreRerankOrder is the fused ranking before the cross-encoder ran, in
	// "chunk:<uuid>" / "article:<id>" form. Carried so an offline evaluator can
	// score the rerank stage's contribution over the RPC surface.
	PreRerankOrder []string
	// RerankApplied reports whether the cross-encoder actually ranked this
	// result set, as opposed to the stage falling back to retrieval scores.
	RerankApplied bool
}

// ContextItem represents a single retrieved chunk with metadata.
type ContextItem struct {
	ChunkText   string
	URL         string
	Title       string
	PublishedAt string // ISO8601 publication date, "" when unknown
	Score       float32
	// ScoreKind declares which space Score lives in. Only a cross-encoder
	// score may be compared against the calibrated quality thresholds; a
	// vector, BM25 or RRF score is a ranking signal and nothing more.
	ScoreKind       domain.ScoreKind
	RerankScore     float32 // Cross-encoder reranker score (meaningful when RerankApplied)
	RerankApplied   bool    // true when RerankScore was produced by the cross-encoder
	DocumentVersion int
	ChunkID         uuid.UUID
	ChunkOrdinal    int
	// ArticleID is the stable alt-db articles.id for this chunk's owning
	// document. Required downstream by Augur to emit kind=ARTICLE citations
	// instead of falling back to UNSPECIFIED / disabled links.
	ArticleID string
}

// RetrieveContextUsecase defines the interface for retrieving context.
type RetrieveContextUsecase interface {
	Execute(ctx context.Context, input RetrieveContextInput) (*RetrieveContextOutput, error)
}

type retrieveContextUsecase struct {
	docRepo        domain.RagDocumentRepository
	chunkRepo      domain.RagChunkRepository
	encoder        domain.VectorEncoder
	llmClient      domain.LLMClient
	searchClient   domain.SearchClient
	queryExpander  domain.QueryExpander
	reranker       domain.Reranker       // Optional: cross-encoder reranking
	bm25Searcher   domain.BM25Searcher   // Optional: BM25 search for hybrid fusion
	hybridSearcher domain.HybridSearcher // Optional: in-DB hybrid search (replaces bm25Searcher)
	dates          domain.PublicationDates
	periodSearcher domain.PeriodSearcher
	config         RetrievalConfig
	logger         *slog.Logger
	graph          *retrieval.RetrievalGraph
}

// RetrieveContextOption is a functional option for configuring the usecase.
type RetrieveContextOption func(*retrieveContextUsecase)

// WithReranker sets an optional cross-encoder reranker.
// If not set or nil, reranking is skipped.
func WithReranker(r domain.Reranker) RetrieveContextOption {
	return func(u *retrieveContextUsecase) {
		u.reranker = r
	}
}

// WithBM25Searcher sets an optional BM25 searcher for hybrid search fusion.
// If not set or nil, pure vector search is used.
func WithBM25Searcher(s domain.BM25Searcher) RetrieveContextOption {
	return func(u *retrieveContextUsecase) {
		u.bm25Searcher = s
	}
}

// WithHybridSearcher sets an in-database hybrid searcher (pgvector + tsvector RRF).
// When set, this replaces the separate BM25 + vector search + application-level fusion.
func WithHybridSearcher(h domain.HybridSearcher) RetrieveContextOption {
	return func(u *retrieveContextUsecase) {
		u.hybridSearcher = h
	}
}

// WithContextPublicationDates sets the source of the dates the contexts carry.
func WithContextPublicationDates(d domain.PublicationDates) RetrieveContextOption {
	return func(u *retrieveContextUsecase) {
		u.dates = d
	}
}

// WithPeriodSearcher sets the search used for questions limited to a period.
func WithPeriodSearcher(s domain.PeriodSearcher) RetrieveContextOption {
	return func(u *retrieveContextUsecase) {
		u.periodSearcher = s
	}
}

// NewRetrieveContextUsecase creates a new RetrieveContextUsecase.
// If config is zero-valued, defaults are used (research-backed values).
func NewRetrieveContextUsecase(
	chunkRepo domain.RagChunkRepository,
	docRepo domain.RagDocumentRepository,
	encoder domain.VectorEncoder,
	llmClient domain.LLMClient,
	searchClient domain.SearchClient,
	queryExpander domain.QueryExpander,
	config RetrievalConfig,
	logger *slog.Logger,
	opts ...RetrieveContextOption,
) RetrieveContextUsecase {
	// Fill missing fields per-key so a zero SearchLimit does not discard
	// other explicitly configured values.
	config = applyRetrievalConfigDefaults(config)
	u := &retrieveContextUsecase{
		chunkRepo:     chunkRepo,
		docRepo:       docRepo,
		encoder:       encoder,
		llmClient:     llmClient,
		searchClient:  searchClient,
		queryExpander: queryExpander,
		config:        config,
		logger:        logger,
	}
	for _, opt := range opts {
		opt(u)
	}

	// Delegate the 5-stage pipeline to RetrievalGraph instead of duplicating it here.
	u.graph = retrieval.NewRetrievalGraph(retrieval.GraphDeps{
		QueryExpander:  u.queryExpander,
		LLMClient:      u.llmClient,
		SearchClient:   u.searchClient,
		Encoder:        u.encoder,
		Reranker:       u.reranker,
		BM25Searcher:   u.bm25Searcher,
		HybridSearcher: u.hybridSearcher,
		PeriodSearcher: u.periodSearcher,
		ChunkRepo:      u.chunkRepo,
		Config: retrieval.GraphConfig{
			SearchLimit:                      u.config.SearchLimit,
			RRFK:                             u.config.RRFK,
			QuotaOriginal:                    u.config.QuotaOriginal,
			QuotaExpanded:                    u.config.QuotaExpanded,
			RerankEnabled:                    u.config.Reranking.Enabled,
			RerankTopK:                       u.config.Reranking.TopK,
			RerankMaxCandidates:              u.config.Reranking.MaxCandidates,
			RerankTimeout:                    u.config.Reranking.Timeout,
			HybridSearchEnabled:              u.config.HybridSearch.Enabled,
			BM25Limit:                        u.config.HybridSearch.BM25Limit,
			DynamicLanguageAllocationEnabled: u.config.LanguageAllocation.Enabled,
		},
		Logger: u.logger,
	})

	return u
}

func (u *retrieveContextUsecase) Execute(ctx context.Context, input RetrieveContextInput) (*RetrieveContextOutput, error) {
	trimmedUserID := strings.TrimSpace(input.UserID)
	if trimmedUserID == "" {
		return nil, ErrEmptyUserID
	}
	if _, err := uuid.Parse(trimmedUserID); err != nil {
		return nil, ErrInvalidUserID
	}

	out, err := u.graph.Execute(ctx, retrieval.GraphInput{
		Query:               input.Query,
		CandidateArticleIDs: input.CandidateArticleIDs,
		OpenedArticleID:     input.OpenedArticleID,
		ConversationHistory: input.ConversationHistory,
		SearchQueries:       input.SearchQueries,
		UserID:              trimmedUserID,
		Period:              input.Period,
	})
	if err != nil {
		return nil, err
	}

	contexts := convertContextItems(out.Contexts)
	dates := lookUpPublicationDates(ctx, u.dates, contextArticleIDs(contexts), u.logger)
	if input.Period != nil {
		contexts = withoutKnownOutsiders(contexts, dates, *input.Period, u.logger)
	}
	for i := range contexts {
		contexts[i].PublishedAt = datelineOf(dates, contexts[i].ArticleID)
	}

	return &RetrieveContextOutput{
		Contexts:        contexts,
		ExpandedQueries: out.ExpandedQueries,
		BM25HitCount:    out.BM25HitCount,
		PreRerankOrder:  out.PreRerankOrder,
		RerankApplied:   out.RerankApplied,
	}, nil
}

func convertContextItems(items []retrieval.ContextItem) []ContextItem {
	result := make([]ContextItem, len(items))
	for i, item := range items {
		result[i] = ContextItem{
			ChunkText:       item.ChunkText,
			URL:             item.URL,
			Title:           item.Title,
			Score:           item.Score,
			ScoreKind:       item.ScoreKind,
			RerankScore:     item.RerankScore,
			RerankApplied:   item.RerankApplied,
			DocumentVersion: item.DocumentVersion,
			ChunkID:         item.ChunkID,
			ArticleID:       item.ArticleID,
		}
	}
	return result
}
