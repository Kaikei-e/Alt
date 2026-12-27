package usecase_test

import (
	"encoding/json"
	"fmt"
	"slices"
	"sort"
	"strconv"
	"strings"
	"testing"

	"rag-orchestrator/internal/usecase"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestOutputValidator_Validate_EscapeSequences(t *testing.T) {
	validator := usecase.NewOutputValidator(0)

	tests := []struct {
		name           string
		input          string
		expectedAnswer string
		description    string
	}{
		{
			name: "newline escape sequence",
			input: `{
				"answer": "Line 1\nLine 2\nLine 3",
				"citations": [],
				"fallback": false,
				"reason": ""
			}`,
			expectedAnswer: "Line 1\nLine 2\nLine 3",
			description:    "JSON \\n should be converted to actual newlines",
		},
		{
			name: "tab escape sequence",
			input: `{
				"answer": "Column1\tColumn2\tColumn3",
				"citations": [],
				"fallback": false,
				"reason": ""
			}`,
			expectedAnswer: "Column1\tColumn2\tColumn3",
			description:    "JSON \\t should be converted to actual tabs",
		},
		{
			name: "carriage return escape sequence",
			input: `{
				"answer": "Line 1\r\nLine 2",
				"citations": [],
				"fallback": false,
				"reason": ""
			}`,
			expectedAnswer: "Line 1\r\nLine 2",
			description:    "JSON \\r\\n should be converted to actual CRLF",
		},
		{
			name: "escaped quote",
			input: `{
				"answer": "He said \"Hello\"",
				"citations": [],
				"fallback": false,
				"reason": ""
			}`,
			expectedAnswer: "He said \"Hello\"",
			description:    "JSON \\\" should be converted to actual quotes",
		},
		{
			name: "escaped backslash",
			input: `{
				"answer": "Path: C:\\Users\\test",
				"citations": [],
				"fallback": false,
				"reason": ""
			}`,
			expectedAnswer: "Path: C:\\Users\\test",
			description:    "JSON \\\\ should be converted to single backslash",
		},
		{
			name: "markdown with newlines",
			input: `{
				"answer": "## Heading\n\n### Subheading\n\n- Item 1\n- Item 2",
				"citations": [],
				"fallback": false,
				"reason": ""
			}`,
			expectedAnswer: "## Heading\n\n### Subheading\n\n- Item 1\n- Item 2",
			description:    "Markdown headings and lists should have proper newlines",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, err := validator.Validate(tt.input, nil)
			require.NoError(t, err, "Validate should not return error")
			assert.Equal(t, tt.expectedAnswer, result.Answer, tt.description)
		})
	}
}

func TestExtractAnswerOnly_EscapeSequences(t *testing.T) {
	// This tests the fallback extraction path when JSON parsing fails
	validator := usecase.NewOutputValidator(0)

	// Truncated JSON that would trigger extractAnswerOnly
	tests := []struct {
		name           string
		input          string
		expectedAnswer string
		description    string
	}{
		{
			name:           "truncated json with newlines",
			input:          `{"answer": "Line 1\nLine 2\nLine 3", "citations": [`,
			expectedAnswer: "Line 1\nLine 2\nLine 3",
			description:    "extractAnswerOnly should properly unescape \\n",
		},
		{
			name:           "truncated json with tabs",
			input:          `{"answer": "Col1\tCol2", "fallback":`,
			expectedAnswer: "Col1\tCol2",
			description:    "extractAnswerOnly should properly unescape \\t",
		},
		{
			name:           "truncated json with escaped quotes",
			input:          `{"answer": "He said \"Hi\"", "other":`,
			expectedAnswer: "He said \"Hi\"",
			description:    "extractAnswerOnly should properly unescape \\\"",
		},
		{
			name:           "truncated json with backslash",
			input:          `{"answer": "C:\\path", "x":`,
			expectedAnswer: "C:\\path",
			description:    "extractAnswerOnly should properly unescape \\\\",
		},
		{
			name:           "truncated json with literal backslash-n",
			input:          `{"answer": "Line 1\\nLine 2", "x":`,
			expectedAnswer: "Line 1\nLine 2",
			description:    "extractAnswerOnly + convertLiteralEscapes should convert literal \\n",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, err := validator.Validate(tt.input, nil)
			require.NoError(t, err, "Validate should recover from truncated JSON")
			assert.Equal(t, tt.expectedAnswer, result.Answer, tt.description)
		})
	}
}

