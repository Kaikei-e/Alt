package usecase

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"rag-orchestrator/internal/domain"
	"rag-orchestrator/internal/usecase/retrieval"

	"github.com/google/uuid"
	"github.com/hashicorp/golang-lru/v2/expirable"
)

type answerWithRAGUsecase struct {
	retrieve          RetrieveContextUsecase
	promptBuilder     PromptBuilder
	llmClient         domain.LLMClient
	validator         OutputValidator
	qualityAssessor   *RetrievalQualityAssessor
	queryExpander     domain.QueryExpander
	queryClassifier   *QueryClassifier
	toolDispatcher    *ToolDispatcher
	planner           *ConversationPlanner
	conversationStore *ConversationStore
	queryPlanner      domain.QueryPlannerPort
	relevanceGate     *RelevanceGate
	maxChunks         int
	maxTokens         int
	maxPromptTokens   int
	promptBudget      PromptBudgetConfig
	// articleContextTokens caps the article chunks of an article-scoped
	// prompt. A small model answers worse when the whole article is in front
	// of it, so this is usually far below maxPromptTokens.
	articleContextTokens int
	promptVersion        string
	defaultLocale        string
	heartbeatInterval    time.Duration
	cache                *expirable.LRU[string, *AnswerWithRAGOutput]
	logger               *slog.Logger
	strategies           map[IntentType]RetrievalStrategy
	generalStrategy      RetrievalStrategy
	templateRegistry     *TemplateRegistry
	// neighborSearcher computes the inline-projected related citations once
	// per assistant turn. Optional: nil leaves RelatedCitations empty, which
	// the FE renders as the "Related" section being hidden.
	neighborSearcher domain.HybridSearcher
	// neighborEncoder embeds the synthetic neighbor query. Without it the
	// neighbor SQL runs its lexical arm alone, and a plainto_tsquery built
	// from concatenated Japanese titles is a conjunction that matches nothing.
	neighborEncoder domain.VectorEncoder
	// neighborLimit caps how many related citations the FE may render. Default
	// 3 matches the rail's compact pencil-margin design.
	neighborLimit int
	// dates supplies the publication dates the related citations carry.
	dates domain.PublicationDates
}

// NewAnswerWithRAGUsecase wires together the components needed to generate a RAG answer.
func NewAnswerWithRAGUsecase(
	retrieve RetrieveContextUsecase,
	promptBuilder PromptBuilder,
	llmClient domain.LLMClient,
	validator OutputValidator,
	maxChunks, maxTokens, maxPromptTokens int,
	promptVersion, defaultLocale string,
	logger *slog.Logger,
	opts ...AnswerUsecaseOption,
) AnswerWithRAGUsecase {
	if maxPromptTokens <= 0 {
		maxPromptTokens = 6000
	}
	cfg := answerUsecaseConfig{
		cacheSize:         256,
		cacheTTL:          10 * time.Minute,
		heartbeatInterval: 5 * time.Second,
	}
	for _, opt := range opts {
		opt(&cfg)
	}
	if !cfg.promptBudgetSet || cfg.promptBudget.ContextWindow <= 0 {
		panic(fmt.Sprintf("answer_with_rag_usecase: WithPromptBudget with positive ContextWindow is required (got %d)", cfg.promptBudget.ContextWindow))
	}
	generalStrat := NewGeneralStrategy(retrieve)
	var tmplRegistry *TemplateRegistry
	if promptVersion == "alpha-v2" {
		tmplRegistry = NewTemplateRegistry()
	}
	strategies := cfg.strategies
	if strategies == nil {
		strategies = make(map[IntentType]RetrievalStrategy)
	}
	neighborLimit := cfg.neighborLimit
	if neighborLimit <= 0 {
		neighborLimit = 3
	}
	articleContextTokens := cfg.articleContextTokens
	if articleContextTokens <= 0 {
		articleContextTokens = maxPromptTokens
	}
	return &answerWithRAGUsecase{
		retrieve:             retrieve,
		promptBuilder:        promptBuilder,
		llmClient:            llmClient,
		validator:            validator,
		qualityAssessor:      cfg.qualityAssessor,
		queryExpander:        cfg.queryExpander,
		queryClassifier:      cfg.queryClassifier,
		toolDispatcher:       cfg.toolDispatcher,
		planner:              cfg.planner,
		conversationStore:    cfg.conversationStore,
		queryPlanner:         cfg.queryPlanner,
		relevanceGate:        cfg.relevanceGate,
		maxChunks:            maxChunks,
		maxTokens:            maxTokens,
		maxPromptTokens:      maxPromptTokens,
		promptBudget:         cfg.promptBudget,
		articleContextTokens: articleContextTokens,
		promptVersion:        promptVersion,
		defaultLocale:        defaultLocale,
		heartbeatInterval:    cfg.heartbeatInterval,
		cache:                expirable.NewLRU[string, *AnswerWithRAGOutput](cfg.cacheSize, nil, cfg.cacheTTL),
		logger:               logger,
		strategies:           strategies,
		generalStrategy:      generalStrat,
		templateRegistry:     tmplRegistry,
		neighborSearcher:     cfg.neighborSearcher,
		neighborEncoder:      cfg.neighborEncoder,
		neighborLimit:        neighborLimit,
		dates:                cfg.dates,
	}
}

// AnswerUsecaseOption configures the answer usecase.
type AnswerUsecaseOption func(cfg *answerUsecaseConfig)

type answerUsecaseConfig struct {
	articleContextTokens int
	promptBudget         PromptBudgetConfig
	promptBudgetSet      bool
	cacheSize            int
	cacheTTL             time.Duration
	heartbeatInterval    time.Duration
	strategies           map[IntentType]RetrievalStrategy
	qualityAssessor      *RetrievalQualityAssessor
	queryExpander        domain.QueryExpander
	queryClassifier      *QueryClassifier
	toolDispatcher       *ToolDispatcher
	planner              *ConversationPlanner
	conversationStore    *ConversationStore
	queryPlanner         domain.QueryPlannerPort
	relevanceGate        *RelevanceGate
	neighborSearcher     domain.HybridSearcher
	neighborEncoder      domain.VectorEncoder
	neighborLimit        int
	dates                domain.PublicationDates
}

// WithCacheConfig sets the cache size and TTL.
func WithCacheConfig(size int, ttl time.Duration) AnswerUsecaseOption {
	return func(cfg *answerUsecaseConfig) {
		cfg.cacheSize = size
		cfg.cacheTTL = ttl
	}
}

// WithHeartbeatInterval sets the interval for heartbeat events during long operations.
// Default is 5 seconds. Set to 0 to disable heartbeats.
func WithHeartbeatInterval(d time.Duration) AnswerUsecaseOption {
	return func(cfg *answerUsecaseConfig) {
		cfg.heartbeatInterval = d
	}
}

// WithArticleContextTokens caps the article chunks of an article-scoped prompt.
func WithArticleContextTokens(n int) AnswerUsecaseOption {
	return func(cfg *answerUsecaseConfig) {
		cfg.articleContextTokens = n
	}
}

// WithPromptBudget caps upfront chunk selection against
// ContextWindow - maxTokens - PromptBudgetSafetyMargin.
func WithPromptBudget(budget PromptBudgetConfig) AnswerUsecaseOption {
	return func(cfg *answerUsecaseConfig) {
		cfg.promptBudget = budget
		cfg.promptBudgetSet = true
	}
}

// WithStrategy registers a retrieval strategy for a given intent type.
func WithStrategy(intentType IntentType, strategy RetrievalStrategy) AnswerUsecaseOption {
	return func(cfg *answerUsecaseConfig) {
		if cfg.strategies == nil {
			cfg.strategies = make(map[IntentType]RetrievalStrategy)
		}
		cfg.strategies[intentType] = strategy
	}
}

// WithQualityAssessor enables retrieval quality gating with adaptive retry.
func WithQualityAssessor(assessor *RetrievalQualityAssessor, expander domain.QueryExpander) AnswerUsecaseOption {
	return func(cfg *answerUsecaseConfig) {
		cfg.qualityAssessor = assessor
		cfg.queryExpander = expander
	}
}

// WithQueryClassifier enables smart query classification for intent routing.
func WithQueryClassifier(classifier *QueryClassifier) AnswerUsecaseOption {
	return func(cfg *answerUsecaseConfig) {
		cfg.queryClassifier = classifier
	}
}

// WithToolDispatcher enables intent-driven tool dispatch alongside retrieval.
func WithToolDispatcher(dispatcher *ToolDispatcher) AnswerUsecaseOption {
	return func(cfg *answerUsecaseConfig) {
		cfg.toolDispatcher = dispatcher
	}
}

// WithConversationPlanner enables conversation-aware planning before retrieval.
func WithConversationPlanner(planner *ConversationPlanner, store *ConversationStore) AnswerUsecaseOption {
	return func(cfg *answerUsecaseConfig) {
		cfg.planner = planner
		cfg.conversationStore = store
	}
}

// WithQueryPlanner enables LLM-based query planning via news-creator.
// When set, this replaces the rule-based ConversationPlanner and query expansion.
func WithQueryPlanner(qp domain.QueryPlannerPort) AnswerUsecaseOption {
	return func(cfg *answerUsecaseConfig) {
		cfg.queryPlanner = qp
	}
}

// WithRelevanceGate enables cross-encoder score-based quality gating.
func WithRelevanceGate(gate *RelevanceGate) AnswerUsecaseOption {
	return func(cfg *answerUsecaseConfig) {
		cfg.relevanceGate = gate
	}
}

// WithNeighborSearcher wires the HybridSearcher used to project the inline
// "related" citation snapshot. When unset, RelatedCitations stays empty and
// the UI hides the Related section — a safe default for tests and any
// deployment where neighbor lookup is intentionally disabled.
func WithNeighborSearcher(s domain.HybridSearcher) AnswerUsecaseOption {
	return func(cfg *answerUsecaseConfig) {
		cfg.neighborSearcher = s
	}
}

// WithNeighborEncoder wires the embedder used to vectorize the synthetic
// neighbor query. Without it SearchNeighbors runs lexical-only, which on a
// Japanese corpus returns nothing — see buildRelatedCitations.
func WithNeighborEncoder(e domain.VectorEncoder) AnswerUsecaseOption {
	return func(cfg *answerUsecaseConfig) {
		cfg.neighborEncoder = e
	}
}

// WithNeighborLimit overrides the default number of related citations
// returned per assistant turn. Default is 3.
func WithNeighborLimit(limit int) AnswerUsecaseOption {
	return func(cfg *answerUsecaseConfig) {
		cfg.neighborLimit = limit
	}
}

// WithRelatedPublicationDates sets the source of the dates the related citations carry.
func WithRelatedPublicationDates(d domain.PublicationDates) AnswerUsecaseOption {
	return func(cfg *answerUsecaseConfig) {
		cfg.dates = d
	}
}

