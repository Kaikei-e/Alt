package handler

import (
	"errors"
	"io"
	"log/slog"
	"net/http"

	"pre-processor/domain"
	"pre-processor/repository"
	"pre-processor/service"
	summarizeuc "pre-processor/usecase/summarize"
	apperrors "pre-processor/utils/errors"

	"github.com/google/uuid"
	"github.com/labstack/echo/v5"
)

// SummarizeRequest represents the request body for article summarization
type SummarizeRequest struct {
	Content   string `json:"content"`
	ArticleID string `json:"article_id" validate:"required"`
	Title     string `json:"title"`
}

// SummarizeResponse represents the response for article summarization
type SummarizeResponse struct {
	Success   bool   `json:"success"`
	Summary   string `json:"summary"`
	ArticleID string `json:"article_id"`
}

// SummarizeHandler handles on-demand article summarization requests
type SummarizeHandler struct {
	apiRepo     repository.ExternalAPIRepository
	summaryRepo repository.SummaryRepository
	articleRepo repository.ArticleRepository
	jobRepo     repository.SummarizeJobRepository
	onDemand    *summarizeuc.OnDemandService
	logger      *slog.Logger
}

// NewSummarizeHandler creates a new summarize handler
func NewSummarizeHandler(apiRepo repository.ExternalAPIRepository, summaryRepo repository.SummaryRepository, articleRepo repository.ArticleRepository, jobRepo repository.SummarizeJobRepository, logger *slog.Logger) *SummarizeHandler {
	return &SummarizeHandler{
		apiRepo:     apiRepo,
		summaryRepo: summaryRepo,
		articleRepo: articleRepo,
		jobRepo:     jobRepo,
		onDemand:    summarizeuc.NewOnDemandService(articleRepo, summaryRepo, apiRepo, logger),
		logger:      logger,
	}
}

// HandleSummarize handles POST /api/v1/summarize requests
func (h *SummarizeHandler) HandleSummarize(c *echo.Context) error {
	ctx := c.Request().Context()

	// Parse request body
	var req SummarizeRequest
	if err := c.Bind(&req); err != nil {
		return apperrors.NewValidationContextError(
			"invalid request format",
			"handler", "SummarizeHandler", "HandleSummarize",
			map[string]interface{}{"bind_error": err.Error()},
		)
	}

	// Validate required fields
	if req.ArticleID == "" {
		return apperrors.NewValidationContextError(
			domain.ErrMissingArticleID.Error(),
			"handler", "SummarizeHandler", "HandleSummarize",
			nil,
		)
	}

	// Check if this article is already being processed to prevent duplicate requests.
	if !summarizeuc.TryAcquireLock(req.ArticleID) {
		h.logger.WarnContext(ctx, "article is already being processed, rejecting duplicate request",
			"article_id", req.ArticleID)
		return apperrors.NewConflictContextError(
			"article is already being processed",
			"handler", "SummarizeHandler", "HandleSummarize",
			map[string]interface{}{"article_id": req.ArticleID},
		)
	}
	defer summarizeuc.ReleaseLock(req.ArticleID)

	// Delegate to shared on-demand summarization usecase
	result, err := h.onDemand.Summarize(ctx, summarizeuc.SummarizeRequest{
		ArticleID: req.ArticleID,
		Content:   req.Content,
		Title:     req.Title,
		Priority:  "high", // UI-triggered requests
	})
	if err != nil {
		return mapDomainErrorToHTTP(err, req.ArticleID)
	}

	return c.JSON(http.StatusOK, SummarizeResponse{
		Success:   true,
		Summary:   result.Summary,
		ArticleID: req.ArticleID,
	})
}

// mapDomainErrorToHTTP converts domain errors to appropriate HTTP error responses.
func mapDomainErrorToHTTP(err error, articleID string) error {
	switch {
	case errors.Is(err, domain.ErrArticleNotFound):
		return apperrors.NewNotFoundContextError(
			domain.ErrArticleNotFound.Error(),
			"handler", "SummarizeHandler", "HandleSummarize",
			map[string]interface{}{"article_id": articleID},
		)
	case errors.Is(err, domain.ErrArticleContentEmpty):
		return apperrors.NewValidationContextError(
			domain.ErrArticleContentEmpty.Error(),
			"handler", "SummarizeHandler", "HandleSummarize",
			map[string]interface{}{"article_id": articleID},
		)
	case errors.Is(err, domain.ErrContentTooShort):
		return apperrors.NewValidationContextError(
			domain.ErrContentTooShort.Error(),
			"handler", "SummarizeHandler", "HandleSummarize",
			map[string]interface{}{"article_id": articleID},
		)
	default:
		return apperrors.NewExternalAPIContextError(
			"failed to generate summary",
			"handler", "SummarizeHandler", "HandleSummarize",
			err,
			map[string]interface{}{"article_id": articleID},
		)
	}
}

// SummarizeQueueRequest represents the request body for queueing a summarization job
type SummarizeQueueRequest struct {
	ArticleID string `json:"article_id" validate:"required"`
	Title     string `json:"title"`
	Origin    string `json:"origin"`
}

