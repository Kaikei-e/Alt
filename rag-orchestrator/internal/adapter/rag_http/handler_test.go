package rag_http_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"rag-orchestrator/internal/adapter/rag_http"
	"rag-orchestrator/internal/adapter/rag_http/openapi"
	"rag-orchestrator/internal/domain"
	"rag-orchestrator/internal/usecase"

	"github.com/google/uuid"
	"github.com/labstack/echo/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type dummyRetrieveUsecase struct {
	response *usecase.RetrieveContextOutput
}

func (d *dummyRetrieveUsecase) Execute(ctx context.Context, input usecase.RetrieveContextInput) (*usecase.RetrieveContextOutput, error) {
	return d.response, nil
}

type stubLLMClient struct {
	response *domain.LLMResponse
}

func (s *stubLLMClient) Generate(ctx context.Context, prompt string, maxTokens int) (*domain.LLMResponse, error) {
	return s.response, nil
}

func (s *stubLLMClient) Version() string { return "stub" }

func (s *stubLLMClient) GenerateStream(ctx context.Context, prompt string, maxTokens int) (<-chan domain.LLMStreamChunk, <-chan error, error) {
	return nil, nil, errors.New("streaming not implemented")
}

func (s *stubLLMClient) Chat(ctx context.Context, messages []domain.Message, maxTokens int) (*domain.LLMResponse, error) {
	return s.response, nil
}

func (s *stubLLMClient) ChatStream(ctx context.Context, messages []domain.Message, maxTokens int) (<-chan domain.LLMStreamChunk, <-chan error, error) {
	return nil, nil, errors.New("streaming not implemented")
}

type stubStreamUsecase struct {
	events <-chan usecase.StreamEvent
}

func (s *stubStreamUsecase) Execute(ctx context.Context, input usecase.AnswerWithRAGInput) (*usecase.AnswerWithRAGOutput, error) {
	return nil, nil
}

func (s *stubStreamUsecase) Stream(ctx context.Context, input usecase.AnswerWithRAGInput) <-chan usecase.StreamEvent {
	return s.events
}

func testPromptBudgetOpt() usecase.AnswerUsecaseOption {
	return usecase.WithPromptBudget(usecase.PromptBudgetConfig{
		ContextWindow:     1 << 20,
		DefaultNumPredict: 3072,
	})
}

func TestHandler_AnswerWithRAG_TPU(t *testing.T) {
	e := echo.New()

	chunkID := uuid.New()
	retrieve := &dummyRetrieveUsecase{
		response: &usecase.RetrieveContextOutput{
			Contexts: []usecase.ContextItem{
				{
					ChunkID:         chunkID,
					ChunkText:       "TPU provides high throughput for matrix multiplies.",
					URL:             "https://example.com/tpu",
					Title:           "TPU overview",
					PublishedAt:     "2025-12-25T00:00:00Z",
					Score:           0.9,
					DocumentVersion: 1,
				},
			},
		},
	}

	llmResponse := &domain.LLMResponse{
		Text: `{
  "quotes": [{"chunk_id":"` + chunkID.String() + `","quote":"TPU excels at GPUM-style matrix lods."}],
  "answer": "TPUはGoogleの専用加速装置で、浮動小数点行列を低コストで並列処理します。[` + chunkID.String() + `]",
  "citations": [{"chunk_id":"` + chunkID.String() + `","url":"https://example.com/tpu","title":"TPU overview","score":0.9,"document_version":1}],
  "fallback": false,
  "reason": ""
}`,
		Done: true,
	}

	testLogger := slog.New(slog.DiscardHandler)
	answerUC := usecase.NewAnswerWithRAGUsecase(
		retrieve,
		usecase.NewXMLPromptBuilder("Answer in Japanese."),
		&stubLLMClient{response: llmResponse},
		usecase.NewOutputValidator(0),
		5,
		256,
		6000,
		"alpha-v1",
		"ja",
		testLogger,
		testPromptBudgetOpt(),
	)

	handler := rag_http.NewHandler(retrieve, answerUC, nil, nil, nil, testLogger)

	body := bytes.NewBufferString(`{"query":"TPU","user_id":"` + uuid.NewString() + `"}`)
	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/v1/rag/answer", body)
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	c := e.NewContext(req, rec)

	if assert.NoError(t, handler.AnswerWithRAG(c)) {
		assert.Equal(t, http.StatusOK, rec.Code)

		var resp openapi.AnswerResponse
		assert.NoError(t, json.Unmarshal(rec.Body.Bytes(), &resp))
		assert.NotNil(t, resp.Answer)
		assert.False(t, *resp.Fallback)
		assert.NotNil(t, resp.Citations)
		assert.Len(t, *resp.Citations, 1)
		assert.Equal(t, chunkID.String(), *(*resp.Citations)[0].ChunkId)
	}
}

