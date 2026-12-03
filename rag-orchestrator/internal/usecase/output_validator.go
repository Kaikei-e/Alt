package usecase

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

// OutputValidator ensures the LLM output follows expected structure and references retrieved chunks.
type OutputValidator struct {
	minAnswerLength int
}

// NewOutputValidator creates a validator instance.
// minAnswerLength sets the minimum rune count for answers; 0 disables the check.
func NewOutputValidator(minAnswerLength int) OutputValidator {
	return OutputValidator{minAnswerLength: minAnswerLength}
}

// Validate parses and checks the JSON output emitted by the LLM.
func (v OutputValidator) Validate(raw string, contexts []ContextItem) (*LLMAnswer, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil, errors.New("llm response is empty")
	}

	var answer LLMAnswer
	// 1. Try standard unmarshal
	if err := json.Unmarshal([]byte(trimmed), &answer); err != nil {
		// 2. Try repairing JSON (often missing closing brace/quote)
		repaired := repairJSON(trimmed)
		if err2 := json.Unmarshal([]byte(repaired), &answer); err2 != nil {
			// 3. Fallback: Regex extraction for Answer only
			// This is useful if the stream cut off mid-JSON but we have some answer text
			extractedAnswer := extractAnswerOnly(trimmed)
			if extractedAnswer != "" {
				extractedAnswer = strings.TrimSpace(extractedAnswer)
				extractedAnswer = convertLiteralEscapes(extractedAnswer)
				citations := extractCitationsOnly(trimmed)
				if len(contexts) > 0 {
					extractedAnswer, citations = reconcileCitations(extractedAnswer, citations, contexts)
				}
				return &LLMAnswer{
					Answer:    extractedAnswer,
					Citations: citations,
					Fallback:  false,
					Reason:    "recovered_from_truncated_json",
				}, nil
			}
			return nil, fmt.Errorf("failed to parse llm response (raw: %s): %w", truncate(trimmed, 200), err)
		}
	}

	// Sanitize output
	answer.Answer = strings.TrimSpace(answer.Answer)
	// Convert any remaining literal escape sequences (for GPT-OSS model quirks)
	// The model sometimes outputs literal \n instead of proper JSON escapes
	answer.Answer = convertLiteralEscapes(answer.Answer)

	// Reconcile citations and inline [n] markers against retrieved contexts
	if len(contexts) > 0 {
		answer.Answer, answer.Citations = reconcileCitations(answer.Answer, answer.Citations, contexts)
	}

	// Reject empty answer when model didn't flag as fallback.
	// This catches the 8B model "headers-only" failure where the model outputs
	// section headings but runs out of tokens before filling content.
	if answer.Answer == "" && !answer.Fallback {
		return nil, errors.New("llm returned empty answer without fallback flag")
	}

	// Soft validation: flag short answers (rune count) but don't reject.
	// 8B models may produce shorter answers for narrow queries.
	if v.minAnswerLength > 0 && utf8.RuneCountInString(answer.Answer) < v.minAnswerLength {
		answer.ShortAnswer = true
	}

	return &answer, nil
}

func repairJSON(raw string) string {
	// Simple heuristic: if it doesn't end with "}", try appending it.
	// If it ends with string content, close quote then brace.
	// This is very naive but covers common "truncated at end" cases.
	trimmed := strings.TrimSpace(raw)
	if strings.HasSuffix(trimmed, "}") {
		return trimmed
	}
	// Try appending "}"
	try1 := trimmed + "}"
	if json.Valid([]byte(try1)) {
		return try1
	}
	// Try appending "]}" (for array truncation?)
	try2 := trimmed + "]}"
	if json.Valid([]byte(try2)) {
		return try2
	}
	// Try appending "\"}" (for string truncation)
	try3 := trimmed + "\"}"
	if json.Valid([]byte(try3)) {
		return try3
	}
	// Try appending "]\"}" (array + string)
	try4 := trimmed + "\"]}"
	if json.Valid([]byte(try4)) {
		return try4
	}
	return raw
}

