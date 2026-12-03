package eval

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"rag-orchestrator/internal/fsperm"
	"rag-orchestrator/internal/usecase"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var (
	uuidPattern          = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)
	syntheticUUIDPattern = regexp.MustCompile(`^00000000-0000-4000-8000-[0-9a-f]{12}$`)
)

// The committed golden file is fully synthetic: this repository is public, so
// no production query, title or article id may live in it. Cases mined from the
// real corpus are generated into an untracked local file and reached through
// GoldenCasesPathEnv.
const syntheticGoldenPath = "testdata/golden_cases.json"

func loadSyntheticCases(t *testing.T) []GoldenCase {
	t.Helper()
	cases, err := LoadGoldenCases(syntheticGoldenPath)
	require.NoError(t, err)
	return cases
}

func TestGoldenSet_SizeAndUniqueness(t *testing.T) {
	cases := loadSyntheticCases(t)
	assert.GreaterOrEqual(t, len(cases), 45, "golden set must be large enough to separate stacks")

	seen := make(map[string]bool, len(cases))
	for _, c := range cases {
		assert.False(t, seen[c.ID], "duplicate case id %q", c.ID)
		seen[c.ID] = true
		assert.NotEmpty(t, c.Query, "case %q has no query", c.ID)
	}
}

func TestGoldenSet_CategoriesAreKnown(t *testing.T) {
	cases := loadSyntheticCases(t)
	for _, c := range cases {
		assert.Contains(t, KnownCategories, c.Category, "case %q has unknown category %q", c.ID, c.Category)
	}
}

func TestGoldenSet_EveryCategoryIsExercised(t *testing.T) {
	cases := loadSyntheticCases(t)
	present := make(map[string]int, len(KnownCategories))
	for _, c := range cases {
		present[c.Category]++
	}
	for _, category := range KnownCategories {
		assert.Positive(t, present[category], "category %q has no case", category)
	}
}

func TestGoldenSet_CrossLingualCoverage(t *testing.T) {
	cases := loadSyntheticCases(t)

	crossLingual := 0
	for _, c := range cases {
		if !c.IsCrossLingual() {
			continue
		}
		crossLingual++
		assert.NotEmpty(t, c.Expected.RelevantArticleIDs,
			"cross-lingual case %q needs article-level ground truth to measure recall", c.ID)
	}
	assert.GreaterOrEqual(t, crossLingual, 8, "cross-lingual recall decides the embedder choice")
}

func TestGoldenSet_ArticleIDsAreWellFormed(t *testing.T) {
	cases := loadSyntheticCases(t)
	for _, c := range cases {
		ids := append([]string{}, c.Expected.RelevantArticleIDs...)
		ids = append(ids, c.Expected.ExpectedCitationArticleIDs...)
		ids = append(ids, c.Expected.ForbiddenArticleIDs...)
		if c.ArticleScope != nil {
			ids = append(ids, c.ArticleScope.ArticleID)
			assert.NotEmpty(t, c.ArticleScope.Title, "article-scoped case %q needs a title", c.ID)
		}
		for _, id := range ids {
			assert.Regexp(t, uuidPattern, id, "case %q references a malformed article id", c.ID)
		}
	}
}

