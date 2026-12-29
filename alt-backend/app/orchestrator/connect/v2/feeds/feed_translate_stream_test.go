package feeds

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"connectrpc.com/connect"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/encoding/protojson"

	"alt/config"
	"alt/domain"
	feedsv2 "alt/gen/proto/alt/feeds/v2"
	"alt/gen/proto/alt/feeds/v2/feedsv2connect"
	"alt/orchestrator/driver/preprocessor_connect"
	"alt/orchestrator/usecase/resolve_article_usecase"
	"alt/utils/logger"
)

// timedEvent is one SSE event that news-creator sends after a silence.
type timedEvent struct {
	silence time.Duration
	sse     string
}

type translateRun struct {
	messages    []*feedsv2.StreamTranslateResponse
	streamError string
	elapsed     time.Duration
	upstreamCtx context.Context
}

func (r translateRun) final() *feedsv2.StreamTranslateResponse {
	if len(r.messages) == 0 || !r.messages[len(r.messages)-1].GetIsFinal() {
		return nil
	}
	return r.messages[len(r.messages)-1]
}

// runTranslate serves one StreamTranslate call against a scripted pre-processor. It must run in a synctest bubble.
func runTranslate(t *testing.T, ctx context.Context, hang bool, events ...timedEvent) translateRun {
	t.Helper()
	logger.InitLogger()
	var run translateRun

	upstream := &fakeUpstreamHTTPClient{doFunc: func(req *http.Request) (*http.Response, error) {
		run.upstreamCtx = req.Context()
		body, w := io.Pipe()
		go func() {
			for _, event := range events {
				select {
				case <-time.After(event.silence):
				case <-req.Context().Done():
					_ = w.CloseWithError(req.Context().Err())
					return
				}
				payload, _ := json.Marshal(map[string]string{"chunk": event.sse})
				if _, err := w.Write(encodeConnectFrame(t, 0, string(payload))); err != nil {
					return
				}
			}
			if hang {
				<-req.Context().Done()
				_ = w.CloseWithError(req.Context().Err())
				return
			}
			_, _ = w.Write(encodeConnectFrame(t, 0, `{"isFinal":true}`))
			_, _ = w.Write(encodeConnectFrame(t, 2, `{}`))
			_ = w.Close()
		}()
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": []string{"application/connect+json"}},
			Body:       body,
		}, nil
	}}

	store := &stubArticleStore{byID: &domain.ArticleContent{
		ID: "art-1", Title: "Title", Content: "An English article to translate.", URL: "https://example.com/art-1",
	}}
	handler := NewHandler(FeedHandlerDeps{
		ArticleStore:       store,
		ResolveArticle:     resolve_article_usecase.New(store, &stubExtractor{}, stubAllowFetchPolicy{}, stubAllowSourceUse{}),
		PreProcessorClient: preprocessor_connect.NewConnectPreProcessorClientWithHTTPClient("https://pre-processor:9443", upstream),
	}, &config.Config{}, slog.Default())
	userCtx, err := domain.GetUserFromContext(createAuthContext())
	require.NoError(t, err)
	_, svcHandler := feedsv2connect.NewFeedServiceHandler(handler,
		connect.WithInterceptors(&streamSummarizeTestInterceptor{userCtx: userCtx}))

	req := httptest.NewRequestWithContext(ctx, http.MethodPost, feedsv2connect.FeedServiceStreamTranslateProcedure,
		bytes.NewReader(encodeConnectFrame(t, 0, `{"articleId":"art-1"}`)))
	req.Header.Set("Content-Type", "application/connect+json")
	rec := httptest.NewRecorder()
	started := time.Now()
	svcHandler.ServeHTTP(rec, req)
	run.elapsed = time.Since(started)

	for body := rec.Body.Bytes(); len(body) >= 5; {
		size := binary.BigEndian.Uint32(body[1:5])
		flag, payload := body[0], body[5:5+size]
		body = body[5+size:]
		if flag == 2 {
			run.streamError = string(payload)
			continue
		}
		msg := &feedsv2.StreamTranslateResponse{}
		require.NoError(t, protojson.Unmarshal(payload, msg))
		run.messages = append(run.messages, msg)
	}
	return run
}

const heartbeat = ":\n\n"

func TestStreamTranslate_RunsPastTenMinutesWhileTheUpstreamKeepsSending(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var events []timedEvent
		for range 60 {
			events = append(events, timedEvent{15 * time.Second, `data: "x"` + "\n\n"})
		}

		run := runTranslate(t, t.Context(), false, events...)

		require.NotNil(t, run.final(), "stream ended with %s", run.streamError)
		assert.Equal(t, strings.Repeat("x", 60), run.final().GetFullTranslation())
	})
}

func TestStreamTranslate_ForwardsHeartbeatsBetweenChunks(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		run := runTranslate(t, t.Context(), false,
			timedEvent{time.Second, `data: "first"` + "\n\n"},
			timedEvent{15 * time.Second, heartbeat},
			timedEvent{15 * time.Second, heartbeat},
			timedEvent{15 * time.Second, `data: "second"` + "\n\n"},
		)

		require.NotNil(t, run.final())
		var chunks []string
		for _, msg := range run.messages[:len(run.messages)-1] {
			if msg.GetChunk() != "" || len(chunks) > 0 {
				chunks = append(chunks, msg.GetChunk())
			}
		}
		assert.Equal(t, []string{"first", "", "", "second"}, chunks)
		assert.Equal(t, "firstsecond", run.final().GetFullTranslation())
	})
}

func TestStreamTranslate_ReportsThatOnlyTheFirstPartWasTranslated(t *testing.T) {
	text := timedEvent{time.Second, `data: "first part"` + "\n\n"}
	cases := map[string]struct {
		events []timedEvent
		want   bool
	}{
		"marked by the upstream": {[]timedEvent{text, {0, "event: truncated\ndata: \"\"\n\n"}}, true},
		"whole article":          {[]timedEvent{text}, false},
		"the word in the text":   {[]timedEvent{text, {0, `data: "event: truncated"` + "\n\n"}}, false},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				run := runTranslate(t, t.Context(), false, tc.events...)

				require.NotNil(t, run.final(), "stream ended with %s", run.streamError)
				assert.Equal(t, tc.want, run.final().GetIsTruncated())
				assert.True(t, strings.HasPrefix(run.final().GetFullTranslation(), "first part"))
				if tc.want {
					assert.Equal(t, "first part", run.final().GetFullTranslation())
				}
			})
		})
	}
}

func TestStreamTranslate_StopsTheUpstreamWhenTheReaderLeaves(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		time.AfterFunc(20*time.Second, cancel)

		run := runTranslate(t, ctx, true,
			timedEvent{time.Second, `data: "first"` + "\n\n"},
			timedEvent{15 * time.Second, heartbeat},
		)

		assert.Nil(t, run.final())
		require.Error(t, run.upstreamCtx.Err(), "the upstream must not keep translating")
		assert.Equal(t, 20*time.Second, run.elapsed)
	})
}

func TestStreamTranslate_FailsWhenTheUpstreamGoesSilent(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		run := runTranslate(t, t.Context(), true, timedEvent{time.Second, `data: "first"` + "\n\n"})

		assert.Nil(t, run.final(), "a cut translation must not look complete")
		assert.Contains(t, run.streamError, `"error"`)
		assert.Equal(t, 61*time.Second, run.elapsed)
		require.Error(t, run.upstreamCtx.Err())
	})
}
