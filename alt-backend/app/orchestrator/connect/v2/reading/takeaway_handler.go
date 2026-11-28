package reading

import (
	"context"
	"errors"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/types/known/timestamppb"

	"alt/connect/errorhandler"
	"alt/connect/v2/middleware"
	"alt/domain"
	readingv1 "alt/gen/proto/alt/reading/v1"
	"alt/orchestrator/usecase/reading_curation_usecase"
	"alt/utils/safeconv"
)

// WithTakeawayUsecases wires the revisit, index, hide and resolve usecases.
// Panics if any dependency is nil (Rule 8: no silent fallback).
func (h *Handler) WithTakeawayUsecases(
	revisit *reading_curation_usecase.ListRevisitTakeawaysUsecase,
	list *reading_curation_usecase.ListTakeawaysUsecase,
	hide *reading_curation_usecase.HideTakeawayUsecase,
	resolve *reading_curation_usecase.ResolveTakeawayQuestionUsecase,
) *Handler {
	if revisit == nil || list == nil || hide == nil || resolve == nil {
		panic("reading: all 4 takeaway usecases are required")
	}
	h.listRevisitUsecase = revisit
	h.listTakeawaysUsecase = list
	h.hideTakeawayUsecase = hide
	h.resolveTakeawayUsecase = resolve
	h.logger.Info("reading_takeaways_enabled")
	return h
}

func (h *Handler) ListRevisitTakeaways(
	ctx context.Context,
	req *connect.Request[readingv1.ListRevisitTakeawaysRequest],
) (*connect.Response[readingv1.ListRevisitTakeawaysResponse], error) {
	if h.listRevisitUsecase == nil {
		panic("reading: ListRevisitTakeaways reached with unwired ListRevisitTakeawaysUsecase (DI gap)")
	}
	user, err := middleware.GetUserContext(ctx)
	if err != nil {
		return nil, connect.NewError(connect.CodeUnauthenticated, nil)
	}
	res, err := h.listRevisitUsecase.Execute(ctx, user.UserID, req.Msg.GetLocalDate(), req.Msg.GetUtcOffsetMinutes())
	if err != nil {
		return nil, h.takeawayError(ctx, err, "ListRevisitTakeaways")
	}
	items := make([]*readingv1.RevisitTakeaway, 0, len(res.Items))
	for _, it := range res.Items {
		items = append(items, &readingv1.RevisitTakeaway{
			Takeaway:            takeawayViewToProto(it.Takeaway),
			Reason:              revisitReasonToProto(it.Reason),
			DaysSinceSaved:      safeconv.Int32(it.DaysSinceSaved),
			RelatedArticleId:    relatedArticleID(it),
			RelatedArticleTitle: it.RelatedArticleTitle,
		})
	}
	return connect.NewResponse(&readingv1.ListRevisitTakeawaysResponse{
		Items:            items,
		SelectorVersion:  res.SelectorVersion,
		TotalCount:       safeconv.Int32(res.TotalCount),
		TotalCountCapped: res.TotalCountCapped,
	}), nil
}

func relatedArticleID(it reading_curation_usecase.RevisitItem) string {
	if it.Reason != reading_curation_usecase.ReasonRelatedRecentRead {
		return ""
	}
	return it.RelatedArticleID.String()
}

func (h *Handler) ListTakeaways(
	ctx context.Context,
	req *connect.Request[readingv1.ListTakeawaysRequest],
) (*connect.Response[readingv1.ListTakeawaysResponse], error) {
	if h.listTakeawaysUsecase == nil {
		panic("reading: ListTakeaways reached with unwired ListTakeawaysUsecase (DI gap)")
	}
	user, err := middleware.GetUserContext(ctx)
	if err != nil {
		return nil, connect.NewError(connect.CodeUnauthenticated, nil)
	}
	page, err := h.listTakeawaysUsecase.Execute(ctx, user.UserID, req.Msg.GetPageSize(), req.Msg.GetPageToken())
	if err != nil {
		return nil, h.takeawayError(ctx, err, "ListTakeaways")
	}
	items := make([]*readingv1.TakeawayItem, 0, len(page.Items))
	for _, v := range page.Items {
		items = append(items, takeawayViewToProto(v))
	}
	return connect.NewResponse(&readingv1.ListTakeawaysResponse{
		Items:         items,
		NextPageToken: page.NextPageToken,
	}), nil
}