func TestGoldenSet_ArticleProbeCases(t *testing.T) {
	// Ensure committed golden_cases.json loads cleanly via the standard loader.
	_ = loadSyntheticCases(t)

	root, err := os.OpenRoot("testdata")
	require.NoError(t, err)
	t.Cleanup(func() { _ = root.Close() })

	data, err := root.ReadFile("golden_cases.json")
	require.NoError(t, err)

	type rawArticleProbeCase struct {
		ID                string            `json:"id"`
		Query             string            `json:"query"`
		ArticleID         string            `json:"article_id"`
		ExpectedSubstring string            `json:"expected_substring"`
		ArticleScope      *ArticleScopeInfo `json:"article_scope"`
		Tags              []string          `json:"tags"`
	}
	var rawCases []rawArticleProbeCase
	require.NoError(t, json.Unmarshal(data, &rawCases))

	probeCount := 0
	for _, c := range rawCases {
		if c.ArticleID == "" && c.ExpectedSubstring == "" {
			continue
		}
		probeCount++

		assert.NotEmpty(t, c.ArticleID, "article-probe case %q must declare article_id", c.ID)
		assert.Regexp(t, syntheticUUIDPattern, c.ArticleID,
			"committed article-probe case %q must use a placeholder synthetic UUID", c.ID)
		assert.NotEmpty(t, c.ExpectedSubstring, "article-probe case %q must declare expected_substring", c.ID)
		assert.NotEmpty(t, c.Query, "article-probe case %q must declare query", c.ID)
		assert.Contains(t, c.Tags, "synthetic", "committed article-probe case %q must be tagged synthetic", c.ID)

		var formatted string
		if c.ArticleScope != nil && strings.TrimSpace(c.ArticleScope.Title) != "" {
			assert.Equal(t, c.ArticleID, c.ArticleScope.ArticleID,
				"case %q article_scope.article_id must match article_id", c.ID)
			formatted = fmt.Sprintf("Regarding the article: %s [articleId: %s]\n\nQuestion:\n%s",
				strings.TrimSpace(c.ArticleScope.Title), c.ArticleID, strings.TrimSpace(c.Query))
		} else {
			formatted = fmt.Sprintf("Regarding the article: [articleId: %s]\n\nQuestion:\n%s",
				c.ArticleID, strings.TrimSpace(c.Query))
		}

		parsed := usecase.ParseQueryIntent(formatted)
		assert.Equal(t, usecase.IntentArticleScoped, parsed.IntentType,
			"article-probe case %q query envelope must parse as IntentArticleScoped", c.ID)
		assert.Equal(t, c.ArticleID, parsed.ArticleID,
			"article-probe case %q parsed ArticleID must match", c.ID)
	}

	assert.GreaterOrEqual(t, probeCount, 3,
		"committed golden_cases.json must contain at least 3 synthetic article-probe cases")
}

func TestGoldenSet_CitationTargetsAreAlsoRelevant(t *testing.T) {
	cases := loadSyntheticCases(t)
	for _, c := range cases {
		relevant := make(map[string]bool, len(c.Expected.RelevantArticleIDs))
		for _, id := range c.Expected.RelevantArticleIDs {
			relevant[id] = true
		}
		for _, id := range c.Expected.ExpectedCitationArticleIDs {
			assert.True(t, relevant[id],
				"case %q expects citation of %s but does not list it as relevant", c.ID, id)
		}
	}
}

func TestGoldenSet_RelevantAndForbiddenAreDisjoint(t *testing.T) {
	cases := loadSyntheticCases(t)
	for _, c := range cases {
		overlap := ForbiddenHits(c.Expected.RelevantArticleIDs, c.Expected.ForbiddenArticleIDs)
		assert.Empty(t, overlap, "case %q lists the same article as relevant and forbidden", c.ID)
	}
}

func TestGoldenSet_NoAnswerCasesForbidCitations(t *testing.T) {
	cases := loadSyntheticCases(t)

	noAnswer := 0
	for _, c := range cases {
		if !c.Expected.ExpectNoAnswer {
			continue
		}
		noAnswer++
		assert.False(t, c.Expected.RequiresCitations,
			"case %q cannot both expect no answer and require citations", c.ID)
		assert.Empty(t, c.Expected.RelevantArticleIDs,
			"case %q expects no answer, so it must not name relevant articles", c.ID)
	}
	assert.GreaterOrEqual(t, noAnswer, 3, "the set needs negative controls against fabricated citations")
}

func TestResolveGoldenCasesPath(t *testing.T) {
	assert.Equal(t, syntheticGoldenPath, ResolveGoldenCasesPath(syntheticGoldenPath))

	local := filepath.Join(t.TempDir(), "golden_cases.local.json")
	t.Setenv(GoldenCasesPathEnv, local)
	assert.Equal(t, local, ResolveGoldenCasesPath(syntheticGoldenPath))
}

func TestLoadGoldenCases_EmptyFileIsRejected(t *testing.T) {
	path := filepath.Join(t.TempDir(), "empty.json")
	require.NoError(t, os.WriteFile(path, []byte("[]"), fsperm.SecretFile))
	_, err := LoadGoldenCases(path)
	assert.Error(t, err)
}
