package rag_http

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"rag-orchestrator/internal/adapter/rag_http/openapi"
	"rag-orchestrator/internal/domain"
	"rag-orchestrator/internal/domain/authcontext"
	"rag-orchestrator/internal/usecase"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/labstack/echo/v5"
)

// EmbedderFactory creates a VectorEncoder from a URL.
type EmbedderFactory func(url string, model string, timeout int) domain.VectorEncoder

// IndexUsecaseFactory creates an IndexArticleUsecase with a given encoder.
type IndexUsecaseFactory func(encoder domain.VectorEncoder) usecase.IndexArticleUsecase

type Handler struct {
	retrieveUsecase            usecase.RetrieveContextUsecase
	answerUsecase              usecase.AnswerWithRAGUsecase
	indexUsecase               usecase.IndexArticleUsecase
	jobRepo                    domain.RagJobRepository
	morningLetterUsecase       usecase.MorningLetterUsecase
	candidateSimilarityUsecase usecase.CandidateSimilarityUsecase
	logger                     *slog.Logger

	// For hyper-boost support
	embedderFactory     EmbedderFactory
	indexUsecaseFactory IndexUsecaseFactory
	embeddingModel      string
	embedderTimeout     int

	// allowedEmbedderOverrideOrigins is the static allowlist (normalized
	// "scheme://host[:port]" strings) X-Embedder-URL is checked against.
	// nil/empty means the override is effectively disabled even if the
	// factories are set — see isAllowedEmbedderOverride.
	allowedEmbedderOverrideOrigins map[string]struct{}
}

const (
	maxRequestBodyBytes = 1 << 20 // 1 MiB
	maxQueryRunes       = 4000
	minMaxChunks        = 1
	maxMaxChunks        = 50
)

func bindBoundedJSON(ctx *echo.Context, dst any) error {
	req := ctx.Request()
	if req != nil && req.Body != nil {
		req.Body = http.MaxBytesReader(ctx.Response(), req.Body, maxRequestBodyBytes)
	}
	return ctx.Bind(dst)
}

func clampQueryRunes(q string) string {
	runes := []rune(q)
	if len(runes) > maxQueryRunes {
		return string(runes[:maxQueryRunes])
	}
	return q
}

func clampMaxChunks(n int) int {
	if n < minMaxChunks {
		return minMaxChunks
	}
	if n > maxMaxChunks {
		return maxMaxChunks
	}
	return n
}

func mapAnswerRequestToInput(req openapi.AnswerRequest) usecase.AnswerWithRAGInput {
	input := usecase.AnswerWithRAGInput{
		Query: clampQueryRunes(req.Query),
	}
	if req.CandidateArticleIds != nil {
		input.CandidateArticleIDs = *req.CandidateArticleIds
	}
	if req.Locale != nil {
		input.Locale = *req.Locale
	}
	if req.UserId != nil {
		input.UserID = *req.UserId
	}
	if req.MaxChunks != nil {
		input.MaxChunks = clampMaxChunks(int(*req.MaxChunks))
	}
	if req.MaxTokens != nil {
		input.MaxTokens = int(*req.MaxTokens)
	}
	return input
}

// HandlerOption configures the Handler.
type HandlerOption func(*Handler)

// WithCandidateSimilarity wires the candidate-set similarity usecase.
func WithCandidateSimilarity(uc usecase.CandidateSimilarityUsecase) HandlerOption {
	return func(h *Handler) {
		h.candidateSimilarityUsecase = uc
	}
}

// WithEmbedderOverride enables X-Embedder-URL header support for hyper-boost.
// allowedOrigins is the static allowlist (config.EmbedderConfig.AllowedOverrideOrigins)
// of "scheme://host[:port]" origins the header may point at — anything else
// is rejected outright rather than silently falling back to the default
// embedder, since a silent fallback would hide that the SSRF guard fired.
func WithEmbedderOverride(
	embedderFactory EmbedderFactory,
	indexUsecaseFactory IndexUsecaseFactory,
	embeddingModel string,
	embedderTimeout int,
	allowedOrigins []string,
) HandlerOption {
	return func(h *Handler) {
		h.embedderFactory = embedderFactory
		h.indexUsecaseFactory = indexUsecaseFactory
		h.embeddingModel = embeddingModel
		h.embedderTimeout = embedderTimeout
		h.allowedEmbedderOverrideOrigins = normalizedOriginSet(allowedOrigins)
	}
}

