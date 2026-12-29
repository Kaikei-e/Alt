package datahubapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"alt/dataplane/port/internal_article_port"
	"alt/domain"
	datahubv1 "alt/gen/proto/services/datahub/v1"

	"connectrpc.com/connect"
	"github.com/google/uuid"
	"google.golang.org/protobuf/types/known/timestamppb"
)

func (h *Handler) SaveArticleSummary(ctx context.Context, req *connect.Request[datahubv1.SaveArticleSummaryRequest]) (*connect.Response[datahubv1.SaveArticleSummaryResponse], error) {
	if h.saveArticleSummary == nil {
		return nil, connect.NewError(connect.CodeUnimplemented, errors.New("not yet implemented"))
	}
	if req.Msg.GetArticleId() == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("article_id is required"))
	}
	if req.Msg.GetSummary() == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("summary is required"))
	}
	if req.Msg.GetUserId() == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("user_id is required"))
	}

	err := h.saveArticleSummary.SaveArticleSummary(ctx, internal_article_port.SaveArticleSummaryParams{
		ArticleID: req.Msg.GetArticleId(),
		UserID:    req.Msg.GetUserId(),
		// Empty for pre-processor, which does not know the title. Set by
		// alt-backend's summarise paths, which do (ADR-000954 Wave 3 batch 5).
		ArticleTitle: req.Msg.GetArticleTitle(),
		Summary:      req.Msg.GetSummary(),
		Language:     req.Msg.GetLanguage(),
	})
	if err != nil {
		h.logger.Error("SaveArticleSummary failed", "error", err)
		return nil, connect.NewError(connect.CodeInternal, errors.New("failed to save article summary"))
	}

	// Also create summary version + knowledge event for Knowledge Home —
	// unless the caller says it owns its own versioning.
	//
	// Chaining the version onto this write is right for pre-processor, which
	// has no other way to record one, and wrong for a caller that appends its
	// own: alt-backend's stream-summarise path does exactly that, under its own
	// model name, and would otherwise get two versions and two
	// SummaryVersionCreated events for one summary. The only symptom would be a
	// duplicated entry in the Knowledge Home timeline, which no test on either
	// side reads. SUMMARY_VERSIONING_SKIP makes the caller say so.
	if req.Msg.GetSummaryVersioning() != datahubv1.SummaryVersioning_SUMMARY_VERSIONING_SKIP &&
		!domain.IsPlaceholderSummary(req.Msg.GetSummary()) &&
		h.createSummaryVersionUsecase != nil {
		articleUUID, parseErr := uuid.Parse(req.Msg.GetArticleId())
		userUUID, userParseErr := uuid.Parse(req.Msg.GetUserId())
		if parseErr == nil && userParseErr == nil {
			sv := domain.SummaryVersion{
				ArticleID:   articleUUID,
				UserID:      userUUID,
				SummaryText: req.Msg.GetSummary(),
				Model:       "pre-processor",
			}
			// Capture the article title at event-emission time so the
			// Knowledge Loop projector's reproject-safe enricher can render a
			// real card narrative (e.g. "{title} — fresh summary ready to
			// read.") instead of falling back to the generic feed-level
			// sentence. The lookup happens here at the handler boundary —
			// projection time stays pure (event payload only).
			if h.getArticleByID != nil {
				if article, lookupErr := h.getArticleByID.GetArticleByID(ctx, req.Msg.GetArticleId()); lookupErr == nil && article != nil {
					sv.ArticleTitle = article.Title
				}
			}
			// Execute writes the summary_versions row and then appends
			// SummaryVersionCreated, so a failure can leave a version row that
			// no projection ever sees and no repair path visits. The RPC
			// result is the only acknowledgement this write has — callers read
			// nothing but Success — so it is what gets withheld, exactly as on
			// the ArticleCreated path. Unavailable rather than Internal
			// because the caller's correct response is to send the summary
			// again: the re-send supersedes the orphaned version and appends
			// the event that was lost.
			if svErr := h.createSummaryVersionUsecase.Execute(ctx, sv); svErr != nil {
				h.logger.Error("failed to create summary version; refusing to acknowledge the write",
					"error", svErr, "article_id", req.Msg.GetArticleId())
				return nil, connect.NewError(connect.CodeUnavailable,
					errors.New("summary written but its version could not be recorded; retry"))
			}
		}
	}

	return connect.NewResponse(&datahubv1.SaveArticleSummaryResponse{
		Success: true,
	}), nil
}

// ── Summary quality operations (quality checker) ──

