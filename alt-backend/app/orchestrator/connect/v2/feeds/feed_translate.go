package feeds

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"connectrpc.com/connect"

	"alt/connect/errorhandler"
	"alt/connect/v2/middleware"
	"alt/domain"
	feedsv2 "alt/gen/proto/alt/feeds/v2"
)

func normalizeTargetLanguage(raw string) (string, error) {
	lang := strings.TrimSpace(strings.ToLower(raw))
	if lang == "" {
		return "ja", nil
	}
	switch lang {
	case "ja", "en":
		return lang, nil
	default:
		return "", fmt.Errorf("unsupported target_language: %s", lang)
	}
}

// StreamTranslate streams article translation in real-time via pre-processor -> news-creator.
func (h *Handler) StreamTranslate(
	ctx context.Context,
	req *connect.Request[feedsv2.StreamTranslateRequest],
	stream *connect.ServerStream[feedsv2.StreamTranslateResponse],
) error {
	if _, err := middleware.GetUserContext(ctx); err != nil {
		return connect.NewError(connect.CodeUnauthenticated, nil)
	}

	feedURL := ""
	if req.Msg.FeedUrl != nil {
		feedURL = req.Msg.GetFeedUrl()
	}
	articleID := ""
	if req.Msg.ArticleId != nil {
		articleID = req.Msg.GetArticleId()
	}
	if feedURL == "" && articleID == "" {
		return connect.NewError(connect.CodeInvalidArgument,
			fmt.Errorf("feed_url or article_id is required"))
	}

	rawLang := ""
	if req.Msg.TargetLanguage != nil {
		rawLang = req.Msg.GetTargetLanguage()
	}
	targetLang, err := normalizeTargetLanguage(rawLang)
	if err != nil {
		return connect.NewError(connect.CodeInvalidArgument, err)
	}

	content := ""
	if req.Msg.Content != nil {
		content = req.Msg.GetContent()
	}
	title := ""
	if req.Msg.Title != nil {
		title = req.Msg.GetTitle()
	}

	resolvedArticleID, resolvedTitle, resolvedContent, err := h.resolveArticle(ctx, feedURL, articleID, content, title)
	if err != nil {
		if errors.Is(err, domain.ErrArticleNotFound) {
			return connect.NewError(connect.CodeNotFound, errors.New("article not found"))
		}
		if mappedErr := mapFetchPolicyConnectError(err); mappedErr != nil {
			return mappedErr
		}
		return errorhandler.HandleUpstreamError(ctx, h.logger, err, "StreamTranslate.ResolveArticle")
	}

	if resolvedContent == "" {
		return connect.NewError(connect.CodeInvalidArgument,
			fmt.Errorf("content cannot be empty for translation"))
	}

	forceRefresh := req.Msg.ForceRefresh != nil && req.Msg.GetForceRefresh()

	h.logger.InfoContext(ctx, "starting stream translation",
		"article_id", resolvedArticleID,
		"target_language", targetLang,
		"force_refresh", forceRefresh,
		"content_length", len(resolvedContent))

	// Immediate heartbeat to start the HTTP response and reset proxy idle timers.
	if sendErr := stream.Send(&feedsv2.StreamTranslateResponse{
		Chunk:          "",
		IsFinal:        false,
		ArticleId:      resolvedArticleID,
		TargetLanguage: targetLang,
	}); sendErr != nil {
		return sendErr
	}

	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	type ppTranslateResult struct {
		stream io.ReadCloser
		err    error
	}
	ppCh := make(chan ppTranslateResult)
	go func() {
		s, e := h.streamPreProcessorTranslate(ctx, resolvedContent, resolvedArticleID, resolvedTitle, targetLang, forceRefresh)
		select {
		case ppCh <- ppTranslateResult{stream: s, err: e}:
		case <-ctx.Done():
			if s != nil {
				if closeErr := s.Close(); closeErr != nil {
					h.logger.DebugContext(ctx, "failed to close pre-processor translate stream", "error", closeErr)
				}
			}
		}
	}()

	heartbeatTicker := time.NewTicker(15 * time.Second)
	var preProcessorStream io.ReadCloser
waitLoop:
	for {
		select {
		case result := <-ppCh:
			if result.err != nil {
				heartbeatTicker.Stop()
				var connectErr *connect.Error
				if errors.As(result.err, &connectErr) {
					return connectErr
				}
				return errorhandler.HandleUpstreamError(ctx, h.logger, result.err, "StreamTranslate.StartStream")
			}
			preProcessorStream = result.stream
			break waitLoop
		case <-heartbeatTicker.C:
			if sendErr := stream.Send(&feedsv2.StreamTranslateResponse{
				Chunk:          "",
				IsFinal:        false,
				ArticleId:      resolvedArticleID,
				TargetLanguage: targetLang,
			}); sendErr != nil {
				heartbeatTicker.Stop()
				return sendErr
			}
		case <-ctx.Done():
			heartbeatTicker.Stop()
			return ctx.Err()
		}
	}
	heartbeatTicker.Stop()

	defer func() {
		if closeErr := preProcessorStream.Close(); closeErr != nil {
			h.logger.DebugContext(ctx, "failed to close pre-processor translate stream", "error", closeErr)
		}
	}()

	fullTranslation, truncated, err := h.streamTranslateAndCaptureWithHeartbeat(ctx, stream, preProcessorStream, resolvedArticleID, targetLang)
	if err != nil {
		return errorhandler.HandleUpstreamError(ctx, h.logger, err, "StreamTranslate.Streaming")
	}

	return stream.Send(&feedsv2.StreamTranslateResponse{
		Chunk:           "",
		IsFinal:         true,
		ArticleId:       resolvedArticleID,
		IsCached:        false,
		FullTranslation: &fullTranslation,
		TargetLanguage:  targetLang,
		IsTruncated:     truncated,
	})
}

