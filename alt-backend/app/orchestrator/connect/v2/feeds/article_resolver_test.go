package feeds

import (
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"alt/config"
	"alt/domain"
	feedsv2 "alt/gen/proto/alt/feeds/v2"
	"alt/gen/proto/alt/feeds/v2/feedsv2connect"
	"alt/orchestrator/driver/preprocessor_connect"
	"alt/orchestrator/usecase/resolve_article_usecase"
	"alt/utils/logger"
)

type stubExtractor struct {
	content string
	title   string
	err     error
}

func (e *stubExtractor) ExtractArticleContent(_ context.Context, _ string) (string, string, error) {
	return e.content, e.title, e.err
}

type stubArticleStore struct {
	byID    *domain.ArticleContent
	byURL   *domain.ArticleContent
	savedID string
	err     error

	askedID        string
	askedURL       string
	savedURL       string
	savedSummaryID string
	savedSummary   string
}

func (s *stubArticleStore) FetchArticleByID(_ context.Context, articleID string) (*domain.ArticleContent, error) {
	s.askedID = articleID
	return s.byID, s.err
}

func (s *stubArticleStore) FetchArticleByURL(_ context.Context, articleURL string) (*domain.ArticleContent, error) {
	s.askedURL = articleURL
	return s.byURL, s.err
}

func (s *stubArticleStore) SaveArticle(_ context.Context, url, _, _ string) (string, error) {
	s.savedURL = url
	return s.savedID, s.err
}

func (s *stubArticleStore) SaveArticleSummary(_ context.Context, articleID, _, _, summary string) error {
	s.savedSummaryID = articleID
	s.savedSummary = summary
	return s.err
}

type stubAllowFetchPolicy struct{}

func (stubAllowFetchPolicy) CanFetchArticle(_ context.Context, _ string) (bool, error) {
	return true, nil
}

type stubAllowSourceUse struct{}

func (stubAllowSourceUse) CheckRequestedSummary(_ context.Context, _ string) error { return nil }
func (stubAllowSourceUse) IsSummaryUnavailable(_ context.Context, _ string) (bool, error) {
	return false, nil
}

func newResolveArticleHandler(store *stubArticleStore) *Handler {
	logger.InitLogger()
	uc := resolve_article_usecase.NewWithPolicies(store, &stubExtractor{}, stubAllowFetchPolicy{}, stubAllowSourceUse{})
	return NewHandler(FeedHandlerDeps{
		ArticleStore:   store,
		ResolveArticle: uc,
	}, &config.Config{
		Server: config.ServerConfig{SSEInterval: 5 * time.Second},
	}, slog.Default())
}

func TestResolveArticle_DBContentPrioritizedOverRequestContent(t *testing.T) {
	articleID := "test-article-id-123"
	store := &stubArticleStore{byID: &domain.ArticleContent{
		ID:      articleID,
		Title:   "DB Title",
		Content: "This is clean content from database",
		URL:     "https://example.com/article",
	}}
	handler := newResolveArticleHandler(store)

	requestContent := "<html><body>This is raw HTML content from request that should be IGNORED</body></html>"
	resolvedArticleID, resolvedTitle, resolvedContent, err := handler.resolveArticle(createAuthContext(), "", articleID, requestContent, "")

	require.NoError(t, err)
	assert.Equal(t, articleID, resolvedArticleID)
	assert.Equal(t, "DB Title", resolvedTitle, "Title should come from the stored article")
	assert.Equal(t, "This is clean content from database", resolvedContent, "Stored content wins over request content")
	assert.Equal(t, articleID, store.askedID)
}

func TestResolveArticle_FallbackToRequestContentWhenDBEmpty(t *testing.T) {
	articleID := "test-article-id-456"
	store := &stubArticleStore{byID: &domain.ArticleContent{
		ID:      articleID,
		Title:   "DB Title",
		Content: "",
		URL:     "https://example.com/article",
	}}
	handler := newResolveArticleHandler(store)

	requestContent := "Request content as fallback"
	resolvedArticleID, resolvedTitle, resolvedContent, err := handler.resolveArticle(createAuthContext(), "", articleID, requestContent, "Request Title")

	require.NoError(t, err)
	assert.Equal(t, articleID, resolvedArticleID)
	assert.Equal(t, "Request Title", resolvedTitle, "Should use provided title when DB title would be overwritten by empty string")
	assert.Equal(t, requestContent, resolvedContent, "Should fallback to request content when stored content is empty")
}

func TestResolveArticle_ErrorWhenDBEmptyAndNoRequestContent(t *testing.T) {
	articleID := "test-article-id-789"
	store := &stubArticleStore{byID: &domain.ArticleContent{
		ID:      articleID,
		Title:   "DB Title",
		Content: "",
		URL:     "https://example.com/article",
	}}
	handler := newResolveArticleHandler(store)

	resolvedArticleID, resolvedTitle, resolvedContent, err := handler.resolveArticle(createAuthContext(), "", articleID, "", "")

	require.Error(t, err, "Should return error when both the stored article and the request are empty")
	assert.Contains(t, err.Error(), "content is empty")
	assert.Empty(t, resolvedArticleID)
	assert.Empty(t, resolvedTitle)
	assert.Empty(t, resolvedContent)
}

