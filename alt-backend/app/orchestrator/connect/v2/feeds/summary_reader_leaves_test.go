package feeds

import (
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"alt/config"
	"alt/connect/v2/middleware"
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

// gatedPreProcessor sends its opening chunks, waits for the gate, then finishes.
type gatedPreProcessor struct {
	preprocessorv2connect.UnimplementedPreProcessorServiceHandler
	opening []string
	gate    chan struct{}
}

func (p gatedPreProcessor) StreamSummarize(ctx context.Context, _ *connect.Request[ppv2.StreamSummarizeRequest], stream *connect.ServerStream[ppv2.StreamSummarizeResponse]) error {
	for _, chunk := range p.opening {
		if err := stream.Send(&ppv2.StreamSummarizeResponse{Chunk: "data: " + chunk + "\n\n"}); err != nil {
			return err
		}
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-p.gate:
	}
	for _, chunk := range []string{"middle-", "end"} {
		if err := stream.Send(&ppv2.StreamSummarizeResponse{Chunk: "data: " + chunk + "\n\n"}); err != nil {
			return err
		}
	}
	return stream.Send(&ppv2.StreamSummarizeResponse{IsFinal: true})
}

// summaryLedger records saves the way a database would: a write on a cancelled context is lost.
type summaryLedger struct {
	*stubArticleStore
	mu       sync.Mutex
	saved    []string
	versions []string
}

func (l *summaryLedger) FetchArticleByID(context.Context, string) (*domain.ArticleContent, error) {
	return l.byID, nil
}

func (l *summaryLedger) SaveArticleSummary(ctx context.Context, _, _, _, summary string) error {
	return l.record(ctx, &l.saved, summary)
}

func (l *summaryLedger) CreateSummaryVersion(ctx context.Context, sv domain.SummaryVersion) error {
	return l.record(ctx, &l.versions, sv.SummaryText)
}

func (l *summaryLedger) AppendKnowledgeEvent(context.Context, domain.KnowledgeEvent) (int64, error) {
	return 0, nil
}

func (l *summaryLedger) MarkSummaryVersionSuperseded(context.Context, uuid.UUID, uuid.UUID, uuid.UUID) (*domain.SummaryVersion, error) {
	return nil, nil
}

func (l *summaryLedger) record(ctx context.Context, to *[]string, summary string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	*to = append(*to, summary)
	return nil
}

func (l *summaryLedger) both() ([]string, []string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]string(nil), l.saved...), append([]string(nil), l.versions...)
}

func summaryServer(t *testing.T, pp gatedPreProcessor) (feedsv2connect.FeedServiceClient, *summaryLedger) {
	t.Helper()
	logger.InitLogger()
	quiet := slog.New(slog.DiscardHandler)

	ppMux := http.NewServeMux()
	ppMux.Handle(preprocessorv2connect.NewPreProcessorServiceHandler(pp))
	ppServer := httptest.NewServer(ppMux)
	t.Cleanup(ppServer.Close)

	ledger := &summaryLedger{stubArticleStore: &stubArticleStore{byID: &domain.ArticleContent{
		ID:      uuid.NewString(),
		Title:   "Example article",
		Content: "Example body text to summarize",
		URL:     "https://example.com/a",
	}}}
	handler := NewHandler(FeedHandlerDeps{
		ArticleStore:         ledger,
		ResolveArticle:       resolve_article_usecase.NewWithPolicies(ledger, &stubExtractor{}, stubAllowFetchPolicy{}, stubAllowSourceUse{}),
		PreProcessorClient:   preprocessor_connect.NewConnectPreProcessorClientWithHTTPClient(ppServer.URL, ppServer.Client()),
		CreateSummaryVersion: create_summary_version_usecase.NewCreateSummaryVersionUsecase(ledger, ledger, ledger),
	}, &config.Config{}, quiet)

	userCtx, err := domain.GetUserFromContext(createAuthContext())
	require.NoError(t, err)
	perMinute := config.OperationQuotaConfig{Rate: 100, Window: time.Minute, Burst: 100, MaxInFlight: 2}
	limiter, err := middleware.NewUserQuotaLimiter(config.UserQuotaConfig{
		Summarize: perMinute, AugurChat: perMinute, MorningChat: perMinute, AugurRetrieve: perMinute, ArticleTags: perMinute,
		MaxTrackedUsers: 10,
	}, time.Now, quiet)
	require.NoError(t, err)

	mux := http.NewServeMux()
	mux.Handle(feedsv2connect.NewFeedServiceHandler(handler, connect.WithInterceptors(
		&streamSummarizeTestInterceptor{userCtx: userCtx},
		middleware.NewUserQuotaInterceptor(limiter).Interceptor(),
	)))
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	return feedsv2connect.NewFeedServiceClient(server.Client(), server.URL), ledger
}

