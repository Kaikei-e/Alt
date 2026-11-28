package config

import (
	"strings"
	"testing"
)

func TestParseReadingConnections(t *testing.T) {
	tests := []struct {
		name        string
		raw         ReadingConnectionsConfig
		wantErr     string
		wantEnabled bool
		wantVersion int
		wantMinSim  float64
		wantRepr    string
	}{
		{name: "unset mode fails", raw: ReadingConnectionsConfig{}, wantErr: "READING_CONNECTIONS_MODE"},
		{name: "unknown mode fails", raw: ReadingConnectionsConfig{Mode: "on"}, wantErr: "READING_CONNECTIONS_MODE"},
		{name: "disabled needs nothing else", raw: ReadingConnectionsConfig{Mode: "disabled"}},
		{name: "disabled ignores stray values", raw: ReadingConnectionsConfig{Mode: "disabled", Representation: "bogus"}},
		{name: "enabled without representation fails", raw: ReadingConnectionsConfig{Mode: "enabled", MinSimilarity: "0.8", ThresholdVersion: "1"}, wantErr: "READING_CONNECTIONS_REPRESENTATION"},
		{name: "enabled with unknown representation fails", raw: ReadingConnectionsConfig{Mode: "enabled", Representation: "mean", MinSimilarity: "0.8", ThresholdVersion: "1"}, wantErr: "READING_CONNECTIONS_REPRESENTATION"},
		{name: "enabled without min similarity fails", raw: ReadingConnectionsConfig{Mode: "enabled", Representation: "first_chunk", ThresholdVersion: "1"}, wantErr: "READING_CONNECTIONS_MIN_SIMILARITY"},
		{name: "min similarity zero fails", raw: ReadingConnectionsConfig{Mode: "enabled", Representation: "first_chunk", MinSimilarity: "0", ThresholdVersion: "1"}, wantErr: "READING_CONNECTIONS_MIN_SIMILARITY"},
		{name: "min similarity above one fails", raw: ReadingConnectionsConfig{Mode: "enabled", Representation: "first_chunk", MinSimilarity: "1.01", ThresholdVersion: "1"}, wantErr: "READING_CONNECTIONS_MIN_SIMILARITY"},
		{name: "min similarity not a number fails", raw: ReadingConnectionsConfig{Mode: "enabled", Representation: "first_chunk", MinSimilarity: "high", ThresholdVersion: "1"}, wantErr: "READING_CONNECTIONS_MIN_SIMILARITY"},
		{name: "min similarity NaN fails", raw: ReadingConnectionsConfig{Mode: "enabled", Representation: "first_chunk", MinSimilarity: "NaN", ThresholdVersion: "1"}, wantErr: "READING_CONNECTIONS_MIN_SIMILARITY"},
		{name: "threshold version missing fails", raw: ReadingConnectionsConfig{Mode: "enabled", Representation: "first_chunk", MinSimilarity: "0.8"}, wantErr: "READING_CONNECTIONS_THRESHOLD_VERSION"},
		{name: "threshold version zero fails", raw: ReadingConnectionsConfig{Mode: "enabled", Representation: "first_chunk", MinSimilarity: "0.8", ThresholdVersion: "0"}, wantErr: "READING_CONNECTIONS_THRESHOLD_VERSION"},
		{name: "threshold version not an int fails", raw: ReadingConnectionsConfig{Mode: "enabled", Representation: "first_chunk", MinSimilarity: "0.8", ThresholdVersion: "1.5"}, wantErr: "READING_CONNECTIONS_THRESHOLD_VERSION"},
		{name: "enabled complete", raw: ReadingConnectionsConfig{Mode: "enabled", Representation: "nearest_chunk_pair", MinSimilarity: "0.75", ThresholdVersion: "3"},
			wantEnabled: true, wantVersion: 3, wantMinSim: 0.75, wantRepr: "nearest_chunk_pair"},
		{name: "min similarity of exactly 1 is allowed", raw: ReadingConnectionsConfig{Mode: "enabled", Representation: "chunk_mean", MinSimilarity: "1", ThresholdVersion: "1"},
			wantEnabled: true, wantVersion: 1, wantMinSim: 1, wantRepr: "chunk_mean"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := ParseReadingConnections(tt.raw)
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("error = %v, want containing %q", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got.Enabled != tt.wantEnabled || got.ThresholdVersion != tt.wantVersion ||
				got.MinSimilarity != tt.wantMinSim || got.Representation != tt.wantRepr {
				t.Errorf("got %+v", got)
			}
		})
	}
}

// Every compose file that defines alt-backend must state the gate explicitly,
// because an unset READING_CONNECTIONS_MODE is a startup failure.
func TestComposeAltBackendReadingConnectionsModeIsExplicitEverywhere(t *testing.T) {
	for _, file := range composeFilesDefiningAltBackend {
		service := loadAltBackendService(t, file)
		env, err := parseEnvironment(&service.Environment)
		if err != nil {
			t.Fatalf("%s: parse environment: %v", file, err)
		}
		mode, ok := env["READING_CONNECTIONS_MODE"]
		if !ok || !strings.Contains(mode, "disabled") {
			t.Errorf("%s: READING_CONNECTIONS_MODE = %q, want an explicit default of disabled", file, mode)
		}
	}
}

func TestComposeAltBackendReadingConnectionsIsExplicit(t *testing.T) {
	service := loadAltBackendService(t, "compose/core.yaml")
	env, err := parseEnvironment(&service.Environment)
	if err != nil {
		t.Fatalf("parse environment: %v", err)
	}
	for _, key := range []string{"READING_CONNECTIONS_REPRESENTATION", "READING_CONNECTIONS_MIN_SIMILARITY", "READING_CONNECTIONS_THRESHOLD_VERSION"} {
		if _, ok := env[key]; !ok {
			t.Errorf("alt-backend is missing pass-through for %s", key)
		}
	}
}