func TestResolveArticle_ReturnsNotFoundWhenArticleNotInDB(t *testing.T) {
	store := &stubArticleStore{byID: nil}
	handler := newResolveArticleHandler(store)

	articleID := "non-existent-article-id"
	resolvedArticleID, resolvedTitle, resolvedContent, err := handler.resolveArticle(createAuthContext(), "", articleID, "Fallback content when article not in DB", "Request Title")

	require.ErrorIs(t, err, domain.ErrArticleNotFound)
	assert.Empty(t, resolvedArticleID)
	assert.Empty(t, resolvedTitle)
	assert.Empty(t, resolvedContent)
}

func TestNewHandler_NilResolveArticlePanics(t *testing.T) {
	assert.Panics(t, func() {
		NewHandler(FeedHandlerDeps{
			ResolveArticle: nil,
		}, &config.Config{}, slog.Default())
	})
}

func TestStream_FetchedPage(t *testing.T) {
	logger.InitLogger()
	feedURL := "https://example.com/fetched"

	type streamed interface {
		Receive() bool
		Err() error
		Close() error
	}
	calls := map[string]struct {
		open           func(feedsv2connect.FeedServiceClient) (streamed, error)
		savedSummaryID string
	}{
		"summarize": {func(c feedsv2connect.FeedServiceClient) (streamed, error) {
			force := true
			return c.StreamSummarize(context.Background(), connect.NewRequest(&feedsv2.StreamSummarizeRequest{FeedUrl: &feedURL, ForceRefresh: &force}))
		}, "saved-id"},
		"translate": {func(c feedsv2connect.FeedServiceClient) (streamed, error) {
			return c.StreamTranslate(context.Background(), connect.NewRequest(&feedsv2.StreamTranslateRequest{FeedUrl: &feedURL}))
		}, ""},
	}

	run := func(t *testing.T, page *stubExtractor, open func(feedsv2connect.FeedServiceClient) (streamed, error)) (*stubArticleStore, int, error) {
		t.Helper()
		modelCalls := 0
		model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			modelCalls++
			w.Header().Set("Content-Type", "application/connect+json")
			_, _ = w.Write(encodeConnectFrame(t, 0, `{"chunk":"data: \"generated\"\n\n","isFinal":false}`))
			_, _ = w.Write(encodeConnectFrame(t, 2, `{}`))
		}))
		defer model.Close()

		store := &stubArticleStore{savedID: "saved-id"}
		handler := NewHandler(FeedHandlerDeps{
			ArticleStore:       store,
			ResolveArticle:     resolve_article_usecase.NewWithPolicies(store, page, stubAllowFetchPolicy{}, stubAllowSourceUse{}),
			PreProcessorClient: preprocessor_connect.NewConnectPreProcessorClientWithHTTPClient(model.URL, model.Client()),
		}, &config.Config{}, slog.Default())
		userCtx, err := domain.GetUserFromContext(createAuthContext())
		require.NoError(t, err)
		path, svc := feedsv2connect.NewFeedServiceHandler(handler, connect.WithInterceptors(&streamSummarizeTestInterceptor{userCtx: userCtx}))
		mux := http.NewServeMux()
		mux.Handle(path, svc)
		srv := httptest.NewServer(mux)
		defer srv.Close()

		stream, err := open(feedsv2connect.NewFeedServiceClient(srv.Client(), srv.URL))
		require.NoError(t, err)
		defer func() { _ = stream.Close() }()
		for stream.Receive() {
		}
		return store, modelCalls, stream.Err()
	}

	for name, call := range calls {
		t.Run(name+" refuses a page without an article", func(t *testing.T) {
			store, modelCalls, err := run(t, &stubExtractor{title: "Gone"}, call.open)

			require.ErrorContains(t, err, "content cannot be empty")
			assert.Equal(t, connect.CodeInvalidArgument, connect.CodeOf(err))
			assert.Zero(t, modelCalls)
			assert.Empty(t, store.savedURL)
			assert.Empty(t, store.savedSummaryID)
			assert.Empty(t, store.savedSummary, "nothing may be stored without an article to store it for")
		})
		t.Run(name+" reads a page with an article", func(t *testing.T) {
			store, modelCalls, err := run(t, &stubExtractor{title: "Title", content: "The body of the article."}, call.open)

			require.NoError(t, err)
			assert.Equal(t, 1, modelCalls)
			assert.Equal(t, feedURL, store.savedURL)
			assert.Equal(t, call.savedSummaryID, store.savedSummaryID)
		})
	}
}
