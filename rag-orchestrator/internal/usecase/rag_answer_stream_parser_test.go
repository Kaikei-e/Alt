package usecase

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestIncrementalAnswerParser_ClosingQuoteAtChunkBoundary_DoesNotLeakJSONTail(t *testing.T) {
	cases := []struct {
		name     string
		chunks   []string
		expected string
	}{
		{
			name: "closing quote at end of chunk before citations field",
			chunks: []string{
				`{"answer":"最初の文です。次の文です。"`,
				`,"citations":[{"chunk_id":"1","reason":"relevant"}],"fallback":false,"reason":""}`,
			},
			expected: "最初の文です。次の文です。",
		},
		{
			name: "closing quote at end of chunk before closing brace",
			chunks: []string{
				`{"fallback":false,"answer":"最後のフィールドの回答です。"`,
				`}`,
			},
			expected: "最後のフィールドの回答です。",
		},
		{
			name: "closing quote followed by whitespace at end of chunk before comma",
			chunks: []string{
				`{"answer":"空白を挟んで閉じる回答です。"   `,
				`,"citations":[],"fallback":false,"reason":""}`,
			},
			expected: "空白を挟んで閉じる回答です。",
		},
		{
			name: "single rune streaming across entire JSON payload",
			chunks: func() []string {
				raw := `{"answer":"段落一の回答です。\n\n段落二では引用[1]を示します。","citations":[{"chunk_id":"1","reason":"cited"}],"fallback":false,"reason":""}`
				var out []string
				for _, r := range raw {
					out = append(out, string(r))
				}
				return out
			}(),
			// Escape sequences split across single-rune chunks stay as literal
			// \n sequences under the current parser semantics.
			expected: `段落一の回答です。\n\n段落二では引用[1]を示します。`,
		},
		{
			name: "embedded unescaped quote at chunk boundary still preserved while real closing quote stops cleanly",
			chunks: []string{
				`{"answer":"HTMLの<meta property="`,
				`og:title" content="`,
				`タイトル">です。"`,
				`,"citations":[{"chunk_id":"1"}],"fallback":false,"reason":""}`,
			},
			expected: `HTMLの<meta property="og:title" content="タイトル">です。`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			parser := &incrementalAnswerParser{}
			var extracted strings.Builder
			for _, chunk := range tc.chunks {
				extracted.WriteString(parser.Feed(chunk))
			}

			got := extracted.String()
			assert.NotContains(t, got, `"citations"`, "JSON tail must never leak into extracted answer")
			assert.NotContains(t, got, `"fallback"`, "JSON tail must never leak into extracted answer")
			assert.Equal(t, tc.expected, got)
			require.True(t, parser.Done(), "parser must report Done() after closing quote and JSON delimiter")
			assert.Empty(t, parser.Feed(`,"extra":"ignored"`), "Feed after Done() must be a no-op")
		})
	}
}