func extractAnswerOnly(raw string) string {
	// Look for "answer": "..." pattern
	// Dealing with escaped quotes is tricky with regex, simpler manual loop or smart index finding

	key := "\"answer\":"
	idx := strings.Index(raw, key)
	if idx == -1 {
		return ""
	}

	// Start of value
	start := idx + len(key)
	// Skip whitespace
	for start < len(raw) && (raw[start] == ' ' || raw[start] == '\n' || raw[start] == '\t' || raw[start] == '\r') {
		start++
	}

	if start >= len(raw) || raw[start] != '"' {
		return "" // unexpected format (maybe null?)
	}
	start++ // skip opening quote

	// Find end quote
	// Use a simple scan handling escapings
	var sb strings.Builder
	escaped := false
	for i := start; i < len(raw); i++ {
		c := raw[i]
		if escaped {
			// Properly unescape JSON escape sequences
			switch c {
			case 'n':
				sb.WriteByte('\n')
			case 'r':
				sb.WriteByte('\r')
			case 't':
				sb.WriteByte('\t')
			case '"':
				sb.WriteByte('"')
			case '\\':
				sb.WriteByte('\\')
			default:
				sb.WriteByte(c)
			}
			escaped = false
			continue
		}
		if c == '\\' {
			escaped = true
			continue
		}
		if c == '"' {
			// End of string found
			return sb.String()
		}
		sb.WriteByte(c)
	}

	// If we reached here, the string is truncated (no closing quote).
	// Return what we have!
	return sb.String()
}

// extractCitationsOnly attempts to extract the citations array from potentially
// truncated JSON. Handles both complete and partial citations arrays.
func extractCitationsOnly(raw string) []LLMCitation {
	key := "\"citations\":"
	idx := strings.Index(raw, key)
	if idx == -1 {
		return nil
	}

	// Find the start of the array
	start := idx + len(key)
	for start < len(raw) && (raw[start] == ' ' || raw[start] == '\n' || raw[start] == '\t') {
		start++
	}
	if start >= len(raw) || raw[start] != '[' {
		return nil
	}

	// Find the end bracket, or take everything if truncated
	depth := 0
	end := -1
	for i := start; i < len(raw); i++ {
		switch raw[i] {
		case '[':
			depth++
		case ']':
			depth--
			if depth == 0 {
				end = i + 1
			}
		}
		if end > 0 {
			break
		}
	}

	var fragment string
	if end > 0 {
		fragment = raw[start:end]
	} else {
		// Truncated: try to repair by closing open objects and the array
		fragment = raw[start:]
		if !strings.HasSuffix(strings.TrimSpace(fragment), "]") {
			// Close any open object and array
			fragment = strings.TrimRight(fragment, ", \n\t")
			if strings.HasSuffix(fragment, "\"") {
				fragment += "}]"
			} else if strings.HasSuffix(fragment, "}") {
				fragment += "]"
			} else {
				fragment += "\"}]"
			}
		}
	}

	var citations []LLMCitation
	if err := json.Unmarshal([]byte(fragment), &citations); err != nil {
		return nil
	}

	// Filter out empty citations
	var valid []LLMCitation
	for _, c := range citations {
		if c.ChunkID != "" {
			valid = append(valid, c)
		}
	}
	return valid
}

// LLMAnswer models the JSON output the prompt format section enforces.
type LLMAnswer struct {
	Answer      string        `json:"answer"`
	Citations   []LLMCitation `json:"citations"`
	Fallback    bool          `json:"fallback"`
	Reason      string        `json:"reason"`
	ShortAnswer bool          // Internal flag: true when answer is below minAnswerLength (rune count)
}

// LLMCitation declares the chunks referenced in the final answer.
type LLMCitation struct {
	ChunkID string `json:"chunk_id"`
	Reason  string `json:"reason,omitempty"`
}