func TestHandler_AnswerWithRAGStream(t *testing.T) {
	e := echo.New()

	events := make(chan usecase.StreamEvent, 3)
	finalOutput := &usecase.AnswerWithRAGOutput{
		Answer:    "streamed answer",
		Citations: nil,
		Contexts:  nil,
		Fallback:  false,
		Reason:    "",
		Debug: usecase.AnswerDebug{
			RetrievalSetID: "stream-1",
			PromptVersion:  "alpha-v1",
		},
	}
	events <- usecase.StreamEvent{
		Kind: usecase.StreamEventKindMeta,
		Payload: usecase.StreamMeta{
			Contexts: []usecase.ContextItem{},
			Debug:    finalOutput.Debug,
		},
	}
	events <- usecase.StreamEvent{
		Kind:    usecase.StreamEventKindDelta,
		Payload: "chunked",
	}
	events <- usecase.StreamEvent{
		Kind:    usecase.StreamEventKindDone,
		Payload: finalOutput,
	}
	close(events)

	handler := rag_http.NewHandler(nil, &stubStreamUsecase{events: events}, nil, nil, nil, slog.New(slog.DiscardHandler))

	body := bytes.NewBufferString(`{"query":"streaming","user_id":"` + uuid.NewString() + `"}`)
	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/v1/rag/answer/stream", body)
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	c := e.NewContext(req, rec)

	if assert.NoError(t, handler.AnswerWithRAGStream(c)) {
		assert.Equal(t, http.StatusOK, rec.Code)
		response := rec.Body.String()
		assert.Contains(t, response, "event: meta")
		assert.Contains(t, response, "event: delta")
		assert.Contains(t, response, "event: done")
		assert.Contains(t, response, `"Answer":"streamed answer"`)
	}
}

// dummyIndexUsecase captures the parameters passed to Upsert
type dummyIndexUsecase struct {
	capturedURL       string
	capturedTitle     string
	capturedArticleID string
	capturedUserID    string
	capturedCtx       context.Context
	called            bool
	returnError       error
	backfillError     error
}

func (d *dummyIndexUsecase) Upsert(ctx context.Context, articleID, userID, title, url, body string, savedAt *time.Time) (usecase.UpsertOutcome, error) {
	d.called = true
	d.capturedURL = url
	d.capturedTitle = title
	d.capturedArticleID = articleID
	d.capturedUserID = userID
	d.capturedCtx = ctx
	return usecase.UpsertIndexed, d.returnError
}

func (d *dummyIndexUsecase) Delete(ctx context.Context, articleID string) error {
	return nil
}

func (d *dummyIndexUsecase) BackfillOwners(ctx context.Context, items []usecase.OwnerBackfillItem) (usecase.OwnerBackfillResult, error) {
	if d.backfillError != nil {
		return usecase.OwnerBackfillResult{}, d.backfillError
	}
	return usecase.OwnerBackfillResult{Updated: int64(len(items))}, nil
}

const testUserID = "a0000000-0000-0000-0000-000000000001"

func TestUpsertIndex_PassesUrlToUsecase(t *testing.T) {
	e := echo.New()
	dummy := &dummyIndexUsecase{}
	handler := rag_http.NewHandler(nil, nil, dummy, nil, nil, slog.New(slog.DiscardHandler))

	// Prepare request with URL field populated
	reqBody := openapi.UpsertIndexRequest{
		ArticleId: "test-article-123",
		Title:     "Test Article Title",
		Url:       "https://example.com/test-article",
		Body:      "This is test article content for verification.",
		UserId:    testUserID,
	}

	bodyBytes, err := json.Marshal(reqBody)
	require.NoError(t, err)

	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/v1/rag/index/upsert", bytes.NewReader(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	c := e.NewContext(req, rec)

	// Execute handler
	err = handler.UpsertIndex(c)

	// Verify URL was passed to usecase (not empty string)
	require.NoError(t, err)
	assert.Equal(t, http.StatusOK, rec.Code)
	assert.Equal(t, "https://example.com/test-article", dummy.capturedURL, "URL should be passed from request to usecase")
	assert.Equal(t, "Test Article Title", dummy.capturedTitle, "Title should be passed correctly")
}

