//go:build integration

package alt_db

import (
	"testing"

	"alt/test_utils/pgtest"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func TestSaveArticleForUserPG_RecordsTheLanguage(t *testing.T) {
	const (
		url      = "https://example.com/a"
		japanese = `<div class="article-body content-wrapper"><p class="paragraph lead-paragraph">` +
			`<a href="https://example.com/some/long/path/to/a/page">火災の範囲</a>が広がった。</p></div>`
		english  = `<p>The area of the fire has grown since the morning.</p>`
		noLetter = `<p class="paragraph">2026-12-26 12:34</p>`
	)
	type save struct{ title, content string }
	for name, tc := range map[string]struct {
		saves []save
		want  string
	}{
		"Japanese text inside Latin markup":          {[]save{{"山林の火災", japanese}}, "ja"},
		"English text":                               {[]save{{"The fire has grown", english}}, "en"},
		"no letters at all":                          {[]save{{"2026", noLetter}}, "und"},
		"the text of a newer save decides":           {[]save{{"The fire has grown", english}, {"山林の火災", japanese}}, "ja"},
		"a save without letters keeps what is known": {[]save{{"山林の火災", japanese}, {"2026", noLetter}}, "ja"},
	} {
		t.Run(name, func(t *testing.T) {
			pool := pgtest.NewDB(t)
			repo := &ArticleRepository{pool: pool}
			user := uuid.New()
			for _, s := range tc.saves {
				_, err := repo.SaveArticleForUser(t.Context(), url, s.title, s.content, user)
				require.NoError(t, err)
			}

			var got string
			require.NoError(t, pool.QueryRow(t.Context(), `SELECT language FROM articles WHERE url = $1`, url).Scan(&got))
			require.Equal(t, tc.want, got)
		})
	}
}
