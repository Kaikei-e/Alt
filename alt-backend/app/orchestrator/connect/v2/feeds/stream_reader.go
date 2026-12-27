package feeds

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"connectrpc.com/connect"

	feedsv2 "alt/gen/proto/alt/feeds/v2"
)

const summaryDeadline = 10 * time.Minute

// summaryReader is the person waiting for a summary. Once a send fails they are gone, and the work goes on without them.
type summaryReader struct {
	stream *connect.ServerStream[feedsv2.StreamSummarizeResponse]
	gone   bool
}

func (r *summaryReader) send(articleID, chunk string) {
	if r.gone {
		return
	}
	r.gone = r.stream.Send(&feedsv2.StreamSummarizeResponse{Chunk: chunk, ArticleId: articleID}) != nil
}

// streamPreProcessorSummarize calls the pre-processor streaming API. The stream ends with ctx.
func (h *Handler) streamPreProcessorSummarize(ctx context.Context, content, articleID, title string) (io.ReadCloser, error) {
	if articleID == "" {
		return nil, fmt.Errorf("article_id is required")
	}

	streamCtx, cancel := context.WithCancel(ctx)

	stream, err := h.deps.PreProcessorClient.StreamSummarize(streamCtx, content, articleID, title)
	if err != nil {
		cancel()
		return nil, err
	}

	h.logger.InfoContext(ctx, "pre-processor Connect-RPC stream obtained", "article_id", articleID)

	return &streamReaderWithCancel{
		ReadCloser: stream,
		cancel:     cancel,
	}, nil
}

// streamReaderWithCancel wraps an io.ReadCloser and cancels the context when closed.
type streamReaderWithCancel struct {
	io.ReadCloser
	cancel context.CancelFunc
}

func (s *streamReaderWithCancel) Close() error {
	s.cancel()
	return s.ReadCloser.Close()
}

// streamAndCapture passes the pre-processor stream on to the reader and captures the full summary.
func (h *Handler) streamAndCapture(
	ctx context.Context,
	reader *summaryReader,
	preProcessorStream io.Reader,
	articleID string,
) (string, error) {
	var summaryBuf strings.Builder
	var sseBuf strings.Builder
	responseBuf := make([]byte, 256)
	bytesWritten := 0

	for {
		select {
		case <-ctx.Done():
			h.logger.InfoContext(ctx, "stream cancelled", "article_id", articleID)
			return summaryBuf.String(), ctx.Err()
		default:
		}

		n, err := preProcessorStream.Read(responseBuf)
		if n > 0 {
			bytesWritten += n
			sseBuf.Write(responseBuf[:n])

			for {
				sseData := sseBuf.String()
				splitIdx := strings.Index(sseData, "\n\n")
				if splitIdx == -1 {
					break
				}

				eventStr := sseData[:splitIdx]
				sseBuf.Reset()
				sseBuf.WriteString(sseData[splitIdx+2:])

				dataContent, sseErr := extractSSEEvent(eventStr)
				if sseErr != nil {
					h.logger.ErrorContext(ctx, "upstream SSE error event received", "error", sseErr, "article_id", articleID)
					return "", sseErr
				}
				if dataContent != "" {
					summaryBuf.WriteString(dataContent)

					reader.send(articleID, dataContent)
				}
			}
		}

		if err != nil {
			if err == io.EOF {
				if sseBuf.Len() > 0 {
					dataContent, sseErr := extractSSEEvent(sseBuf.String())
					if sseErr != nil {
						h.logger.ErrorContext(ctx, "upstream SSE error event received at EOF", "error", sseErr, "article_id", articleID)
						return "", sseErr
					}
					if dataContent != "" {
						summaryBuf.WriteString(dataContent)
						reader.send(articleID, dataContent)
					}
				}
				h.logger.InfoContext(ctx, "stream completed", "article_id", articleID, "bytes_written", bytesWritten)
				break
			}
			h.logger.ErrorContext(ctx, "failed to read from stream", "error", err, "article_id", articleID)
			return "", err
		}
	}

	return summaryBuf.String(), nil
}

// streamAndCaptureWithHeartbeat wraps streamAndCapture with heartbeat support before first token.
func (h *Handler) streamAndCaptureWithHeartbeat(
	ctx context.Context,
	reader *summaryReader,
	preProcessorStream io.Reader,
	articleID string,
) (string, error) {
	type readResult struct {
		buf []byte
		n   int
		err error
	}
	firstRead := make(chan readResult, 1)
	initialBuf := make([]byte, 256)
	go func() {
		n, err := preProcessorStream.Read(initialBuf)
		firstRead <- readResult{buf: initialBuf[:n], n: n, err: err}
	}()

	heartbeatTicker := time.NewTicker(30 * time.Second)
	defer heartbeatTicker.Stop()

	var first readResult
	waiting := true
	for waiting {
		select {
		case first = <-firstRead:
			waiting = false
		case <-heartbeatTicker.C:
			reader.send(articleID, "")
		case <-ctx.Done():
			return "", ctx.Err()
		}
	}
	heartbeatTicker.Stop()

	if first.err != nil && !errors.Is(first.err, io.EOF) && first.n == 0 {
		return "", first.err
	}

	var combinedReader io.Reader
	if first.n > 0 {
		combinedReader = io.MultiReader(
			strings.NewReader(string(first.buf[:first.n])),
			preProcessorStream,
		)
	} else {
		combinedReader = preProcessorStream
	}

	if errors.Is(first.err, io.EOF) {
		combinedReader = strings.NewReader(string(first.buf[:first.n]))
	}

	return h.streamAndCapture(ctx, reader, combinedReader, articleID)
}
