package usecase

import (
	"slices"
	"strings"
	"unicode/utf8"

	"rag-orchestrator/internal/usecase/retrieval"
)

// maxWholeWordLen is the longest Latin keyword that only matches whole words.
const maxWholeWordLen = 3

// QualityVerdict classifies the quality of retrieved context.
type QualityVerdict string

const (
	QualityGood         QualityVerdict = "good"
	QualityMarginal     QualityVerdict = "marginal"
	QualityInsufficient QualityVerdict = "insufficient"
)

// RetrievalQualityAssessor evaluates the quality of retrieved contexts
// using reranker scores (or RRF scores as fallback).
type RetrievalQualityAssessor struct {
	goodThreshold     float32
	marginalThreshold float32
	minContexts       int
}

// NewRetrievalQualityAssessor creates a new assessor.
// goodThreshold: average score >= this → Good
// marginalThreshold: average score >= this → Marginal
// minContexts: minimum number of contexts required (otherwise Insufficient)
func NewRetrievalQualityAssessor(goodThreshold, marginalThreshold float32, minContexts int) *RetrievalQualityAssessor {
	return &RetrievalQualityAssessor{
		goodThreshold:     goodThreshold,
		marginalThreshold: marginalThreshold,
		minContexts:       minContexts,
	}
}

// Assess evaluates the quality of retrieved contexts.
// Uses RerankScore when RerankApplied is set; otherwise falls back to Score.
// Checks: (1) average of top-3 scores, (2) topic coherence across titles,
// (3) score variance to detect "one hit + noise" pattern.
func (a *RetrievalQualityAssessor) Assess(contexts []ContextItem) QualityVerdict {
	if len(contexts) < a.minContexts {
		return QualityInsufficient
	}
	if verdict, ok := uncalibratedVerdict(contexts[0]); ok {
		return verdict
	}

	topN := 3
	if len(contexts) < topN {
		topN = len(contexts)
	}

	scores := make([]float32, topN)
	for i := 0; i < topN; i++ {
		if contexts[i].RerankApplied {
			scores[i] = contexts[i].RerankScore
		} else {
			scores[i] = contexts[i].Score
		}
	}

	var sum float32
	for _, s := range scores {
		sum += s
	}
	avg := sum / float32(topN)

	verdict := QualityInsufficient
	if avg >= a.goodThreshold {
		verdict = QualityGood
	} else if avg >= a.marginalThreshold {
		verdict = QualityMarginal
	}

	// Downgrade: topic incoherence — if top contexts have many unrelated titles
	if verdict == QualityGood && topN >= 2 && hasTopicIncoherence(contexts[:topN]) {
		verdict = QualityMarginal
	}

	// Downgrade: high score variance ("one hit + noise" pattern)
	if verdict == QualityGood && topN >= 2 && hasHighScoreVariance(scores) {
		verdict = QualityMarginal
	}

	return verdict
}

// uncalibratedVerdict declines to average any score outside the calibrated
// cross-encoder space (unknown placeholders, vector similarity, BM25, or RRF)
// against cross-encoder thresholds and reports Marginal instead.
func uncalibratedVerdict(top ContextItem) (QualityVerdict, bool) {
	if !top.ScoreKind.Calibrated() {
		return QualityMarginal, true
	}
	return "", false
}

// intentThresholds returns the effective quality thresholds for a given intent type.
// Cross-encoders (bge-reranker-v2-m3) inherently score lower on causal/abstract queries
// because they're trained primarily on factual QA pairs (CRAG, ICLR 2024).
func (a *RetrievalQualityAssessor) intentThresholds(intentType IntentType) (good, marginal float32) {
	switch intentType {
	case IntentCausalExplanation, IntentSynthesis, IntentTopicDeepDive:
		return 0.30, 0.15
	default:
		return a.goodThreshold, a.marginalThreshold
	}
}

