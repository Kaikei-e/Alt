package retrieval

import (
	"context"
	"fmt"
	"log/slog"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"rag-orchestrator/internal/domain"

	"golang.org/x/sync/errgroup"
)

// LLM token budgets for short generation calls inside the retrieval package.
const (
	llmTokensQueryExpand = 100
)

// ExpandQueries runs query expansion, tag search, and original embedding in parallel (Stage 1).
func ExpandQueries(
	ctx context.Context,
	sc *StageContext,
	queryExpander domain.QueryExpander,
	llmClient domain.LLMClient,
	searchClient domain.SearchClient,
	encoder domain.VectorEncoder,
	logger *slog.Logger,
) error {
	// Multi-turn: conversation history is passed to the expansion step directly,
	// so the fast 4B model handles both coreference resolution and query expansion
	// in a single call (~3s via news-creator).

	g, gctx := errgroup.WithContext(ctx)

	// goroutine A: Query Expansion (with optional conversation history)
	g.Go(func() error {
		// Short-circuit: use planner queries when available (bypass expand-query LLM call)
		if len(sc.PlannerQueries) > 0 {
			sc.ExpandedQueries = sc.PlannerQueries
			logger.Info("expand_query_skipped_planner_queries_available",
				slog.String("retrieval_id", sc.RetrievalID),
				slog.Int("planner_query_count", len(sc.PlannerQueries)),
				slog.Any("planner_queries", sc.PlannerQueries))
			return nil
		}

		expanded, err := expandQuery(gctx, sc.Query, sc.ConversationHistory, queryExpander, llmClient, logger)
		if err != nil {
			logger.Warn("expansion_failed",
				slog.String("retrieval_id", sc.RetrievalID),
				slog.String("query_preview", queryLogPreview(sc.Query)),
				slog.String("error", err.Error()))
			return nil // non-fatal
		}
		if len(expanded) > 0 {
			preFilterCount := len(expanded)
			expanded = filterExpandedQueries(expanded, sc.Query)
			if len(expanded) == 0 {
				logger.Warn("expansion_all_filtered",
					slog.String("retrieval_id", sc.RetrievalID),
					slog.String("query_preview", queryLogPreview(sc.Query)),
					slog.Int("pre_filter_count", preFilterCount),
					slog.String("reason", "all_queries_rejected_by_filter"))
				// The LLM produced output but every candidate was scaffolding/noise.
				// Fall back to the original query rather than leaving ExpandedQueries
				// empty (docs/review/augur-expand-query-filter-investigation-2026-04-11.md).
				expanded = []string{sc.Query}
			}
			sc.ExpandedQueries = expanded
			logger.Info("query_expanded",
				slog.String("retrieval_id", sc.RetrievalID),
				slog.String("original", sc.Query),
				slog.Int("pre_filter_count", preFilterCount),
				slog.Int("post_filter_count", len(expanded)),
				slog.Any("expanded", expanded))
		}
		return nil
	})

	// goroutine B: Tag Search
	g.Go(func() error {
		if searchClient == nil {
			return nil
		}
		tagSearchStart := time.Now()
		hits, err := searchClient.Search(gctx, sc.Query, sc.UserID)
		tagSearchDuration := time.Since(tagSearchStart)

		if err != nil {
			logger.Warn("tag_search_failed",
				slog.String("retrieval_id", sc.RetrievalID),
				slog.String("error", err.Error()))
			return nil // non-fatal
		}

		limit := 3
		if len(hits) < limit {
			limit = len(hits)
		}
		var rawTags []string
		for i := 0; i < limit; i++ {
			rawTags = append(rawTags, hits[i].Tags...)
		}
		sc.TagQueries = filterTagQueries(rawTags, sc.Query)

		logger.Info("tag_search_completed",
			slog.String("retrieval_id", sc.RetrievalID),
			slog.Int("hits_found", len(hits)),
			slog.Int("tags_extracted", len(sc.TagQueries)),
			slog.Int64("duration_ms", tagSearchDuration.Milliseconds()))
		return nil
	})

	// goroutine C: Original Query Embedding (non-fatal: degrades to BM25-only retrieval)
	g.Go(func() error {
		embeddings, err := encoder.Encode(gctx, []string{sc.Query})
		if err != nil {
			logger.Warn("original_embedding_failed",
				slog.String("retrieval_id", sc.RetrievalID),
				slog.String("error", err.Error()),
				slog.String("degraded_mode", "bm25_only"))
			return nil // non-fatal: downstream stages check sc.OriginalEmbedding == nil
		}
		if len(embeddings) == 0 {
			logger.Warn("original_embedding_empty",
				slog.String("retrieval_id", sc.RetrievalID),
				slog.String("degraded_mode", "bm25_only"))
			return nil
		}
		sc.OriginalEmbedding = embeddings[0]
		return nil
	})

	return g.Wait()
}

