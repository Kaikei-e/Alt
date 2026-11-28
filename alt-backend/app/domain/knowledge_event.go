package domain

import (
	"encoding/json"
	"time"

	"github.com/google/uuid"
)

// Event type constants for knowledge events.
const (
	EventArticleCreated        = "ArticleCreated"
	EventArticleUpdated        = "ArticleUpdated"
	EventSummaryVersionCreated = "SummaryVersionCreated"
	EventTagSetVersionCreated  = "TagSetVersionCreated"
	EventHomeItemsSeen         = "HomeItemsSeen"
	EventHomeItemOpened        = "HomeItemOpened"
	EventHomeItemDismissed     = "HomeItemDismissed"
	EventHomeItemAsked         = "HomeItemAsked"
	EventHomeItemListened      = "HomeItemListened"
	EventRecallSnoozed         = "RecallSnoozed"
	EventRecallDismissed       = "RecallDismissed"
	EventSummarySuperseded     = "SummarySuperseded"
	EventSummaryRetracted      = "SummaryRetracted"
	EventTagSetSuperseded      = "TagSetSuperseded"
	EventHomeItemSuperseded    = "HomeItemSuperseded"
	EventReasonMerged          = "ReasonMerged"
	EventHomeItemTagClicked    = "HomeItemTagClicked"

	// EventSummaryNarrativeBackfilled is a discovered event emitted by the
	// summary-narrative-backfill job. It carries an article_title sourced from
	// the current articles row at backfill time so the Knowledge Loop projector
	// can patch why_text on entries whose original SummaryVersionCreated event
	// pre-dated the producer's article_title capture. ADR-000846.
	EventSummaryNarrativeBackfilled = "SummaryNarrativeBackfilled"

	// Knowledge Loop transition events (append-only, versioned string convention).
	// See docs/plan/knowledge-loop-canonical-contract.md §8 and ADR-000831.
	EventKnowledgeLoopObserved          = "knowledge_loop.observed.v1"
	EventKnowledgeLoopOriented          = "knowledge_loop.oriented.v1"
	EventKnowledgeLoopDecisionPresented = "knowledge_loop.decision_presented.v1"
	EventKnowledgeLoopActed             = "knowledge_loop.acted.v1"
	EventKnowledgeLoopReturned          = "knowledge_loop.returned.v1"
	EventKnowledgeLoopDeferred          = "knowledge_loop.deferred.v1"
	EventKnowledgeLoopSessionReset      = "knowledge_loop.session_reset.v1"
	EventKnowledgeLoopLensModeSwitched  = "knowledge_loop.lens_mode_switched.v1"

	// EventKnowledgeLoopReviewed records a deliberate Review-lane action: the
	// user asked the system to recheck (re-surface as NOW with fresh why),
	// archive (dismiss permanently), or mark as reviewed (acknowledge without
	// surfacing again unless new evidence). Promotes Review from a leftover
	// bucket to a re-evaluation queue (fb.md §F goal). Same-stage transition
	// like Deferred — the OODA stage doesn't move; only dismiss_state does.
	EventKnowledgeLoopReviewed = "knowledge_loop.reviewed.v1"

	// EventKnowledgeLoopInternalized is the "I got this" graduation signal
	// emitted from a same-stage TRANSITION_TRIGGER_INTERNALIZE (ADR-000914).
	// The projector flips dismiss_state to DISMISS_STATE_INTERNALIZED, which
	// removes the entry from foreground / Continue / Now reads while keeping
	// the event log appendable so reproject can reconstruct the row. Pairs
	// with the DISMISS_STATE_INTERNALIZED enum value introduced by
	// ADR-000908 §Δ3 — that ADR landed the dismiss state without a producer;
	// this one supplies the canonical producer.
	EventKnowledgeLoopInternalized = "knowledge_loop.internalized.v1"

	// EventKnowledgeLoopActOutcome is a system-emitted closure signal for a
	// prior KnowledgeLoopActed event (ADR-000908 §Δ1). alt-backend view
	// trackers emit `engaged` / `deep_engagement` when dwell or
	// conversation-turn thresholds clear; knowledge-sovereign's
	// act_outcome_cron emits `no_engagement` after a 7-day event-time
	// window expires without an explicit outcome. Consumed by the projector
	// for metrics and by EventLogSurfaceScoreResolver for the
	// ActOutcomeSignal aggregation that drives the down-weight clause in
	// decideBucketV2.
	EventKnowledgeLoopActOutcome = "knowledge_loop.act_outcome.v1"

	// EventArticleUrlBackfilled is a corrective event that repairs the
	// `link` column on `knowledge_home_items` for articles whose original
	// `ArticleCreated` event was written with the legacy wire key (`"link"`)
	// or with no URL key at all. Append-first recovery: the historical
	// event is never mutated; this new event is appended and the projector
	// applies it as a patch-only update. Payload schema lives at
	// `ArticleUrlBackfilledPayload` in knowledge_event_payload.go.
	EventArticleUrlBackfilled = "ArticleUrlBackfilled"

	EventReadingSurfaceViewed       = "reading.surface_viewed.v1"
	EventReadingReachedEnd          = "reading.reached_end.v1"
	EventReadingSessionEnded        = "reading.session_ended.v1"
	EventReadingOpened              = "reading.opened.v1"
	EventReadingQueued              = "reading.queued.v1"
	EventReadingUnqueued            = "reading.unqueued.v1"
	EventReadingThemeOpened         = "reading.theme_opened.v1"
	EventReadingAnnotationCreated   = "reading.annotation_created.v1"
	EventReadingAnnotationDeleted   = "reading.annotation_deleted.v1"
	EventReadingThemeItemCurated    = "reading.theme_item_curated.v1"
	EventReadingThemeCurationRemove = "reading.theme_curation_removed.v1"

	EventReadingAnnotationHidden     = "reading.annotation_hidden.v1"
	EventReadingAnnotationResolved   = "reading.annotation_resolved.v1"
	EventReadingConnectionProposed   = "reading.connection_proposed.v1"
	EventReadingConnectionsEvaluated = "reading.connections_evaluated.v1"
	EventReadingConnectionJudged     = "reading.connection_judged.v1"
)