// SummarizeQueueResponse represents the response for queueing a summarization job
type SummarizeQueueResponse struct {
	JobID   string `json:"job_id"`
	Status  string `json:"status"`
	Message string `json:"message"`
}

// HandleStreamSummarize handles POST /api/v1/summarize/stream requests
func (h *SummarizeHandler) HandleStreamSummarize(c *echo.Context) error {
	ctx := c.Request().Context()

	// Parse request body
	var req SummarizeRequest
	if err := c.Bind(&req); err != nil {
		return apperrors.NewValidationContextError(
			"invalid request format",
			"handler", "SummarizeHandler", "HandleStreamSummarize",
			map[string]interface{}{"bind_error": err.Error()},
		)
	}

	// Validate required fields
	if req.ArticleID == "" {
		return apperrors.NewValidationContextError(
			domain.ErrMissingArticleID.Error(),
			"handler", "SummarizeHandler", "HandleStreamSummarize",
			nil,
		)
	}

	// Check if this article is already being processed to prevent duplicate requests.
	if !summarizeuc.TryAcquireLock(req.ArticleID) {
		h.logger.WarnContext(ctx, "article is already being processed (stream), rejecting duplicate request",
			"article_id", req.ArticleID)
		return apperrors.NewConflictContextError(
			"article is already being processed",
			"handler", "SummarizeHandler", "HandleStreamSummarize",
			map[string]interface{}{"article_id": req.ArticleID},
		)
	}
	defer summarizeuc.ReleaseLock(req.ArticleID)

	// Resolve article content using shared usecase
	resolved, err := h.onDemand.ResolveArticle(ctx, summarizeuc.SummarizeRequest{
		ArticleID: req.ArticleID,
		Content:   req.Content,
		Title:     req.Title,
	})
	if err != nil {
		return mapDomainErrorToHTTP(err, req.ArticleID)
	}

	h.logger.InfoContext(ctx, "processing streaming summarization request", "article_id", req.ArticleID, "content_length", len(resolved.Content))

	article := &domain.Article{
		ID:          req.ArticleID,
		Content:     resolved.Content,
		PublishedAt: resolved.PublishedAt,
	}

	// Call streaming service with HIGH priority for UI-triggered requests
	stream, err := h.apiRepo.StreamSummarizeArticle(ctx, article, "high")
	if err != nil {
		return mapDomainErrorToHTTP(err, req.ArticleID)
	}
	defer func() {
		if cerr := stream.Close(); cerr != nil {
			h.logger.WarnContext(ctx, "failed to close summary stream", "error", cerr, "article_id", req.ArticleID)
		}
	}()

	h.logger.InfoContext(ctx, "stream obtained from news-creator", "article_id", req.ArticleID)

	// Set headers for SSE streaming
	c.Response().Header().Set(echo.HeaderContentType, "text/event-stream; charset=utf-8")
	c.Response().Header().Set(echo.HeaderCacheControl, "no-cache")
	c.Response().Header().Set(echo.HeaderConnection, "keep-alive")
	c.Response().Header().Set("X-Accel-Buffering", "no")
	c.Response().WriteHeader(http.StatusOK)

	// Stream response with smaller buffer for incremental rendering
	buf := make([]byte, 128)
	bytesWritten := 0
	hasData := false
	readAttempts := 0
	for {
		readAttempts++
		n, err := stream.Read(buf)
		if n > 0 {
			hasData = true
			bytesWritten += n
			if readAttempts <= 3 || bytesWritten%5120 == 0 {
				h.logger.InfoContext(ctx, "stream data received and flushed", "article_id", req.ArticleID, "bytes_written", bytesWritten, "chunk_size", n, "read_attempts", readAttempts)
			}
			if _, wErr := c.Response().Write(buf[:n]); wErr != nil {
				h.logger.ErrorContext(ctx, "error writing to response stream", "error", wErr, "article_id", req.ArticleID, "bytes_written", bytesWritten)
				return wErr
			}
			if flusher, ok := c.Response().(http.Flusher); ok {
				flusher.Flush()
			}
		}
		if err != nil {
			if err == io.EOF {
				h.logger.InfoContext(ctx, "stream reached EOF", "article_id", req.ArticleID, "bytes_written", bytesWritten, "read_attempts", readAttempts)
				break
			}
			h.logger.ErrorContext(ctx, "error reading from stream", "error", err, "article_id", req.ArticleID, "bytes_written", bytesWritten, "read_attempts", readAttempts)
			return err
		}
	}

	if !hasData {
		h.logger.WarnContext(ctx, "stream completed but no data was sent", "article_id", req.ArticleID)
	} else {
		h.logger.InfoContext(ctx, "stream completed successfully", "article_id", req.ArticleID, "bytes_written", bytesWritten)
	}

	return nil
}