// normalizeOrigin parses raw and returns its lowercased "scheme://host[:port]"
// origin. Only http/https with a non-empty host are accepted — anything else
// (unparsable, missing scheme, javascript:, file:, etc.) is rejected. This is
// the exact-match primitive .claude/rules/security-boundaries.md requires for
// destination allowlists: no substring/prefix matching, so
// "http://backfill-hyperboost.evil.com:11434" cannot pass as
// "http://backfill-hyperboost:11434".
func normalizeOrigin(raw string) (string, bool) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" {
		return "", false
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return "", false
	}
	return scheme + "://" + strings.ToLower(u.Host), true
}

func normalizedOriginSet(origins []string) map[string]struct{} {
	set := make(map[string]struct{}, len(origins))
	for _, o := range origins {
		if norm, ok := normalizeOrigin(o); ok {
			set[norm] = struct{}{}
		}
	}
	return set
}

// isAllowedEmbedderOverride reports whether raw's origin is in the static
// allowlist. An empty allowlist (override feature configured with no
// entries) rejects everything — there is no "allow all" escape hatch.
func (h *Handler) isAllowedEmbedderOverride(raw string) bool {
	origin, ok := normalizeOrigin(raw)
	if !ok {
		return false
	}
	_, allowed := h.allowedEmbedderOverrideOrigins[origin]
	return allowed
}

func wrapAuthContext(ctx *echo.Context) context.Context {
	reqCtx := ctx.Request().Context()
	if token := ctx.Request().Header.Get("X-Alt-Backend-Token"); token != "" {
		return authcontext.WithJWT(reqCtx, token)
	}
	return reqCtx
}

func NewHandler(
	retrieveUsecase usecase.RetrieveContextUsecase,
	answerUsecase usecase.AnswerWithRAGUsecase,
	indexUsecase usecase.IndexArticleUsecase,
	jobRepo domain.RagJobRepository,
	morningLetterUsecase usecase.MorningLetterUsecase,
	logger *slog.Logger,
	opts ...HandlerOption,
) *Handler {
	if logger == nil {
		logger = slog.Default()
	}
	h := &Handler{
		retrieveUsecase:      retrieveUsecase,
		answerUsecase:        answerUsecase,
		indexUsecase:         indexUsecase,
		jobRepo:              jobRepo,
		morningLetterUsecase: morningLetterUsecase,
		logger:               logger,
	}
	for _, opt := range opts {
		opt(h)
	}
	return h
}

// Ensure Handler implements ServerInterface
var _ openapi.ServerInterface = (*Handler)(nil)

// Delete or tombstone an article from the index
// (POST /internal/rag/index/delete)
func (h *Handler) DeleteIndex(ctx *echo.Context) error {
	return ctx.JSON(http.StatusNotImplemented, map[string]string{"status": "not implemented"})
}

const upsertTimeout = 90 * time.Second

const (
	ConflictCodeOwnerConflict = "owner_conflict"
	ConflictCodeDuplicateKey  = "duplicate_key"
)