func TestOutputValidator_Validate_LiteralBackslashN(t *testing.T) {
	// Test that literal \n in model output (not JSON escape) gets converted
	validator := usecase.NewOutputValidator(0)

	// This simulates what GPT-OSS might output - literal backslash-n in the text
	// Note: In Go raw string literal, \\n represents literal \n (two characters)
	input := `{
		"answer": "## Heading\\n\\n### Subheading\\n\\n- Item 1\\n- Item 2",
		"citations": [],
		"fallback": false,
		"reason": ""
	}`

	result, err := validator.Validate(input, nil)
	require.NoError(t, err)

	// After post-processing, literal \n should be converted to actual newlines
	expected := "## Heading\n\n### Subheading\n\n- Item 1\n- Item 2"
	assert.Equal(t, expected, result.Answer, "Literal \\n in model output should be converted to actual newlines")
}

func TestOutputValidator_Validate_EmptyAnswerRejection(t *testing.T) {
	validator := usecase.NewOutputValidator(0)

	// Empty answer without fallback flag should be rejected
	input := `{
		"answer": "",
		"citations": [],
		"fallback": false,
		"reason": ""
	}`

	result, err := validator.Validate(input, nil)
	require.Error(t, err, "should reject empty answer without fallback")
	assert.Nil(t, result)
	assert.Contains(t, err.Error(), "empty answer without fallback")
}

func TestOutputValidator_Validate_EmptyAnswerWithFallback(t *testing.T) {
	validator := usecase.NewOutputValidator(0)

	// Empty answer WITH fallback flag is valid
	input := `{
		"answer": "",
		"citations": [],
		"fallback": true,
		"reason": "insufficient context"
	}`

	result, err := validator.Validate(input, nil)
	require.NoError(t, err, "empty answer with fallback=true should be valid")
	assert.True(t, result.Fallback)
}

func TestOutputValidator_Validate_WhitespaceOnlyAnswerRejection(t *testing.T) {
	validator := usecase.NewOutputValidator(0)

	// Whitespace-only answer should also be rejected
	input := `{
		"answer": "   \n  \n  ",
		"citations": [],
		"fallback": false,
		"reason": ""
	}`

	result, err := validator.Validate(input, nil)
	require.Error(t, err, "should reject whitespace-only answer without fallback")
	assert.Nil(t, result)
}

func TestOutputValidator_Validate_IndexBasedCitations(t *testing.T) {
	validator := usecase.NewOutputValidator(0)

	contexts := []usecase.ContextItem{
		{ChunkText: "chunk1 text", Title: "Article 1"},
		{ChunkText: "chunk2 text", Title: "Article 2"},
		{ChunkText: "chunk3 text", Title: "Article 3"},
	}
	// Set ChunkIDs (UUIDs won't match "1", "2", "3")
	for i := range contexts {
		contexts[i].ChunkID = uuid.New()
	}

	input := `{
		"answer": "Some answer referencing [1] and [2].",
		"citations": [
			{"chunk_id": "1", "reason": "main source"},
			{"chunk_id": "2", "reason": "supporting source"}
		],
		"fallback": false,
		"reason": ""
	}`

	result, err := validator.Validate(input, contexts)
	require.NoError(t, err)
	assert.False(t, result.Fallback)
	assert.Len(t, result.Citations, 2, "index-based citations (1, 2) should be preserved")
	assert.Equal(t, "1", result.Citations[0].ChunkID)
	assert.Equal(t, "2", result.Citations[1].ChunkID)
}

