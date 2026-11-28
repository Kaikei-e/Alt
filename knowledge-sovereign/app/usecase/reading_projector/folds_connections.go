package reading_projector

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"time"

	"github.com/google/uuid"

	"knowledge-sovereign/driver/sovereign_db"
)

const (
	judgmentConnected    = "connected"
	judgmentNotConnected = "not_connected"
)

type readingAnnotationHiddenPayload struct {
	AnnotationID string `json:"annotation_id"`
	HiddenAt     string `json:"hidden_at"`
}

type readingAnnotationResolvedPayload struct {
	AnnotationID   string `json:"annotation_id"`
	ResolvedAt     string `json:"resolved_at"`
	ResolutionNote string `json:"resolution_note"`
}

type readingConnectionProposedPayload struct {
	OriginArticleID  string  `json:"origin_article_id"`
	TargetArticleID  string  `json:"target_article_id"`
	ThresholdVersion int     `json:"threshold_version"`
	Similarity       float64 `json:"similarity"`
	Representation   string  `json:"representation"`
	Rank             int     `json:"rank"`
	ProposedAt       string  `json:"proposed_at"`
}

type readingConnectionsEvaluatedPayload struct {
	OriginArticleID  string  `json:"origin_article_id"`
	ThresholdVersion int     `json:"threshold_version"`
	Representation   string  `json:"representation"`
	MinSimilarity    float64 `json:"min_similarity"`
	CandidateCount   int     `json:"candidate_count"`
	Truncated        bool    `json:"truncated"`
	ProposedCount    int     `json:"proposed_count"`
	EvaluatedAt      string  `json:"evaluated_at"`

	CandidatesWithoutEmbedding int      `json:"candidates_without_embedding"`
	TargetArticleIDs           []string `json:"target_article_ids"`
}

type readingConnectionJudgedPayload struct {
	OriginArticleID  string `json:"origin_article_id"`
	TargetArticleID  string `json:"target_article_id"`
	ThresholdVersion int    `json:"threshold_version"`
	Judgment         string `json:"judgment"`
	JudgedAt         string `json:"judged_at"`
}

// parseEventTime reads an optional RFC3339 payload timestamp, falling back to
// the event's own occurred_at (payload-only, never wall clock).
func parseEventTime(raw string, fallback time.Time, field, eventType string) (time.Time, error) {
	if raw == "" {
		return fallback, nil
	}
	parsed, err := time.Parse(time.RFC3339Nano, raw)
	if err != nil {
		return time.Time{}, fmt.Errorf("invalid %s in %s: %w", field, eventType, err)
	}
	return parsed, nil
}

func (p *Projector) skipWithoutUser(ctx context.Context, evt sovereign_db.KnowledgeEvent) bool {
	if evt.UserID != nil {
		return false
	}
	p.logger.WarnContext(ctx, "reading_projector: skipping event without user_id",
		slog.String("event_type", evt.EventType),
		slog.String("event_id", evt.EventID.String()))
	return true
}

func (p *Projector) foldAnnotationHidden(ctx context.Context, evt sovereign_db.KnowledgeEvent) error {
	var payload readingAnnotationHiddenPayload
	if err := json.Unmarshal(evt.Payload, &payload); err != nil {
		return fmt.Errorf("unmarshal %s: %w", eventReadingAnnotationHidden, err)
	}
	if p.skipWithoutUser(ctx, evt) {
		return nil
	}
	annID, err := uuid.Parse(payload.AnnotationID)
	if err != nil {
		return fmt.Errorf("invalid annotation_id in %s: %w", eventReadingAnnotationHidden, err)
	}
	hiddenAt, err := parseEventTime(payload.HiddenAt, evt.OccurredAt, "hidden_at", eventReadingAnnotationHidden)
	if err != nil {
		return err
	}
	return p.repo.HideReadingAnnotation(ctx, *evt.UserID, annID, hiddenAt)
}

func (p *Projector) foldAnnotationResolved(ctx context.Context, evt sovereign_db.KnowledgeEvent) error {
	var payload readingAnnotationResolvedPayload
	if err := json.Unmarshal(evt.Payload, &payload); err != nil {
		return fmt.Errorf("unmarshal %s: %w", eventReadingAnnotationResolved, err)
	}
	if p.skipWithoutUser(ctx, evt) {
		return nil
	}
	annID, err := uuid.Parse(payload.AnnotationID)
	if err != nil {
		return fmt.Errorf("invalid annotation_id in %s: %w", eventReadingAnnotationResolved, err)
	}
	resolvedAt, err := parseEventTime(payload.ResolvedAt, evt.OccurredAt, "resolved_at", eventReadingAnnotationResolved)
	if err != nil {
		return err
	}
	return p.repo.ResolveReadingAnnotation(ctx, *evt.UserID, annID, resolvedAt, payload.ResolutionNote)
}

