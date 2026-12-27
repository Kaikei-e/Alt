package usecase

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestMergeContexts_KeepsChunksThatOnlyStartAlike(t *testing.T) {
	const url = "https://news.example.com/a"
	lead := strings.Repeat("同じ書き出しの一文です。", 4)
	first := ContextItem{URL: url, ChunkText: lead + "工場は来月に動き始めます。"}
	second := ContextItem{URL: url, ChunkText: lead + "費用は当初の見込みを下回りました。"}

	merged := mergeContexts(
		&RetrieveContextOutput{Contexts: []ContextItem{first}},
		&RetrieveContextOutput{Contexts: []ContextItem{first, second}},
	)

	assert.Equal(t, []ContextItem{first, second}, merged.Contexts)
}