func (h *Handler) streamPreProcessorTranslate(
	ctx context.Context,
	content, articleID, title, targetLanguage string,
	forceRefresh bool,
) (io.ReadCloser, error) {
	if articleID == "" {
		return nil, fmt.Errorf("article_id is required")
	}

	streamCtx, cancel := context.WithCancel(ctx)
	stream, err := h.deps.PreProcessorClient.StreamTranslate(streamCtx, content, articleID, title, targetLanguage, forceRefresh)
	if err != nil {
		cancel()
		if ctx.Err() != nil {
			return nil, fmt.Errorf("client disconnected during translate stream setup: %w", ctx.Err())
		}
		return nil, err
	}
	if ctx.Err() != nil {
		cancel()
		_ = stream.Close()
		return nil, fmt.Errorf("client disconnected during translate stream setup: %w", ctx.Err())
	}

	return &streamReaderWithCancel{
		ReadCloser: stream,
		cancel:     cancel,
	}, nil
}

func (h *Handler) streamTranslateAndCapture(
	ctx context.Context,
	stream *connect.ServerStream[feedsv2.StreamTranslateResponse],
	preProcessorStream io.Reader,
	articleID string,
	targetLang string,
) (translation string, truncated bool, err error) {
	var translationBuf strings.Builder
	var sseBuf strings.Builder
	responseBuf := make([]byte, 512)

	for {
		select {
		case <-ctx.Done():
			return translationBuf.String(), truncated, ctx.Err()
		default:
		}

		n, err := preProcessorStream.Read(responseBuf)
		if n > 0 {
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
					h.logger.ErrorContext(ctx, "upstream translate SSE error event received", "error", sseErr, "article_id", articleID)
					return "", false, sseErr
				}
				truncated = truncated || isTruncatedSSEEvent(eventStr)
				translationBuf.WriteString(dataContent)
				// An upstream heartbeat has no text. It is still sent, so that proxies see traffic between two chunks.
				if sendErr := stream.Send(&feedsv2.StreamTranslateResponse{
					Chunk:          dataContent,
					IsFinal:        false,
					ArticleId:      articleID,
					IsCached:       false,
					TargetLanguage: targetLang,
				}); sendErr != nil {
					return "", false, sendErr
				}
			}
		}

		if err != nil {
			if errors.Is(err, io.EOF) {
				if sseBuf.Len() > 0 {
					dataContent, sseErr := extractSSEEvent(sseBuf.String())
					if sseErr != nil {
						return "", false, sseErr
					}
					if dataContent != "" {
						translationBuf.WriteString(dataContent)
						_ = stream.Send(&feedsv2.StreamTranslateResponse{
							Chunk:          dataContent,
							IsFinal:        false,
							ArticleId:      articleID,
							IsCached:       false,
							TargetLanguage: targetLang,
						})
					}
				}
				break
			}
			return "", false, err
		}
	}

	return translationBuf.String(), truncated, nil
}

func (h *Handler) streamTranslateAndCaptureWithHeartbeat(
	ctx context.Context,
	stream *connect.ServerStream[feedsv2.StreamTranslateResponse],
	preProcessorStream io.Reader,
	articleID string,
	targetLang string,
) (translation string, truncated bool, err error) {
	type readResult struct {
		buf []byte
		n   int
		err error
	}
	firstRead := make(chan readResult, 1)
	initialBuf := make([]byte, 512)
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
			if sendErr := stream.Send(&feedsv2.StreamTranslateResponse{
				Chunk:          "",
				IsFinal:        false,
				ArticleId:      articleID,
				TargetLanguage: targetLang,
			}); sendErr != nil {
				return "", false, sendErr
			}
		case <-ctx.Done():
			return "", false, ctx.Err()
		}
	}
	heartbeatTicker.Stop()

	if first.err != nil && !errors.Is(first.err, io.EOF) && first.n == 0 {
		return "", false, first.err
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

	return h.streamTranslateAndCapture(ctx, stream, combinedReader, articleID, targetLang)
}