// AssessWithIntent evaluates retrieval quality with intent-aware thresholds.
// Causal, synthesis, and deep-dive queries use lowered thresholds (0.30/0.15)
// because cross-encoders inherently score lower on abstract/explanatory content.
// Downgrade heuristics (topic incoherence, score variance) are applied but
// never downgrade beyond Marginal — hard Insufficient verdicts are reserved for
// genuine content mismatch (query keywords absent from all contexts).
// The query parameter enables query-context relevance checking (pass "" to skip).
func (a *RetrievalQualityAssessor) AssessWithIntent(contexts []ContextItem, intentType IntentType, query string) QualityVerdict {
	if len(contexts) < a.minContexts {
		return QualityInsufficient
	}
	if verdict, ok := uncalibratedVerdict(contexts[0]); ok {
		return verdict
	}

	// Apply intent-aware thresholds
	effectiveGood, effectiveMarginal := a.intentThresholds(intentType)

	topN := 3
	if len(contexts) < topN {
		topN = len(contexts)
	}

	scores := make([]float32, topN)
	for i := 0; i < topN; i++ {
		if contexts[i].RerankApplied {
			scores[i] = contexts[i].RerankScore
		} else {
			scores[i] = contexts[i].Score
		}
	}

	var sum float32
	for _, s := range scores {
		sum += s
	}
	avg := sum / float32(topN)

	verdict := QualityInsufficient
	if avg >= effectiveGood {
		verdict = QualityGood
	} else if avg >= effectiveMarginal {
		verdict = QualityMarginal
	}

	// Downgrade heuristics: topic incoherence and score variance
	// These cap at Marginal — never downgrade to Insufficient
	incoherent := topN >= 2 && hasTopicIncoherence(contexts[:topN])
	highVariance := topN >= 2 && hasHighScoreVariance(scores)

	if verdict == QualityGood && (incoherent || highVariance) {
		verdict = QualityMarginal
	}

	// Query-context mismatch: the only path to Insufficient from Marginal
	// Only when query keywords are completely absent from ALL context chunks
	if verdict == QualityMarginal && query != "" {
		mismatch := hasQueryContextMismatch(query, contexts[:topN])
		if mismatch {
			return QualityInsufficient
		}
	}

	return verdict
}

// hasTopicIncoherence checks if the top contexts are from many unrelated sources.
// If every title is unique (no pair shares any significant word), this signals
// that retrieval scattered across unrelated topics.
// Skips the check when titles are empty (reranking-only flow without metadata).
func hasTopicIncoherence(contexts []ContextItem) bool {
	if len(contexts) < 2 {
		return false
	}
	// Only check when titles are populated
	titledCount := 0
	for _, c := range contexts {
		if strings.TrimSpace(c.Title) != "" {
			titledCount++
		}
	}
	if titledCount < 2 {
		return false
	}

	// Count how many pairs share at least one significant word in titles
	sharedPairs := 0
	totalPairs := 0
	for i := 0; i < len(contexts); i++ {
		if strings.TrimSpace(contexts[i].Title) == "" {
			continue
		}
		for j := i + 1; j < len(contexts); j++ {
			if strings.TrimSpace(contexts[j].Title) == "" {
				continue
			}
			totalPairs++
			if titlesShareWord(contexts[i].Title, contexts[j].Title) {
				sharedPairs++
			}
		}
	}
	// If no pair shares a word, titles are incoherent
	return totalPairs > 0 && sharedPairs == 0
}

// titlesShareWord checks if two titles share a significant word. A Japanese
// one also counts inside a longer compound (半導体, 半導体株).
func titlesShareWord(a, b string) bool {
	wordsB := extractQueryKeywords(b)
	return slices.ContainsFunc(extractQueryKeywords(a), func(x string) bool {
		return slices.ContainsFunc(wordsB, func(y string) bool {
			return x == y || containsCJK(x) && containsCJK(y) && (strings.Contains(x, y) || strings.Contains(y, x))
		})
	})
}

func containsAnyKeyword(text string, keywords []string) bool {
	lower := strings.ToLower(text)
	return slices.ContainsFunc(keywords, func(kw string) bool { return containsKeyword(lower, kw) })
}

// containsKeyword looks for a keyword from extractQueryKeywords in a lowercase
// text. A short Latin one has to be a word of its own, or "ai" is in "said".
func containsKeyword(lowerText, keyword string) bool {
	if utf8.RuneCountInString(keyword) > maxWholeWordLen || containsCJK(keyword) {
		return strings.Contains(lowerText, keyword)
	}
	return slices.ContainsFunc(retrieval.LatinWords(lowerText), func(word string) bool {
		return slices.ContainsFunc(strings.Split(word, "-"), func(part string) bool {
			return strings.TrimSuffix(part, "s") == strings.TrimSuffix(keyword, "s")
		})
	})
}

