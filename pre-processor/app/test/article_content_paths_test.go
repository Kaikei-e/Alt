package test

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/google/uuid"
	"github.com/labstack/echo/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"pre-processor/config"
	"pre-processor/connect/v2/preprocessor"
	"pre-processor/domain"
	preprocessorv2 "pre-processor/gen/proto/services/preprocessor/v2"
	"pre-processor/gen/proto/services/preprocessor/v2/preprocessorv2connect"
	"pre-processor/handler"
	"pre-processor/repository"
	"pre-processor/service"
	"pre-processor/test/mocks"
)

const (
	contentPathArticleID = "article-1"
	contentPathSummary   = "架空の見出し部品の使い方をまとめた要約。"
	codeSample           = "<h1>Hello</h1>"
)

var prose = []string{
	"この文章は、架空の見出し部品の使い方を順番に説明するために書いた例文である。",
	"最初に、部品を画面の一番上に一つだけ置き、読む人が主題をすぐに見つけられるようにする。",
	"次の例は、部品が最後に書き出す文字列をそのまま示したものである。",
	"書き出した文字列は、別の画面に貼り付けても同じ見た目になることを確かめてある。",
	"最後に、部品を二つ以上置いたときに読み上げの順番が崩れる問題と、その避け方をまとめる。",
}

// contentPath is one way an article reaches news-creator.
type contentPath struct {
	name string
	run  func(t *testing.T, p contentPathDeps)
}

type contentPathDeps struct {
	api      repository.ExternalAPIRepository
	articles *mocks.MockArticleRepository
	saved    *mocks.MockSummaryRepository
	jobs     *mocks.MockSummarizeJobRepository
	article  *domain.Article
	logger   *slog.Logger
}

func (p contentPathDeps) connectClient(t *testing.T) preprocessorv2connect.PreProcessorServiceClient {
	t.Helper()
	path, h := preprocessorv2connect.NewPreProcessorServiceHandler(
		preprocessor.NewHandler(p.api, p.saved, p.articles, p.jobs, p.logger))
	mux := http.NewServeMux()
	mux.Handle(path, h)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return preprocessorv2connect.NewPreProcessorServiceClient(srv.Client(), srv.URL)
}

func (p contentPathDeps) post(t *testing.T, path string) {
	t.Helper()
	h := handler.NewSummarizeHandler(p.api, p.saved, p.articles, p.jobs, p.logger)
	e := echo.New()
	e.POST("/api/v1/summarize", h.HandleSummarize)
	e.POST("/api/v1/summarize/stream", h.HandleStreamSummarize)
	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, path,
		strings.NewReader(`{"article_id":"`+contentPathArticleID+`"}`))
	req.Header.Set(echo.HeaderContentType, echo.MIMEApplicationJSON)
	e.ServeHTTP(httptest.NewRecorder(), req)
}

func (p contentPathDeps) processQueue(t *testing.T) {
	t.Helper()
	p.jobs.EXPECT().RecoverStuckJobs(gomock.Any()).Return(int64(0), nil).AnyTimes()
	job := &domain.SummarizeJob{
		JobID: uuid.New(), ArticleID: contentPathArticleID, MaxRetries: 3, Origin: domain.SummarizeOriginSystem,
	}
	gomock.InOrder(
		p.jobs.EXPECT().DequeueJobs(gomock.Any(), gomock.Any()).Return([]*domain.SummarizeJob{job}, nil),
		p.jobs.EXPECT().DequeueJobs(gomock.Any(), gomock.Any()).Return(nil, nil).AnyTimes(),
	)
	p.jobs.EXPECT().HoldsLease(gomock.Any(), job).Return(true, nil).AnyTimes()
	p.jobs.EXPECT().UpdateJobStatus(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).
		Return(nil).AnyTimes()
	worker := service.NewSummarizeQueueWorker(p.jobs, p.articles, p.api, p.saved, p.logger)
	require.NoError(t, worker.ProcessQueue(t.Context(), func(context.Context) (bool, error) { return false, nil }))
}

func contentPaths() []contentPath {
	return []contentPath{
		{"queue worker", func(t *testing.T, p contentPathDeps) { p.processQueue(t) }},
		{"batch summarizer", func(t *testing.T, p contentPathDeps) {
			p.articles.EXPECT().FindForSummarization(gomock.Any(), gomock.Any(), gomock.Any()).
				Return([]*domain.Article{p.article}, nil, nil)
			_, err := service.NewArticleSummarizerService(p.articles, p.saved, p.api, p.logger).
				SummarizeArticles(t.Context(), 1)
			require.NoError(t, err)
		}},
		{"REST summarize", func(t *testing.T, p contentPathDeps) { p.post(t, "/api/v1/summarize") }},
		{"REST stream", func(t *testing.T, p contentPathDeps) { p.post(t, "/api/v1/summarize/stream") }},
		{"Connect Summarize", func(t *testing.T, p contentPathDeps) {
			_, _ = p.connectClient(t).Summarize(t.Context(), connect.NewRequest(
				&preprocessorv2.SummarizeRequest{ArticleId: contentPathArticleID}))
		}},
		{"Connect StreamSummarize", func(t *testing.T, p contentPathDeps) {
			stream, err := p.connectClient(t).StreamSummarize(t.Context(), connect.NewRequest(
				&preprocessorv2.StreamSummarizeRequest{ArticleId: contentPathArticleID}))
			require.NoError(t, err)
			for stream.Receive() {
				continue
			}
			_ = stream.Close()
		}},
		{"Connect StreamTranslate", func(t *testing.T, p contentPathDeps) {
			stream, err := p.connectClient(t).StreamTranslate(t.Context(), connect.NewRequest(
				&preprocessorv2.StreamTranslateRequest{ArticleId: contentPathArticleID}))
			require.NoError(t, err)
			for stream.Receive() {
				continue
			}
			_ = stream.Close()
		}},
	}
}