// Execute performs the Single-Phase RAG generation with caching.
func (u *answerWithRAGUsecase) Execute(ctx context.Context, input AnswerWithRAGInput) (*AnswerWithRAGOutput, error) {
	if strings.TrimSpace(input.Query) == "" {
		return nil, fmt.Errorf("query is required")
	}
	if strings.TrimSpace(input.UserID) == "" {
		return nil, ErrEmptyUserID
	}
	if _, err := uuid.Parse(strings.TrimSpace(input.UserID)); err != nil {
		return nil, ErrInvalidUserID
	}
	ctx = domain.WithUserID(ctx, input.UserID)

	executionStart := time.Now()
	requestID := uuid.NewString()

	u.logger.Info("answer_request_started",
		slog.String("request_id", requestID),
		slog.String("query_preview", queryLogPreview(input.Query)),
		slog.Int("query_len", len(input.Query)),
		slog.String("query_hash", queryLogHash(input.Query)),
		slog.Int("max_chunks", input.MaxChunks),
		slog.String("locale", input.Locale))

	// 1. Check Cache
	cacheKey := u.generateCacheKey(input)
	if val, ok := u.cache.Get(cacheKey); ok {
		u.logger.Info("cache_hit",
			slog.String("request_id", requestID),
			slog.String("cache_key", cacheKey),
			slog.String("query_preview", queryLogPreview(input.Query)),
			slog.Int("query_len", len(input.Query)))
		cached := cloneAnswerOutput(val)
		cached.Debug.CacheHit = true
		return cached, nil
	}

	// 2. Prepare Context (Retrieval)
	// We need to retrieve contexts first to know what to prompt with.
	promptData, err := u.buildPrompt(ctx, input) // Note: buildPrompt calls retrieval
	if err != nil {
		u.logger.Warn("answer_fallback_triggered",
			slog.String("request_id", requestID),
			slog.String("retrieval_set_id", promptData.retrievalSetID),
			slog.String("reason", err.Error()),
			slog.Int("contexts_available", len(promptData.contexts)))
		return u.prepareFallback(
			promptData.contexts,
			promptData.retrievalSetID,
			err.Error(),
			FallbackRetrievalEmpty,
			promptData.strategyUsed,
			promptData.expandedQueries,
		)
	}

	// Clarification: short-circuit before generation. Mirrors the check
	// Stream() already performs (rag_answer_stream.go) — without it,
	// buildPromptWithQueryPlanner's ShouldClarify branch returns a
	// promptData with messages=nil, and generateAnswerWithRetries would call
	// llmClient.Chat(ctx, nil, ...) directly.
	if promptData.plannerOutput != nil && promptData.plannerOutput.NeedsClarification {
		u.logger.Info("clarification_requested",
			slog.String("request_id", requestID),
			slog.String("retrieval_set_id", promptData.retrievalSetID))
		return u.prepareClarification(promptData)
	}

	u.logger.Info("context_retrieved",
		slog.String("request_id", requestID),
		slog.Int("contexts_count", len(promptData.contexts)),
		slog.String("retrieval_set_id", promptData.retrievalSetID))

	// Log context titles for debugging
	for i, ctx := range promptData.contexts {
		u.logger.Debug("context_chunk_detail",
			slog.String("request_id", requestID),
			slog.Int("index", i+1),
			slog.String("title", ctx.Title),
			slog.Float64("score", float64(ctx.Score)),
			slog.Int("chunk_length", len(ctx.ChunkText)))
	}

	// 3. Single Stage Generation — use messages from buildPrompt directly
	finalPromptData, parsedAnswer, qualityFlags, generationRetryCount, accepted, err := u.generateAnswerWithRetries(ctx, input, promptData, requestID)
	if err != nil {
		u.logger.Warn("answer_fallback_triggered",
			slog.String("request_id", requestID),
			slog.String("retrieval_set_id", promptData.retrievalSetID),
			slog.String("reason", fmt.Sprintf("generation failed: %v", err)),
			slog.Int("contexts_available", len(promptData.contexts)))
		return u.prepareFallback(
			promptData.contexts,
			promptData.retrievalSetID,
			fmt.Sprintf("generation failed: %v", err),
			FallbackGenerationFailed,
			promptData.strategyUsed,
			promptData.expandedQueries,
		)
	}

	if parsedAnswer.Fallback {
		u.logger.Warn("answer_fallback_triggered",
			slog.String("request_id", requestID),
			slog.String("retrieval_set_id", finalPromptData.retrievalSetID),
			slog.String("reason", parsedAnswer.Reason),
			slog.Int("contexts_available", len(finalPromptData.contexts)))
		return u.prepareFallback(
			finalPromptData.contexts,
			finalPromptData.retrievalSetID,
			parsedAnswer.Reason,
			FallbackLLMFallback,
			finalPromptData.strategyUsed,
			finalPromptData.expandedQueries,
		)
	}

	if !accepted {
		// Classify rejection against the original query's intent so internal
		// retry hints cannot reclassify a non-causal query as causal.
		fallbackReason := selectFallbackReason(promptData.intentType, qualityFlags)
		u.logger.Warn("answer_fallback_triggered",
			slog.String("request_id", requestID),
			slog.String("retrieval_set_id", finalPromptData.retrievalSetID),
			slog.String("reason", fallbackReason),
			slog.Int("contexts_available", len(finalPromptData.contexts)))
		return u.prepareFallback(
			finalPromptData.contexts,
			finalPromptData.retrievalSetID,
			fallbackReason,
			FallbackShortUnderGrounded,
			finalPromptData.strategyUsed,
			finalPromptData.expandedQueries,
		)
	}

	// Build Citations (Hydration)
	finalCitations := u.buildCitations(finalPromptData.contexts, parsedAnswer.Citations)

	// Phase 4: Answer quality assessment
	if len(qualityFlags) > 0 {
		u.logger.Info("answer_quality_flags",
			slog.String("request_id", requestID),
			slog.Any("flags", qualityFlags))
	}

	debug := AnswerDebug{
		RetrievalSetID:        finalPromptData.retrievalSetID,
		PromptVersion:         u.promptVersion,
		ExpandedQueries:       finalPromptData.expandedQueries,
		StrategyUsed:          finalPromptData.strategyUsed,
		IntentType:            string(finalPromptData.intentType),
		SubIntentType:         string(finalPromptData.subIntentType),
		RetrievalQuality:      string(finalPromptData.retrievalQuality),
		RetryCount:            finalPromptData.retryCount + generationRetryCount,
		ToolsUsed:             finalPromptData.toolsUsed,
		QualityFlags:          qualityFlags,
		RetrievalPolicy:       finalPromptData.retrievalPolicy,
		GeneralRetrievalGated: finalPromptData.generalGated,
		BM25HitCount:          finalPromptData.bm25HitCount,
		ContextScoreKinds:     contextScoreKinds(finalPromptData.contexts),
		PreRerankOrder:        finalPromptData.preRerankOrder,
		RerankApplied:         finalPromptData.rerankApplied,
		LowConfidence:         finalPromptData.lowConfidence,
		AgenticDegraded:       finalPromptData.agenticDegraded,
	}
	if finalPromptData.plannerOutput != nil {
		debug.PlannerOperation = string(finalPromptData.plannerOutput.Operation)
		debug.PlannerConfidence = finalPromptData.plannerOutput.Confidence
		debug.NeedsClarification = finalPromptData.plannerOutput.NeedsClarification
	}

	relatedCitations := u.buildRelatedCitations(ctx, finalCitations, input.Query, input.UserID)
	output := &AnswerWithRAGOutput{
		Answer:           strings.TrimSpace(parsedAnswer.Answer),
		Citations:        finalCitations,
		RelatedCitations: relatedCitations,
		Contexts:         finalPromptData.contexts,
		Fallback:         false,
		Reason:           "",
		Debug:            debug,
	}

	// 5. Store in Cache
	u.cache.Add(cacheKey, output)

	executionDuration := time.Since(executionStart)
	u.logger.Info("answer_request_completed",
		slog.String("request_id", requestID),
		slog.Int("answer_length", len(output.Answer)),
		slog.Int("citations", len(output.Citations)),
		slog.String("strategy_used", finalPromptData.strategyUsed),
		slog.Int64("total_duration_ms", executionDuration.Milliseconds()))

	return output, nil
}

// A cited causal answer under this length is a heading skeleton (observed
// in production at ~360 runes), not an analysis; regenerate once.
const causalRetryMinRunes = 500

type answerAcceptanceProfile struct {
	name                string
	maxRetries          int
	acceptMinRunes      int
	minCitations        int
	strictLongForm      bool
	rejectTruncatedJSON bool
}

func deriveAcceptanceProfile(input AnswerWithRAGInput, promptData *promptBuildResult) answerAcceptanceProfile {
	profile := answerAcceptanceProfile{
		name:                "default",
		maxRetries:          1,
		acceptMinRunes:      0,
		minCitations:        0,
		strictLongForm:      false,
		rejectTruncatedJSON: false,
	}
	if promptData == nil {
		return profile
	}

	isDetailed := queryRequestsDetailedAnswer(ParseQueryIntent(input.Query).UserQuestion) ||
		promptData.intentType == IntentTopicDeepDive ||
		promptData.subIntentType == SubIntentDetail ||
		(promptData.plannerOutput != nil && promptData.plannerOutput.Operation == domain.OpDetail)
	if isDetailed {
		profile = answerAcceptanceProfile{
			name:                "detail",
			maxRetries:          2,
			acceptMinRunes:      240,
			minCitations:        2,
			strictLongForm:      true,
			rejectTruncatedJSON: true,
		}
	}
	if promptData.intentType == IntentSynthesis {
		profile = answerAcceptanceProfile{
			name:                "synthesis",
			maxRetries:          2,
			acceptMinRunes:      420,
			minCitations:        3,
			strictLongForm:      true,
			rejectTruncatedJSON: true,
		}
	}
	return profile
}

func (u *answerWithRAGUsecase) generateAnswerWithRetries(
	ctx context.Context,
	input AnswerWithRAGInput,
	promptData *promptBuildResult,
	requestID string,
) (*promptBuildResult, *LLMAnswer, []string, int, bool, error) {
	profile := deriveAcceptanceProfile(input, promptData)
	u.logger.Info("answer_acceptance_profile",
		slog.String("request_id", requestID),
		slog.String("profile", profile.name),
		slog.Int("max_retries", profile.maxRetries),
		slog.Int("accept_min_runes", profile.acceptMinRunes),
		slog.Int("min_citations", profile.minCitations))

	messages := promptData.messages
	promptSize := 0
	for _, msg := range messages {
		promptSize += len(msg.Content)
	}

	firstTitle := ""
	if len(promptData.contexts) > 0 {
		firstTitle = promptData.contexts[0].Title
	}

	u.logger.Info("prompt_built",
		slog.String("request_id", requestID),
		slog.Int("chunks_used", len(promptData.contexts)),
		slog.Int("prompt_size_chars", promptSize),
		slog.Int("max_tokens", promptData.maxTokens),
		slog.String("first_context_title", firstTitle),
		slog.String("query_preview", queryLogPreview(input.Query)))

	retryCount := 0
	currentPromptData := promptData
	currentAnswer := (*LLMAnswer)(nil)
	currentFlags := []string(nil)

	generationStart := time.Now()
	u.logger.Info("llm_generation_started",
		slog.String("request_id", requestID),
		slog.String("retrieval_set_id", currentPromptData.retrievalSetID),
		slog.String("profile", profile.name),
		slog.Int("attempt", retryCount+1))

	resp, err := u.llmClient.Chat(ctx, currentPromptData.messages, currentPromptData.maxTokens)
	if err != nil {
		return currentPromptData, nil, currentFlags, retryCount, false, fmt.Errorf("generation failed: %w", err)
	}

	generationDuration := time.Since(generationStart)
	u.logger.Info("llm_generation_completed",
		slog.String("request_id", requestID),
		slog.String("profile", profile.name),
		slog.Int("attempt", retryCount+1),
		slog.Int("response_length", len(resp.Text)),
		slog.Int64("generation_ms", generationDuration.Milliseconds()))

	parsedAnswer, err := u.validator.Validate(resp.Text, currentPromptData.contexts)
	if err != nil {
		return currentPromptData, nil, currentFlags, retryCount, false, fmt.Errorf("validation failed: %w", err)
	}

	u.logger.Info("validation_completed",
		slog.String("request_id", requestID),
		slog.String("profile", profile.name),
		slog.Int("attempt", retryCount+1),
		slog.Bool("is_fallback", parsedAnswer.Fallback),
		slog.Int("citations_count", len(parsedAnswer.Citations)))

	if parsedAnswer.Fallback {
		return currentPromptData, parsedAnswer, currentFlags, retryCount, false, nil
	}

	qualityFlags := AssessAnswerQuality(
		parsedAnswer.Answer, input.Query, parsedAnswer.Citations, currentPromptData.intentType, currentPromptData.expandedQueries,
	)
	currentAnswer = parsedAnswer
	currentFlags = qualityFlags

	if len(qualityFlags) > 0 {
		u.logger.Info("answer_quality_flags",
			slog.String("request_id", requestID),
			slog.String("profile", profile.name),
			slog.Int("attempt", retryCount+1),
			slog.Any("flags", qualityFlags))
	}

	return u.retryValidatedAnswer(ctx, input, currentPromptData, currentAnswer, currentFlags, profile, requestID, retryCount)
}

