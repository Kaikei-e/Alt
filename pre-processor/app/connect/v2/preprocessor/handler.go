// Package preprocessor provides Connect-RPC handlers for pre-processor operations.
package preprocessor

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"

	"connectrpc.com/connect"
	"github.com/google/uuid"

	"pre-processor/domain"
	preprocessorv2 "pre-processor/gen/proto/services/preprocessor/v2"
	"pre-processor/gen/proto/services/preprocessor/v2/preprocessorv2connect"
	"pre-processor/repository"
	"pre-processor/service"
	summarizeuc "pre-processor/usecase/summarize"
)

// Handler implements the PreProcessorService Connect-RPC handler.
type Handler struct {
	apiRepo     repository.ExternalAPIRepository
	summaryRepo repository.SummaryRepository
	articleRepo repository.ArticleRepository
	jobRepo     repository.SummarizeJobRepository
	onDemand    *summarizeuc.OnDemandService
	logger      *slog.Logger
}

// NewHandler creates a new preprocessor handler.
func NewHandler(
	apiRepo repository.ExternalAPIRepository,
	summaryRepo repository.SummaryRepository,
	articleRepo repository.ArticleRepository,
	jobRepo repository.SummarizeJobRepository,
	logger *slog.Logger,
) *Handler {
	return &Handler{
		apiRepo:     apiRepo,
		summaryRepo: summaryRepo,
		articleRepo: articleRepo,
		jobRepo:     jobRepo,
		onDemand:    summarizeuc.NewOnDemandService(articleRepo, summaryRepo, apiRepo, logger),
		logger:      logger,
	}
}

// Compile-time check that Handler implements PreProcessorServiceHandler.
var _ preprocessorv2connect.PreProcessorServiceHandler = (*Handler)(nil)

// Summarize performs synchronous article summarization.
func (h *Handler) Summarize(
	ctx context.Context,
	req *connect.Request[preprocessorv2.SummarizeRequest],
) (*connect.Response[preprocessorv2.SummarizeResponse], error) {
	articleID := req.Msg.GetArticleId()

	// Validate required fields
	if articleID == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("article_id is required"))
	}

	// Check if this article is already being processed to prevent duplicate
	// requests. The lock is shared with the REST handler (usecase/summarize)
	// so a concurrent request via either transport for the same article is
	// rejected consistently instead of only the REST path enforcing it.
	if !summarizeuc.TryAcquireLock(articleID) {
		h.logger.WarnContext(ctx, "article is already being processed, rejecting duplicate request",
			"article_id", articleID)
		return nil, connect.NewError(connect.CodeAlreadyExists, fmt.Errorf("article is already being processed"))
	}
	defer summarizeuc.ReleaseLock(articleID)

	// Delegate to shared on-demand summarization usecase
	result, err := h.onDemand.Summarize(ctx, summarizeuc.SummarizeRequest{
		ArticleID: articleID,
		Content:   req.Msg.GetContent(),
		Title:     req.Msg.GetTitle(),
		Priority:  "high", // UI-triggered requests
	})
	if err != nil {
		return nil, mapDomainError(err, articleID)
	}

	return connect.NewResponse(&preprocessorv2.SummarizeResponse{
		Success:   true,
		Summary:   result.Summary,
		ArticleId: articleID,
	}), nil
}

// StreamSummarize performs streaming article summarization.
func (h *Handler) StreamSummarize(
	ctx context.Context,
	req *connect.Request[preprocessorv2.StreamSummarizeRequest],
	stream *connect.ServerStream[preprocessorv2.StreamSummarizeResponse],
) error {
	articleID := req.Msg.GetArticleId()

	// Validate required fields
	if articleID == "" {
		return connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("article_id is required"))
	}

	// Check if this article is already being processed to prevent duplicate
	// requests, shared with the REST streaming handler via usecase/summarize.
	if !summarizeuc.TryAcquireLock(articleID) {
		h.logger.WarnContext(ctx, "article is already being processed (stream), rejecting duplicate request",
			"article_id", articleID)
		return connect.NewError(connect.CodeAlreadyExists, fmt.Errorf("article is already being processed"))
	}
	defer summarizeuc.ReleaseLock(articleID)

	// Resolve article content using shared usecase
	resolved, err := h.onDemand.ResolveArticle(ctx, summarizeuc.SummarizeRequest{
		ArticleID: articleID,
		Content:   req.Msg.GetContent(),
	})
	if err != nil {
		return mapDomainError(err, articleID)
	}

	h.logger.InfoContext(ctx, "processing streaming summarization request", "article_id", articleID, "content_length", len(resolved.Content))

	article := &domain.Article{
		ID:          articleID,
		Content:     resolved.Content,
		PublishedAt: resolved.PublishedAt,
	}

	// Call streaming service with HIGH priority for UI-triggered requests
	ioStream, err := h.apiRepo.StreamSummarizeArticle(ctx, article, "high")
	if err != nil {
		return mapDomainError(err, articleID)
	}
	defer func() { _ = ioStream.Close() }()

	h.logger.InfoContext(ctx, "stream obtained from news-creator", "article_id", articleID)

	// Stream response
	buf := make([]byte, 128)
	for {
		n, err := ioStream.Read(buf)
		if n > 0 {
			if sendErr := stream.Send(&preprocessorv2.StreamSummarizeResponse{
				Chunk:   string(buf[:n]),
				IsFinal: false,
			}); sendErr != nil {
				h.logger.ErrorContext(ctx, "error sending stream chunk", "error", sendErr, "article_id", articleID)
				return sendErr
			}
		}
		if err != nil {
			if errors.Is(err, io.EOF) {
				// Send final chunk
				if sendErr := stream.Send(&preprocessorv2.StreamSummarizeResponse{
					Chunk:   "",
					IsFinal: true,
				}); sendErr != nil {
					return sendErr
				}
				break
			}
			h.logger.ErrorContext(ctx, "error reading from stream", "error", err, "article_id", articleID)
			return err
		}
	}

	h.logger.InfoContext(ctx, "stream completed successfully", "article_id", articleID)
	return nil
}