// AssessAnswerQuality performs post-generation quality checks on the answer.
// All checks are string-based (no LLM calls).
// expandedQueries is the list of queries that survived filtering (nil/empty = expansion failed).
// Returns a list of quality flag names for any failing checks.
func AssessAnswerQuality(answer, query string, citations []LLMCitation, intentType IntentType, expandedQueries []string) []string {
	var flags []string

	// 1. Coverage check: do query keywords appear in the answer?
	if !checkKeywordCoverage(answer, query) {
		flags = append(flags, "low_keyword_coverage")
	}

	// 2. Citation density: long answers should have citations
	if !checkCitationDensity(answer, citations) {
		flags = append(flags, "low_citation_density")
	}

	// 3. Coherence: does the answer end with proper punctuation?
	if !checkCoherentEnding(answer) {
		flags = append(flags, "incoherent_ending")
	}

	// 4. Fact-check intent: answer should contain evidence keywords
	if intentType == IntentFactCheck && !checkFactCheckEvidence(answer) {
		flags = append(flags, "fact_check_missing_evidence")
	}

	// 5. Expansion failure: causal queries with no expanded queries
	if intentType == IntentCausalExplanation && len(expandedQueries) == 0 {
		flags = append(flags, "expansion_failed")
	}

	// 6. Detect terse "context is missing" disclaimer answers so corrective retry
	// can reject degraded outputs instead of overwriting a grounded answer.
	if checkContextInsufficiencyDisclaimer(answer) {
		flags = append(flags, "context_insufficiency_disclaimer")
	}

	return flags
}

func checkKeywordCoverage(answer, query string) bool {
	// For article-scoped queries, extract just the user question to avoid
	// matching English article title keywords against Japanese answer text.
	// The full query format is: "Regarding the article: TITLE [articleId: UUID]\n\nQuestion:\nUSER_QUESTION"
	effectiveQuery := extractUserQuestion(query)

	// Japanese/CJK text doesn't use spaces between words, so strings.Fields
	// treats the entire sentence as one "word". Word-based coverage is meaningless.
	// Skip for CJK-dominant queries.
	if isCJKDominant(effectiveQuery) {
		return true
	}

	lowerAnswer := strings.ToLower(answer)
	words := strings.Fields(strings.ToLower(effectiveQuery))

	significant := 0
	covered := 0
	for _, w := range words {
		if utf8.RuneCountInString(w) < 3 {
			continue
		}
		significant++
		if strings.Contains(lowerAnswer, w) {
			covered++
		}
	}

	if significant == 0 {
		return true
	}
	return float64(covered)/float64(significant) >= 0.5
}

// isCJKDominant returns true when more than 30% of runes are CJK characters.
// This matches the locale detection heuristic used elsewhere in rag-orchestrator.
func isCJKDominant(s string) bool {
	total := 0
	cjk := 0
	for _, r := range s {
		total++
		if (r >= 0x3040 && r <= 0x309F) || // Hiragana
			(r >= 0x30A0 && r <= 0x30FF) || // Katakana
			(r >= 0x4E00 && r <= 0x9FFF) || // CJK Unified Ideographs
			(r >= 0x3400 && r <= 0x4DBF) || // CJK Extension A
			(r >= 0xFF00 && r <= 0xFFEF) { // Fullwidth Forms
			cjk++
		}
	}
	if total == 0 {
		return false
	}
	return float64(cjk)/float64(total) > 0.3
}

// extractUserQuestion strips article metadata from article-scoped queries,
// returning only the user's actual question for keyword analysis.
// For non-article-scoped queries, returns the original query unchanged.
func extractUserQuestion(query string) string {
	const sep = "\n\nQuestion:\n"
	idx := strings.LastIndex(query, sep)
	if idx >= 0 {
		return strings.TrimSpace(query[idx+len(sep):])
	}
	return query
}

func checkCitationDensity(answer string, citations []LLMCitation) bool {
	answerLen := utf8.RuneCountInString(answer)
	if answerLen < 200 {
		return true // Short answers don't need citations
	}
	// At least 1 citation per 500 characters
	minCitations := answerLen / 500
	if minCitations < 1 {
		minCitations = 1
	}
	return len(citations) >= minCitations
}

var trailingCitationRe = regexp.MustCompile(`(?:\s*\[\d+(?:\s*,\s*\d+)*\])+\s*$`)