// contentSentToNewsCreator runs one path over a stored article; it returns what was sent and what was saved.
func contentSentToNewsCreator(t *testing.T, path contentPath, content string) (received, summaries []string) {
	t.Helper()
	newsCreator := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Content string `json:"content"`
			Stream  bool   `json:"stream"`
		}
		assert.NoError(t, json.NewDecoder(r.Body).Decode(&body))
		received = append(received, body.Content)
		if body.Stream {
			_, _ = w.Write([]byte("data: \"" + contentPathSummary + "\"\n\n"))
			return
		}
		assert.NoError(t, json.NewEncoder(w).Encode(map[string]any{
			"success": true, "article_id": contentPathArticleID, "summary": contentPathSummary,
		}))
	}))
	defer newsCreator.Close()

	ctrl := gomock.NewController(t)
	logger := slog.New(slog.DiscardHandler)
	cfg := &config.Config{NewsCreator: config.NewsCreatorConfig{
		Host: newsCreator.URL, APIPath: "/api/v1/summarize", Timeout: 5 * time.Second,
	}}
	deps := contentPathDeps{
		api:      repository.NewExternalAPIRepository(cfg, logger, newsCreator.Client()),
		articles: mocks.NewMockArticleRepository(ctrl),
		saved:    mocks.NewMockSummaryRepository(ctrl),
		jobs:     mocks.NewMockSummarizeJobRepository(ctrl),
		article:  &domain.Article{ID: contentPathArticleID, UserID: "user-1", Title: "見出し部品", Content: content},
		logger:   logger,
	}
	deps.articles.EXPECT().FindByID(gomock.Any(), contentPathArticleID).Return(deps.article, nil).AnyTimes()
	deps.saved.EXPECT().Create(gomock.Any(), gomock.Any()).
		DoAndReturn(func(_ context.Context, s *domain.ArticleSummary) error {
			summaries = append(summaries, s.SummaryJapanese)
			return nil
		}).AnyTimes()

	path.run(t, deps)
	return received, summaries
}

func paragraphs(open, closing, sep string) string {
	parts := make([]string, len(prose))
	for i, s := range prose {
		parts[i] = open + s + closing
	}
	return strings.Join(parts, sep)
}

func TestNewsCreatorReceivesTheWholeArticle(t *testing.T) {
	htmlWithoutCode := "<div><h2>見出し部品</h2>" + paragraphs("<p>", "</p>", "") + "</div>"
	htmlWithCode := strings.Replace(htmlWithoutCode, prose[2]+"</p>",
		prose[2]+"</p><pre><code>&lt;h1&gt;Hello&lt;/h1&gt;</code></pre>", 1)
	textWithCode := strings.Replace(paragraphs("", "", "\n\n"), prose[2], prose[2]+"\n\n"+codeSample, 1)

	cases := []struct {
		name, content string
		hasCode       bool
	}{
		{"stored as HTML", htmlWithoutCode, false},
		{"stored as HTML with a code sample", htmlWithCode, true},
		{"stored as extracted text with a code sample", textWithCode, true},
	}
	for _, path := range contentPaths() {
		for _, tc := range cases {
			t.Run(path.name+"/"+tc.name, func(t *testing.T) {
				received, _ := contentSentToNewsCreator(t, path, tc.content)

				require.Len(t, received, 1, "news-creator must be asked exactly once")
				for _, sentence := range prose {
					assert.Contains(t, received[0], sentence)
				}
				rest := received[0]
				if tc.hasCode {
					assert.Contains(t, rest, codeSample)
					rest = strings.ReplaceAll(rest, codeSample, "")
				}
				assert.NotContains(t, rest, "<", "markup of the page must not reach the model")
			})
		}
	}
}

func TestTooShortIsDecidedOnTheTextTheModelGets(t *testing.T) {
	padding := `<p class="` + strings.Repeat("spacer ", 40) + `">短い案内。</p>`
	cases := []struct {
		name, content, wantSummary string
		wantRequests               int
	}{
		{
			"long markup around a short text", padding,
			domain.PlaceholderTooShort, 0,
		},
		{
			"long text around a code sample",
			strings.Replace(paragraphs("<p>", "</p>", ""), "</p>", "</p><pre>&lt;h1&gt;Hello&lt;/h1&gt;</pre>", 1),
			contentPathSummary, 1,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			received, summaries := contentSentToNewsCreator(t, contentPaths()[0], tc.content)

			assert.Len(t, received, tc.wantRequests)
			assert.Equal(t, []string{tc.wantSummary}, summaries)
		})
	}
}
