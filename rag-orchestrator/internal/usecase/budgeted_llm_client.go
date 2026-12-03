package usecase

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"unicode/utf8"

	"rag-orchestrator/internal/domain"
)

const (
	// PromptBudgetSafetyMargin aliases domain.PromptBudgetSafetyMargin for
	// package-local callers and tests.
	PromptBudgetSafetyMargin = domain.PromptBudgetSafetyMargin

	// messageFramingTokens approximates per-message chat template overhead.
	messageFramingTokens = 12

	// toolResultMinTokens is the floor below which a tool result is not
	// truncated further; if the prompt still overflows, the entire older
	// assistant+tool group is dropped atomically instead.
	toolResultMinTokens = 256
)

// ErrPromptBudgetExceeded is returned when a prompt cannot fit within
// ContextWindow - numPredict - PromptBudgetSafetyMargin even after all
// droppable sections have been removed.
var ErrPromptBudgetExceeded = errors.New("prompt exceeds context window budget")

// PromptBudgetConfig configures the pre-send prompt budget guard.
type PromptBudgetConfig struct {
	ContextWindow     int
	DefaultNumPredict int
}

// BudgetedLLMClient wraps a domain.LLMClient and enforces a pre-send prompt
// token budget across all generation methods.
type BudgetedLLMClient struct {
	inner  domain.LLMClient
	cfg    PromptBudgetConfig
	logger *slog.Logger
}

// NewBudgetedLLMClient wraps inner with a pre-send prompt budget guard.
func NewBudgetedLLMClient(inner domain.LLMClient, cfg PromptBudgetConfig, logger *slog.Logger) *BudgetedLLMClient {
	if inner == nil {
		panic("budgeted_llm_client: inner LLM client must not be nil")
	}
	if logger == nil {
		logger = slog.Default()
	}
	return &BudgetedLLMClient{
		inner:  inner,
		cfg:    cfg,
		logger: logger,
	}
}

func (c *BudgetedLLMClient) Version() string {
	return c.inner.Version()
}

func (c *BudgetedLLMClient) Chat(ctx context.Context, messages []domain.Message, maxTokens int) (*domain.LLMResponse, error) {
	trimmed, err := c.enforceBudget(messages, nil, maxTokens)
	if err != nil {
		return nil, err
	}
	return c.inner.Chat(ctx, trimmed, maxTokens)
}

func (c *BudgetedLLMClient) ChatStream(ctx context.Context, messages []domain.Message, maxTokens int) (<-chan domain.LLMStreamChunk, <-chan error, error) {
	trimmed, err := c.enforceBudget(messages, nil, maxTokens)
	if err != nil {
		return nil, nil, err
	}
	return c.inner.ChatStream(ctx, trimmed, maxTokens)
}

func (c *BudgetedLLMClient) ChatWithTools(ctx context.Context, messages []domain.Message, tools []domain.ToolDefinition, maxTokens int) (*domain.LLMResponse, error) {
	toolCaller, ok := c.inner.(domain.ToolCallingLLMClient)
	if !ok {
		return nil, fmt.Errorf("budgeted_llm_client: inner client %T does not implement ToolCallingLLMClient", c.inner)
	}
	trimmed, err := c.enforceBudget(messages, tools, maxTokens)
	if err != nil {
		return nil, err
	}
	return toolCaller.ChatWithTools(ctx, trimmed, tools, maxTokens)
}

func (c *BudgetedLLMClient) Generate(ctx context.Context, prompt string, maxTokens int) (*domain.LLMResponse, error) {
	trimmed, err := c.enforceBudget([]domain.Message{{Role: "user", Content: prompt}}, nil, maxTokens)
	if err != nil {
		return nil, err
	}
	return c.inner.Generate(ctx, trimmed[0].Content, maxTokens)
}

func (c *BudgetedLLMClient) GenerateStream(ctx context.Context, prompt string, maxTokens int) (<-chan domain.LLMStreamChunk, <-chan error, error) {
	trimmed, err := c.enforceBudget([]domain.Message{{Role: "user", Content: prompt}}, nil, maxTokens)
	if err != nil {
		return nil, nil, err
	}
	return c.inner.GenerateStream(ctx, trimmed[0].Content, maxTokens)
}

