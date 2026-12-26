package domain

import (
	"time"

	"github.com/google/uuid"
)

// SummaryVersion represents a versioned summary artifact.
//
// ArticleTitle is captured at event-emission time and copied verbatim into
// the SummaryVersionCreated event payload so the Knowledge Loop projector's
// reproject-safe enricher can render a substantive narrative (the article's
// title) without doing a latest-state lookup. The field is not persisted on
// the summary_versions row — it is purely transport for the event payload.
type SummaryVersion struct {
	SummaryVersionID uuid.UUID  `json:"summary_version_id" db:"summary_version_id"`
	ArticleID        uuid.UUID  `json:"article_id" db:"article_id"`
	UserID           uuid.UUID  `json:"user_id" db:"user_id"`
	GeneratedAt      time.Time  `json:"generated_at" db:"generated_at"`
	Model            string     `json:"model" db:"model"`
	PromptVersion    string     `json:"prompt_version" db:"prompt_version"`
	InputHash        string     `json:"input_hash" db:"input_hash"`
	QualityScore     *float64   `json:"quality_score" db:"quality_score"`
	SummaryText      string     `json:"summary_text" db:"summary_text"`
	SupersededBy     *uuid.UUID `json:"superseded_by" db:"superseded_by"`
	ArticleTitle     string     `json:"-" db:"-"`
}

// OwedSummaryVersion is a summary version whose knowledge event is not yet known to be in the event log.
type OwedSummaryVersion struct {
	SummaryVersion
	// SavedText is the summary as it is saved now; quality control may have replaced it with a placeholder.
	SavedText string
	// Previous is the version this one replaces, with only its ID and text set.
	Previous *SummaryVersion
}