func askForSummary(ctx context.Context, t *testing.T, client feedsv2connect.FeedServiceClient) *connect.ServerStreamForClient[feedsv2.StreamSummarizeResponse] {
	t.Helper()
	articleID, force := uuid.NewString(), true
	stream, err := client.StreamSummarize(ctx, connect.NewRequest(&feedsv2.StreamSummarizeRequest{ArticleId: &articleID, ForceRefresh: &force}))
	require.NoError(t, err)
	return stream
}

// readAndLeave reads the given number of frames, then disconnects.
func readAndLeave(t *testing.T, client feedsv2connect.FeedServiceClient, frames int) {
	t.Helper()
	ctx, leave := context.WithCancel(t.Context())
	defer leave()
	stream := askForSummary(ctx, t, client)
	for range frames {
		require.True(t, stream.Receive(), "stream ended early: %v", stream.Err())
	}
}

func TestStreamSummarize_ReaderLeaves_TheWholeSummaryIsStillSaved(t *testing.T) {
	const heartbeat = 1
	for name, tc := range map[string]struct {
		opening []string
		frames  int
		want    string
	}{
		"while the first words are awaited": {nil, heartbeat, "middle-end"},
		"halfway through the summary":       {[]string{"start-"}, heartbeat + 1, "start-middle-end"},
	} {
		t.Run(name, func(t *testing.T) {
			gate := make(chan struct{})
			client, ledger := summaryServer(t, gatedPreProcessor{opening: tc.opening, gate: gate})

			readAndLeave(t, client, tc.frames)
			time.Sleep(200 * time.Millisecond)
			close(gate)

			require.Eventually(t, func() bool {
				_, versions := ledger.both()
				return len(versions) == 1
			}, 3*time.Second, 10*time.Millisecond, "the summary was lost with its reader")
			saved, versions := ledger.both()
			assert.Equal(t, []string{tc.want}, saved)
			assert.Equal(t, []string{tc.want}, versions)
		})
	}
}

func TestStreamSummarize_ReaderStays_GetsTheSummaryThatIsSaved(t *testing.T) {
	gate := make(chan struct{})
	close(gate)
	client, ledger := summaryServer(t, gatedPreProcessor{opening: []string{"start-"}, gate: gate})

	stream := askForSummary(t.Context(), t, client)
	var final string
	for stream.Receive() {
		final = stream.Msg().GetFullSummary()
	}

	require.NoError(t, stream.Err())
	assert.Equal(t, "start-middle-end", final)
	saved, versions := ledger.both()
	assert.Equal(t, []string{final}, saved)
	assert.Equal(t, []string{final}, versions)
}

// A summary left behind keeps its place in the per-user quota, so leaving over and over cannot pile them up.
func TestStreamSummarize_SummariesLeftBehindCountAgainstTheUser(t *testing.T) {
	gate := make(chan struct{})
	client, ledger := summaryServer(t, gatedPreProcessor{opening: []string{"start-"}, gate: gate})

	readAndLeave(t, client, 2)
	readAndLeave(t, client, 2)
	time.Sleep(200 * time.Millisecond)

	third := askForSummary(t.Context(), t, client)
	require.False(t, third.Receive(), "a third summary must not start")
	assert.Equal(t, connect.CodeResourceExhausted, connect.CodeOf(third.Err()))

	close(gate)
	require.Eventually(t, func() bool {
		_, versions := ledger.both()
		return len(versions) == 2
	}, 3*time.Second, 10*time.Millisecond)
	require.Eventually(t, func() bool {
		return askForSummary(t.Context(), t, client).Receive()
	}, 3*time.Second, 10*time.Millisecond, "finished summaries must give their place back")
}