// Upsert an article to the RAG index
// (POST /internal/rag/index/upsert)
func (h *Handler) UpsertIndex(ctx *echo.Context) error {
	var req openapi.UpsertIndexRequest
	if err := bindBoundedJSON(ctx, &req); err != nil {
		return ctx.JSON(http.StatusBadRequest, map[string]string{"error": "invalid request"})
	}

	// rag_documents.article_id is text NOT NULL UNIQUE, so an empty string
	// is a legal value the DB will happily accept and dedupe every blank
	// caller onto — silently collapsing unrelated articles onto one
	// document row instead of failing loudly.
	if strings.TrimSpace(req.ArticleId) == "" {
		return ctx.JSON(http.StatusBadRequest, map[string]string{"error": "article_id is required"})
	}
	trimmedUserID := strings.TrimSpace(req.UserId)
	if trimmedUserID == "" {
		return ctx.JSON(http.StatusBadRequest, map[string]string{"error": "user_id is required"})
	}
	parsedUserID, err := uuid.Parse(trimmedUserID)
	if err != nil || parsedUserID == uuid.Nil {
		return ctx.JSON(http.StatusBadRequest, map[string]string{"error": "invalid user_id"})
	}
	req.UserId = parsedUserID.String()

	// Server-side timeout decoupled from caller's context
	timeoutCtx, cancel := context.WithTimeout(wrapAuthContext(ctx), upsertTimeout)
	defer cancel()

	// Check for embedder override (hyper-boost). X-Embedder-URL is
	// caller-controlled input, not a trusted internal detail — an
	// unallowlisted value rejects the whole request instead of silently
	// falling back to the default embedder (that fallback would look
	// identical to a successful override to the caller, hiding the SSRF
	// guard firing).
	indexUsecase := h.indexUsecase
	if embedderURL := ctx.Request().Header.Get("X-Embedder-URL"); embedderURL != "" && h.embedderFactory != nil && h.indexUsecaseFactory != nil {
		if !h.isAllowedEmbedderOverride(embedderURL) {
			return ctx.JSON(http.StatusBadRequest, map[string]string{"error": "X-Embedder-URL origin not allowed"})
		}
		encoder := h.embedderFactory(embedderURL, h.embeddingModel, h.embedderTimeout)
		indexUsecase = h.indexUsecaseFactory(encoder)
	}

	// Index the article with all required fields from the request
	outcome, err := indexUsecase.Upsert(
		timeoutCtx,
		req.ArticleId,
		req.UserId,
		req.Title,
		req.Url, // URL is a required field per OpenAPI spec
		req.Body,
		req.UpdatedAt,
	)
	if err != nil {
		h.logger.Error("failed to upsert index", "error", err)
		if errors.Is(err, usecase.ErrBlankArticleID) {
			return ctx.JSON(http.StatusBadRequest, map[string]string{"error": "article_id is required"})
		}
		if errors.Is(err, usecase.ErrBlankUserID) {
			return ctx.JSON(http.StatusBadRequest, map[string]string{"error": "user_id is required"})
		}
		if errors.Is(err, usecase.ErrInvalidUserID) {
			return ctx.JSON(http.StatusBadRequest, map[string]string{"error": "invalid user_id"})
		}
		if errors.Is(err, usecase.ErrOwnerConflict) {
			return ctx.JSON(http.StatusConflict, map[string]string{
				"code":  ConflictCodeOwnerConflict,
				"error": "document owned by another user",
			})
		}
		if isDuplicateKeyError(err) {
			return ctx.JSON(http.StatusConflict, map[string]string{
				"code":  ConflictCodeDuplicateKey,
				"error": "duplicate key conflict",
			})
		}
		return ctx.JSON(http.StatusInternalServerError, map[string]string{"error": "failed to index article"})
	}

	return ctx.JSON(http.StatusOK, map[string]string{"status": string(outcome)})
}

// BackfillDocumentOwners sets user_id for documents where user_id is currently NULL.
// (POST /v1/documents/owners)
func (h *Handler) BackfillDocumentOwners(ctx *echo.Context) error {
	var req openapi.OwnerBackfillRequest
	if err := bindBoundedJSON(ctx, &req); err != nil {
		return ctx.JSON(http.StatusBadRequest, map[string]string{"error": "invalid request"})
	}

	items := make([]usecase.OwnerBackfillItem, len(req.Items))
	for i, item := range req.Items {
		items[i] = usecase.OwnerBackfillItem{
			ArticleID: item.ArticleId,
			UserID:    item.UserId,
		}
	}

	result, err := h.indexUsecase.BackfillOwners(wrapAuthContext(ctx), items)
	if err != nil {
		h.logger.Error("failed to backfill document owners", "error", err)
		if errors.Is(err, usecase.ErrBlankArticleID) || errors.Is(err, usecase.ErrBlankUserID) || errors.Is(err, usecase.ErrInvalidUserID) {
			return ctx.JSON(http.StatusBadRequest, map[string]string{"error": err.Error()})
		}
		return ctx.JSON(http.StatusInternalServerError, map[string]string{"error": "failed to backfill document owners"})
	}

	return ctx.JSON(http.StatusOK, openapi.OwnerBackfillResponse{
		Updated:    result.Updated,
		AlreadySet: result.AlreadySet,
		NotFound:   result.NotFound,
	})
}

func isDuplicateKeyError(err error) bool {
	msg := err.Error()
	return strings.Contains(msg, "duplicate key") || strings.Contains(msg, "Unique constraint")
}