// Dedupe key namespaces for AppendKnowledgeEvent. Each producer MUST use
// the namespace that matches its event_type so the sovereign dedupe
// registry can reject true duplicates without colliding across producers
// that may legitimately reference the same aggregate id.
const (
	// DedupeKeyArticleCreated is the namespace for `ArticleCreated` events
	// emitted by outbox-worker / connect/v2/internal article-created /
	// knowledge_backfill_job. Format: `article-created:<article_id>`.
	DedupeKeyArticleCreated = "article-created:%s"

	// DedupeKeyArticleUrlBackfill is the namespace for the corrective
	// `ArticleUrlBackfilled` events emitted by the admin one-shot backfill
	// tool. A separate namespace from DedupeKeyArticleCreated so a
	// corrective event for an already-emitted ArticleCreated does NOT
	// collide with the original. Bumped to v2 so the Loop projector
	// (added after v1 had populated the dedupe registry) can finally
	// receive ArticleUrlBackfilled for legacy entries.
	// See: docs/proposals/knowledge-loop-source-url-recovery-dedupe-bump.md
	// Format: `article-url-backfill-v2:<article_id>`.
	DedupeKeyArticleUrlBackfill = "article-url-backfill-v2:%s"
)

// Actor type constants.
const (
	ActorSystem  = "system"
	ActorUser    = "user"
	ActorService = "service"
)

// Aggregate type constants.
const (
	AggregateArticle        = "article"
	AggregateRecap          = "recap"
	AggregateHomeSession    = "home_session"
	AggregateLoopSession    = "loop_session"
	AggregateReadingSession = "reading_session"
	AggregateReadingTheme   = "reading_theme"
)

// KnowledgeEvent represents a single event in the knowledge event store.
type KnowledgeEvent struct {
	EventID       uuid.UUID       `json:"event_id" db:"event_id"`
	EventSeq      int64           `json:"event_seq" db:"event_seq"`
	OccurredAt    time.Time       `json:"occurred_at" db:"occurred_at"`
	TenantID      uuid.UUID       `json:"tenant_id" db:"tenant_id"`
	UserID        *uuid.UUID      `json:"user_id" db:"user_id"`
	ActorType     string          `json:"actor_type" db:"actor_type"`
	ActorID       string          `json:"actor_id" db:"actor_id"`
	EventType     string          `json:"event_type" db:"event_type"`
	AggregateType string          `json:"aggregate_type" db:"aggregate_type"`
	AggregateID   string          `json:"aggregate_id" db:"aggregate_id"`
	CorrelationID *uuid.UUID      `json:"correlation_id" db:"correlation_id"`
	CausationID   *uuid.UUID      `json:"causation_id" db:"causation_id"`
	DedupeKey     string          `json:"dedupe_key" db:"dedupe_key"`
	Payload       json.RawMessage `json:"payload" db:"payload"`
}
