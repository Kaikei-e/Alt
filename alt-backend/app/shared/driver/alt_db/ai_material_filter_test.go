package alt_db

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestAIMaterialHostMatchSQL(t *testing.T) {
	got := aiMaterialHostMatchSQL("a.url", 2)
	assert.Equal(t,
		`substring(lower(a.url) from '^[a-z][a-z0-9+.-]*://(?:[^/?#@]*@)?([^/?#:]+)') = ANY($2::text[])`,
		got,
	)

	feedGot := aiMaterialHostMatchSQL("f.website_url", 5)
	assert.Equal(t,
		`substring(lower(f.website_url) from '^[a-z][a-z0-9+.-]*://(?:[^/?#@]*@)?([^/?#:]+)') = ANY($5::text[])`,
		feedGot,
	)
}

func TestNonNilTextArray(t *testing.T) {
	assert.NotNil(t, nonNilTextArray(nil))
	assert.Empty(t, nonNilTextArray(nil))
	assert.Equal(t, []string{}, nonNilTextArray([]string{}))
	assert.Equal(t, []string{"example.com"}, nonNilTextArray([]string{"example.com"}))
}
