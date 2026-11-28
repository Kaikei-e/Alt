package reading

import (
	"context"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/types/known/timestamppb"

	"alt/connect/v2/middleware"
	"alt/domain"
	readingv1 "alt/gen/proto/alt/reading/v1"
	"alt/orchestrator/usecase/reading_curation_usecase"
)

// WithConnectionUsecases wires the article-connection usecases. They are always
// present; a closed evaluation gate is handled inside them. Panics on nil
// (Rule 8: no silent fallback).
func (h *Handler) WithConnectionUsecases(
	list *reading_curation_usecase.ListArticleConnectionsUsecase,
	judge *reading_curation_usecase.JudgeArticleConnectionUsecase,
) *Handler {
	if list == nil || judge == nil {
		panic("reading: both article-connection usecases are required")
	}
	h.listConnectionsUsecase = list
	h.judgeConnectionUsecase = judge
	h.logger.Info("reading_connections_handler_enabled")
	return h
}

func (h *Handler) ListArticleConnections(
	ctx context.Context,
	req *connect.Request[readingv1.ListArticleConnectionsRequest],
) (*connect.Response[readingv1.ListArticleConnectionsResponse], error) {
	if h.listConnectionsUsecase == nil {
		panic("reading: ListArticleConnections reached with unwired ListArticleConnectionsUsecase (DI gap)")
	}
	user, err := middleware.GetUserContext(ctx)
	if err != nil {
		return nil, connect.NewError(connect.CodeUnauthenticated, nil)
	}
	views, err := h.listConnectionsUsecase.Execute(ctx, user.UserID, user.TenantID, req.Msg.GetArticleId())
	if err != nil {
		return nil, h.takeawayError(ctx, err, "ListArticleConnections")
	}
	out := make([]*readingv1.ArticleConnection, 0, len(views))
	for _, v := range views {
		c := &readingv1.ArticleConnection{
			TargetArticleId: v.TargetArticleID.String(),
			Title:           v.Title,
			Url:             v.URL,
			Judgment:        connectionJudgmentToProto(v.Judgment),
		}
		if v.ReadAt != nil {
			c.ReadAt = timestamppb.New(*v.ReadAt)
		}
		for _, a := range v.Takeaways {
			c.Takeaways = append(c.Takeaways, articleAnnotationToProto(a))
		}
		out = append(out, c)
	}
	return connect.NewResponse(&readingv1.ListArticleConnectionsResponse{Connections: out}), nil
}

func (h *Handler) JudgeArticleConnection(
	ctx context.Context,
	req *connect.Request[readingv1.JudgeArticleConnectionRequest],
) (*connect.Response[readingv1.JudgeArticleConnectionResponse], error) {
	if h.judgeConnectionUsecase == nil {
		panic("reading: JudgeArticleConnection reached with unwired JudgeArticleConnectionUsecase (DI gap)")
	}
	user, err := middleware.GetUserContext(ctx)
	if err != nil {
		return nil, connect.NewError(connect.CodeUnauthenticated, nil)
	}
	if err := h.judgeConnectionUsecase.Execute(ctx, user.UserID, user.TenantID,
		req.Msg.GetOriginArticleId(), req.Msg.GetTargetArticleId(),
		connectionJudgmentFromProto(req.Msg.GetJudgment()), req.Msg.GetClientEventId()); err != nil {
		return nil, h.takeawayError(ctx, err, "JudgeArticleConnection")
	}
	return connect.NewResponse(&readingv1.JudgeArticleConnectionResponse{}), nil
}

func connectionJudgmentToProto(j string) readingv1.ConnectionJudgment {
	switch j {
	case domain.ConnectionJudgmentConnected:
		return readingv1.ConnectionJudgment_CONNECTION_JUDGMENT_CONNECTED
	case domain.ConnectionJudgmentNotConnected:
		return readingv1.ConnectionJudgment_CONNECTION_JUDGMENT_NOT_CONNECTED
	default:
		return readingv1.ConnectionJudgment_CONNECTION_JUDGMENT_UNSPECIFIED
	}
}

// connectionJudgmentFromProto maps UNSPECIFIED and unknown values to the empty
// judgment, which the usecase rejects as invalid.
func connectionJudgmentFromProto(j readingv1.ConnectionJudgment) string {
	switch j {
	case readingv1.ConnectionJudgment_CONNECTION_JUDGMENT_CONNECTED:
		return domain.ConnectionJudgmentConnected
	case readingv1.ConnectionJudgment_CONNECTION_JUDGMENT_NOT_CONNECTED:
		return domain.ConnectionJudgmentNotConnected
	default:
		return domain.ConnectionJudgmentNone
	}
}