func (u *answerWithRAGUsecase) retryValidatedAnswer(
	ctx context.Context,
	input AnswerWithRAGInput,
	promptData *promptBuildResult,
	parsedAnswer *LLMAnswer,
	qualityFlags []string,
	profile answerAcceptanceProfile,
	requestID string,
	retryCount int,
) (*promptBuildResult, *LLMAnswer, []string, int, bool, error) {
	currentPromptData := promptData
	currentAnswer := parsedAnswer
	currentFlags := qualityFlags

	for {
		if u.answerAccepted(profile, currentAnswer, currentFlags) && !currentAnswer.ShortAnswer {
			return currentPromptData, currentAnswer, currentFlags, retryCount, true, nil
		}

		if currentAnswer.ShortAnswer {
			u.logger.Warn("short_answer_detected",
				slog.String("request_id", requestID),
				slog.String("retrieval_set_id", currentPromptData.retrievalSetID),
				slog.String("profile", profile.name),
				slog.Int("answer_rune_length", utf8.RuneCountInString(currentAnswer.Answer)),
				slog.String("query_preview", queryLogPreview(input.Query)),
				slog.Any("quality_flags", currentFlags))
		}

		if retryCount >= profile.maxRetries {
			accepted := u.answerAccepted(profile, currentAnswer, currentFlags)
			if accepted && currentAnswer.ShortAnswer {
				if hasQualityFlag(currentFlags, "low_keyword_coverage") ||
					hasQualityFlag(currentFlags, "incoherent_ending") ||
					hasQualityFlag(currentFlags, "context_insufficiency_disclaimer") {
					accepted = false
				}
			}
			return currentPromptData, currentAnswer, currentFlags, retryCount, accepted, nil
		}
		if !u.shouldRetryGeneratedAnswer(input.Query, currentAnswer, currentPromptData, currentFlags, profile) {
			return currentPromptData, currentAnswer, currentFlags, retryCount, u.answerAccepted(profile, currentAnswer, currentFlags), nil
		}

		// A retry that cannot be produced must not cost the user the answer
		// that already passed validation; keep it, as when retries run out.
		retryInput := u.buildCorrectiveRetryInput(input, promptData, profile, retryCount+1)
		retryPromptData, err := u.buildPrompt(ctx, retryInput)
		if err != nil {
			return u.keepAnswerAfterRetryFailure(currentPromptData, currentAnswer, currentFlags, profile, requestID, retryCount, "build corrective retry prompt", err)
		}

		retryResp, err := u.llmClient.Chat(ctx, retryPromptData.messages, retryPromptData.maxTokens)
		if err != nil {
			return u.keepAnswerAfterRetryFailure(currentPromptData, currentAnswer, currentFlags, profile, requestID, retryCount, "corrective retry generation", err)
		}

		retryParsed, err := u.validator.Validate(retryResp.Text, retryPromptData.contexts)
		if err != nil {
			return u.keepAnswerAfterRetryFailure(currentPromptData, currentAnswer, currentFlags, profile, requestID, retryCount, "corrective retry validation", err)
		}

		retryFlags := AssessAnswerQuality(
			retryParsed.Answer, input.Query, retryParsed.Citations, retryPromptData.intentType, retryPromptData.expandedQueries,
		)
		retryCount++
		if shouldKeepOriginalAfterRetry(currentAnswer, currentFlags, retryParsed, retryFlags) {
			u.logger.Warn("corrective_retry_discarded_degraded_answer",
				slog.String("request_id", requestID),
				slog.String("profile", profile.name),
				slog.String("original_retrieval_set_id", currentPromptData.retrievalSetID),
				slog.String("retry_retrieval_set_id", retryPromptData.retrievalSetID),
				slog.Any("retry_flags", retryFlags))
			continue
		}

		currentPromptData = retryPromptData
		currentAnswer = retryParsed
		currentFlags = retryFlags
		if u.answerAccepted(profile, currentAnswer, currentFlags) && !currentAnswer.ShortAnswer {
			return currentPromptData, currentAnswer, currentFlags, retryCount, true, nil
		}
	}
}

func (u *answerWithRAGUsecase) keepAnswerAfterRetryFailure(
	promptData *promptBuildResult,
	answer *LLMAnswer,
	qualityFlags []string,
	profile answerAcceptanceProfile,
	requestID string,
	retryCount int,
	stage string,
	err error,
) (*promptBuildResult, *LLMAnswer, []string, int, bool, error) {
	u.logger.Warn("corrective_retry_unavailable_keeping_answer",
		slog.String("request_id", requestID),
		slog.String("profile", profile.name),
		slog.String("stage", stage),
		slog.String("error", err.Error()))
	return promptData, answer, qualityFlags, retryCount, u.answerAccepted(profile, answer, qualityFlags), nil
}

func (u *answerWithRAGUsecase) shouldRetryGeneratedAnswer(
	query string,
	parsedAnswer *LLMAnswer,
	promptData *promptBuildResult,
	qualityFlags []string,
	profile answerAcceptanceProfile,
) bool {
	if parsedAnswer == nil || promptData == nil {
		return false
	}
	answerLen := utf8.RuneCountInString(parsedAnswer.Answer)
	if hasQualityFlag(qualityFlags, "low_keyword_coverage") ||
		hasQualityFlag(qualityFlags, "low_citation_density") ||
		hasQualityFlag(qualityFlags, "incoherent_ending") ||
		hasQualityFlag(qualityFlags, "expansion_failed") ||
		hasQualityFlag(qualityFlags, "context_insufficiency_disclaimer") ||
		len(parsedAnswer.Citations) == 0 {
		return true
	}
	if promptData.intentType == IntentCausalExplanation && answerLen < causalRetryMinRunes {
		return true
	}
	if profile.strictLongForm && answerLen < profile.acceptMinRunes {
		return true
	}
	return queryRequestsDetailedAnswer(ParseQueryIntent(query).UserQuestion) && answerLen < profile.acceptMinRunes
}

func (u *answerWithRAGUsecase) answerAccepted(profile answerAcceptanceProfile, parsedAnswer *LLMAnswer, qualityFlags []string) bool {
	if parsedAnswer == nil || parsedAnswer.Fallback {
		return false
	}
	if hasQualityFlag(qualityFlags, "context_insufficiency_disclaimer") {
		return false
	}
	if len(parsedAnswer.Citations) < profile.minCitations {
		return false
	}
	if profile.strictLongForm {
		answerLen := utf8.RuneCountInString(parsedAnswer.Answer)
		if answerLen < profile.acceptMinRunes {
			return false
		}
		if profile.rejectTruncatedJSON && parsedAnswer.Reason == "recovered_from_truncated_json" {
			return false
		}
	}
	return true
}

func (u *answerWithRAGUsecase) buildCorrectiveRetryInput(
	input AnswerWithRAGInput,
	promptData *promptBuildResult,
	profile answerAcceptanceProfile,
	attempt int,
) AnswerWithRAGInput {
	retryInput := input

	baseTokens := promptData.maxTokens
	if baseTokens <= 0 {
		baseTokens = u.maxTokens
	}
	retryInput.MaxTokens = domain.CorrectiveRetryMaxTokens(baseTokens)

	retryHint := "より詳しく、直接原因、背景要因、影響、未確定点を分けて説明してください。"
	if promptData.intentType == IntentCausalExplanation {
		retryHint = "因果関係をより詳しく、直接原因、背景要因、構造要因、影響を分けて説明してください。"
	} else if promptData.intentType == IntentArticleScoped && profile.name == "default" {
		retryHint = "最初の文で質問に直接答え、続けてその根拠となる記述を引用[番号]付きで示してください。"
	}
	if profile.name == "detail" {
		if promptData.intentType == IntentCausalExplanation {
			if attempt == 1 {
				retryHint = "因果関係を短くまとめず、複数段落で直接原因、背景要因、構造要因、影響を分けて詳しく説明してください。"
			} else {
				retryHint = "最低4段落で、直接原因、背景要因、構造要因、影響、不確実性を分けて詳しく説明してください。"
			}
		} else if attempt == 1 {
			retryHint = "短くまとめず、複数段落で具体的な事実と引用を交えて説明してください。"
		} else {
			retryHint = "最低4段落で、背景、直接要因、構造要因、影響、不確実性を分けて詳しく説明してください。"
		}
	} else if profile.name == "synthesis" {
		if attempt == 1 {
			retryHint = "3つ以上の観点を分け、各観点に具体例と引用を付けて包括的に説明してください。"
		} else {
			retryHint = "最低4段落で、相互関係・現状・展望・不確実性を分けて詳しく説明してください。"
		}
	} else if queryRequestsDetailedAnswer(ParseQueryIntent(input.Query).UserQuestion) {
		retryHint += " 短くまとめず、複数段落で具体的な事実と引用を交えて説明してください。"
	}
	if strings.TrimSpace(retryInput.Query) != "" && !strings.Contains(retryInput.Query, retryHint) {
		retryInput.Query = strings.TrimSpace(retryInput.Query) + "\n\n" + retryHint
	}

	return retryInput
}

func shouldKeepOriginalAfterRetry(
	original *LLMAnswer,
	originalFlags []string,
	retry *LLMAnswer,
	retryFlags []string,
) bool {
	if original == nil || retry == nil {
		return false
	}
	if !hasQualityFlag(retryFlags, "context_insufficiency_disclaimer") {
		return false
	}
	if hasQualityFlag(originalFlags, "context_insufficiency_disclaimer") ||
		hasQualityFlag(originalFlags, "low_keyword_coverage") ||
		hasQualityFlag(originalFlags, "incoherent_ending") {
		return false
	}
	return len(original.Citations) > 0
}

func queryRequestsDetailedAnswer(query string) bool {
	trimmed := strings.TrimSpace(strings.ToLower(query))
	if trimmed == "" {
		return false
	}

	detailSignals := []string{
		"詳しく",
		"詳細",
		"くわしく",
		"背景も",
		"背景まで",
		"深く",
		"in detail",
		"detailed",
		"more detail",
		"explain fully",
	}
	for _, signal := range detailSignals {
		if strings.Contains(trimmed, signal) {
			return true
		}
	}
	return false
}

func (u *answerWithRAGUsecase) prepareFallback(
	contexts []ContextItem,
	reqID, reason string,
	category FallbackCategory,
	strategyUsed string,
	expandedQueries []string,
) (*AnswerWithRAGOutput, error) {
	return &AnswerWithRAGOutput{
		Answer:           "",
		Citations:        nil,
		Contexts:         contexts,
		Fallback:         true,
		Reason:           reason,
		FallbackCategory: category,
		Debug: AnswerDebug{
			RetrievalSetID:  reqID,
			PromptVersion:   u.promptVersion,
			ExpandedQueries: expandedQueries,
			StrategyUsed:    strategyUsed,
		},
	}, nil
}

