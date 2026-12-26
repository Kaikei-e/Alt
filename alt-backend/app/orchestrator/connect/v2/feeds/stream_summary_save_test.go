package feeds

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"connectrpc.com/connect"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"alt/config"
	"alt/domain"
	feedsv2 "alt/gen/proto/alt/feeds/v2"
	"alt/gen/proto/alt/feeds/v2/feedsv2connect"
	ppv2 "alt/gen/proto/services/preprocessor/v2"
	"alt/gen/proto/services/preprocessor/v2/preprocessorv2connect"
	"alt/orchestrator/driver/preprocessor_connect"
	"alt/orchestrator/usecase/resolve_article_usecase"
	"alt/shared/usecase/create_summary_version_usecase"
	"alt/utils/logger"
)

const streamedSummary = "An example summary, streamed to the reader."

type streamingPreProcessor struct {
	preprocessorv2connect.UnimplementedPreProcessorServiceHandler
}

func (streamingPreProcessor) StreamSummarize(_ context.Context, _ *connect.Request[ppv2.StreamSummarizeRequest], stream *connect.ServerStream[ppv2.StreamSummarizeResponse]) error {
	if err := stream.Send(&ppv2.StreamSummarizeResponse{Chunk: "data: " + streamedSummary + "\n\n"}); err != nil {
		return err
	}
	return stream.Send(&ppv2.StreamSummarizeResponse{IsFinal: true})
}

type stubSummaryVersions struct {
	created []domain.SummaryVersion
	err     error
}

func (s *stubSummaryVersions) CreateSummaryVersion(_ context.Context, sv domain.SummaryVersion) error {
	if s.err != nil {
		return s.err
	}
	s.created = append(s.created, sv)
	return nil
}

func (s *stubSummaryVersions) MarkSummaryVersionSuperseded(context.Context, uuid.UUID, uuid.UUID, uuid.UUID) (*domain.SummaryVersion, error) {
	return nil, nil
}

func (s *stubSummaryVersions) AppendKnowledgeEvent(context.Context, domain.KnowledgeEvent) (int64, error) {
	return 1, nil
}

func newStreamVersionUsecase(versions *stubSummaryVersions) *create_summary_version_usecase.CreateSummaryVersionUsecase {
	return create_summary_version_usecase.NewCreateSummaryVersionUsecase(versions, versions, versions)
}

// streamSummary runs StreamSummarize against a real pre-processor stream and
// returns the text the reader ends up with.
func streamSummary(t *testing.T, articleID string, versions *stubSummaryVersions) (*stubArticleStore, string) {
	t.Helper()
	logger.InitLogger()

	ppMux := http.NewServeMux()
	ppMux.Handle(preprocessorv2connect.NewPreProcessorServiceHandler(streamingPreProcessor{}))
	pp := httptest.NewServer(ppMux)
	t.Cleanup(pp.Close)

	store := &stubArticleStore{byID: &domain.ArticleContent{
		ID:      articleID,
		Title:   "Example article",
		Content: "Example body text to summarize",
		URL:     "https://example.com/a",
	}}
	handler := NewHandler(FeedHandlerDeps{
		ArticleStore:         store,
		ResolveArticle:       resolve_article_usecase.New(store, &stubExtractor{}),
		PreProcessorClient:   preprocessor_connect.NewConnectPreProcessorClientWithHTTPClient(pp.URL, pp.Client()),
		CreateSummaryVersion: newStreamVersionUsecase(versions),
	}, &config.Config{}, slog.Default())

	userCtx, err := domain.GetUserFromContext(createAuthContext())
	require.NoError(t, err)
	mux := http.NewServeMux()
	mux.Handle(feedsv2connect.NewFeedServiceHandler(handler,
		connect.WithInterceptors(&streamSummarizeTestInterceptor{userCtx: userCtx})))
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	force := true
	stream, err := feedsv2connect.NewFeedServiceClient(srv.Client(), srv.URL).StreamSummarize(t.Context(),
		connect.NewRequest(&feedsv2.StreamSummarizeRequest{ArticleId: &articleID, ForceRefresh: &force}))
	require.NoError(t, err)
	var final string
	for stream.Receive() {
		if stream.Msg().GetIsFinal() {
			final = stream.Msg().GetFullSummary()
		}
	}
	require.NoError(t, stream.Err())
	return store, final
}

func TestStreamSummarize_SavesTheSummaryAndItsVersion(t *testing.T) {
	articleID := uuid.New()
	versions := &stubSummaryVersions{}

	store, final := streamSummary(t, articleID.String(), versions)

	assert.Equal(t, streamedSummary, final)
	assert.Equal(t, articleID.String(), store.savedSummaryID)
	assert.Equal(t, streamedSummary, store.savedSummary)
	require.Len(t, versions.created, 1)
	assert.Equal(t, articleID, versions.created[0].ArticleID)
	assert.Equal(t, streamedSummary, versions.created[0].SummaryText)
}

// A saved summary takes the article off the unsummarized list for good, so one
// saved without a version could never reach Knowledge Home.
func TestStreamSummarize_LeavesTheArticleUnsummarizedWhenItsVersionCannotBeWritten(t *testing.T) {
	versions := &stubSummaryVersions{err: errors.New("data hub unavailable")}

	store, final := streamSummary(t, uuid.NewString(), versions)

	assert.Equal(t, streamedSummary, final, "the reader still gets the text")
	assert.Empty(t, store.savedSummaryID, "the summary must not be saved without its version")
}