func expandQuery(ctx context.Context, query string, history []domain.Message, queryExpander domain.QueryExpander, llmClient domain.LLMClient, logger *slog.Logger) ([]string, error) {
	if queryExpander == nil {
		return expandQueryLegacy(ctx, query, history, llmClient)
	}

	// Single-path expansion via news-creator (semaphore-managed, HIGH PRIORITY).
	// The previous race design (news-creator vs ollama-legacy in parallel) was removed
	// because both paths now route through the same HybridPrioritySemaphore after
	// ADR-567 unified AUGUR_EXTERNAL. Running two goroutines doubled semaphore slot
	// consumption without improving latency.
	var expansions []string
	var err error
	if len(history) > 0 {
		expansions, err = queryExpander.ExpandQueryWithHistory(ctx, query, history, 1, 3)
	} else {
		expansions, err = queryExpander.ExpandQuery(ctx, query, 1, 3)
	}
	if err != nil {
		logger.Warn("query_expansion_source_failed",
			slog.String("source", "news-creator"),
			slog.String("error", err.Error()))
		return nil, fmt.Errorf("query expansion failed: %w", err)
	}
	if len(expansions) > 0 {
		logger.Info("query_expansion_completed",
			slog.String("source", "news-creator"),
			slog.Int("count", len(expansions)))
	}
	return expansions, nil
}

// maxExpandedQueries caps the number of expanded queries to limit embedding + vector search cost.
const maxExpandedQueries = 8

// minQueryRuneLen is the rune length from which a search query is useful
// whatever it says. isShortWord decides on the two-character ones.
const minQueryRuneLen = 3

// maxQueryRuneLen is the maximum rune length before a query is considered prompt leakage.
const maxQueryRuneLen = 200

const (
	maxTagQueries       = 5
	minTagRuneLen       = 2
	maxShortASCIITagLen = 3
	maxTagRuneLen       = 20
	maxASCIITagRuneLen  = 40
)

// filterTagQueries drops generic/noisy tag tokens and caps low-confidence tag expansions.
func filterTagQueries(tags []string, originalQuery string) []string {
	if len(tags) == 0 {
		return nil
	}
	trimmedOriginal := strings.TrimSpace(originalQuery)
	seen := make(map[string]struct{}, len(tags))
	filtered := make([]string, 0, min(len(tags), maxTagQueries))
	for _, raw := range tags {
		q := strings.TrimSpace(raw)
		if q == "" || strings.EqualFold(q, trimmedOriginal) {
			continue
		}
		ascii := isASCII(q)
		maxLen := maxTagRuneLen
		if ascii {
			maxLen = maxASCIITagRuneLen
		}
		runeLen := utf8.RuneCountInString(q)
		if runeLen < minTagRuneLen || runeLen > maxLen {
			continue
		}
		if isPureDigits(q) || isDateOnly(q) {
			continue
		}
		if ascii && len(q) <= maxShortASCIITagLen && !containsLatinWord(originalQuery, q) {
			continue
		}
		key := strings.ToLower(q)
		if _, exists := seen[key]; exists {
			continue
		}
		seen[key] = struct{}{}
		filtered = append(filtered, q)
		if len(filtered) >= maxTagQueries {
			break
		}
	}
	return filtered
}

var latinWordPattern = regexp.MustCompile(`[\p{Latin}0-9][\p{Latin}0-9+#]*(?:[.'’\-][\p{Latin}0-9+#]+)*`)

// LatinWords returns the Latin words and product names in a text, as written.
// Japanese puts no space around them ("Dockerの構築"), so they end where the
// script changes. A bare number is not a word.
func LatinWords(s string) []string {
	return slices.DeleteFunc(latinWordPattern.FindAllString(s, -1), isPureDigits)
}

func containsLatinWord(text, word string) bool {
	return slices.ContainsFunc(LatinWords(text), func(w string) bool { return strings.EqualFold(w, word) })
}

