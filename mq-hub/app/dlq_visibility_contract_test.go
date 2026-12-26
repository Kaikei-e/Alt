package main

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestStreamDLQVisibilityContract(t *testing.T) {
	repoRoot, err := filepath.Abs(filepath.Join("..", ".."))
	require.NoError(t, err)
	_, err = os.Stat(filepath.Join(repoRoot, "compose"))
	require.NoError(t, err, "this test reads files outside mq-hub; check out the paths in scanRoots, the alert rules and the runbook")

	rootFS, err := os.OpenRoot(repoRoot)
	require.NoError(t, err)
	t.Cleanup(func() { _ = rootFS.Close() })

	deadTokens := []string{
		"alt:events:summaries",
		"alt:events:index",
		"StreamKeySummaries",
		"StreamKeyIndex",
	}
	scanRoots := []string{
		"mq-hub/app",
		"alt-backend/app",
		"pre-processor/app",
		"search-indexer/app",
		"compose",
		"e2e/playwright/mq-hub/src",
	}
	skipDirs := map[string]bool{
		"node_modules": true,
		"vendor":       true,
		".git":         true,
		"dist":         true,
		"gen":          true,
		"__pycache__":  true,
		".venv":        true,
		"mocks":        true,
	}
	scanExts := map[string]bool{
		".go":   true,
		".ts":   true,
		".yaml": true,
		".yml":  true,
	}

	t.Run("dead stream names and constants absent from production code", func(t *testing.T) {
		hits := make(map[string][]string, len(deadTokens))
		for _, sub := range scanRoots {
			walkErr := fs.WalkDir(rootFS.FS(), sub, func(path string, d fs.DirEntry, err error) error {
				if err != nil {
					return err
				}
				if d.IsDir() {
					if skipDirs[d.Name()] {
						return filepath.SkipDir
					}
					return nil
				}
				if !scanExts[filepath.Ext(path)] || strings.HasSuffix(d.Name(), "_test.go") {
					return nil
				}
				content, readErr := fs.ReadFile(rootFS.FS(), path)
				if readErr != nil {
					return readErr
				}
				text := string(content)
				for _, tok := range deadTokens {
					if strings.Contains(text, tok) {
						hits[tok] = append(hits[tok], path)
					}
				}
				return nil
			})
			require.NoError(t, walkErr)
		}
		for _, tok := range deadTokens {
			assert.Empty(t, hits[tok], "dead token %q must be removed from production code (ADR-001087)", tok)
		}
	})

	t.Run("mq-hub wires DLQ observer loop in main.go", func(t *testing.T) {
		mainBytes, readErr := fs.ReadFile(rootFS.FS(), "mq-hub/app/main.go")
		require.NoError(t, readErr)
		assert.Contains(t, string(mainBytes), "startDLQObserverLoop",
			"mq-hub/app/main.go must start the DLQ length observer loop (ADR-001087)")
	})

	t.Run("Prometheus DLQ alert rules exist and reference metric and runbook", func(t *testing.T) {
		rulesBytes, readErr := fs.ReadFile(rootFS.FS(), "observability/prometheus/rules/stream-dlq-alerts.yml")
		require.NoError(t, readErr, "observability/prometheus/rules/stream-dlq-alerts.yml must exist")
		rulesText := string(rulesBytes)
		assert.Contains(t, rulesText, "mqhub_dlq_stream_length")
		assert.Contains(t, rulesText, "docs/runbooks/stream-dlq-triage.md")
	})

	t.Run("DLQ triage runbook exists", func(t *testing.T) {
		_, statErr := rootFS.Stat("docs/runbooks/stream-dlq-triage.md")
		require.NoError(t, statErr, "docs/runbooks/stream-dlq-triage.md must exist")
	})
}