type trimStats struct {
	historyDropped       int
	toolResultsTruncated int
	toolGroupsDropped    int
	supplementaryDropped int
	contextsDropped      int
}

func (c *BudgetedLLMClient) enforceBudget(
	messages []domain.Message,
	tools []domain.ToolDefinition,
	maxTokens int,
) ([]domain.Message, error) {
	numPredict := maxTokens
	if numPredict <= 0 {
		numPredict = c.cfg.DefaultNumPredict
	}
	budget := c.cfg.ContextWindow - numPredict - domain.PromptBudgetSafetyMargin
	if budget <= 0 {
		return nil, fmt.Errorf("%w: budget=%d context_window=%d num_predict=%d safety_margin=%d",
			ErrPromptBudgetExceeded, budget, c.cfg.ContextWindow, numPredict, domain.PromptBudgetSafetyMargin)
	}

	toolTokens := estimateToolDefinitionsTokens(tools)
	beforeTokens := estimateMessagesConservativeTokens(messages) + toolTokens
	if beforeTokens <= budget {
		return messages, nil
	}

	trimmed := cloneMessages(messages)
	var stats trimStats
	currentTokens := beforeTokens

	// 1. Drop oldest conversation history before the final user message.
	for currentTokens > budget {
		lastUserIdx := findLastUserIndex(trimmed)
		dropIdx := findFirstDroppableHistoryIndex(trimmed, lastUserIdx)
		if dropIdx < 0 {
			break
		}
		if trimmed[dropIdx].Role == "assistant" && len(trimmed[dropIdx].ToolCalls) > 0 {
			end := toolGroupEnd(trimmed, dropIdx, lastUserIdx)
			trimmed = append(trimmed[:dropIdx], trimmed[end:]...)
			stats.toolGroupsDropped++
		} else if trimmed[dropIdx].Role == "user" &&
			dropIdx+1 < lastUserIdx &&
			trimmed[dropIdx+1].Role == "assistant" &&
			len(trimmed[dropIdx+1].ToolCalls) == 0 {
			trimmed = append(trimmed[:dropIdx], trimmed[dropIdx+2:]...)
			stats.historyDropped += 2
		} else {
			trimmed = append(trimmed[:dropIdx], trimmed[dropIdx+1:]...)
			stats.historyDropped++
		}
		currentTokens = estimateMessagesConservativeTokens(trimmed) + toolTokens
	}

	// 2a. Truncate oversized tool results oldest first.
	for i := 0; i < len(trimmed) && currentTokens > budget; i++ {
		if trimmed[i].Role != "tool" {
			continue
		}
		curContentTokens := estimateConservativeTokens(trimmed[i].Content)
		if curContentTokens <= toolResultMinTokens {
			continue
		}
		target := curContentTokens - (currentTokens - budget)
		if target < toolResultMinTokens {
			target = toolResultMinTokens
		}
		if truncated, ok := truncateToConservativeTokens(trimmed[i].Content, target); ok {
			trimmed[i].Content = truncated
			stats.toolResultsTruncated++
			currentTokens = estimateMessagesConservativeTokens(trimmed) + toolTokens
		}
	}

	// 2b. Drop oldest tool-call groups atomically so no tool result is orphaned.
	for currentTokens > budget {
		groupStart := findFirstToolGroupIndex(trimmed)
		if groupStart < 0 {
			break
		}
		end := toolGroupEnd(trimmed, groupStart, len(trimmed))
		trimmed = append(trimmed[:groupStart], trimmed[end:]...)
		stats.toolGroupsDropped++
		currentTokens = estimateMessagesConservativeTokens(trimmed) + toolTokens
	}

	// 3. Drop <supplementary> blocks from the end of the final user message.
	if lastUserIdx := findLastUserIndex(trimmed); lastUserIdx >= 0 {
		for currentTokens > budget {
			next, ok := dropLastTaggedBlock(trimmed[lastUserIdx].Content, "supplementary")
			if !ok {
				break
			}
			trimmed[lastUserIdx].Content = next
			stats.supplementaryDropped++
			currentTokens = estimateMessagesConservativeTokens(trimmed) + toolTokens
		}
		if stats.supplementaryDropped > 0 && !hasTaggedBlockBeforeQuery(trimmed[lastUserIdx].Content, "supplementary") {
			if cleaned, ok := stripEmptySupplementaryHeading(trimmed[lastUserIdx].Content); ok {
				trimmed[lastUserIdx].Content = cleaned
				currentTokens = estimateMessagesConservativeTokens(trimmed) + toolTokens
			}
		}

		// 4. Drop <context> blocks from the end, preserving original index attributes.
		for currentTokens > budget {
			next, ok := dropLastTaggedBlock(trimmed[lastUserIdx].Content, "context")
			if !ok {
				break
			}
			trimmed[lastUserIdx].Content = next
			stats.contextsDropped++
			currentTokens = estimateMessagesConservativeTokens(trimmed) + toolTokens
		}
	}

	if currentTokens > budget {
		return nil, fmt.Errorf("%w: irreducible_tokens=%d budget=%d context_window=%d num_predict=%d",
			ErrPromptBudgetExceeded, currentTokens, budget, c.cfg.ContextWindow, numPredict)
	}

	c.logger.Warn("prompt_budget_trimmed",
		slog.Int("before_tokens", beforeTokens),
		slog.Int("after_tokens", currentTokens),
		slog.Int("budget_tokens", budget),
		slog.Int("num_predict", numPredict),
		slog.Int("context_window", c.cfg.ContextWindow),
		slog.Int("safety_margin", domain.PromptBudgetSafetyMargin),
		slog.Int("history_dropped", stats.historyDropped),
		slog.Int("tool_results_truncated", stats.toolResultsTruncated),
		slog.Int("tool_groups_dropped", stats.toolGroupsDropped),
		slog.Int("supplementary_dropped", stats.supplementaryDropped),
		slog.Int("contexts_dropped", stats.contextsDropped),
	)

	return trimmed, nil
}