// Answer a query using RAG (with LLM generation)
// (POST /v1/rag/answer)
func (h *Handler) AnswerWithRAG(ctx *echo.Context) error {
	var req openapi.AnswerRequest
	if err := bindBoundedJSON(ctx, &req); err != nil {
		return ctx.JSON(http.StatusBadRequest, map[string]string{"error": "invalid request"})
	}

	if req.Query == "" {
		return ctx.JSON(http.StatusBadRequest, map[string]string{"error": "query is required"})
	}

	input := mapAnswerRequestToInput(req)
	if input.UserID == "" {
		input.UserID = ctx.Request().Header.Get("X-Alt-User-Id")
	}
	if strings.TrimSpace(input.UserID) == "" {
		return ctx.JSON(http.StatusBadRequest, map[string]string{"error": "user_id is required"})
	}
	if _, err := uuid.Parse(strings.TrimSpace(input.UserID)); err != nil {
		return ctx.JSON(http.StatusBadRequest, map[string]string{"error": "invalid user_id"})
	}

	output, err := h.answerUsecase.Execute(wrapAuthContext(ctx), input)
	if err != nil {
		h.logger.Error("failed to answer with RAG", "error", err)
		if errors.Is(err, usecase.ErrEmptyUserID) || errors.Is(err, usecase.ErrInvalidUserID) {
			return ctx.JSON(http.StatusBadRequest, map[string]string{"error": err.Error()})
		}
		return ctx.JSON(http.StatusInternalServerError, map[string]string{"error": "failed to generate answer"})
	}

	contexts := make([]openapi.Context, 0, len(output.Contexts))
	for _, c := range output.Contexts {
		chunkText := c.ChunkText
		url := c.URL
		title := c.Title
		score := float32(c.Score)
		docVer := int64(c.DocumentVersion)
		chunkID := c.ChunkID.String()

		var pubAt *time.Time
		if c.PublishedAt != "" {
			if parsed, perr := time.Parse(time.RFC3339, c.PublishedAt); perr == nil {
				pubAt = &parsed
			}
		}

		contexts = append(contexts, openapi.Context{
			ChunkText:       &chunkText,
			Url:             &url,
			Title:           &title,
			PublishedAt:     pubAt,
			Score:           &score,
			DocumentVersion: &docVer,
			ChunkId:         &chunkID,
		})
	}

	citations := make([]openapi.AnswerCitation, 0, len(output.Citations))
	for _, cite := range output.Citations {
		chunkID := cite.ChunkID
		chunkText := cite.ChunkText
		url := cite.URL
		title := cite.Title
		score := float32(cite.Score)
		docVer := int64(cite.DocumentVersion)

		citations = append(citations, openapi.AnswerCitation{
			ChunkId:         &chunkID,
			ChunkText:       &chunkText,
			Url:             &url,
			Title:           &title,
			Score:           &score,
			DocumentVersion: &docVer,
		})
	}

	var answerPtr *string
	if !output.Fallback && output.Answer != "" {
		answerPtr = &output.Answer
	}

	fallback := output.Fallback
	var reasonPtr *string
	if output.Reason != "" {
		reasonPtr = &output.Reason
	}
	debug := openapi.AnswerDebug{
		RetrievalSetId:   &output.Debug.RetrievalSetID,
		PromptVersion:    &output.Debug.PromptVersion,
		StrategyUsed:     &output.Debug.StrategyUsed,
		IntentType:       ptrIfNotEmpty(output.Debug.IntentType),
		SubIntentType:    ptrIfNotEmpty(output.Debug.SubIntentType),
		RetrievalQuality: ptrIfNotEmpty(output.Debug.RetrievalQuality),
		RetryCount:       &output.Debug.RetryCount,
		ToolsUsed:        ptrSliceIfNotEmpty(output.Debug.ToolsUsed),
		QualityFlags:     ptrSliceIfNotEmpty(output.Debug.QualityFlags),
	}

	var citationsPtr *[]openapi.AnswerCitation
	if len(citations) > 0 {
		citationsPtr = &citations
	}

	return ctx.JSON(http.StatusOK, openapi.AnswerResponse{
		Answer:    answerPtr,
		Contexts:  &contexts,
		Citations: citationsPtr,
		Fallback:  &fallback,
		Reason:    reasonPtr,
		Debug:     &debug,
	})
}