func checkCoherentEnding(answer string) bool {
	trimmed := strings.TrimSpace(answer)
	if len(trimmed) == 0 {
		return true
	}
	trimmed = trailingCitationRe.ReplaceAllString(trimmed, "")
	// Check if answer ends with sentence-ending punctuation
	endings := []string{"。", ".", "！", "!", "？", "?", "）", ")", "」", "\"", "\n"}
	for _, e := range endings {
		if strings.HasSuffix(trimmed, e) {
			return true
		}
	}
	return false
}

func checkFactCheckEvidence(answer string) bool {
	evidenceKeywords := []string{"根拠", "出典", "研究", "evidence", "source", "according", "study", "report", "データ", "調査"}
	lower := strings.ToLower(answer)
	for _, kw := range evidenceKeywords {
		if strings.Contains(lower, kw) || strings.Contains(answer, kw) {
			return true
		}
	}
	return false
}

func checkContextInsufficiencyDisclaimer(answer string) bool {
	trimmed := strings.TrimSpace(answer)
	if trimmed == "" || utf8.RuneCountInString(trimmed) > 260 {
		return false
	}

	japanesePrefixes := []string{
		"提供されたコンテキストには",
		"このコンテキストには",
		"コンテキストには",
	}
	japaneseLackSignals := []string{
		"含まれていません",
		"十分な情報がありません",
		"情報がありません",
		"記載されていません",
	}
	for _, prefix := range japanesePrefixes {
		if strings.HasPrefix(trimmed, prefix) {
			for _, signal := range japaneseLackSignals {
				if strings.Contains(trimmed, signal) {
					return true
				}
			}
		}
	}

	lower := strings.ToLower(trimmed)
	englishPrefixes := []string{
		"the provided context",
		"the supplied context",
		"the context provided",
		"i couldn't find enough information",
	}
	englishLackSignals := []string{
		"does not contain",
		"doesn't contain",
		"does not include",
		"not enough information",
		"insufficient evidence",
		"knowledge base",
		"not enough indexed evidence",
	}
	for _, prefix := range englishPrefixes {
		if strings.HasPrefix(lower, prefix) {
			for _, signal := range englishLackSignals {
				if strings.Contains(lower, signal) {
					return true
				}
			}
		}
	}

	return false
}