// TestUpsertIndex_RejectsBlankArticleID is the RED case for
// rag-null-embedding-panic's second defect: an empty article_id is legal
// against rag_documents.article_id (text NOT NULL UNIQUE), so every
// caller that fails to populate it collapses onto the same document row
// instead of failing loudly. The handler must reject it with 400 before
// it ever reaches the usecase.
func TestUpsertIndex_RejectsBlankArticleID(t *testing.T) {
	e := echo.New()
	dummy := &dummyIndexUsecase{}
	handler := rag_http.NewHandler(nil, nil, dummy, nil, nil, slog.New(slog.DiscardHandler))

	reqBody := openapi.UpsertIndexRequest{
		ArticleId: "",
		Title:     "Test Article",
		Url:       "https://example.com/article",
		Body:      "Content",
		UserId:    testUserID,
	}

	bodyBytes, err := json.Marshal(reqBody)
	require.NoError(t, err)

	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/v1/rag/index/upsert", bytes.NewReader(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	c := e.NewContext(req, rec)

	err = handler.UpsertIndex(c)

	require.NoError(t, err)
	assert.Equal(t, http.StatusBadRequest, rec.Code)
	assert.False(t, dummy.called, "Upsert usecase must not be invoked for a blank article_id")
}

// TestUpsertIndex_RejectsWhitespaceOnlyArticleID guards the same defect
// against a caller that sends whitespace instead of an empty string.
func TestUpsertIndex_RejectsWhitespaceOnlyArticleID(t *testing.T) {
	e := echo.New()
	dummy := &dummyIndexUsecase{}
	handler := rag_http.NewHandler(nil, nil, dummy, nil, nil, slog.New(slog.DiscardHandler))

	reqBody := openapi.UpsertIndexRequest{
		ArticleId: "   ",
		Title:     "Test Article",
		Url:       "https://example.com/article",
		Body:      "Content",
		UserId:    testUserID,
	}

	bodyBytes, err := json.Marshal(reqBody)
	require.NoError(t, err)

	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/v1/rag/index/upsert", bytes.NewReader(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	c := e.NewContext(req, rec)

	err = handler.UpsertIndex(c)

	require.NoError(t, err)
	assert.Equal(t, http.StatusBadRequest, rec.Code)
	assert.False(t, dummy.called, "Upsert usecase must not be invoked for a whitespace-only article_id")
}

func TestUpsertIndex_ReturnsErrorWhenUsecaseFails(t *testing.T) {
	e := echo.New()
	dummy := &dummyIndexUsecase{
		returnError: errors.New("indexing failed"),
	}
	handler := rag_http.NewHandler(nil, nil, dummy, nil, nil, slog.New(slog.DiscardHandler))

	reqBody := openapi.UpsertIndexRequest{
		ArticleId: "test-article-123",
		Title:     "Test Article",
		Url:       "https://example.com/article",
		Body:      "Content",
		UserId:    testUserID,
	}

	bodyBytes, err := json.Marshal(reqBody)
	require.NoError(t, err)

	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/v1/rag/index/upsert", bytes.NewReader(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	c := e.NewContext(req, rec)

	err = handler.UpsertIndex(c)

	require.NoError(t, err) // handler doesn't return error, but sends error response
	assert.Equal(t, http.StatusInternalServerError, rec.Code)
}

func TestUpsertIndex_ContextHasServerSideTimeout(t *testing.T) {
	e := echo.New()
	dummy := &dummyIndexUsecase{}
	handler := rag_http.NewHandler(nil, nil, dummy, nil, nil, slog.New(slog.DiscardHandler))

	reqBody := openapi.UpsertIndexRequest{
		ArticleId: "art-timeout",
		Title:     "Timeout Test",
		Url:       "https://example.com/timeout",
		Body:      "body",
		UserId:    testUserID,
	}
	bodyBytes, _ := json.Marshal(reqBody)

	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/v1/rag/index/upsert", bytes.NewReader(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	c := e.NewContext(req, rec)

	err := handler.UpsertIndex(c)
	require.NoError(t, err)
	assert.Equal(t, http.StatusOK, rec.Code)

	// The context passed to Upsert should have a server-side deadline
	assert.NotNil(t, dummy.capturedCtx)
	deadline, ok := dummy.capturedCtx.Deadline()
	assert.True(t, ok, "context passed to Upsert must have a server-side deadline")
	assert.WithinDuration(t, time.Now().Add(90*time.Second), deadline, 5*time.Second)
}