func TestOutputValidator_Validate_IndexBasedCitationsOutOfRange(t *testing.T) {
	validator := usecase.NewOutputValidator(0)

	contexts := []usecase.ContextItem{
		{ChunkText: "chunk1 text", Title: "Article 1"},
	}
	contexts[0].ChunkID = uuid.New()

	input := `{
		"answer": "Answer with [1] and [99].",
		"citations": [
			{"chunk_id": "1", "reason": "valid"},
			{"chunk_id": "99", "reason": "out of range"}
		],
		"fallback": false,
		"reason": ""
	}`

	result, err := validator.Validate(input, contexts)
	require.NoError(t, err)
	assert.Len(t, result.Citations, 1, "only valid index citation should be kept")
	assert.Equal(t, "1", result.Citations[0].ChunkID)
}

func TestOutputValidator_Validate_ShortAnswerFlag(t *testing.T) {
	validator := usecase.NewOutputValidator(800)

	// 799 runes — should be flagged as short
	shortAnswer := strings.Repeat("あ", 799)
	input := `{"answer": "` + shortAnswer + `", "citations": [], "fallback": false, "reason": ""}`

	result, err := validator.Validate(input, nil)
	require.NoError(t, err)
	assert.True(t, result.ShortAnswer, "answer with 799 runes should be flagged as short")
}

func TestOutputValidator_Validate_LongAnswerNoFlag(t *testing.T) {
	validator := usecase.NewOutputValidator(800)

	// Exactly 800 runes — should NOT be flagged
	longAnswer := strings.Repeat("あ", 800)
	input := `{"answer": "` + longAnswer + `", "citations": [], "fallback": false, "reason": ""}`

	result, err := validator.Validate(input, nil)
	require.NoError(t, err)
	assert.False(t, result.ShortAnswer, "answer with 800 runes should not be flagged as short")
}

func TestOutputValidator_Validate_RuneCountNotByteCount(t *testing.T) {
	validator := usecase.NewOutputValidator(100)

	// 100 Japanese characters = 300 bytes but 100 runes
	japaneseText := strings.Repeat("日", 100)
	input := `{"answer": "` + japaneseText + `", "citations": [], "fallback": false, "reason": ""}`

	result, err := validator.Validate(input, nil)
	require.NoError(t, err)
	assert.False(t, result.ShortAnswer, "should count runes not bytes; 100 Japanese chars = 100 runes >= 100 min")
}

func TestOutputValidator_ConvertLiteralEscapes_OnlyNewlines(t *testing.T) {
	// Test that convertLiteralEscapes only converts \n, not \t or \r
	// This is important to avoid breaking paths like C:\temp
	validator := usecase.NewOutputValidator(0)

	// Model outputs text with literal \n but also \t should not be converted
	// Note: We use \\n in Go string to represent literal backslash-n (2 chars)
	// And \t in Go string is an actual tab character (from JSON parsing)
	input := `{
		"answer": "Line 1\\nLine 2 with tab:\there",
		"citations": [],
		"fallback": false,
		"reason": ""
	}`

	result, err := validator.Validate(input, nil)
	require.NoError(t, err)

	// \n should be converted to newline, but \t in JSON stays as tab (standard JSON behavior)
	// We don't double-convert things
	expected := "Line 1\nLine 2 with tab:\there"
	assert.Equal(t, expected, result.Answer, "Only literal \\n should be converted, not \\t")
}

func TestOutputValidator_ConvertLiteralEscapes_PreservesDriveLetterPaths(t *testing.T) {
	validator := usecase.NewOutputValidator(0)
	// Drive-letter paths like C:\new must not become C: + newline + "ew".
	// Nested segments after the first (C:\new\notes) remain a known limitation
	// of literal-\n rewriting and are not rewritten here.
	input := `{
		"answer": "Open C:\\new then continue\\nNext line",
		"citations": [],
		"fallback": false,
		"reason": ""
	}`

	result, err := validator.Validate(input, nil)
	require.NoError(t, err)
	assert.Contains(t, result.Answer, `C:\new`)
	assert.Contains(t, result.Answer, "\nNext line")
	assert.NotContains(t, result.Answer, "C:\new") // "C:" + real newline + "ew"
}

// --- Phase 4: Answer Quality Checks ---