// isShortWord reports whether a two-character query is a word: two kanji or
// katakana (円安), or a Latin one the question itself uses (AI, Go, 5G) as
// opposed to a stray "OK" from the model.
func isShortWord(q, question string) bool {
	if utf8.RuneCountInString(q) != 2 {
		return false
	}
	for _, r := range q {
		if !unicode.In(r, unicode.Han, unicode.Katakana) {
			return containsLatinWord(question, q)
		}
	}
	return true
}

func isPureDigits(s string) bool {
	for _, r := range s {
		if !unicode.IsDigit(r) {
			return false
		}
	}
	return s != ""
}

func isASCII(s string) bool {
	for _, r := range s {
		if r >= utf8.RuneSelf {
			return false
		}
	}
	return true
}

// filterExpandedQueries removes useless queries and caps the result count.
// Filters applied in order: markdown scaffolding, romanized Japanese, instruction
// leaks, length, dedup.
func filterExpandedQueries(queries []string, question string) []string {
	if len(queries) == 0 {
		return []string{}
	}
	seen := make(map[string]struct{}, len(queries))
	filtered := make([]string, 0, len(queries))
	for _, raw := range queries {
		q, keep := stripMarkdownScaffolding(raw)
		if !keep {
			continue
		}
		// Length filter
		runeLen := len([]rune(q))
		if runeLen > maxQueryRuneLen || (runeLen < minQueryRuneLen && !isShortWord(q, question)) {
			continue
		}
		if isGarbagePattern(q) {
			continue
		}
		if isRomanizedJapanese(q) {
			continue
		}
		if isDateOnly(q) {
			continue
		}
		if isInstructionLeak(q) {
			continue
		}
		if isXMLTagLeak(q) {
			continue
		}
		if isConversationMessageLeak(q) {
			continue
		}
		// Order-preserving dedup (case-insensitive)
		key := strings.ToLower(q)
		if _, exists := seen[key]; exists {
			continue
		}
		seen[key] = struct{}{}
		filtered = append(filtered, q)
		if len(filtered) >= maxExpandedQueries {
			break
		}
	}
	return filtered
}

// instructionLeakExact contains known instruction echo patterns (lowercased, period-stripped).
var instructionLeakExact = []string{
	"japanese queries and english queries must be translated to each other",
	"japanese queries first, then english queries",
	"output only the generated queries, one per line",
	"do not add numbering, bullets, labels, or explanations",
	"output japanese queries first",
	"one query per line",
}

// instructionMetaWords are words that appear in prompt instructions but rarely in real search queries.
// If 3+ appear in a single line, it's likely an instruction leak.
var instructionMetaWords = map[string]struct{}{
	"queries":      {},
	"generate":     {},
	"variations":   {},
	"translate":    {},
	"numbering":    {},
	"bullets":      {},
	"labels":       {},
	"explanations": {},
	"output":       {},
	"exactly":      {},
	"requirements": {},
}

// FilterSearchQueries validates search queries from the LLM query planner.
// It removes date-only, too-short, and instruction leak queries, then falls back
// to resolvedQuery if all queries were filtered out.
func FilterSearchQueries(queries []string, resolvedQuery string) []string {
	filtered := filterExpandedQueries(queries, resolvedQuery)
	if len(filtered) == 0 && resolvedQuery != "" {
		return []string{resolvedQuery}
	}
	return filtered
}

// dateOnlyPattern matches strings that are only a date (e.g., "2026-04-07", "2026/03/15", "2026.01.01").
// These are useless as search queries and appear when LLM hallucinates dates from conversation context.
var dateOnlyPattern = regexp.MustCompile(`^\d{4}[-/\.]\d{1,2}[-/\.]\d{1,2}$`)

// isDateOnly returns true if the string is only a date with no other content.
func isDateOnly(q string) bool {
	return dateOnlyPattern.MatchString(strings.TrimSpace(q))
}

// markdownHeaderPattern matches markdown ATX headers the LLM sometimes emits
// as section scaffolding (e.g. "### Japanese (1)", "## English"). These carry
// no query content and are always dropped.
var markdownHeaderPattern = regexp.MustCompile(`^#{1,6}\s`)

// decorationOnlyPattern matches pure markdown decoration lines (horizontal
// rules) with no content, e.g. "---", "***".
var decorationOnlyPattern = regexp.MustCompile(`^[-=*_]{3,}$`)