// prepareClarification builds the non-streaming counterpart to Stream()'s
// StreamEventKindClarification event: when the query planner determined the
// query is too ambiguous to retrieve against, return the clarification
// question as the answer instead of calling the LLM with the nil messages
// buildPromptWithQueryPlanner leaves on its ShouldClarify branch.
func (u *answerWithRAGUsecase) prepareClarification(promptData *promptBuildResult) (*AnswerWithRAGOutput, error) {
	msg := ""
	debug := AnswerDebug{
		RetrievalSetID: promptData.retrievalSetID,
		PromptVersion:  u.promptVersion,
		StrategyUsed:   promptData.strategyUsed,
		IntentType:     string(promptData.intentType),
	}
	if promptData.plannerOutput != nil {
		msg = promptData.plannerOutput.ClarificationMsg
		debug.PlannerOperation = string(promptData.plannerOutput.Operation)
		debug.PlannerConfidence = promptData.plannerOutput.Confidence
		debug.NeedsClarification = true
	}
	return &AnswerWithRAGOutput{
		Answer:   msg,
		Contexts: promptData.contexts,
		Fallback: false,
		Reason:   "clarification requested",
		Debug:    debug,
	}, nil
}

// buildRelatedCitations returns an inline-projected snapshot of articles
// semantically and lexically near the direct citations. The lookup runs once
// per assistant turn after the LLM has committed to its grounded citations;
// the result is persisted on the same INSERT as the direct citations and is
// never backfilled — see the "Related" UX section of the plan and the
// append-only invariant on augur_messages.
//
// The query vector is the load-bearing input. SearchNeighbors compiles its
// pgvector arm into the SQL only when it is non-empty; without it the whole
// lookup collapses onto a single plainto_tsquery over the concatenated cited
// titles, and plainto_tsquery is a conjunction — on Japanese titles, which the
// default parser keeps as whole-run tokens, that conjunction matches no chunk
// and the search returns zero rows with no error to report.
//
// Every path that comes back empty says so in the log. An empty Related
// section is a UX degradation rather than a request failure, so nothing here
// bubbles up, which is exactly why it must not also be silent.
func (u *answerWithRAGUsecase) buildRelatedCitations(
	ctx context.Context,
	direct []Citation,
	originalQuery string,
	userID string,
) []Citation {
	if u.neighborSearcher == nil {
		u.logger.Warn("related_citation_searcher_unwired",
			slog.String("reason", "neighbor searcher missing from the answer usecase"),
			slog.Int("direct_citations", len(direct)))
		return nil
	}
	if len(direct) == 0 {
		return nil
	}
	if strings.TrimSpace(userID) == "" {
		userID = domain.UserIDFromContext(ctx)
	}
	userUUID, err := uuid.Parse(strings.TrimSpace(userID))
	if err != nil {
		u.logger.Warn("related_citation_empty",
			slog.String("reason", "empty or invalid user_id for neighbor search"),
			slog.Int("direct_citations", len(direct)))
		return nil
	}

	seeds := make([]string, 0, len(direct))
	titleParts := make([]string, 0, len(direct))
	for _, c := range direct {
		if c.ArticleID == "" {
			continue
		}
		if _, err := uuid.Parse(c.ArticleID); err != nil {
			continue
		}
		seeds = append(seeds, c.ArticleID)
		if c.Title != "" {
			titleParts = append(titleParts, c.Title)
		}
	}
	if len(seeds) == 0 {
		u.logger.Warn("related_citation_empty",
			slog.String("reason", "no direct citation carried a parseable article id"),
			slog.Int("direct_citations", len(direct)))
		return nil
	}

	// Synthetic query: cited titles drive both arms. Fall back to the original
	// user query when titles are empty so we still surface something coherent.
	queryText := strings.TrimSpace(strings.Join(titleParts, " "))
	if queryText == "" {
		queryText = strings.TrimSpace(originalQuery)
	}
	if queryText == "" {
		u.logger.Warn("related_citation_empty",
			slog.String("reason", "neither cited titles nor the user query produced a neighbor query"),
			slog.Int("seed_count", len(seeds)))
		return nil
	}

	limit := u.neighborLimit
	if limit <= 0 {
		limit = 3
	}

	queryVector := u.encodeNeighborQuery(ctx, queryText)

	hits, err := u.neighborSearcher.SearchNeighbors(ctx, queryVector, queryText, seeds, limit, userUUID)
	if err != nil {
		u.logger.Warn("related_citation_lookup_failed",
			slog.String("error", err.Error()),
			slog.Int("seed_count", len(seeds)),
			slog.Bool("vector_arm", len(queryVector) > 0))
		return nil
	}
	if len(hits) == 0 {
		u.logger.Warn("related_citation_empty",
			slog.String("reason", "neighbor search returned no rows"),
			slog.Int("seed_count", len(seeds)),
			slog.Int("limit", limit),
			slog.Bool("vector_arm", len(queryVector) > 0),
			slog.String("query_preview", queryLogPreview(queryText)))
		return nil
	}

	hitIDs := make([]string, len(hits))
	for i, h := range hits {
		hitIDs[i] = h.ArticleID
	}
	dates := lookUpPublicationDates(ctx, u.dates, hitIDs, u.logger)

	related := make([]Citation, 0, len(hits))
	for _, h := range hits {
		related = append(related, Citation{
			ChunkID:         h.Chunk.ID.String(),
			ChunkText:       h.Chunk.Content,
			URL:             h.URL,
			Title:           h.Title,
			Score:           h.Score,
			DocumentVersion: h.DocumentVersion,
			ArticleID:       h.ArticleID,
			PublishedAt:     datelineOf(dates, h.ArticleID),
		})
	}
	return related
}

// encodeNeighborQuery embeds the synthetic neighbor query. A nil return means
// the pgvector arm is dropped and the lookup degrades to lexical-only, so both
// the missing-encoder and the failed-encode case are logged: on a Japanese
// corpus that degradation is the difference between neighbors and none.
func (u *answerWithRAGUsecase) encodeNeighborQuery(ctx context.Context, queryText string) []float32 {
	if u.neighborEncoder == nil {
		u.logger.Warn("related_citation_encoder_unwired",
			slog.String("degraded_mode", "lexical_only"))
		return nil
	}
	vectors, err := u.neighborEncoder.Encode(ctx, []string{queryText})
	if err != nil {
		u.logger.Warn("related_citation_embedding_failed",
			slog.String("error", err.Error()),
			slog.String("degraded_mode", "lexical_only"))
		return nil
	}
	if len(vectors) == 0 || len(vectors[0]) == 0 {
		u.logger.Warn("related_citation_embedding_failed",
			slog.String("error", "embedder returned no vector"),
			slog.String("degraded_mode", "lexical_only"))
		return nil
	}
	return vectors[0]
}

func (u *answerWithRAGUsecase) buildCitations(contexts []ContextItem, raw []LLMCitation) []Citation {
	ctxMap := make(map[string]ContextItem, len(contexts))
	for _, ctx := range contexts {
		ctxMap[ctx.ChunkID.String()] = ctx
	}

	var citations []Citation
	for _, cite := range raw {
		var meta ContextItem
		var ok bool

		// 1. Try direct lookup (UUID)
		meta, ok = ctxMap[cite.ChunkID]
		if !ok {
			// 2. Try index lookup (e.g., "1", "2")
			// Used when prompt asks for [index] citations to save tokens
			if idx, err := strconv.Atoi(cite.ChunkID); err == nil {
				// 1-based index -> 0-based slice
				sliceIdx := idx - 1
				if sliceIdx >= 0 && sliceIdx < len(contexts) {
					meta = contexts[sliceIdx]
					ok = true
				}
			}
		}

		if !ok {
			continue
		}
		citations = append(citations, Citation{
			ChunkID:         meta.ChunkID.String(), // Always return real UUID to caller
			ChunkText:       meta.ChunkText,
			URL:             meta.URL,
			Title:           meta.Title,
			Score:           meta.Score, // Use retrieval score
			DocumentVersion: meta.DocumentVersion,
			ArticleID:       meta.ArticleID,
			PublishedAt:     meta.PublishedAt,
		})
	}

	return citations
}

// ArticleContext carries article-scoped metadata into prompt building.
type ArticleContext struct {
	ArticleID string
	Title     string
	Truncated bool // true if token limits caused chunk truncation
}

type promptBuildResult struct {
	retrievalSetID   string
	contexts         []ContextItem
	messages         []domain.Message
	maxTokens        int
	expandedQueries  []string
	strategyUsed     string
	intentType       IntentType
	subIntentType    SubIntentType
	toolsUsed        []string
	articleContext   *ArticleContext
	retrievalQuality QualityVerdict
	retryCount       int
	retrievalPolicy  string
	generalGated     bool
	plannerOutput    *domain.PlannerOutput // Conversation planner result
	parsedIntent     QueryIntent           // Resolved intent for state derivation
	bm25HitCount     int
	lowConfidence    bool // Insufficient quality but generating with disclaimer
	agenticDegraded  bool // Tool-calling loop failed; plain retrieval only
	rerankApplied    bool // Cross-encoder actually ranked the selected contexts
	preRerankOrder   []string
}

// recordRetrievalTelemetry copies the observability-only fields off a retrieval
// result. They never change the answer, so they are collected in one place
// rather than threaded through every branch that produces contexts.
func (r *promptBuildResult) recordRetrievalTelemetry(out *RetrieveContextOutput) {
	if out == nil {
		return
	}
	r.bm25HitCount = out.BM25HitCount
	r.agenticDegraded = r.agenticDegraded || out.AgenticDegraded
	r.rerankApplied = out.RerankApplied
	r.preRerankOrder = out.PreRerankOrder
}

// contextScoreKinds lists the declared score space of each selected context in
// order, so a debug consumer can tell a calibrated score from a ranking signal.
func contextScoreKinds(contexts []ContextItem) []string {
	if len(contexts) == 0 {
		return nil
	}
	kinds := make([]string, len(contexts))
	for i, c := range contexts {
		if c.ScoreKind == domain.ScoreKindUnknown {
			kinds[i] = "unknown"
			continue
		}
		kinds[i] = string(c.ScoreKind)
	}
	return kinds
}