func TestAssessAnswerQuality_CoverageCheck(t *testing.T) {
	flags := usecase.AssessAnswerQuality(
		"This answer discusses AI and machine learning trends",
		"What are the latest AI trends and cybersecurity news?",
		[]usecase.LLMCitation{{ChunkID: "1"}},
		usecase.IntentGeneral,
		[]string{"dummy"},
	)
	// "cybersecurity" not covered in answer
	assert.Contains(t, flags, "low_keyword_coverage")
}

func TestAssessAnswerQuality_GoodCoverage(t *testing.T) {
	flags := usecase.AssessAnswerQuality(
		"AI trends include transformers and large language models. Cybersecurity news covers ransomware.",
		"AI trends and cybersecurity news",
		[]usecase.LLMCitation{{ChunkID: "1"}, {ChunkID: "2"}},
		usecase.IntentGeneral,
		[]string{"dummy"},
	)
	assert.NotContains(t, flags, "low_keyword_coverage")
}

func TestAssessAnswerQuality_CitationDensity(t *testing.T) {
	// Long answer with no citations
	longAnswer := strings.Repeat("This is a detailed answer about technology. ", 50)
	flags := usecase.AssessAnswerQuality(
		longAnswer,
		"tech question",
		nil, // no citations
		usecase.IntentGeneral,
		[]string{"dummy"},
	)
	assert.Contains(t, flags, "low_citation_density")
}

func TestAssessAnswerQuality_CoherenceCheck(t *testing.T) {
	// Answer that doesn't end with sentence-ending punctuation
	flags := usecase.AssessAnswerQuality(
		"This answer is truncated and does not end properly with",
		"test query",
		[]usecase.LLMCitation{{ChunkID: "1"}},
		usecase.IntentGeneral,
		[]string{"dummy"},
	)
	assert.Contains(t, flags, "incoherent_ending")
}

func TestAssessAnswerQuality_CoherentEnding(t *testing.T) {
	flags := usecase.AssessAnswerQuality(
		"This is a complete answer about the topic。",
		"test query",
		[]usecase.LLMCitation{{ChunkID: "1"}},
		usecase.IntentGeneral,
		[]string{"dummy"},
	)
	assert.NotContains(t, flags, "incoherent_ending")
}

func TestAssessAnswerQuality_CoherentEnding_TrailingCitations(t *testing.T) {
	tests := []struct {
		name           string
		answer         string
		wantIncoherent bool
	}{
		{
			name:           "period followed by single citation marker",
			answer:         "第5条は集団防衛条項を指します。[1]",
			wantIncoherent: false,
		},
		{
			name:           "period followed by multi-citation marker",
			answer:         "第5条は集団防衛条項を指します。[1, 2]",
			wantIncoherent: false,
		},
		{
			name:           "citation marker followed by period",
			answer:         "第5条は集団防衛条項を指します[1]。",
			wantIncoherent: false,
		},
		{
			name:           "truncated inside citation bracket",
			answer:         "第5条は集団防衛条項を指しま[1",
			wantIncoherent: true,
		},
		{
			name:           "truncated mid-sentence",
			answer:         "第5条は集団防衛条項を指し",
			wantIncoherent: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			flags := usecase.AssessAnswerQuality(
				tt.answer,
				"第5条が具体的に何を指しているか教えて。",
				[]usecase.LLMCitation{{ChunkID: "1"}, {ChunkID: "2"}},
				usecase.IntentArticleScoped,
				[]string{"dummy"},
			)
			if tt.wantIncoherent {
				assert.Contains(t, flags, "incoherent_ending")
			} else {
				assert.NotContains(t, flags, "incoherent_ending")
			}
		})
	}
}

func TestAssessAnswerQuality_FactCheckNeedsEvidence(t *testing.T) {
	flags := usecase.AssessAnswerQuality(
		"Yes, that is true。",
		"Is it true that AI can do X?",
		[]usecase.LLMCitation{{ChunkID: "1"}},
		usecase.IntentFactCheck,
		[]string{"dummy"},
	)
	assert.Contains(t, flags, "fact_check_missing_evidence")
}