// AnswerWithRAGStream streams a RAG answer using Server-Sent Events.
// (POST /v1/rag/answer/stream)
func (h *Handler) AnswerWithRAGStream(ctx *echo.Context) error {
	var req openapi.AnswerRequest
	if err := bindBoundedJSON(ctx, &req); err != nil {
		return ctx.JSON(http.StatusBadRequest, map[string]string{"error": "invalid request"})
	}

	if req.Query == "" {
		return ctx.JSON(http.StatusBadRequest, map[string]string{"error": "query is required"})
	}

	input := mapAnswerRequestToInput(req)
	if input.UserID == "" {
		input.UserID = ctx.Request().Header.Get("X-Alt-User-Id")
	}
	if strings.TrimSpace(input.UserID) == "" {
		return ctx.JSON(http.StatusBadRequest, map[string]string{"error": "user_id is required"})
	}
	if _, err := uuid.Parse(strings.TrimSpace(input.UserID)); err != nil {
		return ctx.JSON(http.StatusBadRequest, map[string]string{"error": "invalid user_id"})
	}
	events := h.answerUsecase.Stream(wrapAuthContext(ctx), input)

	res := ctx.Response()
	res.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
	res.Header().Set("Cache-Control", "no-cache, no-transform")
	res.Header().Set("Connection", "keep-alive")

	flusher, ok := res.(http.Flusher)
	if !ok {
		return ctx.JSON(http.StatusInternalServerError, map[string]string{"error": "streaming not supported"})
	}
	flusher.Flush()

	ticker := time.NewTicker(10 * time.Second)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Request().Context().Done():
			return nil
		case event, ok := <-events:
			if !ok {
				return nil
			}
			if err := writeSSE(res, event.Kind, event.Payload); err != nil {
				return err
			}
			flusher.Flush()
			if event.Kind == usecase.StreamEventKindDone || event.Kind == usecase.StreamEventKindFallback {
				return nil
			}
		case <-ticker.C:
			if _, err := io.WriteString(res, ":\n\n"); err != nil {
				return err
			}
			flusher.Flush()
		}
	}
}

// backfillRequest is the typed shape of a POST /internal/rag/backfill body.
// article_id must be a valid UUID — it flows unvalidated into the job
// payload otherwise, and downstream processBackfillArticle only checks it
// type-asserts to string, not that it is a real article id.
type backfillRequest struct {
	ArticleID string `json:"article_id"`
	UserID    string `json:"user_id"`
	Title     string `json:"title"`
	Body      string `json:"body"`
	URL       string `json:"url"`
	// UpdatedAt is when the text was saved. A job without it can index an article, but not replace its text.
	UpdatedAt *time.Time `json:"updated_at"`
}

// Backfill enqueues an article for indexing
// (POST /internal/rag/backfill)
func (h *Handler) Backfill(ctx *echo.Context) error {
	var req backfillRequest
	if err := bindBoundedJSON(ctx, &req); err != nil {
		return ctx.JSON(http.StatusBadRequest, map[string]string{"error": "invalid request"})
	}

	// Validate required fields
	if req.ArticleID == "" {
		return ctx.JSON(http.StatusBadRequest, map[string]string{"error": "missing article_id"})
	}
	if _, err := uuid.Parse(req.ArticleID); err != nil {
		return ctx.JSON(http.StatusBadRequest, map[string]string{"error": "invalid article_id"})
	}
	userID := req.UserID
	if userID == "" {
		userID = ctx.Request().Header.Get("X-Alt-User-Id")
	}
	trimmedUserID := strings.TrimSpace(userID)
	if trimmedUserID == "" {
		return ctx.JSON(http.StatusBadRequest, map[string]string{"error": "missing user_id"})
	}
	parsedUID, err := uuid.Parse(trimmedUserID)
	if err != nil || parsedUID == uuid.Nil {
		return ctx.JSON(http.StatusBadRequest, map[string]string{"error": "invalid user_id"})
	}
	if req.Title == "" {
		return ctx.JSON(http.StatusBadRequest, map[string]string{"error": "missing title"})
	}
	if req.Body == "" {
		return ctx.JSON(http.StatusBadRequest, map[string]string{"error": "missing body"})
	}

	payload := map[string]interface{}{
		"article_id": req.ArticleID,
		"user_id":    parsedUID.String(),
		"title":      req.Title,
		"body":       req.Body,
	}
	if req.URL != "" {
		payload["url"] = req.URL
	}
	if req.UpdatedAt != nil {
		payload["updated_at"] = req.UpdatedAt.Format(time.RFC3339Nano)
	}

	job := &domain.RagJob{
		ID:        uuid.New(),
		JobType:   "backfill_article",
		Payload:   payload,
		Status:    "new",
		CreatedAt: time.Now(),
		UpdatedAt: time.Now(),
	}

	if err := h.jobRepo.Enqueue(wrapAuthContext(ctx), job); err != nil {
		h.logger.Error("failed to enqueue backfill job", "error", err)
		return ctx.JSON(http.StatusInternalServerError, map[string]string{"error": "failed to enqueue job"})
	}

	return ctx.JSON(http.StatusAccepted, map[string]string{"job_id": job.ID.String(), "status": "queued"})
}