func (u *answerWithRAGUsecase) buildPrompt(ctx context.Context, input AnswerWithRAGInput) (*promptBuildResult, error) {
	maxChunks := input.MaxChunks
	if maxChunks <= 0 {
		maxChunks = u.maxChunks
	}
	maxTokens := input.MaxTokens
	if maxTokens <= 0 {
		maxTokens = u.maxTokens
	}

	result := &promptBuildResult{
		retrievalSetID: uuid.NewString(),
		maxTokens:      maxTokens,
	}

	// --- LLM-based query planner (P0-4) ---
	// When queryPlanner is configured, it replaces the legacy
	// ResolveQueryIntent + QueryClassifier + ConversationPlanner pipeline.
	if u.queryPlanner != nil {
		return u.buildPromptWithQueryPlanner(ctx, input, result, maxChunks)
	}

	// --- Legacy path (will be removed in P1-3) ---

	// Parse intent from raw query
	intent := ResolveQueryIntent(input.Query, input.ConversationHistory)

	// Smart classification
	if u.queryClassifier != nil {
		if intent.IntentType == IntentArticleScoped {
			// Sub-classify the actual question within article scope
			intent.SubIntentType = u.queryClassifier.ClassifySubIntent(intent.UserQuestion)
		} else {
			// Non-article-scoped: use full classifier for richer intent
			classified := u.queryClassifier.Classify(ctx, intent.UserQuestion)
			if classified != IntentGeneral {
				intent.IntentType = classified
			}
		}
	}

	strategy := u.selectStrategy(intent.IntentType)
	result.strategyUsed = strategy.Name()
	result.intentType = intent.IntentType
	result.subIntentType = intent.SubIntentType
	result.parsedIntent = intent

	u.logger.Info("query_intent_parsed",
		slog.String("intent_type", string(intent.IntentType)),
		slog.String("sub_intent_type", string(intent.SubIntentType)),
		slog.String("article_id", intent.ArticleID),
		slog.String("strategy", strategy.Name()))

	// Use intent.UserQuestion for retrieval (metadata stripped)
	retrieveInput := RetrieveContextInput{
		Query:               intent.UserQuestion,
		UserID:              input.UserID,
		ConversationHistory: input.ConversationHistory,
	}
	if len(input.CandidateArticleIDs) > 0 {
		retrieveInput.CandidateArticleIDs = input.CandidateArticleIDs
	}

	// Conversation planner: resolve ambiguity and determine retrieval policy.
	var plan *domain.PlannerOutput
	if u.planner != nil {
		var convState *domain.ConversationState
		if u.conversationStore != nil {
			convState = u.conversationStore.Get(conversationThreadKey(input))
		}
		plan = u.planner.Plan(intent.UserQuestion, intent, convState, input.ConversationHistory)
		result.plannerOutput = plan

		u.logger.Info("planner_output",
			slog.String("operation", string(plan.Operation)),
			slog.String("retrieval_policy", string(plan.RetrievalPolicy)),
			slog.Float64("confidence", plan.Confidence),
			slog.Bool("needs_clarification", plan.NeedsClarification))
	}

	// Retrieve contexts using planner-driven or legacy policy.
	retrieved, err := u.retrieveWithPolicy(ctx, strategy, retrieveInput, intent, plan, input, result)

	// Legacy path: when no planner, use existing sub-intent policy switch.
	if plan == nil && intent.IntentType == IntentArticleScoped && len(input.ConversationHistory) > 0 && err == nil && retrieved != nil {
		retrieved = u.applyLegacySubIntentPolicy(ctx, intent, input, retrieved, result)
	}

	// 2-stage fallback for article_scoped
	if intent.IntentType == IntentArticleScoped && err != nil && errors.Is(err, ErrArticleNotIndexed) {
		// Fallback stage 1: article-constrained general retrieval
		u.logger.Info("article_scoped_fallback_stage1",
			slog.String("article_id", intent.ArticleID),
			slog.String("reason", err.Error()))
		constrainedInput := retrieveInput
		constrainedInput.CandidateArticleIDs = []string{intent.ArticleID}
		constrainedInput.OpenedArticleID = intent.ArticleID
		retrieved, err = u.generalStrategy.Retrieve(ctx, constrainedInput, intent)
		result.strategyUsed = "article_constrained_fallback"

		if err != nil || (retrieved != nil && len(retrieved.Contexts) == 0) {
			// Fallback stage 2: unrestricted general (last resort)
			u.logger.Warn("unrestricted_fallback",
				slog.String("article_id", intent.ArticleID),
				slog.String("reason", "article_constrained_returned_empty"))
			retrieved, err = u.generalStrategy.Retrieve(ctx, retrieveInput, intent)
			result.strategyUsed = "unrestricted_general_fallback"
		}
	}

	if err != nil {
		return result, fmt.Errorf("failed to retrieve context: %w", err)
	}
	if retrieved == nil {
		// Strategies (e.g. causalStrategy) may return (nil, nil) when every
		// subquery attempt failed or came back empty. Without this guard the
		// unconditional retrieved.Contexts dereference below panics.
		return result, errors.New("no context returned")
	}
	result.recordRetrievalTelemetry(retrieved)

	// Quality gate: assess retrieval quality with intent-aware strictness
	if u.qualityAssessor != nil && retrieved != nil && len(retrieved.Contexts) > 0 {
		verdict := u.qualityAssessor.AssessWithIntent(retrieved.Contexts, intent.IntentType, intent.UserQuestion)
		result.retrievalQuality = verdict

		u.logger.Info("retrieval_quality_verdict",
			slog.String("retrieval_id", result.retrievalSetID),
			slog.String("verdict", string(verdict)),
			slog.String("strategy", result.strategyUsed))

		if verdict == QualityMarginal && u.queryExpander != nil {
			// Retry with expanded/decomposed queries.
			// For causal queries, use multiple focused subqueries instead of a single
			// broad rewrite. This follows Azure RAG guidance: "decomposed subqueries"
			// preserve the original query's intent while narrowing retrieval focus.
			u.logger.Info("retrieval_quality_retry",
				slog.String("retrieval_id", result.retrievalSetID),
				slog.String("reason", "marginal_quality"),
				slog.String("intent_type", string(intent.IntentType)))

			retryQueries := u.buildRetryQueries(ctx, intent, input.ConversationHistory)

			var bestRetrieved *RetrieveContextOutput
			var bestVerdict QualityVerdict
			attempts := 0
			for _, rq := range retryQueries {
				if ctx.Err() != nil {
					break
				}
				attempts++
				retryInput := retrieveInput
				retryInput.Query = rq
				retryRetrieved, retryErr := u.generalStrategy.Retrieve(ctx, retryInput, intent)
				if retryErr != nil || retryRetrieved == nil || len(retryRetrieved.Contexts) == 0 {
					continue
				}
				retryVerdict := u.qualityAssessor.AssessWithIntent(retryRetrieved.Contexts, intent.IntentType, intent.UserQuestion)
				if retryVerdict == QualityGood || (bestRetrieved == nil && retryVerdict == QualityMarginal) {
					bestRetrieved = retryRetrieved
					bestVerdict = retryVerdict
				}
				if retryVerdict == QualityGood {
					break // Found good result, stop trying
				}
			}
			if bestRetrieved != nil {
				retrieved = bestRetrieved
				result.strategyUsed += "_retried"
				result.retrievalQuality = bestVerdict
			}
			result.retryCount = attempts
		} else if verdict == QualityInsufficient {
			// Graceful degradation: generate with low-confidence disclaimer
			// instead of hard fallback. Google ICLR 2025 shows models can
			// correctly answer 35-62% of queries even with insufficient context.
			result.lowConfidence = true
			u.logger.Warn("retrieval_quality_low_confidence",
				slog.String("retrieval_id", result.retrievalSetID),
				slog.String("reason", "insufficient_quality_generating_with_disclaimer"))
		}
	}

	contexts := retrieved.Contexts
	originalContextCount := len(contexts)

	// Allow empty contexts when tool results are the primary content or
	// when the planner determined no retrieval is needed (clarification, tool-only).
	allowEmpty := intent.SubIntentType == SubIntentRelatedArticles
	if plan != nil && (plan.RetrievalPolicy == domain.PolicyToolOnly || plan.RetrievalPolicy == domain.PolicyNoRetrieval) {
		allowEmpty = true
	}
	if len(contexts) == 0 && !allowEmpty {
		if retrieved.ExpandedQueries != nil {
			result.expandedQueries = retrieved.ExpandedQueries
		}
		return result, ErrNoContextRetrieved
	}

	// Phase 3: Tool dispatch (intent-driven, no LLM). Collected before chunk
	// selection so supplementary info counts against the upfront prompt budget.
	var supplementary []string
	if len(retrieved.SupplementaryInfo) > 0 {
		supplementary = append(supplementary, retrieved.SupplementaryInfo...)
	}
	if len(retrieved.ToolsUsed) > 0 {
		result.toolsUsed = append(result.toolsUsed, retrieved.ToolsUsed...)
	}
	if u.toolDispatcher != nil && intent.IntentType != IntentSynthesis {
		toolResults := u.toolDispatcher.Dispatch(ctx, intent, intent.UserQuestion)
		for _, tr := range toolResults {
			supplementary = append(supplementary, tr.Data)
			result.toolsUsed = append(result.toolsUsed, tr.ToolName)
		}
	}

	locale := strings.TrimSpace(input.Locale)
	if locale == "" {
		locale = u.defaultLocale
	}

	basePromptInput := PromptInput{
		Query:               intent.UserQuestion,
		Locale:              locale,
		PromptVersion:       u.promptVersion,
		ConversationHistory: input.ConversationHistory,
		IntentType:          intent.IntentType,
		SubIntentType:       intent.SubIntentType,
		SupplementaryInfo:   supplementary,
		LowConfidence:       result.lowConfidence,
	}
	if intent.IntentType == IntentArticleScoped {
		basePromptInput.ArticleContext = &ArticleContext{
			ArticleID: intent.ArticleID,
			Title:     intent.ArticleTitle,
		}
	}

	// Dynamic token-based limiting: enforce both the soft prompt cap
	// (estimateTokens units) and the conservative hard context-window cap
	// matching BudgetedLLMClient.
	softMaxPromptTokens := u.maxPromptTokens
	baseTokens := u.estimateUpfrontBaseTokens(intent.IntentType, intent.UserQuestion, input.ConversationHistory, supplementary)
	hardBudget := u.newConservativePromptBudget(result.maxTokens, basePromptInput)
	var limitedContexts []ContextItem
	var estimatedTokens int
	var articleTruncated bool
	if intent.IntentType == IntentArticleScoped {
		limitedContexts, estimatedTokens, articleTruncated = selectArticleScopedContextsWithHardBudget(
			contexts, intent.ArticleID, baseTokens, softMaxPromptTokens, u.articleContextTokens, hardBudget,
		)
	} else {
		if len(contexts) > maxChunks {
			contexts = contexts[:maxChunks]
		}
		limitedContexts, estimatedTokens = selectContextsWithDualBudget(contexts, baseTokens, softMaxPromptTokens, hardBudget)
	}
	if len(limitedContexts) < len(contexts) {
		u.logger.Info("context_chunks_limited_by_tokens",
			slog.Int("original_count", len(contexts)),
			slog.Int("limited_count", len(limitedContexts)),
			slog.Int("estimated_tokens", estimatedTokens))
	}

	// Detect truncation for article-scoped context
	var artCtx *ArticleContext
	if intent.IntentType == IntentArticleScoped {
		if articleTruncated {
			u.logger.Info("article_scoped_truncated",
				slog.String("article_id", intent.ArticleID),
				slog.Int("total_chunks", originalContextCount),
				slog.Int("used_chunks", len(limitedContexts)))
		}
		artCtx = &ArticleContext{
			ArticleID: intent.ArticleID,
			Title:     intent.ArticleTitle,
			Truncated: articleTruncated,
		}
		result.articleContext = artCtx
	}
	contexts = limitedContexts

	result.contexts = contexts
	if retrieved.ExpandedQueries != nil {
		result.expandedQueries = retrieved.ExpandedQueries
	}

	promptContexts := u.toPromptContexts(contexts)

	promptInput := basePromptInput
	promptInput.Contexts = promptContexts
	promptInput.ArticleContext = artCtx

	messages, err := u.promptBuilder.Build(promptInput)
	if err != nil {
		return result, fmt.Errorf("build messages: %w", err)
	}

	result.messages = messages
	return result, nil
}

// retrieveArticleScopedFallback mirrors the legacy two-stage recovery for an
// article that is not in the RAG index: first a general search constrained to
// the article, then an unconstrained one. Without it the planner path turns a
// missing index entry into a fallback answer, which reads to the user as "I
// know nothing about the article you are looking at".
func (u *answerWithRAGUsecase) retrieveArticleScopedFallback(
	ctx context.Context,
	retrieveInput RetrieveContextInput,
	intent QueryIntent,
	result *promptBuildResult,
) (*RetrieveContextOutput, error) {
	u.logger.Info("article_scoped_fallback_stage1",
		slog.String("article_id", intent.ArticleID),
		slog.String("reason", ErrArticleNotIndexed.Error()))

	constrained := retrieveInput
	constrained.CandidateArticleIDs = []string{intent.ArticleID}
	constrained.OpenedArticleID = intent.ArticleID
	retrieved, err := u.generalStrategy.Retrieve(ctx, constrained, intent)
	result.strategyUsed = "article_constrained_fallback"
	if err == nil && retrieved != nil && len(retrieved.Contexts) > 0 {
		return retrieved, nil
	}

	u.logger.Warn("unrestricted_fallback",
		slog.String("article_id", intent.ArticleID),
		slog.String("reason", "article_constrained_returned_empty"))
	unrestricted := retrieveInput
	unrestricted.CandidateArticleIDs = nil
	unrestricted.OpenedArticleID = ""
	retrieved, err = u.generalStrategy.Retrieve(ctx, unrestricted, intent)
	result.strategyUsed = "unrestricted_general_fallback"
	return retrieved, err
}