func TestAssessAnswerQuality_FactCheckHasEvidence(t *testing.T) {
	flags := usecase.AssessAnswerQuality(
		"根拠として、最新の研究では... したがって事実です。",
		"AIがXできるのは本当？",
		[]usecase.LLMCitation{{ChunkID: "1"}},
		usecase.IntentFactCheck,
		[]string{"dummy"},
	)
	assert.NotContains(t, flags, "fact_check_missing_evidence")
}

// --- Phase 0: Article-scoped keyword coverage fix ---

func TestAssessAnswerQuality_ArticleScopedJapaneseAnswer_ShouldNotFlagLowCoverage(t *testing.T) {
	// Reproduces production bug: article-scoped query includes English article title,
	// but answer is in Japanese. The keyword coverage check was comparing English
	// title words against Japanese answer text, causing false "low_keyword_coverage".
	answer := "2026年以降、サプライチェーン攻撃はソフトウェア組織を標的とする攻撃の最有力手段となることが予想されます。" +
		"特にCI/CDパイプラインは依然として脆弱であり、攻撃の侵入経路が多く存在します。" +
		"SolarWinds攻撃やLog4Shell、XZ Utilsのバックドアといった過去の事例は、サプライチェーン攻撃の脅威を明確に示しています。"
	query := "Regarding the article: Pipeline Hygiene for Builders: Hardening Continuous Delivery in 2026 - Example Dev [articleId: 00000000-0000-4000-8000-0000000000e1]\n\nQuestion:\n今後の業界への影響は？"

	flags := usecase.AssessAnswerQuality(
		answer,
		query,
		[]usecase.LLMCitation{{ChunkID: "1"}, {ChunkID: "2"}},
		usecase.IntentArticleScoped,
		[]string{"dummy"},
	)
	assert.NotContains(t, flags, "low_keyword_coverage",
		"article-scoped query with English title + Japanese answer should not trigger low_keyword_coverage")
}

func TestAssessAnswerQuality_ArticleScopedJapaneseQuery_ShouldCheckUserQuestionOnly(t *testing.T) {
	// Japanese article title + Japanese question + Japanese answer.
	// Keywords should come from user question, not article metadata.
	answer := "この記事の主張に対して、手順設計を先に直すという方針は個人の責任を軽視する余地があります。" +
		"単に手順を疑うだけでなく、個人の能力開発も重要です。"
	query := "Regarding the article: 合成工場における作業手順の設計指針 | Example Business [articleId: 00000000-0000-4000-8000-0000000000e2]\n\nQuestion:\n反論はある？"

	flags := usecase.AssessAnswerQuality(
		answer,
		query,
		[]usecase.LLMCitation{{ChunkID: "1"}},
		usecase.IntentArticleScoped,
		[]string{"dummy"},
	)
	assert.NotContains(t, flags, "low_keyword_coverage",
		"should check user question keywords, not article title keywords")
}

func TestCheckKeywordCoverage_GeneralQueryStillWorks(t *testing.T) {
	// Non-article-scoped query should work as before
	flags := usecase.AssessAnswerQuality(
		"The latest cybersecurity trends include ransomware and supply chain attacks.",
		"What are the latest cybersecurity trends",
		[]usecase.LLMCitation{{ChunkID: "1"}},
		usecase.IntentGeneral,
		[]string{"dummy"},
	)
	assert.NotContains(t, flags, "low_keyword_coverage",
		"general query with matching keywords should pass")
}

// --- Phase 4: expansion_failed flag tests ---

func TestAssessAnswerQuality_CausalExpansionFailed_FlagsExpansionFailed(t *testing.T) {
	flags := usecase.AssessAnswerQuality(
		"物流網は世界的に相互接続されています。",
		"世界的な物流混乱はなぜ起きた？",
		[]usecase.LLMCitation{{ChunkID: "1"}},
		usecase.IntentCausalExplanation,
		nil, // no expanded queries = expansion failed
	)
	assert.Contains(t, flags, "expansion_failed")
}

