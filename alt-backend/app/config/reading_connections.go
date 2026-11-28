package config

import (
	"fmt"
	"log/slog"
	"math"
	"strconv"
	"strings"
)

const (
	readingConnectionsModeEnabled  = "enabled"
	readingConnectionsModeDisabled = "disabled"
)

// ReadingConnectionRepresentations lists the embedding representations the
// proximity API understands.
var ReadingConnectionRepresentations = []string{"first_chunk", "chunk_mean", "nearest_chunk_pair"}

// ReadingConnectionsConfig is the raw environment form of the evaluation gate.
// Fields are strings so that "unset" and "zero" stay distinguishable; use
// ParseReadingConnections for the typed value.
type ReadingConnectionsConfig struct {
	Mode             string `json:"mode" env:"READING_CONNECTIONS_MODE"`
	Representation   string `json:"representation" env:"READING_CONNECTIONS_REPRESENTATION"`
	MinSimilarity    string `json:"min_similarity" env:"READING_CONNECTIONS_MIN_SIMILARITY"`
	ThresholdVersion string `json:"threshold_version" env:"READING_CONNECTIONS_THRESHOLD_VERSION"`
}

// ReadingConnections is the validated gate shared by every consumer of the
// article-connection feature. Enabled=false means the other fields are zero.
type ReadingConnections struct {
	Enabled          bool
	Representation   string
	MinSimilarity    float64
	ThresholdVersion int
}

// ParseReadingConnections validates the gate. MODE is mandatory; the other
// three values are mandatory only when enabled.
func ParseReadingConnections(raw ReadingConnectionsConfig) (ReadingConnections, error) {
	switch strings.TrimSpace(raw.Mode) {
	case readingConnectionsModeDisabled:
		return ReadingConnections{}, nil
	case readingConnectionsModeEnabled:
	default:
		return ReadingConnections{}, fmt.Errorf("READING_CONNECTIONS_MODE is required and must be %q or %q (got %q)",
			readingConnectionsModeEnabled, readingConnectionsModeDisabled, raw.Mode)
	}

	repr := strings.TrimSpace(raw.Representation)
	valid := false
	for _, r := range ReadingConnectionRepresentations {
		if repr == r {
			valid = true
		}
	}
	if !valid {
		return ReadingConnections{}, fmt.Errorf("READING_CONNECTIONS_REPRESENTATION is required when enabled and must be one of %v (got %q)",
			ReadingConnectionRepresentations, raw.Representation)
	}

	minSim, err := strconv.ParseFloat(strings.TrimSpace(raw.MinSimilarity), 64)
	if err != nil || math.IsNaN(minSim) || minSim <= 0 || minSim > 1 {
		return ReadingConnections{}, fmt.Errorf("READING_CONNECTIONS_MIN_SIMILARITY is required when enabled and must be in (0,1] (got %q)", raw.MinSimilarity)
	}

	version, err := strconv.Atoi(strings.TrimSpace(raw.ThresholdVersion))
	if err != nil || version <= 0 {
		return ReadingConnections{}, fmt.Errorf("READING_CONNECTIONS_THRESHOLD_VERSION is required when enabled and must be a positive integer (got %q)", raw.ThresholdVersion)
	}

	return ReadingConnections{Enabled: true, Representation: repr, MinSimilarity: minSim, ThresholdVersion: version}, nil
}

// LogStartup states the wiring decision so an operator never has to infer it.
func (rc ReadingConnections) LogStartup() {
	if !rc.Enabled {
		slog.Info("reading_connections_disabled")
		return
	}
	slog.Info("reading_connections_enabled",
		"representation", rc.Representation,
		"min_similarity", rc.MinSimilarity,
		"threshold_version", rc.ThresholdVersion)
}
