package handler

import (
	"context"
	"fmt"

	"connectrpc.com/connect"
	"github.com/google/uuid"
	"google.golang.org/protobuf/types/known/timestamppb"

	sovereignv1 "knowledge-sovereign/gen/proto/services/sovereign/v1"
)

const maxReadingLookupIDs = 500

func parseBoundedUUIDList(field string, raw []string) ([]uuid.UUID, error) {
	if len(raw) > maxReadingLookupIDs {
		return nil, fmt.Errorf("%s exceeds the maximum of %d ids", field, maxReadingLookupIDs)
	}
	ids := make([]uuid.UUID, 0, len(raw))
	for _, s := range raw {
		id, err := parseUUIDField(field, s)
		if err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, nil
}

// ListReadingThemeIdsForArticles returns, per article, the themes whose
// current version contains it. Articles without a theme are omitted.
func (h *SovereignHandler) ListReadingThemeIdsForArticles(
	ctx context.Context,
	req *connect.Request[sovereignv1.ListReadingThemeIdsForArticlesRequest],
) (*connect.Response[sovereignv1.ListReadingThemeIdsForArticlesResponse], error) {
	msg := req.Msg
	userID, err := parseUUIDField("user_id", msg.GetUserId())
	if err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, err)
	}
	articleIDs, err := parseBoundedUUIDList("article_ids", msg.GetArticleIds())
	if err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, err)
	}

	rows, err := h.readDB.ListReadingThemeIdsForArticles(ctx, userID, articleIDs)
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, fmt.Errorf("ListReadingThemeIdsForArticles: %w", err))
	}

	entries := make([]*sovereignv1.ArticleThemeIds, 0, len(rows))
	for _, r := range rows {
		themeIDs := make([]string, 0, len(r.ThemeIDs))
		for _, id := range r.ThemeIDs {
			themeIDs = append(themeIDs, id.String())
		}
		entries = append(entries, &sovereignv1.ArticleThemeIds{
			ArticleId: r.ArticleID.String(),
			ThemeIds:  themeIDs,
		})
	}
	return connect.NewResponse(&sovereignv1.ListReadingThemeIdsForArticlesResponse{Entries: entries}), nil
}

// ListReadingConnections returns the proposed connections for the requested
// origins at one threshold version, plus the origins already evaluated at it.
func (h *SovereignHandler) ListReadingConnections(
	ctx context.Context,
	req *connect.Request[sovereignv1.ListReadingConnectionsRequest],
) (*connect.Response[sovereignv1.ListReadingConnectionsResponse], error) {
	msg := req.Msg
	userID, err := parseUUIDField("user_id", msg.GetUserId())
	if err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, err)
	}
	originIDs, err := parseBoundedUUIDList("origin_article_ids", msg.GetOriginArticleIds())
	if err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, err)
	}
	if msg.GetThresholdVersion() < 1 {
		return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("threshold_version must be positive"))
	}

	conns, evaluated, err := h.readDB.ListReadingConnections(ctx, userID, originIDs, int(msg.GetThresholdVersion()))
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, fmt.Errorf("ListReadingConnections: %w", err))
	}

	entries := make([]*sovereignv1.ReadingConnectionEntry, 0, len(conns))
	for _, c := range conns {
		entry := &sovereignv1.ReadingConnectionEntry{
			OriginArticleId:  c.OriginArticleID.String(),
			TargetArticleId:  c.TargetArticleID.String(),
			ThresholdVersion: safeIntToInt32(c.ThresholdVersion),
			Similarity:       c.Similarity,
			Representation:   c.Representation,
			Rank:             safeIntToInt32(c.Rank),
			Judgment:         c.Judgment,
		}
		if c.ProposedAt != nil {
			entry.ProposedAt = timestamppb.New(*c.ProposedAt)
		}
		if c.JudgedAt != nil {
			entry.JudgedAt = timestamppb.New(*c.JudgedAt)
		}
		entries = append(entries, entry)
	}
	evaluatedIDs := make([]string, 0, len(evaluated))
	for _, id := range evaluated {
		evaluatedIDs = append(evaluatedIDs, id.String())
	}
	return connect.NewResponse(&sovereignv1.ListReadingConnectionsResponse{
		Connections:               entries,
		EvaluatedOriginArticleIds: evaluatedIDs,
	}), nil
}
