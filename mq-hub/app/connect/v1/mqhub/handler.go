// Package mqhub provides the Connect-RPC handler for mq-hub service.
package mqhub

import (
	"context"
	"errors"
	"log/slog"
	"math"
	"time"

	"connectrpc.com/connect"

	"mq-hub/domain"
	mqhubv1 "mq-hub/gen/proto/services/mqhub/v1"
	"mq-hub/usecase"
)

// Handler implements the MQHubService Connect-RPC interface.
type Handler struct {
	publishUsecase      *usecase.PublishUsecase
	generateTagsUsecase *usecase.GenerateTagsUsecase
}

// NewHandler creates a new Handler.
func NewHandler(publishUsecase *usecase.PublishUsecase) *Handler {
	return &Handler{publishUsecase: publishUsecase}
}

// NewHandlerWithGenerateTags creates a new Handler with tag generation support.
func NewHandlerWithGenerateTags(publishUsecase *usecase.PublishUsecase, generateTagsUsecase *usecase.GenerateTagsUsecase) *Handler {
	return &Handler{
		publishUsecase:      publishUsecase,
		generateTagsUsecase: generateTagsUsecase,
	}
}

// Publish sends a single event to a Redis Stream.
func (h *Handler) Publish(ctx context.Context, req *connect.Request[mqhubv1.PublishRequest]) (*connect.Response[mqhubv1.PublishResponse], error) {
	protoEvent := req.Msg.GetEvent()
	if protoEvent == nil {
		return connect.NewResponse(&mqhubv1.PublishResponse{
			Success: false,
		}), connect.NewError(connect.CodeInvalidArgument, errors.New("event is required"))
	}

	event := protoEventToDomain(protoEvent)

	result, err := h.publishUsecase.Publish(ctx, domain.StreamKey(req.Msg.GetStream()), event)
	if err != nil {
		return connect.NewResponse(&mqhubv1.PublishResponse{
			Success: false,
		}), mapPublishErr(err)
	}

	return connect.NewResponse(&mqhubv1.PublishResponse{
		MessageId: result.MessageID,
		Success:   result.Success,
	}), nil
}

// PublishBatch sends multiple events to a Redis Stream.
func (h *Handler) PublishBatch(ctx context.Context, req *connect.Request[mqhubv1.PublishBatchRequest]) (*connect.Response[mqhubv1.PublishBatchResponse], error) {
	events := make([]*domain.Event, len(req.Msg.GetEvents()))
	for i, protoEvent := range req.Msg.GetEvents() {
		events[i] = protoEventToDomain(protoEvent)
	}

	result, err := h.publishUsecase.PublishBatch(ctx, domain.StreamKey(req.Msg.GetStream()), events)
	var partialErr *domain.PartialPublishError
	if err != nil && !errors.As(err, &partialErr) {
		return connect.NewResponse(&mqhubv1.PublishBatchResponse{
			SuccessCount: 0,
			FailureCount: int32(min(len(events), math.MaxInt32)),
		}), mapPublishErr(err)
	}

	protoErrors := make([]*mqhubv1.PublishError, len(result.Errors))
	for i, e := range result.Errors {
		protoErrors[i] = &mqhubv1.PublishError{
			Index:        int32(min(max(e.Index, 0), math.MaxInt32)),
			ErrorMessage: e.ErrorMessage,
		}
	}

	response := connect.NewResponse(&mqhubv1.PublishBatchResponse{
		MessageIds:   result.MessageIDs,
		SuccessCount: result.SuccessCount,
		FailureCount: result.FailureCount,
		Errors:       protoErrors,
	})
	if partialErr != nil {
		// Some events in the batch failed; report the partial result but
		// still surface a non-OK status so at-least-once clients retry.
		return response, mapPublishErr(err)
	}
	return response, nil
}

// mapPublishErr classifies usecase/domain errors into Connect RPC codes so
// validation failures (bad input) are distinguishable from upstream
// (Redis) unavailability by callers, instead of collapsing everything to
// CodeUnknown.
func mapPublishErr(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, domain.ErrInvalidEvent) || errors.Is(err, usecase.ErrBatchTooLarge) ||
		errors.Is(err, domain.ErrInvalidStreamKey) || errors.Is(err, domain.ErrInvalidConsumerGroup) {
		return connect.NewError(connect.CodeInvalidArgument, err)
	}
	return connect.NewError(connect.CodeUnavailable, err)
}

// CreateConsumerGroup creates a consumer group for a stream.
func (h *Handler) CreateConsumerGroup(ctx context.Context, req *connect.Request[mqhubv1.CreateConsumerGroupRequest]) (*connect.Response[mqhubv1.CreateConsumerGroupResponse], error) {
	err := h.publishUsecase.CreateConsumerGroup(
		ctx,
		domain.StreamKey(req.Msg.GetStream()),
		domain.ConsumerGroup(req.Msg.GetGroup()),
		req.Msg.GetStartId(),
	)
	if err != nil {
		slog.ErrorContext(ctx, "create consumer group failed",
			"stream", req.Msg.GetStream(), "group", req.Msg.GetGroup(), "error", err)
		if errors.Is(err, domain.ErrInvalidStreamKey) || errors.Is(err, domain.ErrInvalidConsumerGroup) {
			return connect.NewResponse(&mqhubv1.CreateConsumerGroupResponse{
				Success: false,
				Message: err.Error(),
			}), connect.NewError(connect.CodeInvalidArgument, err)
		}
		return connect.NewResponse(&mqhubv1.CreateConsumerGroupResponse{
			Success: false,
			Message: "failed to create consumer group",
		}), connect.NewError(connect.CodeUnavailable, errors.New("failed to create consumer group"))
	}

	return connect.NewResponse(&mqhubv1.CreateConsumerGroupResponse{
		Success: true,
		Message: "consumer group created",
	}), nil
}