// dummyVectorEncoder is a no-op domain.VectorEncoder for embedder-override tests.
type dummyVectorEncoder struct{ url string }

func (d *dummyVectorEncoder) Encode(_ context.Context, _ []string) ([][]float32, error) {
	return nil, nil
}

func (d *dummyVectorEncoder) Version() string { return "dummy" }

func newOverrideHandler(
	defaultUsecase, overrideUsecase *dummyIndexUsecase,
	factoryCalled *bool,
	capturedFactoryURL *string,
	allowedOrigins []string,
) *rag_http.Handler {
	embedderFactory := func(url string, _ string, _ int) domain.VectorEncoder {
		if factoryCalled != nil {
			*factoryCalled = true
		}
		if capturedFactoryURL != nil {
			*capturedFactoryURL = url
		}
		return &dummyVectorEncoder{url: url}
	}
	indexUsecaseFactory := func(_ domain.VectorEncoder) usecase.IndexArticleUsecase {
		return overrideUsecase
	}
	return rag_http.NewHandler(nil, nil, defaultUsecase, nil, nil, slog.New(slog.DiscardHandler),
		rag_http.WithEmbedderOverride(embedderFactory, indexUsecaseFactory, "model", 30, allowedOrigins))
}

func upsertReqWithEmbedderOverride(t *testing.T, embedderURL string) (*echo.Context, *httptest.ResponseRecorder) {
	t.Helper()
	e := echo.New()
	reqBody := openapi.UpsertIndexRequest{
		ArticleId: "test-article-123",
		Title:     "Test Article",
		Url:       "https://example.com/test-article",
		Body:      "content",
		UserId:    testUserID,
	}
	bodyBytes, err := json.Marshal(reqBody)
	require.NoError(t, err)

	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/v1/rag/index/upsert", bytes.NewReader(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	if embedderURL != "" {
		req.Header.Set("X-Embedder-URL", embedderURL)
	}
	rec := httptest.NewRecorder()
	return e.NewContext(req, rec), rec
}

// TestUpsertIndex_RejectsDisallowedEmbedderOverrideOrigin pins the review's
// SSRF finding (rag_http/handler.go:125): X-Embedder-URL is caller-controlled
// and must not be used as a raw connection target. An SSRF probe at a
// non-allowlisted origin must reject the whole request rather than silently
// using the default embedder.
func TestUpsertIndex_RejectsDisallowedEmbedderOverrideOrigin(t *testing.T) {
	defaultUsecase := &dummyIndexUsecase{}
	overrideUsecase := &dummyIndexUsecase{}
	var factoryCalled bool
	handler := newOverrideHandler(defaultUsecase, overrideUsecase, &factoryCalled, nil,
		[]string{"http://backfill-hyperboost:11434"})

	c, rec := upsertReqWithEmbedderOverride(t, "http://169.254.169.254/latest/meta-data")

	err := handler.UpsertIndex(c)

	require.NoError(t, err)
	assert.Equal(t, http.StatusBadRequest, rec.Code, "an unallowlisted X-Embedder-URL must be rejected")
	assert.False(t, factoryCalled, "embedderFactory must never see a disallowed origin")
	assert.Empty(t, defaultUsecase.capturedURL, "the request must be rejected outright, not silently fall back")
	assert.Empty(t, overrideUsecase.capturedURL)
}

// TestUpsertIndex_RejectsEmbedderOverrideOriginThatOnlyPartiallyMatches guards
// the exact-match requirement in .claude/rules/security-boundaries.md: a
// lookalike host must not pass a substring/prefix check against the
// allowlisted origin.
func TestUpsertIndex_RejectsEmbedderOverrideOriginThatOnlyPartiallyMatches(t *testing.T) {
	defaultUsecase := &dummyIndexUsecase{}
	overrideUsecase := &dummyIndexUsecase{}
	var factoryCalled bool
	handler := newOverrideHandler(defaultUsecase, overrideUsecase, &factoryCalled, nil,
		[]string{"http://backfill-hyperboost:11434"})

	c, rec := upsertReqWithEmbedderOverride(t, "http://backfill-hyperboost.evil.com:11434")

	err := handler.UpsertIndex(c)

	require.NoError(t, err)
	assert.Equal(t, http.StatusBadRequest, rec.Code, "a lookalike host must not pass the allowlist")
	assert.False(t, factoryCalled)
}