// appendUnique adds id to ids when it is not already present.
func appendUnique(ids []string, id string) []string {
	for _, existing := range ids {
		if existing == id {
			return ids
		}
	}
	return append(ids, id)
}

// retrieveWithPolicy executes retrieval based on planner output policy.
// When no planner is configured, falls back to the standard strategy.Retrieve path.
func (u *answerWithRAGUsecase) retrieveWithPolicy(
	ctx context.Context,
	strategy RetrievalStrategy,
	retrieveInput RetrieveContextInput,
	intent QueryIntent,
	plan *domain.PlannerOutput,
	input AnswerWithRAGInput,
	result *promptBuildResult,
) (*RetrieveContextOutput, error) {
	if plan == nil {
		return strategy.Retrieve(ctx, retrieveInput, intent)
	}

	generalQuery := retrieveInput.Query
	if strings.TrimSpace(generalQuery) == "" {
		generalQuery = intent.UserQuestion
	}
	generalInput := RetrieveContextInput{
		Query:               generalQuery,
		UserID:              input.UserID,
		ConversationHistory: input.ConversationHistory,
	}

	switch plan.RetrievalPolicy {
	case domain.PolicyArticleOnly:
		result.retrievalPolicy = "article_only"
		result.generalGated = true
		return strategy.Retrieve(ctx, retrieveInput, intent)

	case domain.PolicyArticlePlusGlobal:
		result.retrievalPolicy = "article_plus_global"
		retrieved, err := strategy.Retrieve(ctx, retrieveInput, intent)
		if err != nil {
			return retrieved, fmt.Errorf("retrieve with article_plus_global policy: %w", err)
		}
		if u.qualityAssessor != nil && retrieved != nil {
			verdict := u.qualityAssessor.Assess(retrieved.Contexts)
			if verdict != QualityGood {
				generalResult, genErr := u.generalStrategy.Retrieve(ctx, generalInput, intent)
				if genErr == nil && generalResult != nil && len(generalResult.Contexts) > 0 {
					retrieved = mergeContexts(retrieved, generalResult)
					result.strategyUsed = strategy.Name() + "+general"
				}
			}
		}
		return retrieved, nil

	case domain.PolicyGlobalOnly:
		result.retrievalPolicy = "global_only"
		// Use the intent-selected strategy (e.g. SynthesisStrategy for IntentSynthesis)
		// rather than always falling back to generalStrategy.
		return strategy.Retrieve(ctx, retrieveInput, intent)

	case domain.PolicyToolOnly:
		result.retrievalPolicy = "tool_only"
		result.generalGated = true
		// Tool-only: return empty contexts; tool dispatch later supplies data.
		return &RetrieveContextOutput{Contexts: nil}, nil

	case domain.PolicyNoRetrieval:
		result.retrievalPolicy = "no_retrieval"
		return &RetrieveContextOutput{Contexts: nil}, nil

	default:
		return strategy.Retrieve(ctx, retrieveInput, intent)
	}
}

// applyLegacySubIntentPolicy preserves the existing sub-intent-driven retrieval
// policy for backward compatibility when no ConversationPlanner is configured.
// Returns the (potentially merged) retrieved output.
func (u *answerWithRAGUsecase) applyLegacySubIntentPolicy(
	ctx context.Context,
	intent QueryIntent,
	input AnswerWithRAGInput,
	retrieved *RetrieveContextOutput,
	result *promptBuildResult,
) *RetrieveContextOutput {
	switch intent.SubIntentType {
	case SubIntentDetail, SubIntentEvidence, SubIntentSummaryRefresh:
		u.logger.Info("retrieval_policy_article_only",
			slog.String("sub_intent", string(intent.SubIntentType)),
			slog.String("article_id", intent.ArticleID))
		result.retrievalPolicy = "article_only"
		result.generalGated = true

	case SubIntentRelatedArticles:
		u.logger.Info("retrieval_policy_tool_delegated",
			slog.String("sub_intent", string(intent.SubIntentType)),
			slog.String("article_id", intent.ArticleID))
		result.retrievalPolicy = "tool_delegated"
		result.generalGated = true

	case SubIntentCritique, SubIntentOpinion, SubIntentImplication:
		result.retrievalPolicy = "article_first_analytical"
		result.generalGated = true
		if u.qualityAssessor != nil {
			verdict := u.qualityAssessor.Assess(retrieved.Contexts)
			if verdict == QualityMarginal || verdict == QualityInsufficient {
				u.logger.Info("analytical_subintent_general_augmentation",
					slog.String("sub_intent", string(intent.SubIntentType)),
					slog.String("verdict", string(verdict)))
				generalInput := RetrieveContextInput{
					Query:               intent.UserQuestion,
					UserID:              input.UserID,
					ConversationHistory: input.ConversationHistory,
				}
				generalResult, genErr := u.generalStrategy.Retrieve(ctx, generalInput, intent)
				if genErr == nil && generalResult != nil && len(generalResult.Contexts) > 0 {
					before := len(retrieved.Contexts)
					retrieved = mergeContexts(retrieved, generalResult)
					u.logger.Info("analytical_general_merge",
						slog.Int("article_chunks", before),
						slog.Int("general_chunks", len(generalResult.Contexts)),
						slog.Int("merged_total", len(retrieved.Contexts)))
					result.strategyUsed = "article_scoped+general_analytical"
				}
			}
		}

	default:
		u.logger.Info("agentic_reretrieval_started",
			slog.String("article_id", intent.ArticleID),
			slog.String("query_preview", queryLogPreview(intent.UserQuestion)))
		generalInput := RetrieveContextInput{
			Query:               intent.UserQuestion,
			UserID:              input.UserID,
			ConversationHistory: input.ConversationHistory,
		}
		generalResult, genErr := u.generalStrategy.Retrieve(ctx, generalInput, intent)
		if genErr != nil {
			u.logger.Warn("agentic_reretrieval_failed",
				slog.String("article_id", intent.ArticleID),
				slog.String("error", genErr.Error()))
		}
		if genErr == nil && generalResult != nil && len(generalResult.Contexts) > 0 {
			before := len(retrieved.Contexts)
			retrieved = mergeContexts(retrieved, generalResult)
			u.logger.Info("agentic_reretrieval_completed",
				slog.Int("article_chunks", before),
				slog.Int("general_chunks", len(generalResult.Contexts)),
				slog.Int("merged_total", len(retrieved.Contexts)))
			result.strategyUsed = "article_scoped+general"
		}
	}
	return retrieved
}

// buildRetryQueries generates focused retry queries based on intent type.
// For causal queries, decomposes the question into focused subqueries
// targeting different causal aspects (supply, geopolitical, economic).
// For other intents, uses the standard query expansion approach.
func (u *answerWithRAGUsecase) buildRetryQueries(
	ctx context.Context,
	intent QueryIntent,
	history []domain.Message,
) []string {
	if intent.IntentType == IntentCausalExplanation {
		// Causal decomposition: focused subqueries for different causal aspects
		base := intent.UserQuestion
		return []string{
			base + " 供給 制裁 sanctions supply",
			base + " 地政学 geopolitical conflict",
			base + " 経済 market price impact",
		}
	}

	// Default: use query expander for a single retry
	if u.queryExpander != nil {
		expanded, err := u.queryExpander.ExpandQueryWithHistory(
			ctx, intent.UserQuestion, history, 2, 2,
		)
		if err == nil && len(expanded) > 0 {
			return expanded[:1]
		}
	}
	return nil
}