// GetStreamInfo returns information about a stream.
func (h *Handler) GetStreamInfo(ctx context.Context, req *connect.Request[mqhubv1.GetStreamInfoRequest]) (*connect.Response[mqhubv1.GetStreamInfoResponse], error) {
	info, err := h.publishUsecase.GetStreamInfo(ctx, domain.StreamKey(req.Msg.GetStream()))
	if err != nil {
		return nil, mapPublishErr(err)
	}

	groups := make([]*mqhubv1.ConsumerGroupInfo, len(info.Groups))
	for i, g := range info.Groups {
		groups[i] = &mqhubv1.ConsumerGroupInfo{
			Name:            g.Name,
			Consumers:       g.Consumers,
			Pending:         g.Pending,
			LastDeliveredId: g.LastDeliveredID,
		}
	}

	return connect.NewResponse(&mqhubv1.GetStreamInfoResponse{
		Length:         info.Length,
		RadixTreeKeys:  info.RadixTreeKeys,
		RadixTreeNodes: info.RadixTreeNodes,
		FirstEntryId:   info.FirstEntryID,
		LastEntryId:    info.LastEntryID,
		Groups:         groups,
	}), nil
}

// HealthCheck checks the health of the service.
func (h *Handler) HealthCheck(ctx context.Context, req *connect.Request[mqhubv1.HealthCheckRequest]) (*connect.Response[mqhubv1.HealthCheckResponse], error) {
	health := h.publishUsecase.HealthCheck(ctx)
	redisStatus := "connected"
	if !health.Healthy {
		slog.WarnContext(ctx, "health check failed", "redis_error", health.RedisStatus)
		redisStatus = "disconnected"
	}

	return connect.NewResponse(&mqhubv1.HealthCheckResponse{
		Healthy:       health.Healthy,
		RedisStatus:   redisStatus,
		UptimeSeconds: health.UptimeSeconds,
	}), nil
}

// protoEventToDomain converts a proto Event to a domain Event.
func protoEventToDomain(protoEvent *mqhubv1.Event) *domain.Event {
	if protoEvent == nil {
		return nil
	}

	createdAt := time.Now()
	if protoEvent.GetCreatedAt() != nil {
		createdAt = protoEvent.GetCreatedAt().AsTime()
	}

	return &domain.Event{
		EventID:   protoEvent.GetEventId(),
		EventType: domain.EventType(protoEvent.GetEventType()),
		Source:    protoEvent.GetSource(),
		CreatedAt: createdAt,
		Payload:   protoEvent.GetPayload(),
		Metadata:  protoEvent.GetMetadata(),
	}
}

// GenerateTagsForArticle synchronously generates tags for an article.
func (h *Handler) GenerateTagsForArticle(ctx context.Context, req *connect.Request[mqhubv1.GenerateTagsForArticleRequest]) (*connect.Response[mqhubv1.GenerateTagsForArticleResponse], error) {
	if h.generateTagsUsecase == nil {
		return nil, connect.NewError(connect.CodeUnimplemented, errors.New("tag generation not configured"))
	}
	if req.Msg == nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("request message is required"))
	}

	ucReq := &usecase.GenerateTagsRequest{
		ArticleID: req.Msg.GetArticleId(),
		Title:     req.Msg.GetTitle(),
		Content:   req.Msg.GetContent(),
		FeedID:    req.Msg.GetFeedId(),
		TimeoutMs: req.Msg.GetTimeoutMs(),
	}

	result, err := h.generateTagsUsecase.GenerateTagsForArticle(ctx, ucReq)
	if err != nil {
		slog.ErrorContext(ctx, "generate tags for article failed",
			"article_id", req.Msg.GetArticleId(), "error", err)
		if errors.Is(err, domain.ErrReplyTimeout) {
			return connect.NewResponse(&mqhubv1.GenerateTagsForArticleResponse{
				Success:      false,
				ArticleId:    req.Msg.GetArticleId(),
				ErrorMessage: "tag generation timeout",
			}), connect.NewError(connect.CodeDeadlineExceeded, errors.New("tag generation timeout"))
		}
		return connect.NewResponse(&mqhubv1.GenerateTagsForArticleResponse{
			Success:      false,
			ArticleId:    req.Msg.GetArticleId(),
			ErrorMessage: "tag generation failed",
		}), connect.NewError(connect.CodeUnavailable, errors.New("tag generation failed"))
	}

	// Convert tags to proto format
	protoTags := make([]*mqhubv1.GeneratedTag, len(result.Tags))
	for i, t := range result.Tags {
		protoTags[i] = &mqhubv1.GeneratedTag{
			Id:         t.ID,
			Name:       t.Name,
			Confidence: t.Confidence,
		}
	}

	return connect.NewResponse(&mqhubv1.GenerateTagsForArticleResponse{
		Success:      result.Success,
		ArticleId:    result.ArticleID,
		Tags:         protoTags,
		InferenceMs:  result.InferenceMs,
		ErrorMessage: result.ErrorMessage,
	}), nil
}