// convertLiteralEscapes converts literal backslash-n to actual newline characters.
// This handles cases where the LLM outputs literal \n instead of proper JSON escapes
// (a known issue with GPT-OSS models).
// Windows-style path segments (e.g. C:\new) are preserved: a `\n` immediately
// after `X:` is left unchanged. `\t` and `\r` are never converted.
func convertLiteralEscapes(s string) string {
	if !strings.Contains(s, `\n`) {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); i++ {
		if i+1 < len(s) && s[i] == '\\' && s[i+1] == 'n' {
			// Preserve drive-letter paths: C:\new, D:\notes, etc.
			if i >= 2 && s[i-1] == ':' && isASCIILetter(s[i-2]) {
				b.WriteByte('\\')
				b.WriteByte('n')
				i++
				continue
			}
			b.WriteByte('\n')
			i++
			continue
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

func isASCIILetter(c byte) bool {
	return (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z')
}

// reconcileCitations aligns the answer's inline [n] markers with the returned
// citations so a reader can map every [n] to the n-th citation:
//   - markers pointing outside 1..len(contexts) are removed (mixed lists such as
//     [1, 12] keep their valid part) without leaving stray spaces;
//   - the remaining markers are renumbered by first appearance, and the
//     citation list follows that order, with JSON citations the prose never
//     marks appended after them and repeated JSON entries for the same context
//     kept at the very end (acceptance counts citations, so they stay);
//   - code spans, fenced code blocks, Markdown links and non-numeric brackets
//     are left untouched.
func reconcileCitations(answer string, citations []LLMCitation, contexts []ContextItem) (string, []LLMCitation) {
	if len(contexts) == 0 {
		return answer, citations
	}

	idToIndex := make(map[string]int, len(contexts)*2)
	for i, ctx := range contexts {
		idx := i + 1
		idToIndex[ctx.ChunkID.String()] = idx
		idToIndex[strconv.Itoa(idx)] = idx
	}
	inRange := func(num int) bool { return num >= 1 && num <= len(contexts) }

	var order []int
	position := make(map[int]int, len(contexts))
	walkCitationMarkers(answer, func(nums []int) []int {
		for _, num := range nums {
			if _, seen := position[num]; inRange(num) && !seen {
				order = append(order, num)
				position[num] = len(order)
			}
		}
		return nums
	})

	jsonByIndex := make(map[int]LLMCitation, len(citations))
	var repeated []LLMCitation
	for _, cite := range citations {
		idx, ok := idToIndex[cite.ChunkID]
		if !ok {
			continue
		}
		if _, dup := jsonByIndex[idx]; dup {
			repeated = append(repeated, cite)
			continue
		}
		jsonByIndex[idx] = cite
		if _, marked := position[idx]; !marked {
			order = append(order, idx)
			position[idx] = len(order)
		}
	}

	reconciled := make([]LLMCitation, 0, len(order)+len(repeated))
	for _, idx := range order {
		if cite, ok := jsonByIndex[idx]; ok {
			reconciled = append(reconciled, cite)
			continue
		}
		reconciled = append(reconciled, LLMCitation{ChunkID: strconv.Itoa(idx)})
	}
	reconciled = append(reconciled, repeated...)

	renumbered := walkCitationMarkers(answer, func(nums []int) []int {
		mapped := make([]int, 0, len(nums))
		for _, num := range nums {
			if inRange(num) {
				mapped = append(mapped, position[num])
			}
		}
		return mapped
	})
	return renumbered, reconciled
}

// walkCitationMarkers rewrites every numeric citation marker outside code and
// links through fn. A marker whose numbers fn returns unchanged keeps its
// original spelling; an empty result removes the marker and its spacing.
func walkCitationMarkers(answer string, fn func(nums []int) []int) string {
	out := make([]byte, 0, len(answer))
	n := len(answer)
	i := 0
	for i < n {
		if i == 0 || answer[i-1] == '\n' {
			if fenceByte, fenceLen, ok := matchCodeFenceOpen(answer, i); ok {
				end := advancePastCodeFence(answer, i, fenceByte, fenceLen)
				out = append(out, answer[i:end]...)
				i = end
				continue
			}
		}

		if answer[i] == '`' {
			end := advancePastInlineCode(answer, i)
			out = append(out, answer[i:end]...)
			i = end
			continue
		}

		if answer[i] == '[' {
			if closeIdx := findCitationBracketClose(answer, i); closeIdx != -1 {
				if closeIdx+1 < n && answer[closeIdx+1] == '(' {
					out = append(out, answer[i:closeIdx+1]...)
					i = closeIdx + 1
					continue
				}

				if nums, ok := parseCitationIndices(answer[i+1 : closeIdx]); ok {
					mapped := fn(nums)
					switch {
					case slices.Equal(mapped, nums):
						out = append(out, answer[i:closeIdx+1]...)
						i = closeIdx + 1
					case len(mapped) > 0:
						out = append(out, '[')
						for k, num := range mapped {
							if k > 0 {
								out = append(out, ',', ' ')
							}
							out = strconv.AppendInt(out, int64(num), 10)
						}
						out = append(out, ']')
						i = closeIdx + 1
					default:
						out, i = cleanRemovedMarkerSpacing(out, answer, closeIdx+1)
					}
					continue
				}
			}
		}

		out = append(out, answer[i])
		i++
	}
	return string(out)
}

func matchCodeFenceOpen(s string, pos int) (byte, int, bool) {
	n := len(s)
	p := pos
	for spaces := 0; spaces < 3 && p < n && s[p] == ' '; spaces++ {
		p++
	}
	if p >= n || (s[p] != '`' && s[p] != '~') {
		return 0, 0, false
	}
	fenceByte := s[p]
	start := p
	for p < n && s[p] == fenceByte {
		p++
	}
	fenceLen := p - start
	if fenceLen < 3 {
		return 0, 0, false
	}
	// Backtick fence info strings cannot contain backticks (prevents matching
	// single-line triple-backtick inline code spans as fenced blocks).
	if fenceByte == '`' {
		for q := p; q < n && s[q] != '\n'; q++ {
			if s[q] == '`' {
				return 0, 0, false
			}
		}
	}
	return fenceByte, fenceLen, true
}

func matchCodeFenceClose(s string, pos int, fenceByte byte, fenceLen int) bool {
	n := len(s)
	p := pos
	for spaces := 0; spaces < 3 && p < n && s[p] == ' '; spaces++ {
		p++
	}
	start := p
	for p < n && s[p] == fenceByte {
		p++
	}
	if p-start < fenceLen {
		return false
	}
	for p < n && (s[p] == ' ' || s[p] == '\t' || s[p] == '\r') {
		p++
	}
	return p == n || s[p] == '\n'
}

func advancePastCodeFence(s string, pos int, fenceByte byte, fenceLen int) int {
	n := len(s)
	// Advance past opening fence line.
	p := pos
	for p < n && s[p] != '\n' {
		p++
	}
	if p < n {
		p++
	}
	for p < n {
		lineStart := p
		for p < n && s[p] != '\n' {
			p++
		}
		if p < n {
			p++
		}
		if matchCodeFenceClose(s, lineStart, fenceByte, fenceLen) {
			return p
		}
	}
	return n
}

func advancePastInlineCode(s string, pos int) int {
	n := len(s)
	tickEnd := pos
	for tickEnd < n && s[tickEnd] == '`' {
		tickEnd++
	}
	tickLen := tickEnd - pos
	p := tickEnd
	for p < n {
		if s[p] == '`' {
			closeStart := p
			for p < n && s[p] == '`' {
				p++
			}
			if p-closeStart == tickLen {
				return p
			}
			continue
		}
		p++
	}
	// Unclosed backtick run: consume just the opening run so following prose is scanned.
	return tickEnd
}

func findCitationBracketClose(s string, openIdx int) int {
	for i := openIdx + 1; i < len(s); i++ {
		switch s[i] {
		case ']':
			return i
		case '[', '\n', '\r':
			return -1
		}
	}
	return -1
}

// parseCitationIndices parses a comma-separated list of non-negative decimal
// integers inside [...] (e.g. "3", "1, 2", "1,2"). Non-numeric or malformed
// contents return ok=false so non-citation brackets remain untouched.
func parseCitationIndices(inner string) ([]int, bool) {
	if strings.TrimSpace(inner) == "" {
		return nil, false
	}
	parts := strings.Split(inner, ",")
	nums := make([]int, 0, len(parts))
	for _, part := range parts {
		tok := strings.Trim(part, " \t")
		if tok == "" {
			return nil, false
		}
		for i := 0; i < len(tok); i++ {
			if tok[i] < '0' || tok[i] > '9' {
				return nil, false
			}
		}
		val, err := strconv.Atoi(tok)
		if err != nil {
			// Overflowing integer is still a numeric marker, just out of range.
			val = -1
		}
		nums = append(nums, val)
	}
	return nums, true
}

func cleanRemovedMarkerSpacing(out []byte, answer string, nextPos int) ([]byte, int) {
	n := len(answer)
	outEndsWithSpace := len(out) > 0 && (out[len(out)-1] == ' ' || out[len(out)-1] == '\t')

	if outEndsWithSpace {
		if nextPos >= n || answer[nextPos] == '\n' || answer[nextPos] == '\r' || answer[nextPos] == ' ' || answer[nextPos] == '\t' {
			out = trimTrailingHorizontalSpaces(out)
		} else if r, _ := utf8.DecodeRuneInString(answer[nextPos:]); isCleanupPunctuation(r) {
			out = trimTrailingHorizontalSpaces(out)
		}
	} else if len(out) == 0 || out[len(out)-1] == '\n' {
		for nextPos < n && (answer[nextPos] == ' ' || answer[nextPos] == '\t') {
			nextPos++
		}
	}

	return out, nextPos
}

func trimTrailingHorizontalSpaces(b []byte) []byte {
	for len(b) > 0 && (b[len(b)-1] == ' ' || b[len(b)-1] == '\t') {
		b = b[:len(b)-1]
	}
	return b
}

func isCleanupPunctuation(r rune) bool {
	switch r {
	case '.', ',', '!', '?', ';', ':', ')',
		'。', '、', '！', '？', '」', '』', '）', '】', '》', '・', '：', '；':
		return true
	default:
		return false
	}
}