// HandleSummarizeQueue handles POST /api/v1/summarize/queue requests
// This endpoint queues a summarization job and returns immediately with a job ID
func (h *SummarizeHandler) HandleSummarizeQueue(c *echo.Context) error {
	ctx := c.Request().Context()

	// Parse request body
	var req SummarizeQueueRequest
	if err := c.Bind(&req); err != nil {
		return apperrors.NewValidationContextError(
			"invalid request format",
			"handler", "SummarizeHandler", "HandleSummarizeQueue",
			map[string]interface{}{"bind_error": err.Error()},
		)
	}

	// Validate required fields
	if req.ArticleID == "" {
		return apperrors.NewValidationContextError(
			domain.ErrMissingArticleID.Error(),
			"handler", "SummarizeHandler", "HandleSummarizeQueue",
			nil,
		)
	}
	parsedArticleID, err := uuid.Parse(req.ArticleID)
	if err != nil {
		return apperrors.NewValidationContextError(
			"article_id must be a valid UUID",
			"handler", "SummarizeHandler", "HandleSummarizeQueue",
			map[string]interface{}{"article_id": req.ArticleID},
		)
	}
	articleID := parsedArticleID.String()

	origin, err := domain.ParseSummarizeOrigin(req.Origin)
	if err != nil {
		return apperrors.NewValidationContextError(
			"origin must be 'user' or 'system'",
			"handler", "SummarizeHandler", "HandleSummarizeQueue",
			map[string]interface{}{"origin": req.Origin},
		)
	}

	h.logger.InfoContext(ctx, "queueing summarization job", "article_id", articleID, "origin", origin)

	shouldQueue, reason, err := service.ShouldQueueSummarizeJob(ctx, articleID, h.summaryRepo, h.jobRepo, h.logger)
	if err != nil {
		return apperrors.NewDatabaseContextError(
			"failed to evaluate summarization job creation",
			"handler", "SummarizeHandler", "HandleSummarizeQueue",
			err,
			map[string]interface{}{"article_id": articleID},
		)
	}
	if !shouldQueue {
		if origin == domain.SummarizeOriginUser && reason == "in_flight" {
			// Hand a waiting system job to the reader before answering.
			if _, err := h.jobRepo.CreateJob(ctx, articleID, origin); err != nil {
				return apperrors.NewDatabaseContextError(
					"failed to queue summarization job",
					"handler", "SummarizeHandler", "HandleSummarizeQueue",
					err,
					map[string]interface{}{"article_id": articleID},
				)
			}
		}
		return c.JSON(http.StatusAccepted, SummarizeQueueResponse{
			JobID:   "",
			Status:  "skipped",
			Message: "Summarization job not queued: " + reason,
		})
	}

	// Create job in queue
	jobID, err := h.jobRepo.CreateJob(ctx, articleID, origin)
	if err != nil {
		return apperrors.NewDatabaseContextError(
			"failed to queue summarization job",
			"handler", "SummarizeHandler", "HandleSummarizeQueue",
			err,
			map[string]interface{}{"article_id": articleID},
		)
	}

	h.logger.InfoContext(ctx, "summarization job queued successfully", "job_id", jobID, "article_id", articleID)

	// Return 202 Accepted with job ID
	response := SummarizeQueueResponse{
		JobID:   jobID,
		Status:  "pending",
		Message: "Summarization job queued successfully",
	}

	return c.JSON(http.StatusAccepted, response)
}

// SummarizeStatusResponse represents the response for job status check
type SummarizeStatusResponse struct {
	JobID        string `json:"job_id"`
	Status       string `json:"status"`
	Summary      string `json:"summary,omitempty"`
	ErrorMessage string `json:"error_message,omitempty"`
	ArticleID    string `json:"article_id"`
}

// HandleSummarizeStatus handles GET /api/v1/summarize/status/{job_id} requests
// This endpoint returns the current status of a summarization job
func (h *SummarizeHandler) HandleSummarizeStatus(c *echo.Context) error {
	ctx := c.Request().Context()

	jobID := c.Param("job_id")
	if jobID == "" {
		return apperrors.NewValidationContextError(
			"job ID is required",
			"handler", "SummarizeHandler", "HandleSummarizeStatus",
			nil,
		)
	}

	h.logger.DebugContext(ctx, "checking summarization job status", "job_id", jobID)

	// Get job from queue. Only a genuine "no rows" maps to 404 — a DB
	// connection failure or other repository error must not be reported as
	// "job not found", which would tell a polling client to give up instead
	// of retrying.
	job, err := h.jobRepo.GetJob(ctx, jobID)
	if err != nil {
		if errors.Is(err, domain.ErrJobNotFound) {
			return apperrors.NewNotFoundContextError(
				domain.ErrJobNotFound.Error(),
				"handler", "SummarizeHandler", "HandleSummarizeStatus",
				map[string]interface{}{"job_id": jobID},
			)
		}
		return apperrors.NewDatabaseContextError(
			"failed to get summarization job",
			"handler", "SummarizeHandler", "HandleSummarizeStatus",
			err,
			map[string]interface{}{"job_id": jobID},
		)
	}

	response := SummarizeStatusResponse{
		JobID:     job.JobID.String(),
		Status:    string(job.Status),
		ArticleID: job.ArticleID,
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
	return c.JSON(http.StatusOK, response)
}
