package preprocessor_test

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"pre-processor/connect/v2/preprocessor"
	"pre-processor/domain"
	preprocessorv2 "pre-processor/gen/proto/services/preprocessor/v2"
	"pre-processor/gen/proto/services/preprocessor/v2/preprocessorv2connect"
	"pre-processor/test/mocks"
)

func TestHandler_StreamSummarize_SendsThePublishedDate(t *testing.T) {
	publishedAt := time.Date(2026, 3, 25, 9, 30, 0, 0, time.UTC)
	ctrl := gomock.NewController(t)
	mockAPIRepo := mocks.NewMockExternalAPIRepository(ctrl)
	mockArticleRepo := mocks.NewMockArticleRepository(ctrl)

	mockArticleRepo.EXPECT().
		FindByID(gomock.Any(), "stream-dated").
		Return(&domain.Article{ID: "stream-dated", Content: "Stored body.", UserID: "user-1", PublishedAt: publishedAt}, nil)
	mockAPIRepo.EXPECT().
		StreamSummarizeArticle(gomock.Any(), gomock.Any(), "high").
		DoAndReturn(func(_ context.Context, article *domain.Article, _ string) (io.ReadCloser, error) {
			assert.Equal(t, publishedAt, article.PublishedAt)
			return io.NopCloser(strings.NewReader("data: \"要約\"\n\n")), nil
		})

	h := preprocessor.NewHandler(mockAPIRepo, mocks.NewMockSummaryRepository(ctrl), mockArticleRepo,
		mocks.NewMockSummarizeJobRepository(ctrl), slog.New(slog.DiscardHandler))
	mux := http.NewServeMux()
	mux.Handle(preprocessorv2connect.NewPreProcessorServiceHandler(h))
	srv := httptest.NewServer(mux)
	defer srv.Close()

	stream, err := preprocessorv2connect.NewPreProcessorServiceClient(srv.Client(), srv.URL).
		StreamSummarize(context.Background(), connect.NewRequest(&preprocessorv2.StreamSummarizeRequest{ArticleId: "stream-dated"}))
	require.NoError(t, err)
	defer func() { _ = stream.Close() }()

	var received strings.Builder
	for stream.Receive() {
		received.WriteString(stream.Msg().GetChunk())
	}
	require.NoError(t, stream.Err())
	assert.Contains(t, received.String(), "要約")
}