func (h *Handler) DeleteArticleSummary(ctx context.Context, req *connect.Request[datahubv1.DeleteArticleSummaryRequest]) (*connect.Response[datahubv1.DeleteArticleSummaryResponse], error) {
	if h.deleteArticleSummary == nil {
		return nil, connect.NewError(connect.CodeUnimplemented, errors.New("not yet implemented"))
	}
	if req.Msg.GetArticleId() == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("article_id is required"))
	}

	err := h.deleteArticleSummary.DeleteArticleSummary(ctx, req.Msg.GetArticleId())
	if err != nil {
		h.logger.Error("DeleteArticleSummary failed", "error", err)
		return nil, connect.NewError(connect.CodeInternal, errors.New("failed to delete article summary"))
	}

	// Emit SummaryRetracted so knowledge-sovereign clears stale/rejected
	// summary excerpts from knowledge_home_items (ADR-001042).
	if h.knowledgeEventPort != nil && h.getArticleByID != nil {
		article, lookupErr := h.getArticleByID.GetArticleByID(ctx, req.Msg.GetArticleId())
		if lookupErr != nil || article == nil {
			h.logger.Warn("DeleteArticleSummary: could not resolve article owner for SummaryRetracted",
				"article_id", req.Msg.GetArticleId(), "error", lookupErr)
		} else if userUUID, parseErr := uuid.Parse(article.UserID); parseErr == nil && userUUID != uuid.Nil {
			now := time.Now().UTC()
			eventID := uuid.New()
			payload, _ := json.Marshal(map[string]string{
				"article_id": req.Msg.GetArticleId(),
				"reason":     "quality_deleted",
			})
			kevent := domain.KnowledgeEvent{
				EventID:       eventID,
				OccurredAt:    now,
				TenantID:      userUUID,
				UserID:        &userUUID,
				ActorType:     domain.ActorService,
				ActorID:       "alt-data-hub",
				EventType:     domain.EventSummaryRetracted,
				AggregateType: domain.AggregateArticle,
				AggregateID:   req.Msg.GetArticleId(),
				DedupeKey:     fmt.Sprintf("summary-retracted:%s:%s", req.Msg.GetArticleId(), eventID.String()),
				Payload:       payload,
			}
			if _, appendErr := h.knowledgeEventPort.AppendKnowledgeEvent(ctx, kevent); appendErr != nil {
				h.logger.Error("DeleteArticleSummary: failed to append SummaryRetracted event",
					"article_id", req.Msg.GetArticleId(), "error", appendErr)
				return nil, connect.NewError(connect.CodeUnavailable,
					errors.New("summary deleted but retraction event could not be recorded; retry"))
			}
		}
	} else {
		h.logger.Warn("DeleteArticleSummary: knowledgeEventPort or getArticleByID is unwired; SummaryRetracted skipped",
			"article_id", req.Msg.GetArticleId(),
			"knowledge_event_port_wired", h.knowledgeEventPort != nil,
			"get_article_by_id_wired", h.getArticleByID != nil)
	}

	return connect.NewResponse(&datahubv1.DeleteArticleSummaryResponse{
		Success: true,
	}), nil
}

func (h *Handler) CheckArticleSummaryExists(ctx context.Context, req *connect.Request[datahubv1.CheckArticleSummaryExistsRequest]) (*connect.Response[datahubv1.CheckArticleSummaryExistsResponse], error) {
	if h.checkArticleSummaryExists == nil {
		return nil, connect.NewError(connect.CodeUnimplemented, errors.New("not yet implemented"))
	}
	if req.Msg.GetArticleId() == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("article_id is required"))
	}

	exists, summaryID, err := h.checkArticleSummaryExists.CheckArticleSummaryExists(ctx, req.Msg.GetArticleId())
	if err != nil {
		h.logger.Error("CheckArticleSummaryExists failed", "error", err)
		return nil, connect.NewError(connect.CodeInternal, errors.New("failed to check article summary existence"))
	}

	return connect.NewResponse(&datahubv1.CheckArticleSummaryExistsResponse{
		Exists:    exists,
		SummaryId: summaryID,
	}), nil
}

func (h *Handler) FindArticlesWithSummaries(ctx context.Context, req *connect.Request[datahubv1.FindArticlesWithSummariesRequest]) (*connect.Response[datahubv1.FindArticlesWithSummariesResponse], error) {
	if h.findSummariesForAI == nil {
		return nil, connect.NewError(connect.CodeUnimplemented, errors.New("not yet implemented"))
	}

	hosts, err := h.loadAIMaterialHosts(ctx)
	if err != nil {
		return nil, err
	}

	limit := clampLimit(int(req.Msg.GetLimit()))

	var lastCreatedAt *time.Time
	if req.Msg.GetLastCreatedAt() != nil {
		t := req.Msg.GetLastCreatedAt().AsTime()
		lastCreatedAt = &t
	}

	articles, nextCreatedAt, nextID, err := h.findSummariesForAI.FindArticlesWithSummariesForAIMaterial(ctx, lastCreatedAt, req.Msg.GetLastId(), limit, hosts)
	if err != nil {
		h.logger.Error("FindArticlesWithSummaries failed", "error", err)
		return nil, connect.NewError(connect.CodeInternal, errors.New("failed to find articles with summaries"))
	}

	protoArticles := make([]*datahubv1.ArticleWithSummaryItem, len(articles))
	for i, a := range articles {
		protoArticles[i] = &datahubv1.ArticleWithSummaryItem{
			ArticleId:       a.ArticleID,
			ArticleContent:  a.ArticleContent,
			ArticleUrl:      a.ArticleURL,
			SummaryId:       a.SummaryID,
			SummaryJapanese: a.SummaryJapanese,
			CreatedAt:       timestamppb.New(a.CreatedAt),
		}
	}

	resp := &datahubv1.FindArticlesWithSummariesResponse{
		Articles: protoArticles,
		NextId:   nextID,
	}
	if nextCreatedAt != nil {
		resp.NextCreatedAt = timestamppb.New(*nextCreatedAt)
	}

	return connect.NewResponse(resp), nil
}