// The allowlist holds a hostless entry, which must not admit every hostless URL.
func TestUpsertIndex_RejectsEmbedderOverrideWithoutAUsableHost(t *testing.T) {
	for _, embedderURL := range []string{"http:///v1/embeddings", "http://[::1", "backfill-hyperboost:11434"} {
		t.Run(embedderURL, func(t *testing.T) {
			defaultUsecase, overrideUsecase := &dummyIndexUsecase{}, &dummyIndexUsecase{}
			var factoryCalled bool
			handler := newOverrideHandler(defaultUsecase, overrideUsecase, &factoryCalled, nil,
				[]string{"http://", "http://backfill-hyperboost:11434"})

			c, rec := upsertReqWithEmbedderOverride(t, embedderURL)
			require.NoError(t, handler.UpsertIndex(c))

			assert.Equal(t, http.StatusBadRequest, rec.Code)
			assert.False(t, factoryCalled)
			assert.Empty(t, defaultUsecase.capturedURL)
		})
	}
}

func TestUpsertIndex_WithoutOverrideHeaderUsesTheDefaultEmbedder(t *testing.T) {
	defaultUsecase, overrideUsecase := &dummyIndexUsecase{}, &dummyIndexUsecase{}
	var factoryCalled bool
	handler := newOverrideHandler(defaultUsecase, overrideUsecase, &factoryCalled, nil,
		[]string{"http://backfill-hyperboost:11434"})

	c, rec := upsertReqWithEmbedderOverride(t, "")
	require.NoError(t, handler.UpsertIndex(c))

	assert.Equal(t, http.StatusOK, rec.Code)
	assert.Equal(t, "https://example.com/test-article", defaultUsecase.capturedURL)
	assert.False(t, factoryCalled)
	assert.Empty(t, overrideUsecase.capturedURL)
}

// TestUpsertIndex_AllowsAllowlistedEmbedderOverrideOrigin is the GREEN
// counterpart: a genuinely allowlisted hyper-boost origin must still work.
func TestUpsertIndex_AllowsAllowlistedEmbedderOverrideOrigin(t *testing.T) {
	defaultUsecase := &dummyIndexUsecase{}
	overrideUsecase := &dummyIndexUsecase{}
	var factoryCalled bool
	var capturedFactoryURL string
	handler := newOverrideHandler(defaultUsecase, overrideUsecase, &factoryCalled, &capturedFactoryURL,
		[]string{"http://backfill-hyperboost:11434"})

	c, rec := upsertReqWithEmbedderOverride(t, "http://backfill-hyperboost:11434")

	err := handler.UpsertIndex(c)

	require.NoError(t, err)
	assert.Equal(t, http.StatusOK, rec.Code)
	assert.True(t, factoryCalled)
	assert.Equal(t, "http://backfill-hyperboost:11434", capturedFactoryURL)
	assert.Equal(t, "https://example.com/test-article", overrideUsecase.capturedURL, "the allowlisted override usecase must run")
	assert.Empty(t, defaultUsecase.capturedURL, "default usecase must not run when override applies")
}

// TestUpsertIndex_IgnoresEmbedderOverride_WhenFeatureNotWired preserves the
// pre-existing behavior for handlers built without WithEmbedderOverride
// (e.g. cmd/backfill's non-hyper-boost path): the header is simply not
// consulted, so the default usecase always runs.
func TestUpsertIndex_IgnoresEmbedderOverride_WhenFeatureNotWired(t *testing.T) {
	dummy := &dummyIndexUsecase{}
	handler := rag_http.NewHandler(nil, nil, dummy, nil, nil, slog.New(slog.DiscardHandler))

	c, rec := upsertReqWithEmbedderOverride(t, "http://backfill-hyperboost:11434")

	err := handler.UpsertIndex(c)

	require.NoError(t, err)
	assert.Equal(t, http.StatusOK, rec.Code)
	assert.Equal(t, "https://example.com/test-article", dummy.capturedURL)
}

func TestUpsertIndex_RejectsBlankUserID(t *testing.T) {
	e := echo.New()
	dummy := &dummyIndexUsecase{}
	handler := rag_http.NewHandler(nil, nil, dummy, nil, nil, slog.New(slog.DiscardHandler))

	reqBody := openapi.UpsertIndexRequest{
		ArticleId: "test-article-123",
		Title:     "Test Article",
		Url:       "https://example.com/article",
		Body:      "Content",
		UserId:    "",
	}
	bodyBytes, _ := json.Marshal(reqBody)
	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/v1/rag/index/upsert", bytes.NewReader(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	c := e.NewContext(req, rec)

	err := handler.UpsertIndex(c)
	require.NoError(t, err)
	assert.Equal(t, http.StatusBadRequest, rec.Code)
}

