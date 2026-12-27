package alt_db

import (
	"strings"
	"testing"
	"unicode/utf8"

	"alt/utils/constants"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
)

func TestClampFullText_KeepsWholeCharacters(t *testing.T) {
	long := strings.Repeat("あ", constants.MaxRecapArticleBytes/3+1)
	for _, prefix := range []string{"", "a", "ab"} {
		got := clampFullText(t.Context(), uuid.New(), prefix+long)

		assert.True(t, utf8.ValidString(got), "prefix %q", prefix)
		assert.LessOrEqual(t, len(got), constants.MaxRecapArticleBytes)
		assert.Greater(t, len(got), constants.MaxRecapArticleBytes-utf8.UTFMax)
	}
}

func TestClampFullText_LeavesAShortBodyAlone(t *testing.T) {
	assert.Equal(t, "短い本文です。", clampFullText(t.Context(), uuid.New(), "短い本文です。"))
}