// boldLabelPattern matches a leading bold (or malformed bold) label followed
// by a colon, e.g. "**Generated Query:** foo", "*Execution:**", "**Strategy:**".
// Group 1 is the label text, group 2 is whatever follows the colon.
var boldLabelPattern = regexp.MustCompile(`^\*{1,2}\s*([A-Za-z][A-Za-z \-]{0,40}?)\s*\*{0,2}:\s*\*{0,2}\s*(.*)$`)

// queryExtractionLabels are bold labels whose trailing content is the actual
// generated query, not meta-commentary about how the query was produced
// (e.g. "**Query Generation Strategy:** ..." or "**Input Translation:** ...").
var queryExtractionLabels = map[string]struct{}{
	"generated query":  {},
	"query":            {},
	"final query":      {},
	"translated query": {},
	"search query":     {},
	"output query":     {},
}

// stripMarkdownScaffolding removes markdown headers/decoration and extracts
// query content from bold-label lines like "**Generated Query:** X". It
// returns the cleaned candidate and whether it should proceed to the
// remaining filters — headers, decoration, and unrecognized bold labels
// (strategy/translation/execution commentary) are dropped outright, while a
// recognized query label ("Generated Query:", "Query:", ...) has its content
// extracted and kept. Plain lines are passed through unchanged.
func stripMarkdownScaffolding(line string) (string, bool) {
	trimmed := strings.TrimSpace(line)
	if trimmed == "" {
		return "", false
	}
	if markdownHeaderPattern.MatchString(trimmed) {
		return "", false
	}
	if decorationOnlyPattern.MatchString(trimmed) {
		return "", false
	}
	if m := boldLabelPattern.FindStringSubmatch(trimmed); m != nil {
		label := strings.ToLower(strings.TrimSpace(m[1]))
		if _, ok := queryExtractionLabels[label]; !ok {
			return "", false
		}
		content := strings.Trim(strings.TrimSpace(m[2]), "*\"'“”")
		content = strings.TrimSpace(content)
		if content == "" {
			return "", false
		}
		return content, true
	}
	return trimmed, true
}

// isXMLTagLeak detects leaked XML tags from the prompt structure.
func isXMLTagLeak(q string) bool {
	trimmed := strings.TrimSpace(q)
	if trimmed == "" {
		return false
	}
	// XML tags like </example>, <input>..., </task>, <rules>
	if strings.HasPrefix(trimmed, "<") && strings.Contains(trimmed, ">") {
		return true
	}
	return false
}

// isConversationMessageLeak detects leaked conversation messages (e.g., "assistant: Hello!").
// These appear when the frontend's welcome message or conversation history leaks into expanded queries.
func isConversationMessageLeak(q string) bool {
	lower := strings.ToLower(strings.TrimSpace(q))
	return strings.HasPrefix(lower, "assistant:") || strings.HasPrefix(lower, "user:")
}

// isInstructionLeak detects if a query is an echoed prompt instruction.
// Uses three signals:
//  1. Exact match against known instruction patterns
//  2. High-overlap containment of known instruction patterns
//  3. High density of meta-words (3+ in a single line)
func isInstructionLeak(q string) bool {
	normalized := strings.TrimRight(strings.ToLower(strings.TrimSpace(q)), ".")

	// Check exact or high-overlap match against known patterns
	for _, pattern := range instructionLeakExact {
		if normalized == pattern {
			return true
		}
		// Long patterns: containment is enough
		if len(pattern) > 20 && strings.Contains(normalized, pattern) {
			return true
		}
	}

	// Meta-word density check
	words := strings.Fields(normalized)
	metaCount := 0
	for _, w := range words {
		if _, ok := instructionMetaWords[w]; ok {
			metaCount++
		}
	}
	return metaCount >= 3
}

// isGarbagePattern detects repetitive character sequences like ":):):):)..." or "hahahahaha".
// These appear when the LLM enters a degenerate decoding state during query expansion.
func isGarbagePattern(q string) bool {
	runes := []rune(strings.TrimSpace(q))
	if len(runes) < 6 {
		return false
	}
	for patLen := 1; patLen <= 4; patLen++ {
		if len(runes) < patLen*3 {
			continue
		}
		pat := string(runes[:patLen])
		repetitions := 0
		for i := 0; i+patLen <= len(runes); i += patLen {
			if string(runes[i:i+patLen]) == pat {
				repetitions++
			} else {
				break
			}
		}
		if repetitions >= 3 && repetitions*patLen*3 >= len(runes)*2 {
			return true
		}
	}
	return false
}