func TestAssessAnswerQuality_CausalExpansionSucceeded_NoFlag(t *testing.T) {
	flags := usecase.AssessAnswerQuality(
		"物流網は世界的に相互接続されています。",
		"世界的な物流混乱はなぜ起きた？",
		[]usecase.LLMCitation{{ChunkID: "1"}},
		usecase.IntentCausalExplanation,
		[]string{"logistics disruption", "物流 混乱 原因"},
	)
	assert.NotContains(t, flags, "expansion_failed")
}

func TestAssessAnswerQuality_NonCausal_ExpansionFailed_NoFlag(t *testing.T) {
	flags := usecase.AssessAnswerQuality(
		"Some general answer.",
		"General question",
		[]usecase.LLMCitation{{ChunkID: "1"}},
		usecase.IntentGeneral,
		nil,
	)
	assert.NotContains(t, flags, "expansion_failed")
}

func TestAssessAnswerQuality_ContextInsufficiencyDisclaimer_FlagsDisclaimer(t *testing.T) {
	flags := usecase.AssessAnswerQuality(
		"提供されたコンテキストには、世界的な物流混乱に関する情報、因果分析、または関連するデータは含まれていません。",
		"世界的な物流混乱はなぜ起きたの？詳しく教えて",
		nil,
		usecase.IntentCausalExplanation,
		[]string{"物流 混乱 原因"},
	)
	assert.Contains(t, flags, "context_insufficiency_disclaimer")
}

// --- Inline citation reconciliation ---

func makeSyntheticContexts(n int) []usecase.ContextItem {
	articleID := uuid.New().String()
	contexts := make([]usecase.ContextItem, n)
	for i := 0; i < n; i++ {
		contexts[i] = usecase.ContextItem{
			ChunkID:     uuid.New(),
			ChunkText:   fmt.Sprintf("Synthetic chunk %d body.", i+1),
			URL:         "https://example.test/articles/synthetic-report",
			Title:       "Synthetic Report",
			ArticleID:   articleID,
			PublishedAt: "2026-05-26T10:00:00Z",
		}
	}
	return contexts
}

// resolveCitationIndices maps each returned LLMCitation.ChunkID to its 1-based
// context index (accepting either a 1-based integer string or a ChunkID UUID).
func resolveCitationIndices(t *testing.T, citations []usecase.LLMCitation, contexts []usecase.ContextItem) []int {
	t.Helper()
	uuidToIdx := make(map[string]int, len(contexts))
	for i, ctx := range contexts {
		uuidToIdx[ctx.ChunkID.String()] = i + 1
	}

	indices := make([]int, 0, len(citations))
	for _, cite := range citations {
		if idx, ok := uuidToIdx[cite.ChunkID]; ok {
			indices = append(indices, idx)
			continue
		}
		idx, err := strconv.Atoi(cite.ChunkID)
		require.NoError(t, err, "citation chunk_id %q must be a valid context UUID or 1-based index", cite.ChunkID)
		require.GreaterOrEqual(t, idx, 1, "citation index must be >= 1")
		require.LessOrEqual(t, idx, len(contexts), "citation index must be <= len(contexts)")
		indices = append(indices, idx)
	}
	return indices
}