func (h *Handler) HideTakeawayFromRevisit(
	ctx context.Context,
	req *connect.Request[readingv1.HideTakeawayFromRevisitRequest],
) (*connect.Response[readingv1.HideTakeawayFromRevisitResponse], error) {
	if h.hideTakeawayUsecase == nil {
		panic("reading: HideTakeawayFromRevisit reached with unwired HideTakeawayUsecase (DI gap)")
	}
	user, err := middleware.GetUserContext(ctx)
	if err != nil {
		return nil, connect.NewError(connect.CodeUnauthenticated, nil)
	}
	if err := h.hideTakeawayUsecase.Execute(ctx, user.UserID, user.TenantID, req.Msg.GetAnnotationId(), req.Msg.GetClientEventId()); err != nil {
		return nil, h.takeawayError(ctx, err, "HideTakeawayFromRevisit")
	}
	return connect.NewResponse(&readingv1.HideTakeawayFromRevisitResponse{}), nil
}

func (h *Handler) ResolveTakeawayQuestion(
	ctx context.Context,
	req *connect.Request[readingv1.ResolveTakeawayQuestionRequest],
) (*connect.Response[readingv1.ResolveTakeawayQuestionResponse], error) {
	if h.resolveTakeawayUsecase == nil {
		panic("reading: ResolveTakeawayQuestion reached with unwired ResolveTakeawayQuestionUsecase (DI gap)")
	}
	user, err := middleware.GetUserContext(ctx)
	if err != nil {
		return nil, connect.NewError(connect.CodeUnauthenticated, nil)
	}
	if err := h.resolveTakeawayUsecase.Execute(ctx, user.UserID, user.TenantID,
		req.Msg.GetAnnotationId(), req.Msg.GetResolutionNote(), req.Msg.GetClientEventId()); err != nil {
		return nil, h.takeawayError(ctx, err, "ResolveTakeawayQuestion")
	}
	return connect.NewResponse(&readingv1.ResolveTakeawayQuestionResponse{}), nil
}

func (h *Handler) takeawayError(ctx context.Context, err error, op string) error {
	switch {
	case errors.Is(err, domain.ErrTakeawayNotFound):
		return connect.NewError(connect.CodeNotFound, err)
	case errors.Is(err, domain.ErrReadingConnectionsDisabled):
		return connect.NewError(connect.CodeFailedPrecondition, err)
	case errors.Is(err, domain.ErrInvalidAnnotationInput):
		return connect.NewError(connect.CodeInvalidArgument, err)
	default:
		return errorhandler.HandleUpstreamError(ctx, h.logger, err, op)
	}
}

func takeawayViewToProto(v reading_curation_usecase.TakeawayView) *readingv1.TakeawayItem {
	out := &readingv1.TakeawayItem{
		Annotation:     articleAnnotationToProto(v.Annotation),
		ArticleTitle:   v.ArticleTitle,
		ArticleUrl:     v.ArticleURL,
		ThemeIds:       v.ThemeIDs,
		ResolutionNote: v.Annotation.ResolutionNote,
	}
	if v.Annotation.HiddenAt != nil {
		out.HiddenAt = timestamppb.New(*v.Annotation.HiddenAt)
	}
	if v.Annotation.ResolvedAt != nil {
		out.ResolvedAt = timestamppb.New(*v.Annotation.ResolvedAt)
	}
	return out
}

func revisitReasonToProto(r reading_curation_usecase.RevisitReason) readingv1.RevisitReason {
	switch r {
	case reading_curation_usecase.ReasonSavedDaysAgo:
		return readingv1.RevisitReason_REVISIT_REASON_SAVED_DAYS_AGO
	case reading_curation_usecase.ReasonOpenQuestion:
		return readingv1.RevisitReason_REVISIT_REASON_OPEN_QUESTION
	case reading_curation_usecase.ReasonRelatedRecentRead:
		return readingv1.RevisitReason_REVISIT_REASON_RELATED_RECENT_READ
	default:
		return readingv1.RevisitReason_REVISIT_REASON_UNSPECIFIED
	}
}