// estimateConservativeTokens computes a non-underestimating token count:
// digits = 1.0, ASCII punctuation/markup = 0.5, ASCII letters/whitespace = 0.25,
// non-ASCII = 0.75 (quarter-tokens rounded up), floored at estimateTokens.
func estimateConservativeTokens(text string) int {
	var quarters, wide, narrow int
	for _, r := range text {
		q, isWide := runeConservativeCost(r)
		quarters += q
		if isWide {
			wide++
		} else {
			narrow++
		}
	}
	conservative := (quarters + 3) / 4
	base := (wide*20+32)/33 + (narrow*2+10)/11
	if base > conservative {
		return base
	}
	return conservative
}

func runeConservativeCost(r rune) (quarters int, isWide bool) {
	if r >= utf8.RuneSelf {
		return 3, true
	}
	switch {
	case r >= '0' && r <= '9':
		return 4, false
	case (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || r == ' ' || r == '\t' || r == '\n' || r == '\r':
		return 1, false
	default:
		return 2, false
	}
}

func estimateMessageConservativeTokens(msg domain.Message) int {
	tokens := messageFramingTokens + estimateConservativeTokens(msg.Content)
	if msg.Name != "" {
		tokens += estimateConservativeTokens(msg.Name)
	}
	if msg.ToolCallID != "" {
		tokens += estimateConservativeTokens(msg.ToolCallID)
	}
	if len(msg.ToolCalls) > 0 {
		if raw, err := json.Marshal(msg.ToolCalls); err == nil {
			tokens += estimateConservativeTokens(string(raw))
		}
	}
	return tokens
}

func estimateMessagesConservativeTokens(messages []domain.Message) int {
	total := 0
	for _, m := range messages {
		total += estimateMessageConservativeTokens(m)
	}
	return total
}

func estimateToolDefinitionsTokens(tools []domain.ToolDefinition) int {
	if len(tools) == 0 {
		return 0
	}
	raw, err := json.Marshal(tools)
	if err != nil {
		return 0
	}
	return estimateConservativeTokens(string(raw))
}

func cloneMessages(msgs []domain.Message) []domain.Message {
	out := make([]domain.Message, len(msgs))
	for i, m := range msgs {
		out[i] = m
		if len(m.ToolCalls) > 0 {
			out[i].ToolCalls = append([]domain.ToolCall(nil), m.ToolCalls...)
		}
	}
	return out
}

func findLastUserIndex(msgs []domain.Message) int {
	for i := len(msgs) - 1; i >= 0; i-- {
		if msgs[i].Role == "user" {
			return i
		}
	}
	return -1
}

func findFirstDroppableHistoryIndex(msgs []domain.Message, lastUserIdx int) int {
	if lastUserIdx <= 0 {
		return -1
	}
	for i := 0; i < lastUserIdx; i++ {
		if msgs[i].Role != "system" {
			return i
		}
	}
	return -1
}

func findFirstToolGroupIndex(msgs []domain.Message) int {
	for i := range msgs {
		if msgs[i].Role == "assistant" && len(msgs[i].ToolCalls) > 0 {
			return i
		}
	}
	return -1
}

func toolGroupEnd(msgs []domain.Message, start, limit int) int {
	end := start + 1
	for end < limit && msgs[end].Role == "tool" {
		end++
	}
	return end
}

func truncateToConservativeTokens(s string, targetTokens int) (string, bool) {
	if targetTokens <= 0 || len(s) == 0 {
		return s, false
	}
	if estimateConservativeTokens(s) <= targetTokens {
		return s, false
	}

	const ellipsis = "..."
	const ellipsisQuarters = 6 // 3 ASCII punctuation runes
	const ellipsisNarrow = 3

	var quarters, wide, narrow int
	cutByteIdx := 0
	for i, r := range s {
		q, isWide := runeConservativeCost(r)
		nextQ := quarters + q
		nextW := wide
		nextN := narrow
		if isWide {
			nextW++
		} else {
			nextN++
		}
		candCons := (nextQ + ellipsisQuarters + 3) / 4
		candBase := (nextW*20+32)/33 + ((nextN+ellipsisNarrow)*2+10)/11
		if max(candCons, candBase) > targetTokens {
			break
		}
		quarters, wide, narrow = nextQ, nextW, nextN
		cutByteIdx = i + utf8.RuneLen(r)
	}
	if cutByteIdx == 0 {
		_, size := utf8.DecodeRuneInString(s)
		cutByteIdx = size
	}
	if cutByteIdx >= len(s) {
		return s, false
	}
	return s[:cutByteIdx] + ellipsis, true
}

func querySectionStart(content string) int {
	best := len(content)
	for _, marker := range []string{"\n### Query\n", "\n### クエリ\n"} {
		if idx := strings.LastIndex(content, marker); idx >= 0 && idx < best {
			best = idx
		}
	}
	for _, prefix := range []string{"### Query\n", "### クエリ\n"} {
		if strings.HasPrefix(content, prefix) {
			return 0
		}
	}
	return best
}

func dropLastTaggedBlock(content, tag string) (string, bool) {
	searchEnd := querySectionStart(content)
	prefix := content[:searchEnd]
	closeTag := "</" + tag + ">"
	closeIdx := strings.LastIndex(prefix, closeTag)
	if closeIdx < 0 {
		return content, false
	}

	openPrefix := "<" + tag
	openIdx := -1
	for cursor := closeIdx; ; {
		idx := strings.LastIndex(prefix[:cursor], openPrefix)
		if idx < 0 {
			break
		}
		after := idx + len(openPrefix)
		if after < closeIdx && (prefix[after] == ' ' || prefix[after] == '>') {
			openIdx = idx
			break
		}
		cursor = idx
	}
	if openIdx < 0 {
		return content, false
	}

	blockEnd := closeIdx + len(closeTag)
	for newlines := 0; newlines < 2 && blockEnd < searchEnd && content[blockEnd] == '\n'; newlines++ {
		blockEnd++
	}
	return content[:openIdx] + content[blockEnd:], true
}

func hasTaggedBlockBeforeQuery(content, tag string) bool {
	prefix := content[:querySectionStart(content)]
	return strings.Contains(prefix, "</"+tag+">")
}

func stripEmptySupplementaryHeading(content string) (string, bool) {
	searchEnd := querySectionStart(content)
	prefix := content[:searchEnd]
	idx := strings.Index(prefix, "### 補足情報")
	if idx < 0 {
		return content, false
	}
	end := idx
	for end < searchEnd && content[end] != '\n' {
		end++
	}
	for end < searchEnd && content[end] == '\n' {
		end++
	}
	return content[:idx] + content[end:], true
}
