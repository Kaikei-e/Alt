package main

import (
	"os"
	"path/filepath"
	"testing"

	"rag-orchestrator/internal/fsperm"

	"github.com/stretchr/testify/require"
)

func TestRunCommand_FailsWhenTheCursorWouldSkipTheRange(t *testing.T) {
	cursor := filepath.Join(t.TempDir(), "cursor.json")
	require.NoError(t, os.WriteFile(cursor, []byte(`{"version":1,"from":"2026-05-01","to":"2026-05-02","current_date":"2026-04-30"}`), fsperm.GeneratedFile))
	t.Setenv("DATABASE_URL", "postgres://nobody@127.0.0.1:1/none")

	rootCmd.SetArgs([]string{"run", "--dry-run", "--from", "2026-05-02", "--to", "2026-05-02", "--cursor-file", cursor})
	require.ErrorContains(t, rootCmd.Execute(), "reset-cursor")
}