// StreamTranslate performs streaming article translation.
func (h *Handler) StreamTranslate(
	ctx context.Context,
	req *connect.Request[preprocessorv2.StreamTranslateRequest],
	stream *connect.ServerStream[preprocessorv2.StreamTranslateResponse],
) error {
	articleID := req.Msg.GetArticleId()
	if articleID == "" {
		return connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("article_id is required"))
	}

	targetLanguage := req.Msg.GetTargetLanguage()
	if targetLanguage == "" {
		targetLanguage = "ja"
	}
	switch targetLanguage {
	case "ja", "en":
	default:
		return connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("unsupported target_language: %s", targetLanguage))
	}

	lockKey := articleID + ":" + targetLanguage
	if !summarizeuc.TryAcquireTranslateLock(lockKey) {
		h.logger.WarnContext(ctx, "article translation already in progress, rejecting duplicate request",
			"article_id", articleID,
			"target_language", targetLanguage)
		return connect.NewError(connect.CodeAlreadyExists, fmt.Errorf("article translation is already in progress"))
	}
	defer summarizeuc.ReleaseTranslateLock(lockKey)

	resolved, err := h.onDemand.ResolveArticle(ctx, summarizeuc.SummarizeRequest{
		ArticleID: articleID,
		Content:   req.Msg.GetContent(),
		Title:     req.Msg.GetTitle(),
	})
	if err != nil {
		return mapDomainError(err, articleID)
	}

	h.logger.InfoContext(ctx, "processing streaming translation request",
		"article_id", articleID,
		"target_language", targetLanguage,
		"force_refresh", req.Msg.GetForceRefresh(),
		"content_length", len(resolved.Content))

	article := &domain.Article{
		ID:      articleID,
		Title:   resolved.Title,
		Content: resolved.Content,
	}

	ioStream, err := h.apiRepo.StreamTranslateArticle(ctx, article, targetLanguage, req.Msg.GetForceRefresh(), "high")
	if err != nil {
		return mapDomainError(err, articleID)
	}
	defer func() { _ = ioStream.Close() }()

	buf := make([]byte, 256)
	for {
		n, readErr := ioStream.Read(buf)
		if n > 0 {
			if sendErr := stream.Send(&preprocessorv2.StreamTranslateResponse{
				Chunk:   string(buf[:n]),
				IsFinal: false,
			}); sendErr != nil {
				h.logger.ErrorContext(ctx, "error sending translate stream chunk", "error", sendErr, "article_id", articleID)
				return sendErr
			}
		}
		if readErr != nil {
			if errors.Is(readErr, io.EOF) {
				if sendErr := stream.Send(&preprocessorv2.StreamTranslateResponse{
					Chunk:   "",
					IsFinal: true,
				}); sendErr != nil {
					return sendErr
				}
				break
			}
			h.logger.ErrorContext(ctx, "error reading from translate stream", "error", readErr, "article_id", articleID)
			return readErr
		}
	}

	h.logger.InfoContext(ctx, "translate stream completed successfully", "article_id", articleID, "target_language", targetLanguage)
	return nil
}

// mapDomainError converts domain errors to Connect-RPC errors.
func mapDomainError(err error, articleID string) error {
	switch {
	case errors.Is(err, domain.ErrArticleNotFound):
		return connect.NewError(connect.CodeNotFound, fmt.Errorf("article not found"))
	case errors.Is(err, domain.ErrArticleContentEmpty):
		return connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("article content is empty"))
	case errors.Is(err, domain.ErrContentTooShort):
		return connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("content too short"))
	case errors.Is(err, domain.ErrContentTooLong):
		return connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("content too long"))
	case errors.Is(err, domain.ErrInvalidRequest):
		return connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("invalid request"))
	case errors.Is(err, domain.ErrServiceOverloaded):
		return connect.NewError(connect.CodeResourceExhausted, fmt.Errorf("service overloaded"))
	case errors.Is(err, domain.ErrUpstreamBusy):
		return connect.NewError(connect.CodeUnavailable, fmt.Errorf("upstream service busy"))
	default:
		return connect.NewError(connect.CodeInternal, fmt.Errorf("failed to process article %s", articleID))
	}
}

