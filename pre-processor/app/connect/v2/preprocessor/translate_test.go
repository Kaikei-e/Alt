package preprocessor_test

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"connectrpc.com/connect"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"pre-processor/connect/v2/preprocessor"
	"pre-processor/domain"
	preprocessorv2 "pre-processor/gen/proto/services/preprocessor/v2"
	"pre-processor/gen/proto/services/preprocessor/v2/preprocessorv2connect"
	"pre-processor/test/mocks"
	summarizeuc "pre-processor/usecase/summarize"
)

func TestHandler_StreamTranslate(t *testing.T) {
	logger := slog.New(slog.DiscardHandler)

	t.Run("streams translation chunks and terminates with is_final", func(t *testing.T) {
		ctrl := gomock.NewController(t)
		defer ctrl.Finish()

		mockAPIRepo := mocks.NewMockExternalAPIRepository(ctrl)
		mockSummaryRepo := mocks.NewMockSummaryRepository(ctrl)
		mockArticleRepo := mocks.NewMockArticleRepository(ctrl)
		mockJobRepo := mocks.NewMockSummarizeJobRepository(ctrl)

		mockArticleRepo.EXPECT().
			FindByID(gomock.Any(), "art-1").
			Return(&domain.Article{
				ID:      "art-1",
				Title:   "Sample",
				Content: "<h2>Heading</h2><p>Paragraph body.</p>",
				UserID:  "user-1",
			}, nil)

		mockAPIRepo.EXPECT().
			StreamTranslateArticle(
				gomock.Any(),
				gomock.AssignableToTypeOf(&domain.Article{}),
				"ja",
				true,
				"high",
			).
			DoAndReturn(func(_ context.Context, art *domain.Article, _ string, _ bool, _ string) (io.ReadCloser, error) {
				assert.Equal(t, "<h2>Heading</h2><p>Paragraph body.</p>", art.Content)
				return io.NopCloser(strings.NewReader("data: \"見出し\"\n\ndata: \"本文\"\n\n")), nil
			})

		h := preprocessor.NewHandler(mockAPIRepo, mockSummaryRepo, mockArticleRepo, mockJobRepo, logger)
		path, svcHandler := preprocessorv2connect.NewPreProcessorServiceHandler(h)
		mux := http.NewServeMux()
		mux.Handle(path, svcHandler)
		srv := httptest.NewServer(mux)
		defer srv.Close()

		client := preprocessorv2connect.NewPreProcessorServiceClient(srv.Client(), srv.URL)
		stream, err := client.StreamTranslate(context.Background(), connect.NewRequest(&preprocessorv2.StreamTranslateRequest{
			ArticleId:    "art-1",
			ForceRefresh: true,
		}))
		require.NoError(t, err)
		defer func() { _ = stream.Close() }()

		var combined strings.Builder
		sawFinal := false
		for stream.Receive() {
			msg := stream.Msg()
			if msg.GetIsFinal() {
				sawFinal = true
				break
			}
			combined.WriteString(msg.GetChunk())
		}
		require.NoError(t, stream.Err())
		assert.True(t, sawFinal)
		assert.Equal(t, "data: \"見出し\"\n\ndata: \"本文\"\n\n", combined.String())
	})

	t.Run("rejects unsupported target_language with InvalidArgument", func(t *testing.T) {
		ctrl := gomock.NewController(t)
		defer ctrl.Finish()

		h := preprocessor.NewHandler(
			mocks.NewMockExternalAPIRepository(ctrl),
			mocks.NewMockSummaryRepository(ctrl),
			mocks.NewMockArticleRepository(ctrl),
			mocks.NewMockSummarizeJobRepository(ctrl),
			logger,
		)

		err := h.StreamTranslate(context.Background(), connect.NewRequest(&preprocessorv2.StreamTranslateRequest{
			ArticleId:      "art-2",
			TargetLanguage: "de",
		}), nil)
		require.Error(t, err)
		assert.Equal(t, connect.CodeInvalidArgument, connect.CodeOf(err))
	})

	t.Run("translate lock is independent from summarize lock", func(t *testing.T) {
		ctrl := gomock.NewController(t)
		defer ctrl.Finish()

		releaseSummary, ok := summarizeuc.TryAcquireLock("art-lock-test")
		require.True(t, ok)
		defer releaseSummary()

		releaseTranslation, ok := summarizeuc.TryAcquireTranslateLock("art-lock-test:ja")
		require.True(t, ok)
		_, ok = summarizeuc.TryAcquireTranslateLock("art-lock-test:ja")
		assert.False(t, ok)
		releaseTranslation()
		releaseTranslation, ok = summarizeuc.TryAcquireTranslateLock("art-lock-test:ja")
		require.True(t, ok)
		releaseTranslation()
	})
}
