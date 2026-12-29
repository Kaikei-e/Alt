package feeds

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"connectrpc.com/connect"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"alt/config"
	"alt/domain"
	feedsv2 "alt/gen/proto/alt/feeds/v2"
	"alt/gen/proto/alt/feeds/v2/feedsv2connect"
	"alt/orchestrator/driver/preprocessor_connect"
	"alt/orchestrator/port/source_use_port"
	"alt/orchestrator/usecase/resolve_article_usecase"
	"alt/utils/logger"
)

func TestStreamSummarize_RequiresAuth(t *testing.T) {
	handler := createTestHandler()
	ctx := context.Background()

	feedURL := "https://example.com/article"
	req := connect.NewRequest(&feedsv2.StreamSummarizeRequest{
		FeedUrl: &feedURL,
	})

	err := handler.StreamSummarize(ctx, req, nil)

	require.Error(t, err)
	var connectErr *connect.Error
	require.ErrorAs(t, err, &connectErr)
	assert.Equal(t, connect.CodeUnauthenticated, connectErr.Code())
}

func TestStreamSummarize_RequiresFeedURLOrArticleID(t *testing.T) {
	handler := createTestHandler()
	ctx := createAuthContext()

	req := connect.NewRequest(&feedsv2.StreamSummarizeRequest{})

	err := handler.StreamSummarize(ctx, req, nil)

	require.Error(t, err)
	var connectErr *connect.Error
	require.ErrorAs(t, err, &connectErr)
	assert.Equal(t, connect.CodeInvalidArgument, connectErr.Code())
}

func TestStreamSummarizeResponse_Construction(t *testing.T) {
	articleID := "test-article-id"
	summary := "This is a test summary"

	cachedResp := &feedsv2.StreamSummarizeResponse{
		Chunk:       "",
		IsFinal:     true,
		ArticleId:   articleID,
		IsCached:    true,
		FullSummary: &summary,
	}

	assert.Equal(t, articleID, cachedResp.GetArticleId())
	assert.True(t, cachedResp.GetIsCached())
	assert.True(t, cachedResp.GetIsFinal())
	assert.Equal(t, summary, cachedResp.GetFullSummary())

	chunkText := "This is a chunk"
	chunkResp := &feedsv2.StreamSummarizeResponse{
		Chunk:     chunkText,
		IsFinal:   false,
		ArticleId: articleID,
		IsCached:  false,
	}

	assert.Equal(t, chunkText, chunkResp.GetChunk())
	assert.False(t, chunkResp.GetIsFinal())
	assert.False(t, chunkResp.GetIsCached())
}

type trackingUpstreamBody struct {
	closed    atomic.Bool
	closeOnce sync.Once
	closedCh  chan struct{}
}

func newTrackingUpstreamBody() *trackingUpstreamBody {
	return &trackingUpstreamBody{
		closedCh: make(chan struct{}),
	}
}

func (b *trackingUpstreamBody) Read(_ []byte) (int, error) {
	return 0, io.EOF
}

func (b *trackingUpstreamBody) Close() error {
	b.closed.Store(true)
	b.closeOnce.Do(func() {
		close(b.closedCh)
	})
	return nil
}

type fakeUpstreamHTTPClient struct {
	doFunc func(req *http.Request) (*http.Response, error)
}

func (f *fakeUpstreamHTTPClient) Do(req *http.Request) (*http.Response, error) {
	return f.doFunc(req)
}

type failOnSecondSendConn struct {
	connect.StreamingHandlerConn
	sendCount atomic.Int32
	sendErr   error
}

func (c *failOnSecondSendConn) Send(msg any) error {
	if c.sendCount.Add(1) >= 2 {
		return c.sendErr
	}
	return c.StreamingHandlerConn.Send(msg)
}

type streamSummarizeTestInterceptor struct {
	userCtx *domain.UserContext
	sendErr error
}

func (i *streamSummarizeTestInterceptor) WrapUnary(next connect.UnaryFunc) connect.UnaryFunc {
	return next
}