// Retrieve context for a query (Retrieve-Only)
// (POST /v1/rag/retrieve)
func (h *Handler) RetrieveContext(ctx *echo.Context) error {
	var req openapi.RetrieveRequest
	if err := bindBoundedJSON(ctx, &req); err != nil {
		return ctx.JSON(http.StatusBadRequest, map[string]string{"error": "invalid request"})
	}

	if strings.TrimSpace(req.Query) == "" {
		return ctx.JSON(http.StatusBadRequest, map[string]string{"error": "query is required"})
	}

	userID := req.UserId
	if userID == "" {
		userID = ctx.Request().Header.Get("X-Alt-User-Id")
	}
	if strings.TrimSpace(userID) == "" {
		return ctx.JSON(http.StatusBadRequest, map[string]string{"error": "user_id is required"})
	}
	if _, err := uuid.Parse(strings.TrimSpace(userID)); err != nil {
		return ctx.JSON(http.StatusBadRequest, map[string]string{"error": "invalid user_id"})
	}

	input := usecase.RetrieveContextInput{
		Query:  clampQueryRunes(req.Query),
		UserID: userID,
	}
	if req.CandidateArticleIds != nil {
		input.CandidateArticleIDs = *req.CandidateArticleIds
	}

	output, err := h.retrieveUsecase.Execute(wrapAuthContext(ctx), input)
	if err != nil {
		h.logger.Error("failed to retrieve context", "error", err)
		if errors.Is(err, usecase.ErrEmptyUserID) || errors.Is(err, usecase.ErrInvalidUserID) {
			return ctx.JSON(http.StatusBadRequest, map[string]string{"error": err.Error()})
		}
		return ctx.JSON(http.StatusInternalServerError, map[string]string{"error": "failed to retrieve context"})
	}

	contexts := make([]openapi.Context, 0)
	if output != nil {
		for _, c := range output.Contexts {
			score := float32(c.Score)
			docVer := int64(c.DocumentVersion)

			var pubAt *time.Time
			if c.PublishedAt != "" {
				if t, err := time.Parse(time.RFC3339, c.PublishedAt); err == nil {
					pubAt = &t
				}
			}

			var chunkID *string
			if c.ChunkID != uuid.Nil {
				str := c.ChunkID.String()
				chunkID = &str
			}

			contexts = append(contexts, openapi.Context{
				ChunkId:         chunkID,
				ChunkText:       &c.ChunkText,
				Url:             &c.URL,
				Title:           &c.Title,
				PublishedAt:     pubAt,
				Score:           &score,
				DocumentVersion: &docVer,
			})
		}
	}

	return ctx.JSON(http.StatusOK, openapi.RetrieveResponse{
		Contexts: &contexts,
	})
}

func writeSSE(w io.Writer, kind usecase.StreamEventKind, payload interface{}) error {
	if _, err := fmt.Fprintf(w, "event: %s\n", kind); err != nil {
		return err
	}

	var data string
	switch v := payload.(type) {
	case nil:
		data = ""
	case string:
		data = v
	case []byte:
		data = string(v)
	default:
		bytes, err := json.Marshal(v)
		if err != nil {
			return err
		}
		data = string(bytes)
	}

	for _, line := range strings.Split(data, "\n") {
		if _, err := fmt.Fprintf(w, "data: %s\n", line); err != nil {
			return err
		}
	}

	if _, err := io.WriteString(w, "\n"); err != nil {
		return err
	}

	return nil
}