// buildPromptWithQueryPlanner uses the LLM-based QueryPlannerPort to plan retrieval.
// This replaces the legacy ResolveQueryIntent + QueryClassifier + ConversationPlanner.
func (u *answerWithRAGUsecase) buildPromptWithQueryPlanner(
	ctx context.Context,
	input AnswerWithRAGInput,
	result *promptBuildResult,
	maxChunks int,
) (*promptBuildResult, error) {
	// Call the query planner
	qpInput := domain.QueryPlannerInput{
		Query:               input.Query,
		ConversationHistory: input.ConversationHistory,
	}

	// Extract article scope from the current query or conversation history
	parsedIntent := ResolveQueryIntent(input.Query, input.ConversationHistory)
	if parsedIntent.IntentType == IntentArticleScoped {
		qpInput.ArticleID = parsedIntent.ArticleID
		qpInput.ArticleTitle = parsedIntent.ArticleTitle
		qpInput.Query = parsedIntent.UserQuestion // Strip article metadata
	}

	qPlan, err := u.queryPlanner.PlanQuery(ctx, qpInput)
	if err != nil {
		u.logger.Warn("query_planner_failed_falling_back",
			slog.String("error", err.Error()),
			slog.String("query_preview", queryLogPreview(input.Query)))
		// Fallback: use original query directly
		qPlan = &domain.QueryPlan{
			ResolvedQuery:   qpInput.Query,
			SearchQueries:   []string{qpInput.Query},
			Intent:          "general",
			RetrievalPolicy: "global_only",
			AnswerFormat:    "summary",
		}
	}

	u.logger.Info("query_planner_output",
		slog.String("resolved_query", qPlan.ResolvedQuery),
		slog.String("intent", qPlan.Intent),
		slog.String("retrieval_policy", qPlan.RetrievalPolicy),
		slog.Bool("should_clarify", qPlan.ShouldClarify),
		slog.Int("search_queries", len(qPlan.SearchQueries)))

	// Map plan to result metadata
	result.intentType = IntentType(qPlan.Intent)
	result.retrievalPolicy = qPlan.RetrievalPolicy
	result.expandedQueries = retrieval.FilterSearchQueries(qPlan.SearchQueries, qPlan.ResolvedQuery)
	plannerIntent := parsedIntent
	plannerIntent.IntentType = result.intentType
	plannerIntent.SearchQueries = result.expandedQueries

	// Map to PlannerOutput for compatibility with stream clarification
	plannerOut := &domain.PlannerOutput{
		Operation:          domain.PlannerOperation(qPlan.Intent),
		RetrievalPolicy:    domain.RetrievalPolicy(qPlan.RetrievalPolicy),
		NeedsClarification: qPlan.ShouldClarify,
		ClarificationMsg:   qPlan.ClarificationMsg,
		// QueryPlan has no confidence field; use a fixed prior matching the
		// rule-based ConversationPlanner baseline (planner.go TopicConfidence).
		Confidence: llmPlannerDefaultConfidence,
	}
	result.plannerOutput = plannerOut

	// Article scope is a structural fact of the request envelope, not something
	// the planner gets a vote on: domain.QueryPlan.Intent has no article_scoped
	// member, so taking the intent straight off the plan guarantees
	// selectStrategy never returns the article-scoped strategy, and the article
	// the user is reading is dropped from retrieval while retrieval_policy
	// still reports "article_only".
	if parsedIntent.IntentType == IntentArticleScoped {
		u.logger.Info("article_scope_pinned",
			slog.String("article_id", parsedIntent.ArticleID),
			slog.String("planner_intent", qPlan.Intent),
			slog.String("planner_policy", qPlan.RetrievalPolicy))
		result.intentType = IntentArticleScoped
		plannerIntent.IntentType = IntentArticleScoped
		if plannerOut.RetrievalPolicy != domain.PolicyArticleOnly {
			// Any other policy would gate the article out. Augmenting with
			// global retrieval is the widest scope that still keeps it.
			plannerOut.RetrievalPolicy = domain.PolicyArticlePlusGlobal
		}
		result.retrievalPolicy = string(plannerOut.RetrievalPolicy)
	}
	result.parsedIntent = plannerIntent

	// Clarification: short-circuit before retrieval
	if qPlan.ShouldClarify {
		result.contexts = nil
		return result, nil
	}

	// Select strategy based on LLM-classified intent
	strategy := u.selectStrategy(result.intentType)
	result.strategyUsed = strategy.Name()

	// Use resolved query for retrieval, passing planner's search queries
	// to bypass the expand-query LLM call (which often over-filters).
	retrieveInput := RetrieveContextInput{
		Query:               qPlan.ResolvedQuery,
		UserID:              input.UserID,
		ConversationHistory: input.ConversationHistory,
		SearchQueries:       result.expandedQueries,
	}
	if len(input.CandidateArticleIDs) > 0 {
		retrieveInput.CandidateArticleIDs = input.CandidateArticleIDs
	} else {
		plannerIntent.Period = questionPeriod(parsedIntent.UserQuestion, result.intentType, time.Now())
		retrieveInput.Period = plannerIntent.Period
	}
	// A strategy that ignores intent.ArticleID (every non-article-scoped one)
	// still has to see the article as a candidate, or the scope exists only in
	// the debug label.
	if parsedIntent.IntentType == IntentArticleScoped && parsedIntent.ArticleID != "" {
		retrieveInput.CandidateArticleIDs = appendUnique(retrieveInput.CandidateArticleIDs, parsedIntent.ArticleID)
		retrieveInput.OpenedArticleID = parsedIntent.ArticleID
	}

	// Retrieve with the planner's policy
	retrieved, err := u.retrieveWithPolicy(ctx, strategy, retrieveInput, plannerIntent, plannerOut, input, result)
	if err != nil && parsedIntent.IntentType == IntentArticleScoped && errors.Is(err, ErrArticleNotIndexed) {
		retrieved, err = u.retrieveArticleScopedFallback(ctx, retrieveInput, plannerIntent, result)
	}
	if err != nil {
		return result, fmt.Errorf("failed to retrieve context: %w", err)
	}
	if retrieved == nil {
		return result, ErrNoContextRetrieved
	}
	result.recordRetrievalTelemetry(retrieved)

	// Quality gate: prefer RelevanceGate (cross-encoder score based),
	// fall back to legacy heuristic assessor.
	if retrieved != nil && len(retrieved.Contexts) > 0 {
		var verdict QualityVerdict
		if u.relevanceGate != nil {
			verdict = u.relevanceGate.Evaluate(retrieved.Contexts)
		} else if u.qualityAssessor != nil {
			verdict = u.qualityAssessor.AssessWithIntent(retrieved.Contexts, result.intentType, qPlan.ResolvedQuery)
		}
		result.retrievalQuality = verdict

		if verdict == QualityInsufficient {
			return result, ErrRelevanceInsufficient
		}
	}

	contexts := retrieved.Contexts
	originalContextCount := len(contexts)

	if len(contexts) == 0 && qPlan.RetrievalPolicy != "tool_only" && qPlan.RetrievalPolicy != "no_retrieval" {
		if retrieved.ExpandedQueries != nil {
			result.expandedQueries = retrieved.ExpandedQueries
		}
		return result, ErrNoContextRetrieved
	}

	// Tool dispatch (supplementary info) runs before chunk selection so its
	// tokens are counted against the upfront prompt budget.
	var supplementary []string
	if len(retrieved.SupplementaryInfo) > 0 {
		supplementary = append(supplementary, retrieved.SupplementaryInfo...)
	}
	if len(retrieved.ToolsUsed) > 0 {
		result.toolsUsed = append(result.toolsUsed, retrieved.ToolsUsed...)
	}
	if u.toolDispatcher != nil {
		toolResults := u.toolDispatcher.Dispatch(ctx, plannerIntent, qPlan.ResolvedQuery)
		for _, tr := range toolResults {
			result.toolsUsed = append(result.toolsUsed, tr.ToolName)
			if !tr.NothingFound {
				supplementary = append(supplementary, tr.Data)
			}
		}
	}
	if len(contexts) == 0 && len(supplementary) == 0 {
		return result, ErrNoContextRetrieved
	}

	locale := strings.TrimSpace(input.Locale)
	if locale == "" {
		locale = u.defaultLocale
	}

	basePromptInput := PromptInput{
		Query:               parsedIntent.UserQuestion,
		Locale:              locale,
		PromptVersion:       u.promptVersion,
		ConversationHistory: input.ConversationHistory,
		IntentType:          result.intentType,
		SupplementaryInfo:   supplementary,
		PlannerOutput:       plannerOut,
	}
	if parsedIntent.IntentType == IntentArticleScoped {
		basePromptInput.ArticleContext = &ArticleContext{
			ArticleID: parsedIntent.ArticleID,
			Title:     parsedIntent.ArticleTitle,
		}
	}

	// Token-based limiting. The budget has to cover everything that reaches the
	// model, not just the system prompt and the chunks: the query, supplementary
	// info, and replayed conversation turns are sent too, and omitting them is
	// how a prompt that "fits" still overflows num_ctx. Enforce both the soft cap
	// (estimateTokens units) and the conservative hard window cap matching
	// BudgetedLLMClient.
	softMaxPromptTokens := u.maxPromptTokens
	baseTokens := u.estimateUpfrontBaseTokens(result.intentType, parsedIntent.UserQuestion, input.ConversationHistory, supplementary)
	hardBudget := u.newConservativePromptBudget(result.maxTokens, basePromptInput)
	var limitedContexts []ContextItem
	var estimatedTokens int
	var articleTruncated bool
	if parsedIntent.IntentType == IntentArticleScoped {
		limitedContexts, estimatedTokens, articleTruncated = selectArticleScopedContextsWithHardBudget(
			contexts, parsedIntent.ArticleID, baseTokens, softMaxPromptTokens, u.articleContextTokens, hardBudget,
		)
	} else {
		if len(contexts) > maxChunks {
			contexts = contexts[:maxChunks]
		}
		limitedContexts, estimatedTokens = selectContextsWithDualBudget(contexts, baseTokens, softMaxPromptTokens, hardBudget)
	}
	if len(limitedContexts) < len(contexts) {
		u.logger.Info("context_chunks_limited_by_tokens",
			slog.Int("original_count", len(contexts)),
			slog.Int("limited_count", len(limitedContexts)),
			slog.Int("estimated_tokens", estimatedTokens))
	}
	var artCtx *ArticleContext
	if parsedIntent.IntentType == IntentArticleScoped {
		if articleTruncated {
			u.logger.Info("article_scoped_truncated",
				slog.String("article_id", parsedIntent.ArticleID),
				slog.Int("total_chunks", originalContextCount),
				slog.Int("used_chunks", len(limitedContexts)))
		}
		artCtx = &ArticleContext{
			ArticleID: parsedIntent.ArticleID,
			Title:     parsedIntent.ArticleTitle,
			Truncated: articleTruncated,
		}
		result.articleContext = artCtx
	}
	contexts = limitedContexts

	result.contexts = contexts
	if retrieved.ExpandedQueries != nil {
		result.expandedQueries = retrieved.ExpandedQueries
	}

	// Build prompt messages
	promptContexts := u.toPromptContexts(contexts)

	promptInput := basePromptInput
	promptInput.Contexts = promptContexts
	promptInput.ArticleContext = artCtx

	messages, err := u.promptBuilder.Build(promptInput)
	if err != nil {
		return result, fmt.Errorf("build messages: %w", err)
	}

	result.messages = messages
	return result, nil
}

func (u *answerWithRAGUsecase) toPromptContexts(contexts []ContextItem) []PromptContext {
	promptContexts := make([]PromptContext, len(contexts))
	for i, ctxItem := range contexts {
		promptContexts[i] = PromptContext{
			ChunkID:         ctxItem.ChunkID.String(),
			ChunkText:       ctxItem.ChunkText,
			Title:           ctxItem.Title,
			URL:             ctxItem.URL,
			PublishedAt:     ctxItem.PublishedAt,
			Score:           ctxItem.Score,
			DocumentVersion: ctxItem.DocumentVersion,
		}
	}
	return promptContexts
}

func (u *answerWithRAGUsecase) generateCacheKey(input AnswerWithRAGInput) string {
	// Normalize by sorting article IDs for consistent cache keys
	ids := make([]string, len(input.CandidateArticleIDs))
	copy(ids, input.CandidateArticleIDs)
	sort.Strings(ids)

	// Scope the key by UserID and conversation history so multi-turn
	// follow-ups ("tell me more") never reuse an unrelated earlier
	// conversation's cached answer, and so the cache isn't shared across
	// users. MaxChunks/MaxTokens are included because they change the shape
	// of the generated answer for an otherwise-identical query.
	return fmt.Sprintf("%s|%v|%s|user=%s|hist=%s|chunks=%d|tokens=%d",
		input.Query, ids, input.Locale, input.UserID,
		hashConversationHistory(input.ConversationHistory),
		input.MaxChunks, input.MaxTokens)
}

// hashConversationHistory returns a short deterministic hash of the most
// recent conversation turns, bounding the cache key size regardless of how
// long the conversation has grown. Empty for single-turn requests, leaving
// their cache key unchanged.
func hashConversationHistory(history []domain.Message) string {
	if len(history) == 0 {
		return ""
	}
	const maxTurns = 6
	recent := history
	if len(recent) > maxTurns {
		recent = recent[len(recent)-maxTurns:]
	}
	h := sha256.New()
	for _, msg := range recent {
		h.Write([]byte(msg.Role))
		h.Write([]byte{0})
		h.Write([]byte(msg.Content))
		h.Write([]byte{0})
	}
	return hex.EncodeToString(h.Sum(nil))[:16]
}

func truncate(s string, maxLen int) string {
	if len(s) <= maxLen {
		return s
	}
	return s[:maxLen] + "..."
}

// llmPlannerDefaultConfidence is used when mapping domain.QueryPlan (no confidence
// field) onto PlannerOutput. Matches the ConversationPlanner topic-confidence prior.
const llmPlannerDefaultConfidence = 0.8

const queryLogPreviewRunes = 48

func queryLogPreview(query string) string {
	runes := []rune(query)
	if len(runes) <= queryLogPreviewRunes {
		return query
	}
	return string(runes[:queryLogPreviewRunes]) + "..."
}

func queryLogHash(query string) string {
	sum := sha256.Sum256([]byte(query))
	return hex.EncodeToString(sum[:8])
}

// cloneAnswerOutput returns a shallow copy so cache hits do not share mutable
// slice headers with callers that may mutate Citations/Contexts/etc.
func cloneAnswerOutput(src *AnswerWithRAGOutput) *AnswerWithRAGOutput {
	if src == nil {
		return nil
	}
	dst := *src
	if src.Citations != nil {
		dst.Citations = append([]Citation(nil), src.Citations...)
	}
	if src.RelatedCitations != nil {
		dst.RelatedCitations = append([]Citation(nil), src.RelatedCitations...)
	}
	if src.Contexts != nil {
		dst.Contexts = append([]ContextItem(nil), src.Contexts...)
	}
	if src.Debug.ExpandedQueries != nil {
		dst.Debug.ExpandedQueries = append([]string(nil), src.Debug.ExpandedQueries...)
	}
	if src.Debug.ToolsUsed != nil {
		dst.Debug.ToolsUsed = append([]string(nil), src.Debug.ToolsUsed...)
	}
	if src.Debug.QualityFlags != nil {
		dst.Debug.QualityFlags = append([]string(nil), src.Debug.QualityFlags...)
	}
	if src.Debug.AgentSteps != nil {
		dst.Debug.AgentSteps = append([]AgentStep(nil), src.Debug.AgentSteps...)
	}
	if src.Debug.ContextScoreKinds != nil {
		dst.Debug.ContextScoreKinds = append([]string(nil), src.Debug.ContextScoreKinds...)
	}
	if src.Debug.PreRerankOrder != nil {
		dst.Debug.PreRerankOrder = append([]string(nil), src.Debug.PreRerankOrder...)
	}
	return &dst
}

