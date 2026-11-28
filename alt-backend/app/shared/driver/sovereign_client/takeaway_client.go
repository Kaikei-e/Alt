package sovereign_client

import (
	"context"
	"fmt"
	"time"

	"connectrpc.com/connect"
	"github.com/google/uuid"

	sovereignv1 "alt/gen/proto/services/sovereign/v1"
)

type ReadingConnectionRow struct {
	OriginArticleID  uuid.UUID
	TargetArticleID  uuid.UUID
	ThresholdVersion int
	Similarity       float64
	Representation   string
	Rank             int
	ProposedAt       time.Time
	Judgment         string
	JudgedAt         *time.Time
}

type ReadingConnectionsResult struct {
	Connections               []ReadingConnectionRow
	EvaluatedOriginArticleIDs []uuid.UUID
}

// ListReadingThemeIDsForArticles returns, per article, the ids of the themes
// whose current membership contains it. Articles with no theme are absent.
func (c *Client) ListReadingThemeIDsForArticles(ctx context.Context, userID uuid.UUID, articleIDs []uuid.UUID) (map[uuid.UUID][]string, error) {
	if !c.enabled {
		return nil, ErrSovereignDisabled
	}
	out := make(map[uuid.UUID][]string, len(articleIDs))
	if len(articleIDs) == 0 {
		return out, nil
	}
	resp, err := c.client.ListReadingThemeIdsForArticles(ctx, connect.NewRequest(&sovereignv1.ListReadingThemeIdsForArticlesRequest{
		UserId:     userID.String(),
		ArticleIds: uuidStrings(articleIDs),
	}))
	if err != nil {
		return nil, fmt.Errorf("sovereign ListReadingThemeIdsForArticles: %w", err)
	}
	for _, e := range resp.Msg.GetEntries() {
		id, err := uuid.Parse(e.GetArticleId())
		if err != nil {
			return nil, fmt.Errorf("sovereign ListReadingThemeIdsForArticles invalid article_id %q: %w", e.GetArticleId(), err)
		}
		out[id] = e.GetThemeIds()
	}
	return out, nil
}

// ListReadingConnections reads the proposed connections of the given origin
// articles at one threshold version, plus which origins already have an
// evaluation record at that version.
func (c *Client) ListReadingConnections(ctx context.Context, userID uuid.UUID, originArticleIDs []uuid.UUID, thresholdVersion int32) (ReadingConnectionsResult, error) {
	if !c.enabled {
		return ReadingConnectionsResult{}, ErrSovereignDisabled
	}
	resp, err := c.client.ListReadingConnections(ctx, connect.NewRequest(&sovereignv1.ListReadingConnectionsRequest{
		UserId:           userID.String(),
		OriginArticleIds: uuidStrings(originArticleIDs),
		ThresholdVersion: thresholdVersion,
	}))
	if err != nil {
		return ReadingConnectionsResult{}, fmt.Errorf("sovereign ListReadingConnections: %w", err)
	}

	var res ReadingConnectionsResult
	for _, pb := range resp.Msg.GetConnections() {
		origin, err := uuid.Parse(pb.GetOriginArticleId())
		if err != nil {
			return ReadingConnectionsResult{}, fmt.Errorf("sovereign ListReadingConnections invalid origin_article_id %q: %w", pb.GetOriginArticleId(), err)
		}
		target, err := uuid.Parse(pb.GetTargetArticleId())
		if err != nil {
			return ReadingConnectionsResult{}, fmt.Errorf("sovereign ListReadingConnections invalid target_article_id %q: %w", pb.GetTargetArticleId(), err)
		}
		var proposedAt time.Time
		if pb.GetProposedAt() != nil {
			proposedAt = pb.GetProposedAt().AsTime()
		}
		res.Connections = append(res.Connections, ReadingConnectionRow{
			OriginArticleID:  origin,
			TargetArticleID:  target,
			ThresholdVersion: int(pb.GetThresholdVersion()),
			Similarity:       pb.GetSimilarity(),
			Representation:   pb.GetRepresentation(),
			Rank:             int(pb.GetRank()),
			ProposedAt:       proposedAt,
			Judgment:         pb.GetJudgment(),
			JudgedAt:         optionalTime(pb.GetJudgedAt()),
		})
	}
	for _, raw := range resp.Msg.GetEvaluatedOriginArticleIds() {
		id, err := uuid.Parse(raw)
		if err != nil {
			return ReadingConnectionsResult{}, fmt.Errorf("sovereign ListReadingConnections invalid evaluated origin %q: %w", raw, err)
		}
		res.EvaluatedOriginArticleIDs = append(res.EvaluatedOriginArticleIDs, id)
	}
	return res, nil
}
