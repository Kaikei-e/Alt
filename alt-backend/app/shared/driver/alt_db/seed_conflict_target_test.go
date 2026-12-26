package alt_db

import (
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestArticleSeedFilesUseCompositeConflictTarget(t *testing.T) {
	_, self, _, ok := runtime.Caller(0)
	require.True(t, ok)
	repoRoot := filepath.Clean(filepath.Join(filepath.Dir(self), "..", "..", "..", "..", ".."))

	root, err := os.OpenRoot(repoRoot)
	require.NoError(t, err)
	defer func() { _ = root.Close() }()

	legacyClause := regexp.MustCompile(`(?i)ON\s+CONFLICT\s*\(\s*url\s*\)`)
	compositeClause := regexp.MustCompile(`(?i)ON\s+CONFLICT\s*\(\s*url\s*,\s*user_id\s*\)`)

	for _, rel := range []string{
		"db/seeds/dev-comprehensive.sql",
		"db/init/02-seed-sample-data.sql",
	} {
		t.Run(rel, func(t *testing.T) {
			raw, err := root.ReadFile(rel)
			require.NoError(t, err)
			sqlText := string(raw)
			require.Contains(t, sqlText, "INSERT INTO articles", "expected articles insert in %s", rel)
			require.False(t, legacyClause.MatchString(sqlText), "%s still uses ON CONFLICT (url)", rel)
			require.True(t, compositeClause.MatchString(sqlText), "%s must use ON CONFLICT (url, user_id)", rel)
		})
	}
}