func (i *streamSummarizeTestInterceptor) WrapStreamingClient(next connect.StreamingClientFunc) connect.StreamingClientFunc {
	return next
}

func (i *streamSummarizeTestInterceptor) WrapStreamingHandler(next connect.StreamingHandlerFunc) connect.StreamingHandlerFunc {
	return func(ctx context.Context, conn connect.StreamingHandlerConn) error {
		ctx = domain.SetUserContext(ctx, i.userCtx)
		if i.sendErr != nil {
			conn = &failOnSecondSendConn{
				StreamingHandlerConn: conn,
				sendErr:              i.sendErr,
			}
		}
		return next(ctx, conn)
	}
}

func TestStreamSummarize_AbandonedSummaryEndsAtItsDeadline(t *testing.T) {
	logger.InitLogger()

	t.Run("reader gone and upstream silent: the handler returns, closes the late stream and cancels streamCtx", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			upstreamStarted := make(chan struct{})
			releaseUpstream := make(chan struct{})
			upstreamBody := newTrackingUpstreamBody()

			var capturedStreamCtx context.Context
			fakeClient := &fakeUpstreamHTTPClient{
				doFunc: func(req *http.Request) (*http.Response, error) {
					capturedStreamCtx = req.Context()
					close(upstreamStarted)
					<-releaseUpstream
					return &http.Response{
						StatusCode: http.StatusOK,
						Header: http.Header{
							"Content-Type": []string{"application/connect+json"},
						},
						Body: upstreamBody,
					}, nil
				},
			}

			store := &stubArticleStore{
				byID: &domain.ArticleContent{
					ID:      "art-1",
					Title:   "Article Title",
					Content: "Article body content to summarize",
					URL:     "https://example.com/art-1",
				},
			}
			ppClient := preprocessor_connect.NewConnectPreProcessorClientWithHTTPClient("https://pre-processor:9443", fakeClient)
			handler := NewHandler(FeedHandlerDeps{
				ArticleStore:       store,
				ResolveArticle:     resolve_article_usecase.NewWithPolicies(store, &stubExtractor{}, stubAllowFetchPolicy{}, stubAllowSourceUse{}),
				PreProcessorClient: ppClient,
			}, &config.Config{}, slog.Default())

			authCtx := createAuthContext()
			userCtx, err := domain.GetUserFromContext(authCtx)
			require.NoError(t, err)

			_, svcHandler := feedsv2connect.NewFeedServiceHandler(
				handler,
				connect.WithInterceptors(&streamSummarizeTestInterceptor{
					userCtx: userCtx,
					sendErr: errors.New("client disconnected on heartbeat"),
				}),
			)

			reqCtx, cancelReq := context.WithCancel(context.Background())
			defer cancelReq()

			payload := `{"articleId":"art-1","forceRefresh":true}`
			framed := append([]byte{0, 0, 0, 0, byte(len(payload) & 0xff)}, []byte(payload)...)
			httpReq := httptest.NewRequestWithContext(t.Context(),
				http.MethodPost,
				feedsv2connect.FeedServiceStreamSummarizeProcedure,
				strings.NewReader(string(framed)),
			).WithContext(reqCtx)
			httpReq.Header.Set("Content-Type", "application/connect+json")
			rec := httptest.NewRecorder()

			start := time.Now()
			handlerDone := make(chan struct{})
			go func() {
				defer close(handlerDone)
				svcHandler.ServeHTTP(rec, httpReq)
			}()

			// Wait for the background goroutine to start the upstream request.
			<-upstreamStarted

			// Virtual time runs past the 15s heartbeat, whose Send fails, to the deadline.
			<-handlerDone
			assert.Equal(t, 10*time.Minute, time.Since(start))

			// Now the fake upstream delivers its stream after the handler already returned.
			close(releaseUpstream)
			synctest.Wait()

			require.NotNil(t, capturedStreamCtx)
			assert.True(t, upstreamBody.closed.Load(), "expected upstream stream Close to be called when delivered after handler returned")
			assert.Error(t, capturedStreamCtx.Err(), "expected 10-minute streamCtx to be cancelled when the handler returned")
		})
	})
}