// romajiPattern matches a word made of Japanese syllables only.
var romajiPattern = regexp.MustCompile(`^(?:(?:k?ky?|s?sh?|t?t|tsu?|t?ch|ny?|hy?|my?|ry?|gy?|by?|p?py?|z|j|d|f|w|y)?[aeiou]|n|[kstp]$)+$`)

// isRomanizedJapanese detects romanized Japanese strings like "Sei-sai naiyō Rosia Amerika".
// Uses two signals: (1) macron diacritics (ō, ū, ā) typical of romaji long vowels,
// (2) multiple hyphenated words, all of them made of Japanese syllables: English
// technical queries hyphenate too ("real-time cross-origin").
func isRomanizedJapanese(q string) bool {
	if q == "" {
		return false
	}
	hasMacron := false
	for _, r := range q {
		// CJK characters mean real Japanese text, not romanized
		if (r >= 0x3040 && r <= 0x309F) || // Hiragana
			(r >= 0x30A0 && r <= 0x30FF) || // Katakana
			(r >= 0x4E00 && r <= 0x9FFF) { // CJK Unified Ideographs
			return false
		}
		// Macron vowels are a strong signal of romanized Japanese
		switch r {
		case 'ō', 'ū', 'ā', 'ē', 'ī', 'Ō', 'Ū', 'Ā', 'Ē', 'Ī':
			hasMacron = true
		}
	}
	if hasMacron {
		return true
	}
	hyphenatedWords := 0
	for _, w := range strings.Fields(strings.ToLower(q)) {
		w = strings.Trim(w, "-")
		if !strings.Contains(w, "-") {
			continue
		}
		if !romajiPattern.MatchString(strings.ReplaceAll(w, "-", "")) {
			return false
		}
		hyphenatedWords++
	}
	return hyphenatedWords >= 2
}

func expandQueryLegacy(ctx context.Context, query string, history []domain.Message, llmClient domain.LLMClient) ([]string, error) {
	currentDate := time.Now().Format("2006-01-02")

	var prompt string
	if len(history) > 0 {
		// Multi-turn: include conversation context for coreference resolution
		maxTurns := 6
		start := 0
		if len(history) > maxTurns {
			start = len(history) - maxTurns
		}
		var historyLines strings.Builder
		for _, msg := range history[start:] {
			fmt.Fprintf(&historyLines, "%s: %s\n", msg.Role, runeTruncate(msg.Content, 200))
		}
		prompt = fmt.Sprintf(`You are a search query generator. Current Date: %s

The user is in a conversation. Resolve coreferences using the context, then generate queries.

Conversation:
%s
Latest query: %s

Generate 3 to 5 diverse search queries based on the resolved meaning.
Include 1-2 Japanese and 2-3 English variations.
Output ONLY queries, one per line. No numbering, bullets, or explanations.`, currentDate, historyLines.String(), query)
	} else {
		prompt = fmt.Sprintf(`You are a search query generator. Current Date: %s

Generate 3 to 5 diverse search queries for the user's input.
If the input is Japanese, include 1-2 Japanese variations and 2-3 English translations.
If the input is English, generate English variations.
Interpret relative dates based on Current Date.
Output ONLY queries, one per line. No numbering, bullets, or explanations.

User Input: %s`, currentDate, query)
	}

	resp, err := llmClient.Generate(ctx, prompt, llmTokensQueryExpand)
	if err != nil {
		return nil, err
	}

	rawLines := strings.Split(resp.Text, "\n")
	var expansions []string
	for _, line := range rawLines {
		trimmed := strings.TrimSpace(line)
		if trimmed != "" {
			expansions = append(expansions, trimmed)
		}
	}
	return expansions, nil
}

// runeTruncate truncates s to at most n runes, appending "...". Byte-slicing
// (s[:n]) can split a multi-byte rune (e.g. Japanese text) and corrupt the
// prompt with invalid UTF-8; this always cuts on a rune boundary.
func runeTruncate(s string, n int) string {
	runes := []rune(s)
	if len(runes) <= n {
		return s
	}
	return string(runes[:n]) + "..."
}