const maxGeneralSupplementHits = 3

type indexedContextItem struct {
	item    ContextItem
	origIdx int
}

// contextEnvelopeTokens covers the <context index="" title="" published="">
// wrapper and its closing tag that the prompt builder adds around every chunk.
const (
	contextEnvelopeTokens       = 14
	supplementaryEnvelopeTokens = 10
)

type conservativePromptBudget struct {
	enabled    bool
	baseTokens int
	maxTokens  int
}

func (u *answerWithRAGUsecase) hardPromptBudget(maxTokens int) int {
	numPredict := maxTokens
	if numPredict <= 0 {
		numPredict = u.promptBudget.DefaultNumPredict
	}
	budget := u.promptBudget.ContextWindow - numPredict - domain.PromptBudgetSafetyMargin
	if budget < 0 {
		return 0
	}
	return budget
}

func (u *answerWithRAGUsecase) newConservativePromptBudget(maxTokens int, baseInput PromptInput) conservativePromptBudget {
	if u.promptBudget.ContextWindow <= 0 {
		return conservativePromptBudget{}
	}
	return conservativePromptBudget{
		enabled:    true,
		baseTokens: u.estimateUpfrontConservativeBaseTokens(baseInput),
		maxTokens:  u.hardPromptBudget(maxTokens),
	}
}

func (u *answerWithRAGUsecase) estimateUpfrontConservativeBaseTokens(baseInput PromptInput) int {
	baseInput.Contexts = nil
	measure := func(in PromptInput) int {
		var msgs []domain.Message
		var err error
		if u.promptVersion == "alpha-v2" && u.templateRegistry != nil {
			msgs, err = u.templateRegistry.Build(in)
		} else {
			xb, ok := u.promptBuilder.(*XMLPromptBuilder)
			if !ok {
				xb = &XMLPromptBuilder{}
			}
			if len(in.ConversationHistory) > 0 {
				msgs, err = xb.buildMultiTurn(in)
			} else {
				msgs, err = xb.buildSingleTurn(in)
			}
		}
		if err == nil && len(msgs) > 0 {
			return estimateMessagesConservativeTokens(msgs)
		}
		return 0
	}

	tokens := measure(baseInput)
	if baseInput.ArticleContext != nil {
		alt := *baseInput.ArticleContext
		alt.Truncated = !alt.Truncated
		altInput := baseInput
		altInput.ArticleContext = &alt
		if altTokens := measure(altInput); altTokens > tokens {
			tokens = altTokens
		}
	}
	return tokens
}

func (u *answerWithRAGUsecase) estimateUpfrontBaseTokens(
	intentType IntentType,
	query string,
	history []domain.Message,
	supplementary []string,
) int {
	base := EstimateSystemPromptTokens(u.promptVersion, intentType, u.templateRegistry)
	base += 2 * messageFramingTokens
	base += estimateConservativeTokens(query)
	recentHistory := recentConversationTurns(history)
	base += len(recentHistory)*messageFramingTokens + estimateConversationTokens(history)
	for _, item := range supplementary {
		base += estimateConservativeTokens(item) + supplementaryEnvelopeTokens
	}
	return base
}

// estimateContextTokens estimates what one context costs in the prompt,
// wrapper and title included.
func estimateContextTokens(c ContextItem) int {
	return estimateTokens(c.ChunkText) +
		estimateTokens(runeTruncate(c.Title, retrievedTitleRuneLimit)) +
		estimateTokens(c.PublishedAt) +
		contextEnvelopeTokens
}

// estimateContextConservativeTokens computes the conservative token cost of a
// single context chunk rendered with its <context ...> envelope, using the
// same estimator as BudgetedLLMClient.
func estimateContextConservativeTokens(c ContextItem, index int) int {
	var sb strings.Builder
	fmt.Fprintf(&sb, "<context index=\"%d\" title=%q", index,
		escapeContextTags(runeTruncate(c.Title, retrievedTitleRuneLimit)))
	if c.PublishedAt != "" {
		fmt.Fprintf(&sb, " published=%q", escapeContextTags(c.PublishedAt))
	}
	sb.WriteString(">\n")
	sb.WriteString(escapeContextTags(c.ChunkText))
	sb.WriteString("\n</context>\n\n")
	return estimateConservativeTokens(sb.String())
}

func selectContextsWithDualBudget(
	contexts []ContextItem,
	softBaseTokens int,
	softMaxTokens int,
	hard conservativePromptBudget,
) ([]ContextItem, int) {
	var limited []ContextItem
	softTokens := softBaseTokens
	hardTokens := hard.baseTokens
	for _, c := range contexts {
		chunkSoftTokens := estimateContextTokens(c)
		overSoft := softTokens+chunkSoftTokens > softMaxTokens
		overHard := false
		chunkHardTokens := 0
		if hard.enabled {
			chunkHardTokens = estimateContextConservativeTokens(c, len(limited)+1)
			overHard = hardTokens+chunkHardTokens > hard.maxTokens
		}
		if (overSoft || overHard) && len(limited) > 0 {
			break
		}
		softTokens += chunkSoftTokens
		hardTokens += chunkHardTokens
		limited = append(limited, c)
	}
	return limited, softTokens
}

// selectArticleScopedContexts picks article chunks by descending relevance
// until either articleBudget (article chunks only) or the whole prompt budget
// runs out, restores the survivors to document order, and appends the
// supplementary general hits after them.
func selectArticleScopedContexts(
	contexts []ContextItem,
	articleID string,
	baseTokens int,
	maxPromptTokens int,
	articleBudget int,
) ([]ContextItem, int, bool) {
	return selectArticleScopedContextsWithHardBudget(
		contexts, articleID, baseTokens, maxPromptTokens, articleBudget, conservativePromptBudget{},
	)
}

func selectArticleScopedContextsWithHardBudget(
	contexts []ContextItem,
	articleID string,
	baseTokens int,
	maxPromptTokens int,
	articleBudget int,
	hard conservativePromptBudget,
) ([]ContextItem, int, bool) {
	if len(contexts) == 0 {
		return nil, baseTokens, false
	}

	hasMatchingArticleID := false
	if articleID != "" {
		for _, c := range contexts {
			if c.ArticleID == articleID {
				hasMatchingArticleID = true
				break
			}
		}
	}

	var articleItems []indexedContextItem
	var generalItems []indexedContextItem
	for i, c := range contexts {
		isArticle := c.ArticleID == articleID
		if !hasMatchingArticleID {
			// Fall back to empty ArticleID only when no item carries the scoped ID
			// (such as lightweight unit-test fixtures).
			isArticle = c.ArticleID == ""
		}
		if isArticle {
			articleItems = append(articleItems, indexedContextItem{item: c, origIdx: i})
		} else {
			generalItems = append(generalItems, indexedContextItem{item: c, origIdx: i})
		}
	}

	sort.SliceStable(articleItems, func(i, j int) bool {
		return articleItems[i].item.Score > articleItems[j].item.Score
	})

	maxIndex := max(1, len(contexts))

	// A long article fills any budget on its own, which would silently drop the
	// global supplement. Reserve room for it up front; the article gives up only
	// its least relevant chunks.
	reserved := 0
	hardReserved := 0
	for _, entry := range generalItems {
		reserved += estimateContextTokens(entry.item)
		if hard.enabled {
			hardReserved += estimateContextConservativeTokens(entry.item, maxIndex)
		}
	}

	estimatedTokens := baseTokens
	hardEstimatedTokens := hard.baseTokens
	articleTokens := 0
	selectedArticle := make([]indexedContextItem, 0, len(articleItems))
	for _, entry := range articleItems {
		chunkTokens := estimateContextTokens(entry.item)
		overPrompt := estimatedTokens+chunkTokens+reserved > maxPromptTokens
		overArticle := articleTokens+chunkTokens > articleBudget
		overHard := false
		chunkHardTokens := 0
		if hard.enabled {
			chunkHardTokens = estimateContextConservativeTokens(entry.item, maxIndex)
			overHard = hardEstimatedTokens+chunkHardTokens+hardReserved > hard.maxTokens
		}
		if (overPrompt || overArticle || overHard) && len(selectedArticle) > 0 {
			// Stop at the first overflow so lower-scoring shorter chunks cannot
			// leapfrog higher-scoring chunks that did not fit.
			break
		}
		estimatedTokens += chunkTokens
		hardEstimatedTokens += chunkHardTokens
		articleTokens += chunkTokens
		selectedArticle = append(selectedArticle, entry)
	}

	// Restore reading order for the prompt; tie-break by original slice index
	// when ChunkOrdinal is zero across mock fixtures.
	sort.Slice(selectedArticle, func(i, j int) bool {
		if selectedArticle[i].item.ChunkOrdinal != selectedArticle[j].item.ChunkOrdinal {
			return selectedArticle[i].item.ChunkOrdinal < selectedArticle[j].item.ChunkOrdinal
		}
		return selectedArticle[i].origIdx < selectedArticle[j].origIdx
	})

	limited := make([]ContextItem, 0, len(selectedArticle)+len(generalItems))
	for _, entry := range selectedArticle {
		limited = append(limited, entry.item)
	}

	for _, entry := range generalItems {
		chunkTokens := estimateContextTokens(entry.item)
		overPrompt := estimatedTokens+chunkTokens > maxPromptTokens
		overHard := false
		chunkHardTokens := 0
		if hard.enabled {
			chunkHardTokens = estimateContextConservativeTokens(entry.item, maxIndex)
			overHard = hardEstimatedTokens+chunkHardTokens > hard.maxTokens
		}
		if (overPrompt || overHard) && len(limited) > 0 {
			break
		}
		estimatedTokens += chunkTokens
		hardEstimatedTokens += chunkHardTokens
		limited = append(limited, entry.item)
	}

	var articleTruncated bool
	if len(articleItems) > 0 {
		articleTruncated = len(selectedArticle) < len(articleItems)
	} else {
		articleTruncated = len(limited) < len(contexts)
	}
	return limited, estimatedTokens, articleTruncated
}

// mergeContexts combines article-scoped chunks with supplementary global retrieval
// results. Article chunks stay primary and come first so global hits cannot crowd
// them out; deduplicated global hits are appended after, capped at
// maxGeneralSupplementHits.
func mergeContexts(article, general *RetrieveContextOutput) *RetrieveContextOutput {
	generalCap := min(len(general.Contexts), maxGeneralSupplementHits)
	seen := make(map[string]bool, len(article.Contexts)+generalCap)
	merged := make([]ContextItem, 0, len(article.Contexts)+generalCap)

	for _, ctx := range article.Contexts {
		key := dedupeKey(ctx)
		if !seen[key] {
			seen[key] = true
			merged = append(merged, ctx)
		}
	}

	generalAdded := 0
	for _, ctx := range general.Contexts {
		if generalAdded >= maxGeneralSupplementHits {
			break
		}
		key := dedupeKey(ctx)
		if !seen[key] {
			seen[key] = true
			merged = append(merged, ctx)
			generalAdded++
		}
	}

	result := *article
	result.Contexts = merged
	return &result
}

func dedupeKey(ctx ContextItem) string {
	text := ctx.ChunkText
	if len(text) > 80 {
		text = text[:80]
	}
	return ctx.URL + "|" + text
}
