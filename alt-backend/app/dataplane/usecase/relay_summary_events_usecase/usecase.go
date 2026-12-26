// Package relay_summary_events_usecase is the only sender of summary events: a second one could put an older text last.
package relay_summary_events_usecase

import (
	"context"
	"encoding/json"
	"fmt"

	"alt/dataplane/port/summary_event_port"
	"alt/domain"
	"alt/shared/port/knowledge_event_port"
	"alt/shared/port/summary_version_port"
	"alt/utils/textutil"

	"github.com/google/uuid"
)

const (
	batchSize             = 50
	maxPreviousExcerptLen = 200
)

// Result counts what one run did.
type Result struct {
	Settled int
	Failed  int
}

// Usecase relays owed summary events to the event log.
type Usecase struct {
	owed      summary_event_port.OwedSummaryVersionPort
	events    knowledge_event_port.AppendKnowledgeEventPort
	supersede summary_version_port.MarkSummaryVersionSupersededPort
}

// NewUsecase panics on a missing dependency: without it summaries would be saved and never announced.
func NewUsecase(
	owed summary_event_port.OwedSummaryVersionPort,
	events knowledge_event_port.AppendKnowledgeEventPort,
	supersede summary_version_port.MarkSummaryVersionSupersededPort,
) *Usecase {
	if owed == nil || events == nil || supersede == nil {
		panic("relay_summary_events_usecase: every port is required — wire them at the composition root")
	}
	return &Usecase{owed: owed, events: events, supersede: supersede}
}

// RelayOnce works through one batch and returns the first error; a version that fails stays owed and does not stop the rest.
func (u *Usecase) RelayOnce(ctx context.Context) (Result, error) {
	owed, err := u.owed.ListOwedSummaryVersions(ctx, batchSize)
	if err != nil {
		return Result{}, fmt.Errorf("list owed summary events: %w", err)
	}

	var result Result
	var firstErr error
	for i := range owed {
		if err := u.relay(ctx, &owed[i]); err != nil {
			result.Failed++
			if firstErr == nil {
				firstErr = fmt.Errorf("summary version %s: %w", owed[i].SummaryVersionID, err)
			}
			continue
		}
		result.Settled++
	}
	return result, firstErr
}

// relay settles last: a stop at any point leaves the version owed, and every step may be repeated.
func (u *Usecase) relay(ctx context.Context, v *domain.OwedSummaryVersion) error {
	// Quality control has replaced this summary; its event would bring the rejected text to the reader.
	if !domain.IsPlaceholderSummary(v.SavedText) {
		if err := u.announce(ctx, v); err != nil {
			return err
		}
	}
	if err := u.owed.SettleSummaryVersionEvent(ctx, v.SummaryVersionID); err != nil {
		return fmt.Errorf("settle: %w", err)
	}
	return nil
}

func (u *Usecase) announce(ctx context.Context, v *domain.OwedSummaryVersion) error {
	created := map[string]any{
		"summary_version_id": v.SummaryVersionID.String(),
		"article_id":         v.ArticleID.String(),
		"model":              v.Model,
		"prompt_version":     v.PromptVersion,
		"summary_text":       v.SummaryText,
	}
	if v.ArticleTitle != "" {
		created["article_title"] = v.ArticleTitle
	}
	if v.QualityScore != nil {
		created["quality_score"] = *v.QualityScore
	}
	if err := u.appendEvent(ctx, v, domain.EventSummaryVersionCreated, created); err != nil {
		return err
	}

	if v.Previous == nil {
		return nil
	}
	if err := u.appendEvent(ctx, v, domain.EventSummarySuperseded, map[string]any{
		"article_id":               v.ArticleID.String(),
		"new_summary_version_id":   v.SummaryVersionID.String(),
		"old_summary_version_id":   v.Previous.SummaryVersionID.String(),
		"previous_summary_excerpt": textutil.TruncateValidUTF8(v.Previous.SummaryText, maxPreviousExcerptLen),
	}); err != nil {
		return err
	}
	if _, err := u.supersede.MarkSummaryVersionSuperseded(ctx, v.ArticleID, v.SummaryVersionID, v.UserID); err != nil {
		return fmt.Errorf("mark superseded: %w", err)
	}
	return nil
}

func (u *Usecase) appendEvent(ctx context.Context, v *domain.OwedSummaryVersion, eventType string, fields map[string]any) error {
	payload, err := json.Marshal(fields)
	if err != nil {
		return fmt.Errorf("encode %s: %w", eventType, err)
	}
	if _, err := u.events.AppendKnowledgeEvent(ctx, domain.KnowledgeEvent{
		EventID:       uuid.New(),
		OccurredAt:    v.GeneratedAt,
		TenantID:      v.UserID,
		UserID:        &v.UserID,
		ActorType:     domain.ActorService,
		ActorID:       "news-creator",
		EventType:     eventType,
		AggregateType: domain.AggregateArticle,
		AggregateID:   v.ArticleID.String(),
		DedupeKey:     fmt.Sprintf("%s:%s", eventType, v.SummaryVersionID),
		Payload:       payload,
	}); err != nil {
		return fmt.Errorf("append %s: %w", eventType, err)
	}
	return nil
}