func TestOutputValidator_Validate_InlineCitationReconciliation(t *testing.T) {
	validator := usecase.NewOutputValidator(0)

	tests := []struct {
		name            string
		numContexts     int
		answer          string
		buildCitations  func(contexts []usecase.ContextItem) []usecase.LLMCitation
		expectedAnswer  string
		expectedIndices []int
	}{
		{
			name:        "adds missing valid single inline marker in Japanese prose",
			numContexts: 3,
			answer:      "この記事の要点は公開手順の見直しです[1]。さらに検証体制も更新されました[3]。",
			buildCitations: func(_ []usecase.ContextItem) []usecase.LLMCitation {
				return []usecase.LLMCitation{{ChunkID: "1", Reason: "main"}}
			},
			expectedAnswer:  "この記事の要点は公開手順の見直しです[1]。さらに検証体制も更新されました[2]。",
			expectedIndices: []int{1, 3},
		},
		{
			name:        "expands comma-separated markers with and without spaces and adjacent brackets",
			numContexts: 5,
			answer:      "前段の議論[1, 2]と補足[3,4]に加え、最終結論[4][5]が示されています。",
			buildCitations: func(_ []usecase.ContextItem) []usecase.LLMCitation {
				return nil
			},
			expectedAnswer:  "前段の議論[1, 2]と補足[3,4]に加え、最終結論[4][5]が示されています。",
			expectedIndices: []int{1, 2, 3, 4, 5},
		},
		{
			name:        "does not duplicate chunk already cited by UUID ChunkID",
			numContexts: 3,
			answer:      "導入部[1]と後半の分析[2]を参照した[1]。",
			buildCitations: func(contexts []usecase.ContextItem) []usecase.LLMCitation {
				return []usecase.LLMCitation{{ChunkID: contexts[0].ChunkID.String(), Reason: "uuid cite"}}
			},
			expectedAnswer:  "導入部[1]と後半の分析[2]を参照した[1]。",
			expectedIndices: []int{1, 2},
		},
		{
			name:        "prunes out-of-range index from mixed bracket and renumbers the valid ones",
			numContexts: 5,
			answer:      "根拠は複数あります[1, 12]。また別節でも言及されています[12, 4]。",
			buildCitations: func(_ []usecase.ContextItem) []usecase.LLMCitation {
				return []usecase.LLMCitation{{ChunkID: "1", Reason: "valid"}}
			},
			expectedAnswer:  "根拠は複数あります[1]。また別節でも言及されています[2]。",
			expectedIndices: []int{1, 4},
		},
		{
			name:        "removes all-invalid markers before Japanese punctuation without extra space",
			numContexts: 3,
			answer:      "第1の主張 [12]。第2の主張 [99]、さらに第3の主張[0]と根拠[1]。",
			buildCitations: func(_ []usecase.ContextItem) []usecase.LLMCitation {
				return []usecase.LLMCitation{{ChunkID: "1", Reason: "valid"}}
			},
			expectedAnswer:  "第1の主張。第2の主張、さらに第3の主張と根拠[1]。",
			expectedIndices: []int{1},
		},
		{
			name:        "removes all-invalid markers in ASCII prose without double spaces or space before punctuation",
			numContexts: 3,
			answer:      "The service [12] restarted [99]. Also [12, 13], check [2]!",
			buildCitations: func(_ []usecase.ContextItem) []usecase.LLMCitation {
				return []usecase.LLMCitation{{ChunkID: "2", Reason: "valid"}}
			},
			expectedAnswer:  "The service restarted. Also, check [1]!",
			expectedIndices: []int{2},
		},
		{
			name:        "removes adjacent all-invalid markers cleanly",
			numContexts: 3,
			answer:      "確認結果 [12][13]。次の点 [2]。",
			buildCitations: func(_ []usecase.ContextItem) []usecase.LLMCitation {
				return nil
			},
			expectedAnswer:  "確認結果。次の点 [1]。",
			expectedIndices: []int{2},
		},
		{
			name:        "preserves non-citation brackets, markdown links, inline code, and fenced code blocks",
			numContexts: 3,
			answer:      "注記[Note]と[TODO]および[詳細](https://example.test/doc)と[99](https://example.test/link)を残す。コード内の `items[12]` と `[99]` も残す。\n```go\nv := arr[12]\n```\n本文の有効な引用[2]と範囲外 [12]。",
			buildCitations: func(_ []usecase.ContextItem) []usecase.LLMCitation {
				return nil
			},
			expectedAnswer:  "注記[Note]と[TODO]および[詳細](https://example.test/doc)と[99](https://example.test/link)を残す。コード内の `items[12]` と `[99]` も残す。\n```go\nv := arr[12]\n```\n本文の有効な引用[1]と範囲外。",
			expectedIndices: []int{2},
		},
		{
			name:        "renumbers markers to citation positions when lower indices are absent",
			numContexts: 9,
			answer:      "後半の要点[4, 7]と結論[9]。",
			buildCitations: func(_ []usecase.ContextItem) []usecase.LLMCitation {
				return []usecase.LLMCitation{{ChunkID: "4", Reason: "mid"}}
			},
			expectedAnswer:  "後半の要点[1, 2]と結論[3]。",
			expectedIndices: []int{4, 7, 9},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			contexts := makeSyntheticContexts(tt.numContexts)
			payload := struct {
				Answer    string                `json:"answer"`
				Citations []usecase.LLMCitation `json:"citations"`
				Fallback  bool                  `json:"fallback"`
				Reason    string                `json:"reason"`
			}{
				Answer:    tt.answer,
				Citations: tt.buildCitations(contexts),
				Fallback:  false,
				Reason:    "",
			}
			rawBytes, err := json.Marshal(payload)
			require.NoError(t, err)

			result, err := validator.Validate(string(rawBytes), contexts)
			require.NoError(t, err)
			assert.Equal(t, tt.expectedAnswer, result.Answer)

			gotIndices := resolveCitationIndices(t, result.Citations, contexts)
			assert.Len(t, gotIndices, len(tt.expectedIndices), "should have no missing or duplicate citations: got %v", gotIndices)
			sort.Ints(gotIndices)
			assert.Equal(t, tt.expectedIndices, gotIndices)
		})
	}
}