// MorningLetterRequest defines the request for morning letter
type MorningLetterRequest struct {
	Query       string `json:"query"`
	UserId      string `json:"user_id,omitempty"`
	WithinHours *int   `json:"within_hours,omitempty"`
	TopicLimit  *int   `json:"topic_limit,omitempty"`
	Locale      string `json:"locale,omitempty"`
}

// MorningLetterResponse defines the response for morning letter
type MorningLetterResponse struct {
	Topics          []TopicSummary     `json:"topics"`
	TimeWindow      TimeWindowResponse `json:"time_window"`
	ArticlesScanned int                `json:"articles_scanned"`
	GenerationInfo  GenerationInfo     `json:"generation_info"`
}

// TopicSummary represents a summarized topic
type TopicSummary struct {
	Topic       string       `json:"topic"`
	Headline    string       `json:"headline"`
	Summary     string       `json:"summary"`
	Importance  float32      `json:"importance"`
	ArticleRefs []ArticleRef `json:"article_refs"`
	Keywords    []string     `json:"keywords"`
}

// ArticleRef is a lightweight reference to a source article
type ArticleRef struct {
	ID          string    `json:"id"`
	Title       string    `json:"title"`
	URL         string    `json:"url"`
	PublishedAt time.Time `json:"published_at,omitzero"`
}

// TimeWindowResponse represents the time range in the response
type TimeWindowResponse struct {
	Since time.Time `json:"since"`
	Until time.Time `json:"until"`
}

// GenerationInfo contains info about the LLM generation
type GenerationInfo struct {
	Model    string `json:"model"`
	Fallback bool   `json:"fallback"`
}

// MorningLetter extracts important topics from recent articles
// (POST /v1/rag/morning-letter)
func (h *Handler) MorningLetter(ctx *echo.Context) error {
	var req MorningLetterRequest
	if err := bindBoundedJSON(ctx, &req); err != nil {
		return ctx.JSON(http.StatusBadRequest, map[string]string{"error": "invalid request"})
	}

	if req.Query == "" {
		return ctx.JSON(http.StatusBadRequest, map[string]string{"error": "query is required"})
	}

	userID := req.UserId
	if userID == "" {
		userID = ctx.Request().Header.Get("X-Alt-User-Id")
	}
	if strings.TrimSpace(userID) == "" {
		return ctx.JSON(http.StatusBadRequest, map[string]string{"error": "user_id is required"})
	}
	if _, err := uuid.Parse(strings.TrimSpace(userID)); err != nil {
		return ctx.JSON(http.StatusBadRequest, map[string]string{"error": "invalid user_id"})
	}

	input := usecase.MorningLetterInput{
		Query:  clampQueryRunes(req.Query),
		UserID: userID,
		Locale: req.Locale,
	}
	if req.WithinHours != nil {
		input.WithinHours = *req.WithinHours
	}
	if req.TopicLimit != nil {
		input.TopicLimit = *req.TopicLimit
	}

	output, err := h.morningLetterUsecase.Execute(wrapAuthContext(ctx), input)
	if err != nil {
		h.logger.Error("failed to generate morning letter", "error", err)
		if errors.Is(err, usecase.ErrEmptyUserID) || errors.Is(err, usecase.ErrInvalidUserID) {
			return ctx.JSON(http.StatusBadRequest, map[string]string{"error": err.Error()})
		}
		return ctx.JSON(http.StatusInternalServerError, map[string]string{"error": "failed to generate morning letter"})
	}

	// Map domain types to response types
	topics := make([]TopicSummary, len(output.Topics))
	for i, t := range output.Topics {
		refs := make([]ArticleRef, len(t.ArticleRefs))
		for j, r := range t.ArticleRefs {
			refs[j] = ArticleRef{
				ID:          r.ID.String(),
				Title:       r.Title,
				URL:         r.URL,
				PublishedAt: r.PublishedAt,
			}
		}
		topics[i] = TopicSummary{
			Topic:       t.Topic,
			Headline:    t.Headline,
			Summary:     t.Summary,
			Importance:  t.Importance,
			ArticleRefs: refs,
			Keywords:    t.Keywords,
		}
	}

	return ctx.JSON(http.StatusOK, MorningLetterResponse{
		Topics: topics,
		TimeWindow: TimeWindowResponse{
			Since: output.TimeWindow.Since,
			Until: output.TimeWindow.Until,
		},
		ArticlesScanned: output.ArticlesScanned,
		GenerationInfo: GenerationInfo{
			Model:    output.GenerationInfo.Model,
			Fallback: output.GenerationInfo.Fallback,
		},
	})
}