// ── Summarization operations (pre-processor polling) ──

func (h *Handler) ListUnsummarizedArticles(ctx context.Context, req *connect.Request[datahubv1.ListUnsummarizedArticlesRequest]) (*connect.Response[datahubv1.ListUnsummarizedArticlesResponse], error) {
	if h.listUnsummarizedForAI == nil {
		return nil, connect.NewError(connect.CodeUnimplemented, errors.New("not yet implemented"))
	}

	hosts, err := h.loadAIMaterialHosts(ctx)
	if err != nil {
		return nil, err
	}

	limit := clampLimit(int(req.Msg.GetLimit()))

	var lastCreatedAt *time.Time
	if req.Msg.GetLastCreatedAt() != nil {
		t := req.Msg.GetLastCreatedAt().AsTime()
		lastCreatedAt = &t
	}

	articles, nextCreatedAt, nextID, err := h.listUnsummarizedForAI.ListUnsummarizedArticlesForAIMaterial(ctx, lastCreatedAt, req.Msg.GetLastId(), limit, hosts)
	if err != nil {
		h.logger.Error("ListUnsummarizedArticles failed", "error", err)
		return nil, connect.NewError(connect.CodeInternal, errors.New("failed to list unsummarized articles"))
	}

	protoArticles := make([]*datahubv1.UnsummarizedArticle, len(articles))
	for i, a := range articles {
		protoArticles[i] = &datahubv1.UnsummarizedArticle{
			Id:        a.ID,
			Title:     a.Title,
			Content:   a.Content,
			Url:       a.URL,
			CreatedAt: timestamppb.New(a.CreatedAt),
			UserId:    a.UserID,
		}
	}

	resp := &datahubv1.ListUnsummarizedArticlesResponse{
		Articles: protoArticles,
		NextId:   nextID,
	}
	if nextCreatedAt != nil {
		resp.NextCreatedAt = timestamppb.New(*nextCreatedAt)
	}

	return connect.NewResponse(resp), nil
}

func (h *Handler) HasUnsummarizedArticles(ctx context.Context, _ *connect.Request[datahubv1.HasUnsummarizedArticlesRequest]) (*connect.Response[datahubv1.HasUnsummarizedArticlesResponse], error) {
	if h.hasUnsummarizedForAI == nil {
		return nil, connect.NewError(connect.CodeUnimplemented, errors.New("not yet implemented"))
	}

	hosts, err := h.loadAIMaterialHosts(ctx)
	if err != nil {
		return nil, err
	}

	has, err := h.hasUnsummarizedForAI.HasUnsummarizedArticlesForAIMaterial(ctx, hosts)
	if err != nil {
		h.logger.Error("HasUnsummarizedArticles failed", "error", err)
		return nil, connect.NewError(connect.CodeInternal, errors.New("failed to check unsummarized articles"))
	}

	return connect.NewResponse(&datahubv1.HasUnsummarizedArticlesResponse{
		HasUnsummarized: has,
	}), nil
}

func (h *Handler) GetArticleSummaryByArticleID(ctx context.Context, req *connect.Request[datahubv1.GetArticleSummaryByArticleIDRequest]) (*connect.Response[datahubv1.GetArticleSummaryByArticleIDResponse], error) {
	if req.Msg.GetArticleId() == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("article_id is required"))
	}

	userID, err := requiredUUID(req.Msg.GetUserId(), "user_id")
	if err != nil {
		return nil, err
	}

	summary, err := h.feed.GetSummaryByArticleID(ctx, req.Msg.GetArticleId(), &userID)
	if err != nil {
		h.logger.ErrorContext(ctx, "GetArticleSummaryByArticleID failed", "error", err)
		return nil, connect.NewError(connect.CodeInternal, errors.New("failed to get article summary"))
	}
	return connect.NewResponse(&datahubv1.GetArticleSummaryByArticleIDResponse{Summary: feedSummaryToProto(summary)}), nil
}