func TestOutputValidator_Validate_TruncatedJSONReconcilesCitations(t *testing.T) {
	validator := usecase.NewOutputValidator(0)
	contexts := makeSyntheticContexts(5)

	// Truncated mid-citations array so neither json.Unmarshal nor repairJSON
	// succeeds, forcing the extractAnswerOnly/extractCitationsOnly recovery path.
	raw := `{"answer": "冒頭の要点[1, 2]と詳細[4]、そして範囲外 [12]。", "citations": [{"chunk_id": "1", "reason": "first"}, {"chunk_id": "12", "reason": "out of range"}, {"chunk_id": "2"`

	result, err := validator.Validate(raw, contexts)
	require.NoError(t, err)
	assert.Equal(t, "recovered_from_truncated_json", result.Reason)
	assert.Equal(t, "冒頭の要点[1, 2]と詳細[3]、そして範囲外。", result.Answer)

	gotIndices := resolveCitationIndices(t, result.Citations, contexts)
	assert.Len(t, gotIndices, 3, "recovered citations must include 1, 2, 4 without duplicates or out-of-range 12: got %v", gotIndices)
	sort.Ints(gotIndices)
	assert.Equal(t, []int{1, 2, 4}, gotIndices)
}

// TestOutputValidator_Validate_MarkersPointAtCitationPositions pins that a
// reader can map every [n] in the answer to the n-th entry of the citation
// list: markers are renumbered by first appearance, and citations follow the
// same order.
func TestOutputValidator_Validate_MarkersPointAtCitationPositions(t *testing.T) {
	validator := usecase.NewOutputValidator(0)
	contexts := makeSyntheticContexts(9)

	raw := `{"answer": "結論[7]と背景[2]、補足[7, 9]と範囲外[12]。", "citations": [{"chunk_id": "4", "reason": "json only"}], "fallback": false, "reason": ""}`

	result, err := validator.Validate(raw, contexts)
	require.NoError(t, err)
	assert.Equal(t, "結論[1]と背景[2]、補足[1, 3]と範囲外。", result.Answer)

	got := resolveCitationIndices(t, result.Citations, contexts)
	assert.Equal(t, []int{7, 2, 9, 4}, got, "citation list order must match marker numbering, uncited JSON entries last")
}

func TestAssessAnswerQuality_MixedQuestionIsNotOneWord(t *testing.T) {
	const query = "KubernetesのIngressControllerとServiceMeshの違い"
	for answer, flagged := range map[string]bool{
		"Kubernetes の Ingress は外部からの入口、ServiceMesh は内部の通信を受け持ちます。この違いで使い分けます。": false,
		"家庭菜園では、土の水はけと日当たりを先に確かめます。":                                           true,
	} {
		flags := usecase.AssessAnswerQuality(answer, query, []usecase.LLMCitation{{ChunkID: "1"}}, usecase.IntentGeneral, []string{"dummy"})
		assert.Equal(t, flagged, slices.Contains(flags, "low_keyword_coverage"), answer)
	}
}
