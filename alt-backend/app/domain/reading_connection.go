package domain

import (
	"errors"
	"time"

	"github.com/google/uuid"
)

// Judgments recorded against a proposed article connection.
const (
	ConnectionJudgmentNone         = ""
	ConnectionJudgmentConnected    = "connected"
	ConnectionJudgmentNotConnected = "not_connected"
)

// ReadingConnection is one read-model row: article Target was proposed as
// related to article Origin under a given threshold version.
type ReadingConnection struct {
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

// ReadingConnectionsSnapshot is the read-model answer for a set of origins:
// their connections and which origins already carry an evaluation record at
// the requested threshold version.
type ReadingConnectionsSnapshot struct {
	Connections               []ReadingConnection
	EvaluatedOriginArticleIDs []uuid.UUID
}

// AggregateReadingConnection is the aggregate type of connection events; the
// aggregate id is the origin article id.
const AggregateReadingConnection = "reading_connection"

var (
	// ErrReadingConnectionsDisabled means the ADR-001049 evaluation gate is closed.
	ErrReadingConnectionsDisabled = errors.New("reading connections are disabled")
)