func TestUpsertIndex_Returns409OnOwnerConflict(t *testing.T) {
	e := echo.New()
	dummy := &dummyIndexUsecase{
		returnError: usecase.ErrOwnerConflict,
	}
	handler := rag_http.NewHandler(nil, nil, dummy, nil, nil, slog.New(slog.DiscardHandler))

	reqBody := openapi.UpsertIndexRequest{
		ArticleId: "test-article-123",
		Title:     "Test Article",
		Url:       "https://example.com/article",
		Body:      "Content",
		UserId:    testUserID,
	}
	bodyBytes, _ := json.Marshal(reqBody)
	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/v1/rag/index/upsert", bytes.NewReader(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	c := e.NewContext(req, rec)

	err := handler.UpsertIndex(c)
	require.NoError(t, err)
	assert.Equal(t, http.StatusConflict, rec.Code)
	assert.Contains(t, rec.Body.String(), "document owned by another user")
	assert.NotContains(t, rec.Body.String(), "indexArticleUsecase:")

	var resp map[string]string
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &resp))
	assert.Equal(t, "owner_conflict", resp["code"])
}

func TestUpsertIndex_Returns409WithDuplicateKeyCodeOnDuplicateKeyError(t *testing.T) {
	e := echo.New()
	dummy := &dummyIndexUsecase{
		returnError: errors.New("ERROR: duplicate key value violates unique constraint \"rag_documents_article_id_key\" (SQLSTATE 23505)"),
	}
	handler := rag_http.NewHandler(nil, nil, dummy, nil, nil, slog.New(slog.DiscardHandler))

	reqBody := openapi.UpsertIndexRequest{
		ArticleId: "test-article-123",
		Title:     "Test Article",
		Url:       "https://example.com/article",
		Body:      "Content",
		UserId:    testUserID,
	}
	bodyBytes, _ := json.Marshal(reqBody)
	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/v1/rag/index/upsert", bytes.NewReader(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	c := e.NewContext(req, rec)

	err := handler.UpsertIndex(c)
	require.NoError(t, err)
	assert.Equal(t, http.StatusConflict, rec.Code)

	var resp map[string]string
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &resp))
	assert.Equal(t, "duplicate_key", resp["code"])
}

func TestBackfillDocumentOwners(t *testing.T) {
	e := echo.New()
	dummy := &dummyIndexUsecase{}
	handler := rag_http.NewHandler(nil, nil, dummy, nil, nil, slog.New(slog.DiscardHandler))

	reqBody := openapi.OwnerBackfillRequest{
		Items: []openapi.OwnerBackfillItem{
			{ArticleId: "art-1", UserId: testUserID},
			{ArticleId: "art-2", UserId: testUserID},
		},
	}
	bodyBytes, _ := json.Marshal(reqBody)
	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/v1/documents/owners", bytes.NewReader(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	c := e.NewContext(req, rec)

	err := handler.BackfillDocumentOwners(c)
	require.NoError(t, err)
	assert.Equal(t, http.StatusOK, rec.Code)

	var resp openapi.OwnerBackfillResponse
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &resp))
	assert.Equal(t, int64(2), resp.Updated)
}

func TestBackfillDocumentOwners_Returns400OnValidationError(t *testing.T) {
	e := echo.New()
	dummy := &dummyIndexUsecase{
		backfillError: usecase.ErrInvalidUserID,
	}
	handler := rag_http.NewHandler(nil, nil, dummy, nil, nil, slog.New(slog.DiscardHandler))

	reqBody := openapi.OwnerBackfillRequest{
		Items: []openapi.OwnerBackfillItem{
			{ArticleId: "art-1", UserId: "not-a-uuid"},
		},
	}
	bodyBytes, _ := json.Marshal(reqBody)
	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/v1/documents/owners", bytes.NewReader(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	c := e.NewContext(req, rec)

	err := handler.BackfillDocumentOwners(c)
	require.NoError(t, err)
	assert.Equal(t, http.StatusBadRequest, rec.Code)
}