func (p *Projector) foldConnectionProposed(ctx context.Context, evt sovereign_db.KnowledgeEvent) error {
	var payload readingConnectionProposedPayload
	if err := json.Unmarshal(evt.Payload, &payload); err != nil {
		return fmt.Errorf("unmarshal %s: %w", eventReadingConnectionProposed, err)
	}
	if p.skipWithoutUser(ctx, evt) {
		return nil
	}
	origin, err := uuid.Parse(payload.OriginArticleID)
	if err != nil {
		return fmt.Errorf("invalid origin_article_id in %s: %w", eventReadingConnectionProposed, err)
	}
	target, err := uuid.Parse(payload.TargetArticleID)
	if err != nil {
		return fmt.Errorf("invalid target_article_id in %s: %w", eventReadingConnectionProposed, err)
	}
	if payload.ThresholdVersion < 1 {
		return fmt.Errorf("invalid threshold_version %d in %s", payload.ThresholdVersion, eventReadingConnectionProposed)
	}
	proposedAt, err := parseEventTime(payload.ProposedAt, evt.OccurredAt, "proposed_at", eventReadingConnectionProposed)
	if err != nil {
		return err
	}
	return p.repo.UpsertReadingConnectionProposed(ctx, sovereign_db.ReadingConnection{
		UserID:           *evt.UserID,
		TenantID:         evt.TenantID,
		OriginArticleID:  origin,
		TargetArticleID:  target,
		ThresholdVersion: payload.ThresholdVersion,
		Similarity:       payload.Similarity,
		Representation:   payload.Representation,
		Rank:             payload.Rank,
		ProposedAt:       &proposedAt,
	})
}

func (p *Projector) foldConnectionsEvaluated(ctx context.Context, evt sovereign_db.KnowledgeEvent) error {
	var payload readingConnectionsEvaluatedPayload
	if err := json.Unmarshal(evt.Payload, &payload); err != nil {
		return fmt.Errorf("unmarshal %s: %w", eventReadingConnectionsEvaluated, err)
	}
	if p.skipWithoutUser(ctx, evt) {
		return nil
	}
	origin, err := uuid.Parse(payload.OriginArticleID)
	if err != nil {
		return fmt.Errorf("invalid origin_article_id in %s: %w", eventReadingConnectionsEvaluated, err)
	}
	if payload.ThresholdVersion < 1 {
		return fmt.Errorf("invalid threshold_version %d in %s", payload.ThresholdVersion, eventReadingConnectionsEvaluated)
	}
	evaluatedAt, err := parseEventTime(payload.EvaluatedAt, evt.OccurredAt, "evaluated_at", eventReadingConnectionsEvaluated)
	if err != nil {
		return err
	}
	targets := make([]uuid.UUID, 0, len(payload.TargetArticleIDs))
	for _, raw := range payload.TargetArticleIDs {
		id, err := uuid.Parse(raw)
		if err != nil {
			return fmt.Errorf("invalid target_article_ids entry in %s: %w", eventReadingConnectionsEvaluated, err)
		}
		targets = append(targets, id)
	}
	return p.repo.UpsertReadingConnectionEvaluation(ctx, sovereign_db.ReadingConnectionEvaluation{
		UserID:                     *evt.UserID,
		TenantID:                   evt.TenantID,
		OriginArticleID:            origin,
		ThresholdVersion:           payload.ThresholdVersion,
		Representation:             payload.Representation,
		MinSimilarity:              payload.MinSimilarity,
		CandidateCount:             payload.CandidateCount,
		Truncated:                  payload.Truncated,
		ProposedCount:              payload.ProposedCount,
		CandidatesWithoutEmbedding: payload.CandidatesWithoutEmbedding,
		TargetArticleIDs:           targets,
		EvaluatedAt:                evaluatedAt,
		LastEventSeq:               evt.EventSeq,
	})
}

func (p *Projector) foldConnectionJudged(ctx context.Context, evt sovereign_db.KnowledgeEvent) error {
	var payload readingConnectionJudgedPayload
	if err := json.Unmarshal(evt.Payload, &payload); err != nil {
		return fmt.Errorf("unmarshal %s: %w", eventReadingConnectionJudged, err)
	}
	if p.skipWithoutUser(ctx, evt) {
		return nil
	}
	origin, err := uuid.Parse(payload.OriginArticleID)
	if err != nil {
		return fmt.Errorf("invalid origin_article_id in %s: %w", eventReadingConnectionJudged, err)
	}
	target, err := uuid.Parse(payload.TargetArticleID)
	if err != nil {
		return fmt.Errorf("invalid target_article_id in %s: %w", eventReadingConnectionJudged, err)
	}
	if payload.ThresholdVersion < 1 {
		return fmt.Errorf("invalid threshold_version %d in %s", payload.ThresholdVersion, eventReadingConnectionJudged)
	}
	if payload.Judgment != judgmentConnected && payload.Judgment != judgmentNotConnected {
		return fmt.Errorf("invalid judgment %q in %s", payload.Judgment, eventReadingConnectionJudged)
	}
	judgedAt, err := parseEventTime(payload.JudgedAt, evt.OccurredAt, "judged_at", eventReadingConnectionJudged)
	if err != nil {
		return err
	}
	return p.repo.UpsertReadingConnectionJudged(ctx, sovereign_db.ReadingConnection{
		UserID:           *evt.UserID,
		TenantID:         evt.TenantID,
		OriginArticleID:  origin,
		TargetArticleID:  target,
		ThresholdVersion: payload.ThresholdVersion,
		Judgment:         payload.Judgment,
		JudgedAt:         &judgedAt,
		LastEventSeq:     evt.EventSeq,
	})
}
