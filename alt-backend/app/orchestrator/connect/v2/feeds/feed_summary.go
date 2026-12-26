package feeds

import (
	"context"
	"errors"
	"fmt"
	"io"
	"time"

	"connectrpc.com/connect"
	"github.com/google/uuid"

	feedsv2 "alt/gen/proto/alt/feeds/v2"

	"alt/connect/errorhandler"
	"alt/connect/v2/middleware"
	"alt/domain"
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

	resolvedArticleID, resolvedTitle, resolvedContent, err := h.resolveArticle(ctx, feedURL, articleID, content, title)
	if err != nil {
		if errors.Is(err, domain.ErrArticleNotFound) {
			return connect.NewError(connect.CodeNotFound, errors.New("article not found"))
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

	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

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
			if sendErr := stream.Send(&feedsv2.StreamSummarizeResponse{
				Chunk: "", IsFinal: false, ArticleId: resolvedArticleID,
			}); sendErr != nil {
				heartbeatTicker.Stop()
				return sendErr
			}
			h.logger.DebugContext(ctx, "sent heartbeat while waiting for pre-processor", "article_id", resolvedArticleID)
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

	fullSummary, err := h.streamAndCaptureWithHeartbeat(ctx, stream, preProcessorStream, resolvedArticleID)
	if err != nil {
		return errorhandler.HandleUpstreamError(ctx, h.logger, err, "StreamSummarize.Streaming")
	}

	if fullSummary != "" && resolvedArticleID != "" {
		if err := h.saveStreamedSummary(ctx, resolvedArticleID, userCtx.UserID, resolvedTitle, fullSummary); err != nil {
			h.logger.ErrorContext(ctx, "failed to save summary", "error", err, "article_id", resolvedArticleID)
		} else {
			h.logger.InfoContext(ctx, "summary saved", "article_id", resolvedArticleID, "summary_length", len(fullSummary))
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

// saveStreamedSummary writes the version first: a summary saved without one would never reach Knowledge Home.
func (h *Handler) saveStreamedSummary(ctx context.Context, articleID string, userID uuid.UUID, title, summary string) error {
	articleUUID, err := uuid.Parse(articleID)
	if err != nil {
		return fmt.Errorf("article id: %w", err)
	}
	if err := h.deps.CreateSummaryVersion.Execute(ctx, domain.SummaryVersion{
		ArticleID:   articleUUID,
		UserID:      userID,
		SummaryText: summary,
		Model:       "stream-summarize",
	}); err != nil {
		return err
	}
	return h.deps.ArticleStore.SaveArticleSummary(ctx, articleID, userID.String(), title, summary)
}