// hasHighScoreVariance detects the "one strong hit + noise" pattern.
// If the top score is more than 5x the second score, the retrieval likely
// found one relevant chunk amid irrelevant noise.
func hasHighScoreVariance(scores []float32) bool {
	if len(scores) < 2 || scores[1] == 0 {
		return scores[0] > 0
	}
	ratio := scores[0] / scores[1]
	return ratio > 5.0
}

// hasQueryContextMismatch checks whether retrieved contexts are relevant to the query.
// Examines both Title and ChunkText (not title only) to avoid false positives.
// Returns true if NONE of the top contexts contain any significant query keyword.
func hasQueryContextMismatch(query string, contexts []ContextItem) bool {
	if query == "" || len(contexts) == 0 {
		return false
	}

	keywords := extractQueryKeywords(query)
	if len(keywords) == 0 {
		return false
	}

	// Check if ANY context matches ANY keyword (in title or chunk text)
	return !slices.ContainsFunc(contexts, func(ctx ContextItem) bool {
		return containsAnyKeyword(ctx.Title+" "+ctx.ChunkText, keywords)
	})
}

// extractQueryKeywords extracts the significant words of a question or a title.
// For CJK: splits at hiragana boundaries, extracts katakana/kanji segments of 2+ runes.
// For Latin: extracts lowercased words of 2+ runes (excluding stop words).
func extractQueryKeywords(query string) []string {
	var keywords []string

	// Extract CJK keyword segments: accumulate katakana + kanji runs,
	// treating hiragana as word boundaries (particles like の、は、が).
	var segBuf []rune
	for _, r := range query {
		if isKeywordCJKRune(r) {
			segBuf = append(segBuf, r)
		} else {
			if len(segBuf) >= 2 {
				keywords = append(keywords, string(segBuf))
			}
			segBuf = segBuf[:0]
		}
	}
	if len(segBuf) >= 2 {
		keywords = append(keywords, string(segBuf))
	}

	for _, w := range retrieval.LatinWords(query) {
		if utf8.RuneCountInString(w) >= 2 && !isStopWord(w) {
			keywords = append(keywords, strings.ToLower(w))
		}
	}

	return keywords
}

// isKeywordCJKRune returns true for katakana and kanji (content characters),
// but false for hiragana (grammatical particles used as word boundaries).
func isKeywordCJKRune(r rune) bool {
	return r == '々' || (r >= 0x30A0 && r <= 0x30FF) || // Katakana
		(r >= 0x4E00 && r <= 0x9FFF) || // CJK Unified Ideographs
		(r >= 0x3400 && r <= 0x4DBF) // CJK Extension A
}

func isCJKRune(r rune) bool {
	return (r >= 0x3040 && r <= 0x309F) || // Hiragana
		(r >= 0x30A0 && r <= 0x30FF) || // Katakana
		(r >= 0x4E00 && r <= 0x9FFF) || // CJK Unified Ideographs
		(r >= 0x3400 && r <= 0x4DBF) // CJK Extension A
}

func containsCJK(s string) bool {
	for _, r := range s {
		if isCJKRune(r) {
			return true
		}
	}
	return false
}

var stopWords = map[string]bool{
	"the": true, "and": true, "for": true, "are": true, "was": true,
	"were": true, "been": true, "has": true, "have": true, "had": true,
	"not": true, "but": true, "with": true, "this": true, "that": true,
	"from": true, "they": true, "what": true, "why": true, "how": true,
	"who": true, "which": true, "when": true, "where": true,
	"am": true, "an": true, "as": true, "at": true, "be": true, "by": true,
	"do": true, "if": true, "in": true, "is": true, "it": true, "me": true,
	"my": true, "no": true, "of": true, "on": true, "or": true, "so": true,
	"to": true, "up": true, "us": true, "we": true,
}

// isStopWord takes the word as written: "IT" and "US" are not "it" and "us".
func isStopWord(w string) bool {
	if len(w) == 2 && w == strings.ToUpper(w) {
		return false
	}
	return stopWords[strings.ToLower(w)]
}