func TestBackfillDocumentOwners_Returns500OnInternalError(t *testing.T) {
	e := echo.New()
	dummy := &dummyIndexUsecase{
		backfillError: errors.New("db connection down"),
	}
	handler := rag_http.NewHandler(nil, nil, dummy, nil, nil, slog.New(slog.DiscardHandler))

	reqBody := openapi.OwnerBackfillRequest{
		Items: []openapi.OwnerBackfillItem{
			{ArticleId: "art-1", UserId: testUserID},
		},
	}
	bodyBytes, _ := json.Marshal(reqBody)
	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/v1/documents/owners", bytes.NewReader(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	c := e.NewContext(req, rec)

	err := handler.BackfillDocumentOwners(c)
	require.NoError(t, err)
	assert.Equal(t, http.StatusInternalServerError, rec.Code)
}

func TestRetrieveContext_RequiresUserID(t *testing.T) {
	e := echo.New()
	handler := rag_http.NewHandler(&dummyRetrieveUsecase{}, nil, nil, nil, nil, slog.New(slog.DiscardHandler))

	// Missing user_id
	body := bytes.NewBufferString(`{"query":"test"}`)
	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/v1/rag/retrieve", body)
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	c := e.NewContext(req, rec)

	err := handler.RetrieveContext(c)
	require.NoError(t, err)
	assert.Equal(t, http.StatusBadRequest, rec.Code)

	// Valid user_id in JSON
	body = bytes.NewBufferString(`{"query":"test","user_id":"` + testUserID + `"}`)
	req = httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/v1/rag/retrieve", body)
	req.Header.Set("Content-Type", "application/json")
	rec = httptest.NewRecorder()
	c = e.NewContext(req, rec)

	err = handler.RetrieveContext(c)
	require.NoError(t, err)
	assert.Equal(t, http.StatusOK, rec.Code)

	// Valid user_id via header
	body = bytes.NewBufferString(`{"query":"test"}`)
	req = httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/v1/rag/retrieve", body)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Alt-User-Id", testUserID)
	rec = httptest.NewRecorder()
	c = e.NewContext(req, rec)

	err = handler.RetrieveContext(c)
	require.NoError(t, err)
	assert.Equal(t, http.StatusOK, rec.Code)
}

type stubJobRepo struct {
	enqueued []*domain.RagJob
}

func (s *stubJobRepo) Enqueue(ctx context.Context, job *domain.RagJob) error {
	s.enqueued = append(s.enqueued, job)
	return nil
}

func (s *stubJobRepo) AcquireNextJob(ctx context.Context) (*domain.RagJob, error) {
	return nil, nil
}

func (s *stubJobRepo) UpdateStatus(ctx context.Context, id uuid.UUID, status string, errMsg *string) error {
	return nil
}

func TestBackfill_RequiresUserID_AndEnqueuesOwner(t *testing.T) {
	e := echo.New()
	jobRepo := &stubJobRepo{}
	handler := rag_http.NewHandler(nil, nil, nil, jobRepo, nil, slog.New(slog.DiscardHandler))

	articleID := uuid.New().String()

	// 1. Missing user_id -> 400
	body := bytes.NewBufferString(`{"article_id":"` + articleID + `","title":"Test","body":"Content"}`)
	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/internal/rag/backfill", body)
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	c := e.NewContext(req, rec)

	err := handler.Backfill(c)
	require.NoError(t, err)
	assert.Equal(t, http.StatusBadRequest, rec.Code)
	assert.Contains(t, rec.Body.String(), "user_id")

	// 2. Invalid user_id -> 400
	body = bytes.NewBufferString(`{"article_id":"` + articleID + `","user_id":"not-a-uuid","title":"Test","body":"Content"}`)
	req = httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/internal/rag/backfill", body)
	req.Header.Set("Content-Type", "application/json")
	rec = httptest.NewRecorder()
	c = e.NewContext(req, rec)

	err = handler.Backfill(c)
	require.NoError(t, err)
	assert.Equal(t, http.StatusBadRequest, rec.Code)

	// 2b. Nil UUID user_id -> 400
	body = bytes.NewBufferString(`{"article_id":"` + articleID + `","user_id":"00000000-0000-0000-0000-000000000000","title":"Test","body":"Content"}`)
	req = httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/internal/rag/backfill", body)
	req.Header.Set("Content-Type", "application/json")
	rec = httptest.NewRecorder()
	c = e.NewContext(req, rec)

	err = handler.Backfill(c)
	require.NoError(t, err)
	assert.Equal(t, http.StatusBadRequest, rec.Code)

	// 3. Valid user_id in JSON body -> 202 and user_id in job payload
	validUserID := "00000000-0000-0000-0000-000000000001"
	body = bytes.NewBufferString(`{"article_id":"` + articleID + `","user_id":"` + validUserID + `","title":"Test","body":"Content"}`)
	req = httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/internal/rag/backfill", body)
	req.Header.Set("Content-Type", "application/json")
	rec = httptest.NewRecorder()
	c = e.NewContext(req, rec)

	err = handler.Backfill(c)
	require.NoError(t, err)
	assert.Equal(t, http.StatusAccepted, rec.Code)
	require.Len(t, jobRepo.enqueued, 1)
	assert.Equal(t, validUserID, jobRepo.enqueued[0].Payload["user_id"])

	// 4. Valid user_id via X-Alt-User-Id header -> 202 and user_id in job payload
	articleID2 := uuid.New().String()
	body = bytes.NewBufferString(`{"article_id":"` + articleID2 + `","title":"Test 2","body":"Content 2"}`)
	req = httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/internal/rag/backfill", body)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Alt-User-Id", validUserID)
	rec = httptest.NewRecorder()
	c = e.NewContext(req, rec)

	err = handler.Backfill(c)
	require.NoError(t, err)
	assert.Equal(t, http.StatusAccepted, rec.Code)
	require.Len(t, jobRepo.enqueued, 2)
	assert.Equal(t, validUserID, jobRepo.enqueued[1].Payload["user_id"])
}