func fromProtoOrigin(origin preprocessorv2.SummarizeOrigin) (domain.SummarizeOrigin, error) {
	switch origin {
	case preprocessorv2.SummarizeOrigin_SUMMARIZE_ORIGIN_USER:
		return domain.SummarizeOriginUser, nil
	case preprocessorv2.SummarizeOrigin_SUMMARIZE_ORIGIN_SYSTEM:
		return domain.SummarizeOriginSystem, nil
	case preprocessorv2.SummarizeOrigin_SUMMARIZE_ORIGIN_UNSPECIFIED:
		return "", fmt.Errorf("origin is required")
	default:
		return "", fmt.Errorf("invalid origin: %d", origin)
	}
}

// QueueSummarize submits an article for async summarization.
func (h *Handler) QueueSummarize(
	ctx context.Context,
	req *connect.Request[preprocessorv2.QueueSummarizeRequest],
) (*connect.Response[preprocessorv2.QueueSummarizeResponse], error) {
	articleID := req.Msg.GetArticleId()

	// Validate required fields
	if articleID == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("article_id is required"))
	}
	parsedArticleID, err := uuid.Parse(articleID)
	if err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("article_id must be a valid UUID"))
	}
	articleID = parsedArticleID.String()

	origin, err := fromProtoOrigin(req.Msg.GetOrigin())
	if err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, err)
	}

	h.logger.InfoContext(ctx, "queueing summarization job", "article_id", articleID, "origin", origin)

	shouldQueue, reason, err := service.ShouldQueueSummarizeJob(ctx, articleID, h.summaryRepo, h.jobRepo, h.logger)
	if err != nil {
		h.logger.ErrorContext(ctx, "failed to evaluate summarization job creation", "error", err, "article_id", articleID)
		return nil, connect.NewError(connect.CodeInternal, fmt.Errorf("failed to queue summarization job"))
	}
	if !shouldQueue {
		if origin == domain.SummarizeOriginUser && reason == "in_flight" {
			// Hand a waiting system job to the reader before answering.
			if _, err := h.jobRepo.CreateJob(ctx, articleID, origin); err != nil {
				h.logger.ErrorContext(ctx, "failed to queue summarization job", "error", err, "article_id", articleID)
				return nil, connect.NewError(connect.CodeInternal, fmt.Errorf("failed to queue summarization job"))
			}
		}
		h.logger.InfoContext(ctx, "skipping summarization job creation", "article_id", articleID, "reason", reason)
		return connect.NewResponse(&preprocessorv2.QueueSummarizeResponse{
			JobId:   "",
			Status:  "skipped",
			Message: "Summarization job not queued",
		}), nil
	}

	// Create job in queue
	jobID, err := h.jobRepo.CreateJob(ctx, articleID, origin)
	if err != nil {
		h.logger.ErrorContext(ctx, "failed to queue summarization job", "error", err, "article_id", articleID)
		return nil, connect.NewError(connect.CodeInternal, fmt.Errorf("failed to queue summarization job"))
	}

	h.logger.InfoContext(ctx, "summarization job queued successfully", "job_id", jobID, "article_id", articleID)

	return connect.NewResponse(&preprocessorv2.QueueSummarizeResponse{
		JobId:   jobID,
		Status:  "pending",
		Message: "Summarization job queued successfully",
	}), nil
}

// GetSummarizeStatus checks the status of a summarization job.
func (h *Handler) GetSummarizeStatus(
	ctx context.Context,
	req *connect.Request[preprocessorv2.GetSummarizeStatusRequest],
) (*connect.Response[preprocessorv2.GetSummarizeStatusResponse], error) {
	jobID := req.Msg.GetJobId()

	// Validate required fields
	if jobID == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("job_id is required"))
	}

	h.logger.DebugContext(ctx, "checking summarization job status", "job_id", jobID)

	// Get job from queue. Only a genuine "no rows" maps to NotFound — a DB
	// connection failure or other repository error must surface as Internal,
	// not be reported as "job not found".
	job, err := h.jobRepo.GetJob(ctx, jobID)
	if err != nil {
		if errors.Is(err, domain.ErrJobNotFound) {
			return nil, connect.NewError(connect.CodeNotFound, fmt.Errorf("job not found"))
		}
		return nil, connect.NewError(connect.CodeInternal, fmt.Errorf("failed to get summarization job: %w", err))
	}

	response := &preprocessorv2.GetSummarizeStatusResponse{
		JobId:     job.JobID.String(),
		Status:    string(job.Status),
		ArticleId: job.ArticleID,
	}

	// Include summary if completed
	if job.Status == domain.SummarizeJobStatusCompleted && job.Summary != nil {
		response.Summary = *job.Summary
	}

	// Include error message if failed
	if job.Status == domain.SummarizeJobStatusFailed && job.ErrorMessage != nil {
		response.ErrorMessage = *job.ErrorMessage
	}

	h.logger.DebugContext(ctx, "summarization job status retrieved", "job_id", jobID, "status", job.Status)
	return connect.NewResponse(response), nil
}
