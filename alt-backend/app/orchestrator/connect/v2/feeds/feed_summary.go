package feeds

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"strconv"
	"time"

	"connectrpc.com/connect"
	"github.com/google/uuid"

	feedsv2 "alt/gen/proto/alt/feeds/v2"

	"alt/connect/errorhandler"
	"alt/connect/v2/middleware"
	"alt/domain"
	"alt/orchestrator/port/source_use_port"
	"alt/orchestrator/usecase/resolve_article_usecase"
	"alt/orchestrator/usecase/summarize_article_usecase"
)

// StreamSummarize streams article summarization in real-time.
func (h *Handler) StreamSummarize(
	ctx context.Context,
	req *connect.Request[feedsv2.StreamSummarizeRequest],
	stream *connect.ServerStream[feedsv2.StreamSummarizeResponse],
) error {
	userCtx, err := middleware.GetUserContext(ctx)
	if err != nil {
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

	content := ""
	if req.Msg.Content != nil {
		content = req.Msg.GetContent()
	}
	title := ""
	if req.Msg.Title != nil {
		title = req.Msg.GetTitle()
	}

	summaryResolver, ok := h.deps.ResolveArticle.(resolve_article_usecase.SummaryArticleResolver)
	if !ok {
		panic("feeds handler: ResolveArticle must implement SummaryArticleResolver")
	}
	resolvedArticleID, resolvedTitle, resolvedContent, err := summaryResolver.ResolveArticleForSummary(ctx, feedURL, articleID, content, title)
	if err != nil {
		if mappedErr := mapSummaryResolveError(err); mappedErr != nil {
			return mappedErr
		}
		return errorhandler.HandleUpstreamError(ctx, h.logger, err, "StreamSummarize.ResolveArticle")
	}

	if resolvedContent == "" {
		return connect.NewError(connect.CodeInvalidArgument,
			fmt.Errorf("content cannot be empty for summarization"))
	}

	forceRefresh := req.Msg.ForceRefresh != nil && req.Msg.GetForceRefresh()
	if !forceRefresh {
		existingSummary, err := h.deps.SummaryStore.FetchArticleSummaryByArticleID(ctx, resolvedArticleID)
		if err == nil && existingSummary != nil && existingSummary.Summary != "" && !summarize_article_usecase.IsErrorPayloadSummary(existingSummary.Summary) {
			h.logger.InfoContext(ctx, "returning cached summary", "article_id", resolvedArticleID)
			return stream.Send(&feedsv2.StreamSummarizeResponse{
				Chunk:       "",
				IsFinal:     true,
				ArticleId:   resolvedArticleID,
				IsCached:    true,
				FullSummary: &existingSummary.Summary,
			})
		}
	} else {
		h.logger.InfoContext(ctx, "force refresh: skipping summary cache", "article_id", resolvedArticleID)
	}

	h.logger.InfoContext(ctx, "starting stream summarization",
		"article_id", resolvedArticleID,
		"content_length", len(resolvedContent))

	// Send initial heartbeat immediately to start the HTTP response.
	// This resets Cloudflare's 100s idle timer before the potentially slow
	// pre-processor connection is established (semaphore wait can take minutes).
	if sendErr := stream.Send(&feedsv2.StreamSummarizeResponse{
		Chunk: "", IsFinal: false, ArticleId: resolvedArticleID,
	}); sendErr != nil {
		return sendErr
	}

	// From here the summary is finished and saved even if the reader leaves.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), summaryDeadline)
	defer cancel()
	reader := &summaryReader{stream: stream}

	type ppStreamResult struct {
		stream io.ReadCloser
		err    error
	}
	ppCh := make(chan ppStreamResult)
	go func() {
		s, e := h.streamPreProcessorSummarize(ctx, resolvedContent, resolvedArticleID, resolvedTitle)
		select {
		case ppCh <- ppStreamResult{stream: s, err: e}:
		case <-ctx.Done():
			if s != nil {
				if closeErr := s.Close(); closeErr != nil {
					h.logger.DebugContext(ctx, "failed to close pre-processor stream", "error", closeErr)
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
					h.logger.InfoContext(ctx, "pre-processor returned client error",
						"article_id", resolvedArticleID,
						"code", connectErr.Code(),
						"message", connectErr.Message())
					return connectErr
				}
				return errorhandler.HandleUpstreamError(ctx, h.logger, result.err, "StreamSummarize.StartStream")
			}
			preProcessorStream = result.stream
			break waitLoop
		case <-heartbeatTicker.C:
			reader.send(resolvedArticleID, "")
		case <-ctx.Done():
			heartbeatTicker.Stop()
			return ctx.Err()
		}
	}
	heartbeatTicker.Stop()

	defer func() {
		if closeErr := preProcessorStream.Close(); closeErr != nil {
			h.logger.DebugContext(ctx, "failed to close pre-processor stream", "error", closeErr)
		}
	}()

	fullSummary, err := h.streamAndCaptureWithHeartbeat(ctx, reader, preProcessorStream, resolvedArticleID)
	if err != nil {
		return errorhandler.HandleUpstreamError(ctx, h.logger, err, "StreamSummarize.Streaming")
	}

	if reader.gone {
		h.logger.InfoContext(ctx, "reader left before the summary was finished", "article_id", resolvedArticleID)
	}

	if fullSummary != "" && resolvedArticleID != "" {
		if err := h.deps.ArticleStore.SaveArticleSummary(ctx, resolvedArticleID, userCtx.UserID.String(), resolvedTitle, fullSummary); err != nil {
			h.logger.ErrorContext(ctx, "failed to save summary", "error", err, "article_id", resolvedArticleID)
		} else {
			h.logger.InfoContext(ctx, "summary saved", "article_id", resolvedArticleID, "summary_length", len(fullSummary))

			if h.deps.CreateSummaryVersion != nil {
				articleUUID, parseErr := uuid.Parse(resolvedArticleID)
				if parseErr == nil {
					sv := domain.SummaryVersion{
						ArticleID:   articleUUID,
						UserID:      userCtx.UserID,
						SummaryText: fullSummary,
						Model:       "stream-summarize",
					}
					if svErr := h.deps.CreateSummaryVersion.Execute(ctx, sv); svErr != nil {
						h.logger.ErrorContext(ctx, "failed to create summary version", "error", svErr, "article_id", resolvedArticleID)
					}
				}
			}
		}
	}

	return stream.Send(&feedsv2.StreamSummarizeResponse{
		Chunk:       "",
		IsFinal:     true,
		ArticleId:   resolvedArticleID,
		IsCached:    false,
		FullSummary: &fullSummary,
	})
}

func mapSummaryResolveError(err error) *connect.Error {
	if errors.Is(err, domain.ErrArticleNotFound) {
		return connect.NewError(connect.CodeNotFound, errors.New("article not found"))
	}
	if errors.Is(err, source_use_port.ErrReadingOnly) {
		cErr := connect.NewError(connect.CodePermissionDenied, errors.New(source_use_port.ReadingOnlyMsg))
		cErr.Meta().Set(source_use_port.RefusalHeader, source_use_port.RefusalReadOnly)
		return cErr
	}
	if errors.Is(err, source_use_port.ErrPolicyUnavailable) {
		return connect.NewError(connect.CodeUnavailable, errors.New("source policy lookup unavailable"))
	}
	return mapFetchPolicyConnectError(err)
}

func mapFetchPolicyConnectError(err error) *connect.Error {
	// Checked before ComplianceError so a crawl-delay wait stays retryable.
	var rateErr *domain.RateLimitedError
	if errors.As(err, &rateErr) {
		cErr := connect.NewError(connect.CodeResourceExhausted, fmt.Errorf("%s", rateErr.Message))
		if rateErr.RetryAfter > 0 {
			cErr.Meta().Set("Retry-After", strconv.Itoa(int(math.Ceil(rateErr.RetryAfter.Seconds()))))
		}
		return cErr
	}
	var complianceErr *domain.ComplianceError
	if errors.As(err, &complianceErr) {
		return connect.NewError(connect.CodePermissionDenied, fmt.Errorf("%s", complianceErr.Message))
	}
	return nil
}