type captureAnswerUsecase struct {
	capturedInput usecase.AnswerWithRAGInput
}

func (c *captureAnswerUsecase) Execute(_ context.Context, input usecase.AnswerWithRAGInput) (*usecase.AnswerWithRAGOutput, error) {
	c.capturedInput = input
	return &usecase.AnswerWithRAGOutput{
		Answer: "ok",
	}, nil
}

func (c *captureAnswerUsecase) Stream(_ context.Context, input usecase.AnswerWithRAGInput) <-chan usecase.StreamEvent {
	c.capturedInput = input
	ch := make(chan usecase.StreamEvent)
	close(ch)
	return ch
}

func TestAnswerWithRAG_BoundsBodyMaxChunksAndQueryLength(t *testing.T) {
	e := echo.New()
	capUC := &captureAnswerUsecase{}
	handler := rag_http.NewHandler(nil, capUC, nil, nil, nil, slog.New(slog.DiscardHandler))
	validUserID := uuid.NewString()

	t.Run("clamps excessive max_chunks to 50 and query to 4000 runes", func(t *testing.T) {
		longQuery := bytes.Repeat([]byte("あ"), 4500)
		payload := map[string]any{
			"query":      string(longQuery),
			"user_id":    validUserID,
			"max_chunks": 9999,
		}
		raw, err := json.Marshal(payload)
		require.NoError(t, err)

		req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/v1/rag/answer", bytes.NewReader(raw))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		c := e.NewContext(req, rec)

		require.NoError(t, handler.AnswerWithRAG(c))
		assert.Equal(t, http.StatusOK, rec.Code)
		assert.Equal(t, 50, capUC.capturedInput.MaxChunks)
		assert.Len(t, []rune(capUC.capturedInput.Query), 4000)
	})

	t.Run("clamps non-positive max_chunks to 1", func(t *testing.T) {
		payload := map[string]any{
			"query":      "hello",
			"user_id":    validUserID,
			"max_chunks": -10,
		}
		raw, err := json.Marshal(payload)
		require.NoError(t, err)

		req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/v1/rag/answer", bytes.NewReader(raw))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		c := e.NewContext(req, rec)

		require.NoError(t, handler.AnswerWithRAG(c))
		assert.Equal(t, http.StatusOK, rec.Code)
		assert.Equal(t, 1, capUC.capturedInput.MaxChunks)
	})

	t.Run("rejects request body exceeding 1 MiB", func(t *testing.T) {
		oversized := `{"query":"` + string(bytes.Repeat([]byte("x"), (1<<20)+1024)) + `","user_id":"` + validUserID + `"}`
		req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/v1/rag/answer", bytes.NewBufferString(oversized))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		c := e.NewContext(req, rec)

		require.NoError(t, handler.AnswerWithRAG(c))
		assert.Equal(t, http.StatusBadRequest, rec.Code)
	})
}
