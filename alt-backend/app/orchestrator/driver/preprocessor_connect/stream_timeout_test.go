package preprocessor_connect

import (
	"context"
	"fmt"
	"io"
	"math"
	"net/http"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"connectrpc.com/connect"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const testUnaryTimeout = 60 * time.Second

// scriptedTransport sends one message after each silence, then finishes the stream or, with hang set, stays silent.
type scriptedTransport struct {
	headerDelay time.Duration
	silences    []time.Duration
	hang        bool
	upstreamCtx context.Context
}

func (s *scriptedTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	s.upstreamCtx = req.Context()
	select {
	case <-time.After(s.headerDelay):
	case <-req.Context().Done():
		return nil, req.Context().Err()
	}
	body, upstream := io.Pipe()
	go s.write(req.Context(), upstream)
	return &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": []string{"application/connect+json"}},
		Body:       body,
		Request:    req,
	}, nil
}

func (s *scriptedTransport) write(ctx context.Context, upstream *io.PipeWriter) {
	for i, silence := range s.silences {
		select {
		case <-time.After(silence):
		case <-ctx.Done():
			_ = upstream.CloseWithError(ctx.Err())
			return
		}
		if _, err := upstream.Write(frame(0, fmt.Sprintf(`{"chunk":"%d,"}`, i))); err != nil {
			return
		}
	}
	if s.hang {
		<-ctx.Done()
		_ = upstream.CloseWithError(ctx.Err())
		return
	}
	_, _ = upstream.Write(append(frame(0, `{"isFinal":true}`), frame(2, `{}`)...))
	_ = upstream.Close()
}

func frame(flag byte, payload string) []byte {
	size := len(payload)
	if size > math.MaxUint8 {
		panic("frame: payload does not fit a one-byte length")
	}
	return append([]byte{flag, 0, 0, 0, byte(size)}, payload...)
}

func every(interval time.Duration, count int) []time.Duration {
	silences := make([]time.Duration, count)
	for i := range silences {
		silences[i] = interval
	}
	return silences
}

type openStream func(ctx context.Context, c *ConnectPreProcessorClient) (io.ReadCloser, error)

func eachStream(t *testing.T, run func(t *testing.T, open openStream)) {
	t.Helper()
	streams := map[string]openStream{
		"summarize": func(ctx context.Context, c *ConnectPreProcessorClient) (io.ReadCloser, error) {
			return c.StreamSummarize(ctx, "content", "art-1", "title")
		},
		"translate": func(ctx context.Context, c *ConnectPreProcessorClient) (io.ReadCloser, error) {
			return c.StreamTranslate(ctx, "content", "art-1", "title", "ja", false)
		},
	}
	for name, open := range streams {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) { run(t, open) })
		})
	}
}

func clientFor(transport http.RoundTripper) *ConnectPreProcessorClient {
	return NewConnectPreProcessorClientWithHTTPClient("https://pre-processor:9443",
		&http.Client{Timeout: testUnaryTimeout, Transport: transport})
}

func TestStream_LongerThanTheUnaryTimeoutIsReadToTheEnd(t *testing.T) {
	eachStream(t, func(t *testing.T, open openStream) {
		transport := &scriptedTransport{silences: every(10*time.Second, 30)}

		stream, err := open(t.Context(), clientFor(transport))
		require.NoError(t, err)
		body, err := io.ReadAll(stream)

		require.NoError(t, err, "a stream that keeps sending must not be cut")
		assert.Equal(t, 30, strings.Count(string(body), ","))
		require.NoError(t, stream.Close())
	})
}

func TestStream_IsCutAfterOneMinuteOfSilence(t *testing.T) {
	eachStream(t, func(t *testing.T, open openStream) {
		transport := &scriptedTransport{silences: every(50*time.Second, 2), hang: true}
		started := time.Now()

		stream, err := open(t.Context(), clientFor(transport))
		require.NoError(t, err)
		body, err := io.ReadAll(stream)

		assert.Equal(t, connect.CodeDeadlineExceeded, connect.CodeOf(err), "got %v", err)
		assert.Equal(t, "0,1,", string(body))
		assert.Equal(t, 160*time.Second, time.Since(started))
		require.Error(t, transport.upstreamCtx.Err(), "the upstream request must be released")
		_ = stream.Close()
	})
}

func TestStream_IsCutWhenTheUpstreamNeverAnswers(t *testing.T) {
	eachStream(t, func(t *testing.T, open openStream) {
		started := time.Now()

		_, err := open(t.Context(), clientFor(&scriptedTransport{headerDelay: time.Hour}))

		assert.Equal(t, connect.CodeDeadlineExceeded, connect.CodeOf(err), "got %v", err)
		assert.Equal(t, time.Minute, time.Since(started))
	})
}

func TestStream_TimeSpentByTheReaderIsNotUpstreamSilence(t *testing.T) {
	eachStream(t, func(t *testing.T, open openStream) {
		stream, err := open(t.Context(), clientFor(&scriptedTransport{silences: every(time.Second, 3)}))
		require.NoError(t, err)

		first := make([]byte, 16)
		n, err := stream.Read(first)
		require.NoError(t, err)
		time.Sleep(5 * time.Minute)
		rest, err := io.ReadAll(stream)

		require.NoError(t, err)
		assert.Equal(t, "0,1,2,", string(first[:n])+string(rest))
		require.NoError(t, stream.Close())
	})
}

func TestStream_CallerCancelStopsASilentUpstreamAtOnce(t *testing.T) {
	eachStream(t, func(t *testing.T, open openStream) {
		transport := &scriptedTransport{silences: every(time.Second, 1), hang: true}
		ctx, cancel := context.WithCancel(t.Context())
		started := time.Now()

		stream, err := open(ctx, clientFor(transport))
		require.NoError(t, err)
		time.AfterFunc(5*time.Second, cancel)
		_, err = io.ReadAll(stream)

		assert.Equal(t, connect.CodeCanceled, connect.CodeOf(err), "got %v", err)
		assert.Equal(t, 5*time.Second, time.Since(started))
		require.Error(t, transport.upstreamCtx.Err())
		_ = stream.Close()
	})
}

func TestStream_CloseReleasesASilentUpstream(t *testing.T) {
	eachStream(t, func(t *testing.T, open openStream) {
		transport := &scriptedTransport{silences: every(time.Second, 1), hang: true}

		stream, err := open(t.Context(), clientFor(transport))
		require.NoError(t, err)
		_, err = stream.Read(make([]byte, 16))
		require.NoError(t, err)
		started := time.Now()
		_ = stream.Close()

		require.Error(t, transport.upstreamCtx.Err())
		assert.Zero(t, time.Since(started))
	})
}

func TestUnaryCall_KeepsTheWholeRequestTimeout(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		started := time.Now()

		_, err := clientFor(&scriptedTransport{headerDelay: time.Hour}).Summarize(t.Context(), "content", "art-1", "title")

		assert.Equal(t, connect.CodeDeadlineExceeded, connect.CodeOf(err), "got %v", err)
		assert.Equal(t, testUnaryTimeout, time.Since(started))
	})
}