func TestStreamSummarize_UnownedArticleIDReturnsNotFoundEvenWithContent(t *testing.T) {
	store := &stubArticleStore{byID: nil}
	handler := newResolveArticleHandler(store)
	ctx := createAuthContext()

	articleID := "11111111-1111-4111-8111-111111111111"
	content := "injected content for another user's article"
	title := "Injected Title"

	errWithContent := handler.StreamSummarize(ctx, connect.NewRequest(&feedsv2.StreamSummarizeRequest{
		ArticleId: &articleID,
		Content:   &content,
		Title:     &title,
	}), nil)
	require.Error(t, errWithContent)
	var connectErrWithContent *connect.Error
	require.ErrorAs(t, errWithContent, &connectErrWithContent)
	assert.Equal(t, connect.CodeNotFound, connectErrWithContent.Code())

	errWithoutContent := handler.StreamSummarize(ctx, connect.NewRequest(&feedsv2.StreamSummarizeRequest{
		ArticleId: &articleID,
	}), nil)
	require.Error(t, errWithoutContent)
	var connectErrWithoutContent *connect.Error
	require.ErrorAs(t, errWithoutContent, &connectErrWithoutContent)
	assert.Equal(t, connect.CodeNotFound, connectErrWithoutContent.Code())
	assert.Equal(t, connectErrWithoutContent.Message(), connectErrWithContent.Message())
	assert.Empty(t, store.savedSummaryID)
}

type stubErrResolver struct{ err error }

func (s stubErrResolver) ResolveArticle(_ context.Context, _, _, _, _ string) (string, string, string, error) {
	return "", "", "", s.err
}

func (s stubErrResolver) ResolveArticleForSummary(_ context.Context, _, _, _, _ string) (string, string, string, error) {
	return "", "", "", s.err
}

func TestStreamSummarize_MapsRefusalAndPolicyErrors(t *testing.T) {
	logger.InitLogger()
	feedURL := "https://readonly.example.com/a"
	tests := []struct {
		name        string
		err         error
		wantCode    connect.Code
		wantRefusal string
		wantMsg     string
		wantRetry   string
	}{
		{
			name:        "reading-only refusal",
			err:         source_use_port.ErrReadingOnly,
			wantCode:    connect.CodePermissionDenied,
			wantRefusal: source_use_port.RefusalReadOnly,
			wantMsg:     source_use_port.ReadingOnlyMsg,
		},
		{
			name:     "policy lookup unavailable",
			err:      &source_use_port.PolicyUnavailableError{Host: "readonly.example.com", Cause: errors.New("db down")},
			wantCode: connect.CodeUnavailable,
		},
		{
			name:      "crawl delay",
			err:       &domain.RateLimitedError{Message: "wait", RetryAfter: 6 * time.Second},
			wantCode:  connect.CodeResourceExhausted,
			wantRetry: "6",
		},
		{
			name:     "compliance refusal",
			err:      &domain.ComplianceError{Code: http.StatusForbidden, Message: "declined"},
			wantCode: connect.CodePermissionDenied,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			handler := NewHandler(FeedHandlerDeps{
				ResolveArticle: stubErrResolver{err: tc.err},
			}, &config.Config{}, slog.Default())

			err := handler.StreamSummarize(createAuthContext(), connect.NewRequest(&feedsv2.StreamSummarizeRequest{
				FeedUrl: &feedURL,
			}), nil)
			require.Error(t, err)
			var connectErr *connect.Error
			require.ErrorAs(t, err, &connectErr)
			assert.Equal(t, tc.wantCode, connectErr.Code())
			if tc.wantRefusal != "" {
				assert.Equal(t, tc.wantRefusal, connectErr.Meta().Get(source_use_port.RefusalHeader))
			}
			if tc.wantMsg != "" {
				assert.Equal(t, tc.wantMsg, connectErr.Message())
			}
			if tc.wantRetry != "" {
				assert.Equal(t, tc.wantRetry, connectErr.Meta().Get("Retry-After"))
			}
		})
	}
}
