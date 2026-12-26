package alt_db

import (
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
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
	} {
		t.Run(rel, func(t *testing.T) {
			raw, err := root.ReadFile(rel)
			require.NoError(t, err)
			sqlText := string(raw)
			idx := strings.Index(strings.ToUpper(sqlText), "INSERT INTO ARTICLES")
			require.NotEqual(t, -1, idx, "expected articles insert in %s", rel)
			articlesSQL := sqlText[idx:]
			require.False(t, legacyClause.MatchString(articlesSQL), "%s still uses ON CONFLICT (url) for articles", rel)
			require.True(t, compositeClause.MatchString(articlesSQL), "%s must use ON CONFLICT (url, user_id)", rel)
		})
	}
}
