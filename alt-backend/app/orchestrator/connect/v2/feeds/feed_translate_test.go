package feeds

import (
	"bytes"
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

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

func encodeConnectFrame(t *testing.T, flag byte, payload string) []byte {
	t.Helper()
	n := len(payload)
	if n < 0 || n > 0xffff {
		t.Fatalf("payload length out of range: %d", n)
	}
	var buf bytes.Buffer
	header := []byte{flag, 0, 0, byte((n >> 8) & 0xff), byte(n & 0xff)}
	buf.Write(header)
	buf.WriteString(payload)
	return buf.Bytes()
}

func TestStreamTranslate_RequiresAuth(t *testing.T) {
	handler := createTestHandler()
	feedURL := "https://example.com/article"
	err := handler.StreamTranslate(context.Background(), connect.NewRequest(&feedsv2.StreamTranslateRequest{
		FeedUrl: &feedURL,
	}), nil)

	require.Error(t, err)
	assert.Equal(t, connect.CodeUnauthenticated, connect.CodeOf(err))
}

func TestStreamTranslate_RequiresFeedURLOrArticleID(t *testing.T) {
	handler := createTestHandler()
	ctx := createAuthContext()

	err := handler.StreamTranslate(ctx, connect.NewRequest(&feedsv2.StreamTranslateRequest{}), nil)

	require.Error(t, err)
	assert.Equal(t, connect.CodeInvalidArgument, connect.CodeOf(err))
}

func TestStreamTranslate_RejectsUnsupportedTargetLanguage(t *testing.T) {
	handler := createTestHandler()
	ctx := createAuthContext()
	feedURL := "https://example.com/article"
	lang := "fr"

	err := handler.StreamTranslate(ctx, connect.NewRequest(&feedsv2.StreamTranslateRequest{
		FeedUrl:        &feedURL,
		TargetLanguage: &lang,
	}), nil)

	require.Error(t, err)
	assert.Equal(t, connect.CodeInvalidArgument, connect.CodeOf(err))
}

func TestStreamTranslate_UnownedArticleIDReturnsNotFoundEvenWithContent(t *testing.T) {
	store := &stubArticleStore{byID: nil}
	handler := newResolveArticleHandler(store)
	ctx := createAuthContext()

	articleID := "11111111-1111-4111-8111-111111111111"
	content := "injected content for another user's article"
	title := "Injected Title"

	err := handler.StreamTranslate(ctx, connect.NewRequest(&feedsv2.StreamTranslateRequest{
		ArticleId: &articleID,
		Content:   &content,
		Title:     &title,
	}), nil)

	require.Error(t, err)
	assert.Equal(t, connect.CodeNotFound, connect.CodeOf(err))
}

func TestStreamTranslate_StreamsChunksAndFinalTranslation(t *testing.T) {
	logger.InitLogger()

	var upstreamBody bytes.Buffer
	upstreamBody.Write(encodeConnectFrame(t, 0, `{"chunk":"data: \"これは\"\n\n","isFinal":false}`))
	upstreamBody.Write(encodeConnectFrame(t, 0, `{"chunk":"data: \"翻訳です。\"\n\n","isFinal":false}`))
	upstreamBody.Write(encodeConnectFrame(t, 0, `{"chunk":"","isFinal":true}`))
	upstreamBody.Write(encodeConnectFrame(t, 2, `{}`))

	upstreamSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "/services.preprocessor.v2.PreProcessorService/StreamTranslate", r.URL.Path)
		w.Header().Set("Content-Type", "application/connect+json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(upstreamBody.Bytes())
	}))
	defer upstreamSrv.Close()

	store := &stubArticleStore{
		byID: &domain.ArticleContent{
			ID:      "art-tr-1",
			Title:   "English Title",
			Content: "This is an English article to translate.",
			URL:     "https://example.com/art-tr-1",
		},
	}
	ppClient := preprocessor_connect.NewConnectPreProcessorClientWithHTTPClient(upstreamSrv.URL, upstreamSrv.Client())
	handler := NewHandler(FeedHandlerDeps{
		ArticleStore:       store,
		ResolveArticle:     resolve_article_usecase.New(store, &stubExtractor{}, stubAllowFetchPolicy{}, stubAllowSourceUse{}),
		PreProcessorClient: ppClient,
	}, &config.Config{}, slog.Default())

	authCtx := createAuthContext()
	userCtx, err := domain.GetUserFromContext(authCtx)
	require.NoError(t, err)

	path, svcHandler := feedsv2connect.NewFeedServiceHandler(
		handler,
		connect.WithInterceptors(&streamSummarizeTestInterceptor{userCtx: userCtx}),
	)
	mux := http.NewServeMux()
	mux.Handle(path, svcHandler)
	srv := httptest.NewServer(mux)
	defer srv.Close()

	client := feedsv2connect.NewFeedServiceClient(srv.Client(), srv.URL)
	articleID := "art-tr-1"
	stream, err := client.StreamTranslate(context.Background(), connect.NewRequest(&feedsv2.StreamTranslateRequest{
		ArticleId: &articleID,
	}))
	require.NoError(t, err)
	defer func() { _ = stream.Close() }()

	var chunks strings.Builder
	var finalTranslation string
	var finalTargetLang string
	sawFinal := false
	for stream.Receive() {
		msg := stream.Msg()
		if msg.GetChunk() != "" {
			chunks.WriteString(msg.GetChunk())
		}
		if msg.GetIsFinal() {
			sawFinal = true
			finalTranslation = msg.GetFullTranslation()
			finalTargetLang = msg.GetTargetLanguage()
		}
	}
	require.NoError(t, stream.Err())
	assert.True(t, sawFinal)
	assert.Equal(t, "これは翻訳です。", chunks.String())
	assert.Equal(t, "これは翻訳です。", finalTranslation)
	assert.Equal(t, "ja", finalTargetLang)
}
