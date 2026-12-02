package eval

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGoldenCase_SchemaHasArticleProbeFields(t *testing.T) {
	rt := reflect.TypeOf(GoldenCase{})

	findByJSONName := func(wantName string) (reflect.StructField, bool) {
		for i := range rt.NumField() {
			f := rt.Field(i)
			tag := f.Tag.Get("json")
			name, _, _ := strings.Cut(tag, ",")
			if name == wantName {
				return f, true
			}
		}
		return reflect.StructField{}, false
	}

	articleIDField, hasArticleID := findByJSONName("article_id")
	require.True(t, hasArticleID, "GoldenCase must declare a field with json tag `article_id`")
	assert.Equal(t, reflect.String, articleIDField.Type.Kind(), "article_id field must be a string")

	subField, hasSub := findByJSONName("expected_substring")
	require.True(t, hasSub, "GoldenCase must declare a field with json tag `expected_substring`")
	assert.Equal(t, reflect.String, subField.Type.Kind(), "expected_substring field must be a string")

	raw := `{
		"id": "article-probe-example",
		"query": "この記事の末尾で述べられている結論は？",
		"category": "article-scoped",
		"article_id": "00000000-0000-4000-8000-00000000005e",
		"expected_substring": "Example Conclusion Phrase",
		"tags": ["article-scoped", "article-probe", "synthetic"],
		"expected": {"retrieval_scope": "article_only"}
	}`

	var gc GoldenCase
	require.NoError(t, json.Unmarshal([]byte(raw), &gc))

	encoded, err := json.Marshal(gc)
	require.NoError(t, err)

	var roundTrip map[string]any
	require.NoError(t, json.Unmarshal(encoded, &roundTrip))
	assert.Equal(t, "00000000-0000-4000-8000-00000000005e", roundTrip["article_id"])
	assert.Equal(t, "Example Conclusion Phrase", roundTrip["expected_substring"])
}