func ptrIfNotEmpty(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func ptrSliceIfNotEmpty(s []string) *[]string {
	if len(s) == 0 {
		return nil
	}
	return &s
}

// CandidateSimilarityRequest is the JSON body for POST /internal/rag/candidate-similarity.
type CandidateSimilarityRequest struct {
	SeedArticleID       string   `json:"seed_article_id"`
	CandidateArticleIDs []string `json:"candidate_article_ids"`
	Representation      string   `json:"representation"`
	UserID              string   `json:"user_id,omitempty"`
}

// CandidateSimilarityItem is a single scored candidate article.
type CandidateSimilarityItem struct {
	ArticleID  string  `json:"article_id"`
	Similarity float64 `json:"similarity"`
}

// CandidateSimilarityResponse is the JSON response for POST /internal/rag/candidate-similarity.
type CandidateSimilarityResponse struct {
	SeedIndexed                bool                      `json:"seed_indexed"`
	CandidatesWithoutEmbedding int                       `json:"candidates_without_embedding"`
	Results                    []CandidateSimilarityItem `json:"results"`
}

// CandidateSimilarity computes similarity between a seed article and a caller-provided
// candidate article set under a chosen embedding representation.
// (POST /internal/rag/candidate-similarity)
func (h *Handler) CandidateSimilarity(ctx *echo.Context) error {
	if h.candidateSimilarityUsecase == nil {
		panic("rag_http: candidateSimilarityUsecase is not wired")
	}

	var req CandidateSimilarityRequest
	if err := bindBoundedJSON(ctx, &req); err != nil {
		return ctx.JSON(http.StatusBadRequest, map[string]string{"error": "invalid request"})
	}

	userID := strings.TrimSpace(req.UserID)
	if userID == "" {
		userID = strings.TrimSpace(ctx.Request().Header.Get("X-Alt-User-Id"))
	}
	if userID == "" {
		return ctx.JSON(http.StatusBadRequest, map[string]string{"error": "user_id is required"})
	}
	parsedUserID, err := uuid.Parse(userID)
	if err != nil || parsedUserID == uuid.Nil {
		return ctx.JSON(http.StatusBadRequest, map[string]string{"error": "invalid user_id"})
	}

	if strings.TrimSpace(req.SeedArticleID) == "" {
		return ctx.JSON(http.StatusBadRequest, map[string]string{"error": "seed_article_id is required"})
	}
	if _, ok := domain.ParseSimilarityRepresentation(req.Representation); !ok {
		return ctx.JSON(http.StatusBadRequest, map[string]string{"error": "invalid representation"})
	}

	output, err := h.candidateSimilarityUsecase.Execute(wrapAuthContext(ctx), usecase.CandidateSimilarityInput{
		UserID:              parsedUserID.String(),
		SeedArticleID:       req.SeedArticleID,
		CandidateArticleIDs: req.CandidateArticleIDs,
		Representation:      req.Representation,
	})
	if err != nil {
		if errors.Is(err, usecase.ErrEmptyUserID) ||
			errors.Is(err, usecase.ErrInvalidUserID) ||
			errors.Is(err, usecase.ErrBlankSeedArticleID) ||
			errors.Is(err, usecase.ErrInvalidRepresentation) ||
			errors.Is(err, usecase.ErrTooManyCandidates) {
			return ctx.JSON(http.StatusBadRequest, map[string]string{"error": err.Error()})
		}
		h.logger.Error("failed to compute candidate similarity", "error", err)
		return ctx.JSON(http.StatusInternalServerError, map[string]string{"error": "failed to compute candidate similarity"})
	}

	items := make([]CandidateSimilarityItem, 0, len(output.Results))
	for _, r := range output.Results {
		items = append(items, CandidateSimilarityItem{
			ArticleID:  r.ArticleID,
			Similarity: r.Similarity,
		})
	}

	return ctx.JSON(http.StatusOK, CandidateSimilarityResponse{
		SeedIndexed:                output.SeedIndexed,
		CandidatesWithoutEmbedding: output.CandidatesWithoutEmbedding,
		Results:                    items,
	})
}
