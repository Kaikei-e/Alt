package usecase

import (
	"context"
	"fmt"
	"log/slog"
	"math"
	"rag-orchestrator/internal/domain"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const testBudgetSafetyMargin = 1024

// Compile-time assertions that BudgetedLLMClient implements both LLM ports.
var (
	_ domain.LLMClient            = (*BudgetedLLMClient)(nil)
	_ domain.ToolCallingLLMClient = (*BudgetedLLMClient)(nil)
)

type recordingBudgetInnerClient struct {
	mu                 sync.Mutex
	chatCalls          int
	chatStreamCalls    int
	chatWithToolsCalls int
	generateCalls      int
	generateStreamCall int

	lastMessages  []domain.Message
	lastTools     []domain.ToolDefinition
	lastPrompt    string
	lastMaxTokens int

	response *domain.LLMResponse
	err      error
	version  string
}

func newRecordingBudgetInnerClient() *recordingBudgetInnerClient {
	return &recordingBudgetInnerClient{
		response: &domain.LLMResponse{Text: "ok", Done: true},
		version:  "inner-v1",
	}
}

func (c *recordingBudgetInnerClient) totalCalls() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.chatCalls + c.chatStreamCalls + c.chatWithToolsCalls + c.generateCalls + c.generateStreamCall
}

func (c *recordingBudgetInnerClient) Generate(_ context.Context, prompt string, maxTokens int) (*domain.LLMResponse, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.generateCalls++
	c.lastPrompt = prompt
	c.lastMaxTokens = maxTokens
	return c.response, c.err
}

func (c *recordingBudgetInnerClient) GenerateStream(_ context.Context, prompt string, maxTokens int) (<-chan domain.LLMStreamChunk, <-chan error, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.generateStreamCall++
	c.lastPrompt = prompt
	c.lastMaxTokens = maxTokens
	if c.err != nil {
		return nil, nil, c.err
	}
	ch := make(chan domain.LLMStreamChunk, 1)
	errCh := make(chan error)
	ch <- domain.LLMStreamChunk{Response: "ok", Done: true}
	close(ch)
	close(errCh)
	return ch, errCh, nil
}

func (c *recordingBudgetInnerClient) Chat(_ context.Context, messages []domain.Message, maxTokens int) (*domain.LLMResponse, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.chatCalls++
	c.lastMessages = cloneMessagesForTest(messages)
	c.lastMaxTokens = maxTokens
	return c.response, c.err
}

func (c *recordingBudgetInnerClient) ChatStream(_ context.Context, messages []domain.Message, maxTokens int) (<-chan domain.LLMStreamChunk, <-chan error, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.chatStreamCalls++
	c.lastMessages = cloneMessagesForTest(messages)
	c.lastMaxTokens = maxTokens
	if c.err != nil {
		return nil, nil, c.err
	}
	ch := make(chan domain.LLMStreamChunk, 1)
	errCh := make(chan error)
	ch <- domain.LLMStreamChunk{Response: "ok", Done: true}
	close(ch)
	close(errCh)
	return ch, errCh, nil
}

func (c *recordingBudgetInnerClient) ChatWithTools(_ context.Context, messages []domain.Message, tools []domain.ToolDefinition, maxTokens int) (*domain.LLMResponse, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.chatWithToolsCalls++
	c.lastMessages = cloneMessagesForTest(messages)
	c.lastTools = append([]domain.ToolDefinition(nil), tools...)
	c.lastMaxTokens = maxTokens
	return c.response, c.err
}

func (c *recordingBudgetInnerClient) Version() string {
	return c.version
}

func cloneMessagesForTest(msgs []domain.Message) []domain.Message {
	out := make([]domain.Message, len(msgs))
	for i, m := range msgs {
		out[i] = m
		if m.ToolCalls != nil {
			out[i].ToolCalls = append([]domain.ToolCall(nil), m.ToolCalls...)
		}
	}
	return out
}

type capturedBudgetLogEntry struct {
	level   slog.Level
	message string
	attrs   map[string]any
}

type budgetLogCaptureHandler struct {
	mu      sync.Mutex
	entries []capturedBudgetLogEntry
}

func (h *budgetLogCaptureHandler) Enabled(_ context.Context, _ slog.Level) bool { return true }

func (h *budgetLogCaptureHandler) Handle(_ context.Context, r slog.Record) error {
	attrs := make(map[string]any)
	r.Attrs(func(a slog.Attr) bool {
		flattenAttrForTest("", a, attrs)
		return true
	})
	h.mu.Lock()
	defer h.mu.Unlock()
	h.entries = append(h.entries, capturedBudgetLogEntry{
		level:   r.Level,
		message: r.Message,
		attrs:   attrs,
	})
	return nil
}

func flattenAttrForTest(prefix string, a slog.Attr, dst map[string]any) {
	key := a.Key
	if prefix != "" {
		key = prefix + "." + key
	}
	v := a.Value.Resolve()
	if v.Kind() == slog.KindGroup {
		for _, sub := range v.Group() {
			flattenAttrForTest(key, sub, dst)
		}
		return
	}
	dst[key] = v.Any()
}

func (h *budgetLogCaptureHandler) WithAttrs(_ []slog.Attr) slog.Handler { return h }
func (h *budgetLogCaptureHandler) WithGroup(_ string) slog.Handler      { return h }

func (h *budgetLogCaptureHandler) warns() []capturedBudgetLogEntry {
	h.mu.Lock()
	defer h.mu.Unlock()
	var out []capturedBudgetLogEntry
	for _, e := range h.entries {
		if e.level == slog.LevelWarn {
			out = append(out, e)
		}
	}
	return out
}

func attrInt64ForTest(t *testing.T, attrs map[string]any, key string) int64 {
	t.Helper()
	raw, ok := attrs[key]
	require.True(t, ok, "expected log attribute %q in %v", key, attrs)
	switch v := raw.(type) {
	case int64:
		return v
	case int:
		return int64(v)
	case uint64:
		if v <= math.MaxInt64 {
			return int64(v)
		}
		require.Failf(t, "integer overflow", "key %q value %d exceeds math.MaxInt64", key, v)
		return 0
	default:
		require.Failf(t, "unexpected attr type", "key %q has type %T (%v), want integer", key, raw, raw)
		return 0
	}
}

func assertTrimWarnLogged(
	t *testing.T,
	logHandler *budgetLogCaptureHandler,
	wantContextWindow int,
	wantNumPredict int,
	wantKindSubstrings ...string,
) capturedBudgetLogEntry {
	t.Helper()
	warns := logHandler.warns()
	require.Len(t, warns, 1, "expected exactly one WARN log per trimming operation")

	entry := warns[0]
	assert.Equal(t, "prompt_budget_trimmed", entry.message)

	wantBudget := int64(wantContextWindow - wantNumPredict - testBudgetSafetyMargin)
	beforeTokens := attrInt64ForTest(t, entry.attrs, "before_tokens")
	afterTokens := attrInt64ForTest(t, entry.attrs, "after_tokens")
	budgetTokens := attrInt64ForTest(t, entry.attrs, "budget_tokens")
	numPredict := attrInt64ForTest(t, entry.attrs, "num_predict")
	contextWindow := attrInt64ForTest(t, entry.attrs, "context_window")

	assert.Equal(t, int64(wantContextWindow), contextWindow)
	assert.Equal(t, int64(wantNumPredict), numPredict)
	assert.Equal(t, wantBudget, budgetTokens)
	assert.Greater(t, beforeTokens, budgetTokens, "before_tokens must exceed budget_tokens when trimming fires")
	assert.LessOrEqual(t, afterTokens, budgetTokens, "after_tokens must fit within budget_tokens")
	assert.Less(t, afterTokens, beforeTokens, "trimming must reduce token count")

	for _, kind := range wantKindSubstrings {
		foundPositive := false
		for k, v := range entry.attrs {
			if k == "before_tokens" || k == "after_tokens" || k == "budget_tokens" || k == "num_predict" || k == "context_window" {
				continue
			}
			if !strings.Contains(strings.ToLower(k), strings.ToLower(kind)) {
				continue
			}
			switch n := v.(type) {
			case int64:
				if n > 0 {
					foundPositive = true
				}
			case int:
				if n > 0 {
					foundPositive = true
				}
			}
		}
		assert.True(t, foundPositive, "expected a positive integer trim-count attribute matching %q in %v", kind, entry.attrs)
	}

	return entry
}

func assertNoOrphanedToolMessages(t *testing.T, msgs []domain.Message) {
	t.Helper()
	inToolGroup := false
	for i, m := range msgs {
		switch m.Role {
		case "assistant":
			inToolGroup = len(m.ToolCalls) > 0
		case "tool":
			assert.True(t, inToolGroup, "orphaned tool message at index %d without preceding assistant tool_calls: %+v", i, m)
		default:
			inToolGroup = false
		}
	}
}

func TestBudgetedLLMClient_UnderBudget_PassesThroughUnchangedAcrossAllMethods(t *testing.T) {
	inner := newRecordingBudgetInnerClient()
	logHandler := &budgetLogCaptureHandler{}
	client := NewBudgetedLLMClient(inner, PromptBudgetConfig{
		ContextWindow:     12288,
		DefaultNumPredict: 3072,
	}, slog.New(logHandler))

	ctx := context.Background()
	msgs := []domain.Message{
		{Role: "system", Content: "You are a research analyst."},
		{Role: "user", Content: "What is the key conclusion?"},
	}
	tools := []domain.ToolDefinition{
		{
			Type: "function",
			Function: domain.ToolDescriptorFn{
				Name:        "search_articles",
				Description: "Search indexed articles.",
				Parameters:  map[string]any{"type": "object"},
			},
		},
	}

	assert.Equal(t, "inner-v1", client.Version())

	resp, err := client.Chat(ctx, msgs, 1024)
	require.NoError(t, err)
	assert.Equal(t, "ok", resp.Text)
	assert.Equal(t, msgs, inner.lastMessages)
	assert.Equal(t, 1024, inner.lastMaxTokens)

	ch, errCh, err := client.ChatStream(ctx, msgs, 1024)
	require.NoError(t, err)
	require.NotNil(t, ch)
	require.NotNil(t, errCh)
	assert.Equal(t, msgs, inner.lastMessages)

	resp, err = client.ChatWithTools(ctx, msgs, tools, 512)
	require.NoError(t, err)
	assert.Equal(t, "ok", resp.Text)
	assert.Equal(t, msgs, inner.lastMessages)
	assert.Equal(t, tools, inner.lastTools)
	assert.Equal(t, 512, inner.lastMaxTokens)

	prompt := "Summarize the main finding in one paragraph."
	resp, err = client.Generate(ctx, prompt, 512)
	require.NoError(t, err)
	assert.Equal(t, "ok", resp.Text)
	assert.Equal(t, prompt, inner.lastPrompt)

	ch, errCh, err = client.GenerateStream(ctx, prompt, 512)
	require.NoError(t, err)
	require.NotNil(t, ch)
	require.NotNil(t, errCh)
	assert.Equal(t, prompt, inner.lastPrompt)

	assert.Equal(t, 5, inner.totalCalls())
	assert.Empty(t, logHandler.warns(), "under-budget calls must not emit WARN logs")
}

func TestBudgetedLLMClient_BudgetCalculation_MaxTokensAndDefaultNumPredict(t *testing.T) {
	ctx := context.Background()

	// Single user message with 200 digits: 200 tokens + 12 framing = 212 tokens.
	const msgTokens = 212
	msgs := []domain.Message{
		{Role: "user", Content: strings.Repeat("9", 200)},
	}

	t.Run("explicit_maxTokens_uses_ContextWindow_minus_maxTokens_minus_1024", func(t *testing.T) {
		const maxTokens = 3072
		exactCtx := maxTokens + testBudgetSafetyMargin + msgTokens

		inner := newRecordingBudgetInnerClient()
		client := NewBudgetedLLMClient(inner, PromptBudgetConfig{
			ContextWindow:     exactCtx,
			DefaultNumPredict: 512,
		}, slog.New(slog.DiscardHandler))

		_, err := client.Chat(ctx, msgs, maxTokens)
		require.NoError(t, err, "exact fit (tokens == budget) must pass")
		assert.Equal(t, 1, inner.chatCalls)

		tightInner := newRecordingBudgetInnerClient()
		tightClient := NewBudgetedLLMClient(tightInner, PromptBudgetConfig{
			ContextWindow:     exactCtx - 1,
			DefaultNumPredict: 512,
		}, slog.New(slog.DiscardHandler))

		_, err = tightClient.Chat(ctx, msgs, maxTokens)
		require.ErrorIs(t, err, ErrPromptBudgetExceeded, "exceeding budget by 1 token must fail")
		assert.Zero(t, tightInner.chatCalls)
	})

	t.Run("non_positive_maxTokens_falls_back_to_DefaultNumPredict", func(t *testing.T) {
		const defaultPredict = 2048
		exactCtx := defaultPredict + testBudgetSafetyMargin + msgTokens

		for _, maxTokens := range []int{0, -1} {
			inner := newRecordingBudgetInnerClient()
			client := NewBudgetedLLMClient(inner, PromptBudgetConfig{
				ContextWindow:     exactCtx,
				DefaultNumPredict: defaultPredict,
			}, slog.New(slog.DiscardHandler))

			_, err := client.Chat(ctx, msgs, maxTokens)
			require.NoError(t, err, "maxTokens=%d should fall back to DefaultNumPredict", maxTokens)
			assert.Equal(t, 1, inner.chatCalls)

			tightInner := newRecordingBudgetInnerClient()
			tightClient := NewBudgetedLLMClient(tightInner, PromptBudgetConfig{
				ContextWindow:     exactCtx - 1,
				DefaultNumPredict: defaultPredict,
			}, slog.New(slog.DiscardHandler))

			_, err = tightClient.Chat(ctx, msgs, maxTokens)
			require.ErrorIs(t, err, ErrPromptBudgetExceeded)
			assert.Zero(t, tightInner.chatCalls)
		}
	})

	t.Run("default_num_predict_is_reported_in_warn_when_maxTokens_is_zero", func(t *testing.T) {
		const (
			ctxWindow      = 4096
			defaultPredict = 2048
		)
		// Budget = 4096 - 2048 - 1024 = 1024.
		inner := newRecordingBudgetInnerClient()
		logHandler := &budgetLogCaptureHandler{}
		client := NewBudgetedLLMClient(inner, PromptBudgetConfig{
			ContextWindow:     ctxWindow,
			DefaultNumPredict: defaultPredict,
		}, slog.New(logHandler))

		overMsgs := []domain.Message{
			{Role: "system", Content: "System instruction."},
			{Role: "user", Content: strings.Repeat("あ", 1600)},
			{Role: "assistant", Content: "Previous answer."},
			{Role: "user", Content: "Follow-up question."},
		}

		_, err := client.Chat(ctx, overMsgs, 0)
		require.NoError(t, err)
		assertTrimWarnLogged(t, logHandler, ctxWindow, defaultPredict, "history")
	})
}

func TestBudgetedLLMClient_ConservativeEstimator_CharacterClassesAndFraming(t *testing.T) {
	ctx := context.Background()
	const (
		maxTokens   = 100
		framingCost = 12
	)

	cases := []struct {
		name           string
		messages       []domain.Message
		expectedTokens int
	}{
		{
			name:           "single_empty_message_framing_only",
			messages:       []domain.Message{{Role: "user", Content: ""}},
			expectedTokens: framingCost,
		},
		{
			name: "two_empty_messages_double_framing",
			messages: []domain.Message{
				{Role: "system", Content: ""},
				{Role: "user", Content: ""},
			},
			expectedTokens: 2 * framingCost,
		},
		{
			name:           "digits_1_token_per_rune",
			messages:       []domain.Message{{Role: "user", Content: strings.Repeat("7", 200)}},
			expectedTokens: 200 + framingCost,
		},
		{
			name:           "ascii_punctuation_markup_0_5_per_rune_rounded_up",
			messages:       []domain.Message{{Role: "user", Content: strings.Repeat("<>", 50) + "<"}},
			expectedTokens: 51 + framingCost,
		},
		{
			name:           "ascii_letters_and_space_0_25_per_rune_rounded_up",
			messages:       []domain.Message{{Role: "user", Content: strings.Repeat("abcd ", 40) + "a"}},
			expectedTokens: 51 + framingCost,
		},
		{
			name:           "non_ascii_0_75_per_rune_rounded_up",
			messages:       []domain.Message{{Role: "user", Content: strings.Repeat("あ", 101)}},
			expectedTokens: 76 + framingCost,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			exactCtx := maxTokens + testBudgetSafetyMargin + tc.expectedTokens

			passInner := newRecordingBudgetInnerClient()
			passClient := NewBudgetedLLMClient(passInner, PromptBudgetConfig{
				ContextWindow:     exactCtx,
				DefaultNumPredict: maxTokens,
			}, slog.New(slog.DiscardHandler))
			_, err := passClient.Chat(ctx, tc.messages, maxTokens)
			require.NoError(t, err, "exact token count %d should fit", tc.expectedTokens)
			assert.Equal(t, 1, passInner.chatCalls)

			failInner := newRecordingBudgetInnerClient()
			failClient := NewBudgetedLLMClient(failInner, PromptBudgetConfig{
				ContextWindow:     exactCtx - 1,
				DefaultNumPredict: maxTokens,
			}, slog.New(slog.DiscardHandler))
			_, err = failClient.Chat(ctx, tc.messages, maxTokens)
			require.ErrorIs(t, err, ErrPromptBudgetExceeded, "token count %d should exceed budget %d", tc.expectedTokens, tc.expectedTokens-1)
			assert.Zero(t, failInner.chatCalls)
		})
	}

	t.Run("never_less_than_estimateTokens_and_higher_for_digits_and_xml", func(t *testing.T) {
		samples := []struct {
			name           string
			text           string
			strictlyHigher bool
		}{
			{
				name: "english_prose",
				text: "The central bank maintained benchmark interest rates while signaling a measured review of inflation expectations.",
			},
			{
				name: "japanese_prose",
				text: "政府は新たなエネルギー基本計画を公表し、再生可能エネルギーの導入目標と送電網の増強方針を明確に示した。",
			},
			{
				name: "mixed_japanese_english",
				text: "Kubernetes 1.32 のリリースでは Sidecar Container の安定化と OpenTelemetry 連携の改善が進められた。",
			},
			{
				name:           "digit_heavy",
				text:           "2026-04-01T09:15:32Z 9876543210 1234567890 20260401001 404 503 12288 3072 4096 1024",
				strictlyHigher: true,
			},
			{
				name:           "xml_heavy",
				text:           `<context index="1" title="Report &amp; Summary" published="2026-04-01T09:00:00Z"><item key="a/b">v</item></context>`,
				strictlyHigher: true,
			},
			{
				name:           "json_and_url",
				text:           `{"url":"https://example.com/articles/2026/04/01?id=48291&lang=ja","scores":[0.912,0.874,0.631]}`,
				strictlyHigher: true,
			},
		}

		// Force a trim of a large history pair so surviving messages are exactly
		// [system(""), user(sample)], letting after_tokens - 24 report the exact
		// conservative token count of sample.
		const (
			ctxWindow = 4096
			predict   = 512
		)
		hugeHistory := strings.Repeat("あ", 4500)

		for _, s := range samples {
			t.Run(s.name, func(t *testing.T) {
				inner := newRecordingBudgetInnerClient()
				logHandler := &budgetLogCaptureHandler{}
				client := NewBudgetedLLMClient(inner, PromptBudgetConfig{
					ContextWindow:     ctxWindow,
					DefaultNumPredict: predict,
				}, slog.New(logHandler))

				msgs := []domain.Message{
					{Role: "system", Content: ""},
					{Role: "user", Content: "earlier turn"},
					{Role: "assistant", Content: hugeHistory},
					{Role: "user", Content: s.text},
				}

				_, err := client.Chat(ctx, msgs, predict)
				require.NoError(t, err)
				require.Len(t, inner.lastMessages, 2, "history must be trimmed leaving [system, user]")

				entry := assertTrimWarnLogged(t, logHandler, ctxWindow, predict, "history")
				afterTokens := int(attrInt64ForTest(t, entry.attrs, "after_tokens"))
				conservativeTextTokens := afterTokens - 2*framingCost
				baseEstimate := estimateTokens(s.text)

				assert.GreaterOrEqual(t, conservativeTextTokens, baseEstimate,
					"conservative estimator must never return less than estimateTokens for %s", s.name)
				if s.strictlyHigher {
					assert.Greater(t, conservativeTextTokens, baseEstimate,
						"conservative estimator must exceed estimateTokens for %s", s.name)
				}
			})
		}
	})
}

func TestBudgetedLLMClient_ChatWithTools_CountsSerializedToolDefinitions(t *testing.T) {
	ctx := context.Background()
	msgs := []domain.Message{
		{Role: "system", Content: "You are an agent."},
		{Role: "user", Content: "Find recent articles on semiconductor tariffs."},
	}

	largeDesc := strings.Repeat("Detailed tool schema guidance for structured query execution. ", 30)
	tools := []domain.ToolDefinition{
		{
			Type: "function",
			Function: domain.ToolDescriptorFn{
				Name:        "search_articles",
				Description: largeDesc,
				Parameters: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"query":     map[string]any{"type": "string", "description": largeDesc},
						"date_from": map[string]any{"type": "string", "description": "ISO-8601 start timestamp"},
						"date_to":   map[string]any{"type": "string", "description": "ISO-8601 end timestamp"},
					},
					"required": []string{"query"},
				},
			},
		},
	}

	// Budget of 250 tokens easily fits msgs (~50 tokens) alone, but cannot fit
	// msgs + serialized tool definitions (~1100+ tokens).
	const (
		maxTokens = 256
		tightCtx  = maxTokens + testBudgetSafetyMargin + 250
	)

	plainInner := newRecordingBudgetInnerClient()
	plainClient := NewBudgetedLLMClient(plainInner, PromptBudgetConfig{
		ContextWindow:     tightCtx,
		DefaultNumPredict: maxTokens,
	}, slog.New(slog.DiscardHandler))
	_, err := plainClient.Chat(ctx, msgs, maxTokens)
	require.NoError(t, err, "messages alone must fit within 250-token budget")
	assert.Equal(t, 1, plainInner.chatCalls)

	toolInner := newRecordingBudgetInnerClient()
	toolClient := NewBudgetedLLMClient(toolInner, PromptBudgetConfig{
		ContextWindow:     tightCtx,
		DefaultNumPredict: maxTokens,
	}, slog.New(slog.DiscardHandler))
	_, err = toolClient.ChatWithTools(ctx, msgs, tools, maxTokens)
	require.ErrorIs(t, err, ErrPromptBudgetExceeded, "serialized tool definitions must count toward budget")
	assert.Zero(t, toolInner.chatWithToolsCalls, "inner must not be called when tools + irreducible messages exceed budget")

	wideInner := newRecordingBudgetInnerClient()
	wideClient := NewBudgetedLLMClient(wideInner, PromptBudgetConfig{
		ContextWindow:     8192,
		DefaultNumPredict: maxTokens,
	}, slog.New(slog.DiscardHandler))
	_, err = wideClient.ChatWithTools(ctx, msgs, tools, maxTokens)
	require.NoError(t, err)
	assert.Equal(t, tools, wideInner.lastTools, "tool definitions must never be dropped")
}

func TestBudgetedLLMClient_TrimOrder_DropsOldestHistoryFirst(t *testing.T) {
	ctx := context.Background()
	inner := newRecordingBudgetInnerClient()
	logHandler := &budgetLogCaptureHandler{}

	const (
		ctxWindow = 4096
		maxTokens = 1024
	)
	// Budget = 4096 - 1024 - 1024 = 2048 tokens.
	client := NewBudgetedLLMClient(inner, PromptBudgetConfig{
		ContextWindow:     ctxWindow,
		DefaultNumPredict: maxTokens,
	}, slog.New(logHandler))

	sysMsg := domain.Message{Role: "system", Content: "Always answer in Japanese with citations."}
	turn1User := domain.Message{Role: "user", Content: "TURN1_USER " + strings.Repeat("あ", 1100)}
	turn1Asst := domain.Message{Role: "assistant", Content: "TURN1_ASST " + strings.Repeat("い", 1100)}
	turn2User := domain.Message{Role: "user", Content: "TURN2_USER " + strings.Repeat("う", 400)}
	turn2Asst := domain.Message{Role: "assistant", Content: "TURN2_ASST " + strings.Repeat("え", 400)}
	finalUser := domain.Message{
		Role: "user",
		Content: "### 補足情報\n<supplementary index=\"1\">\nSupplement A\n</supplementary>\n\n" +
			"### Context\n<context index=\"1\" title=\"Article 1\">\nContext body 1.\n</context>\n\n" +
			"### Query\nWhat changed in Q2?\n(Language: ja)",
	}

	orig := []domain.Message{sysMsg, turn1User, turn1Asst, turn2User, turn2Asst, finalUser}
	origSnapshot := cloneMessagesForTest(orig)

	_, err := client.Chat(ctx, orig, maxTokens)
	require.NoError(t, err)
	require.Equal(t, 1, inner.chatCalls)

	assert.Equal(t, origSnapshot, orig, "caller message slice must not be mutated")

	sent := inner.lastMessages
	require.GreaterOrEqual(t, len(sent), 2)
	assert.Equal(t, sysMsg, sent[0], "system message must remain intact")
	assert.Equal(t, finalUser, sent[len(sent)-1], "final user message with supplementary and context must remain intact when history drop suffices")

	joined := joinMessageContentsForTest(sent)
	assert.NotContains(t, joined, "TURN1_USER", "oldest history turn must be dropped first")
	assert.NotContains(t, joined, "TURN1_ASST", "oldest history assistant reply must be dropped")
	assert.Contains(t, joined, "TURN2_USER", "newer history turn must survive when budget is satisfied")
	assert.Contains(t, joined, "TURN2_ASST", "newer history assistant reply must survive")
	assert.Contains(t, joined, "Supplement A")
	assert.Contains(t, joined, "Context body 1.")
	assert.Contains(t, joined, "What changed in Q2?")

	assertTrimWarnLogged(t, logHandler, ctxWindow, maxTokens, "history")
}

func TestBudgetedLLMClient_ChatWithTools_TruncatesOversizedToolResultsOldestFirst(t *testing.T) {
	ctx := context.Background()
	inner := newRecordingBudgetInnerClient()
	logHandler := &budgetLogCaptureHandler{}

	const (
		ctxWindow = 4096
		maxTokens = 512
	)
	// Budget = 4096 - 512 - 1024 = 2560 tokens.
	client := NewBudgetedLLMClient(inner, PromptBudgetConfig{
		ContextWindow:     ctxWindow,
		DefaultNumPredict: maxTokens,
	}, slog.New(logHandler))

	tools := []domain.ToolDefinition{
		{
			Type: "function",
			Function: domain.ToolDescriptorFn{
				Name:        "tag_search",
				Description: "Search articles by tag.",
			},
		},
	}

	hugeTool1 := "TOOL1_HEAD " + strings.Repeat("あ", 3000) + " TOOL1_TAIL"
	recentTool2 := "TOOL2_KEEP " + strings.Repeat("い", 300)

	msgs := []domain.Message{
		{Role: "system", Content: "You are a retrieval agent."},
		{Role: "user", Content: "Explain recent semiconductor export controls."},
		{
			Role: "assistant",
			ToolCalls: []domain.ToolCall{
				{Function: domain.ToolCallFunction{Name: "tag_search", Arguments: map[string]any{"tag": "chips"}}},
			},
		},
		{Role: "tool", Name: "tag_search", ToolCallID: "call_1", Content: hugeTool1},
		{
			Role: "assistant",
			ToolCalls: []domain.ToolCall{
				{Function: domain.ToolCallFunction{Name: "tag_search", Arguments: map[string]any{"tag": "exports"}}},
			},
		},
		{Role: "tool", Name: "tag_search", ToolCallID: "call_2", Content: recentTool2},
	}

	_, err := client.ChatWithTools(ctx, msgs, tools, maxTokens)
	require.NoError(t, err)
	require.Equal(t, 1, inner.chatWithToolsCalls)

	sent := inner.lastMessages
	assertNoOrphanedToolMessages(t, sent)
	assert.Equal(t, tools, inner.lastTools, "tool definitions must remain intact")
	assert.Equal(t, msgs[0], sent[0], "system message must remain intact")
	assert.Equal(t, msgs[1], sent[1], "user question must remain intact")

	// Truncating oversized tool 1 should be enough without dropping group 1 or touching tool 2.
	require.Len(t, sent, len(msgs), "oversized tool result should be truncated before dropping the tool group")
	assert.Less(t, len(sent[3].Content), len(hugeTool1), "oldest oversized tool result must be truncated")
	assert.NotEmpty(t, sent[3].Content, "truncated tool result must keep leading content")
	assert.Equal(t, recentTool2, sent[5].Content, "newer tool result must remain untouched when truncating oldest suffices")

	assertTrimWarnLogged(t, logHandler, ctxWindow, maxTokens, "tool")
}

func TestBudgetedLLMClient_ChatWithTools_DropsOldestToolGroupTogetherNoOrphans(t *testing.T) {
	ctx := context.Background()
	inner := newRecordingBudgetInnerClient()
	logHandler := &budgetLogCaptureHandler{}

	const (
		ctxWindow = 2048
		maxTokens = 512
	)
	// Budget = 2048 - 512 - 1024 = 512 tokens.
	client := NewBudgetedLLMClient(inner, PromptBudgetConfig{
		ContextWindow:     ctxWindow,
		DefaultNumPredict: maxTokens,
	}, slog.New(logHandler))

	tools := []domain.ToolDefinition{
		{
			Type: "function",
			Function: domain.ToolDescriptorFn{
				Name:        "search",
				Description: "Search.",
			},
		},
	}

	// Group 1 has one assistant message requesting two tools + two tool responses,
	// with large tool-call arguments so even truncating tool results cannot fit
	// both groups inside 512 tokens.
	msgs := []domain.Message{
		{Role: "system", Content: "Retrieval agent."},
		{Role: "user", Content: "Compare tariff policies."},
		{
			Role:    "assistant",
			Content: "GROUP1_PLAN " + strings.Repeat("あ", 350),
			ToolCalls: []domain.ToolCall{
				{Function: domain.ToolCallFunction{Name: "search", Arguments: map[string]any{"q": "group1_a"}}},
				{Function: domain.ToolCallFunction{Name: "search", Arguments: map[string]any{"q": "group1_b"}}},
			},
		},
		{Role: "tool", Name: "search", ToolCallID: "g1_a", Content: "GROUP1_RES_A " + strings.Repeat("い", 200)},
		{Role: "tool", Name: "search", ToolCallID: "g1_b", Content: "GROUP1_RES_B " + strings.Repeat("う", 200)},
		{
			Role:    "assistant",
			Content: "GROUP2_PLAN",
			ToolCalls: []domain.ToolCall{
				{Function: domain.ToolCallFunction{Name: "search", Arguments: map[string]any{"q": "group2"}}},
			},
		},
		{Role: "tool", Name: "search", ToolCallID: "g2", Content: "GROUP2_RES"},
	}

	_, err := client.ChatWithTools(ctx, msgs, tools, maxTokens)
	require.NoError(t, err)
	require.Equal(t, 1, inner.chatWithToolsCalls)

	sent := inner.lastMessages
	assertNoOrphanedToolMessages(t, sent)
	assert.Equal(t, tools, inner.lastTools)
	assert.Equal(t, msgs[0], sent[0])
	assert.Equal(t, msgs[1], sent[1])

	joined := joinMessageContentsForTest(sent)
	assert.NotContains(t, joined, "GROUP1_PLAN", "oldest tool-call assistant must be dropped")
	assert.NotContains(t, joined, "GROUP1_RES_A", "first tool result of dropped group must be dropped with it")
	assert.NotContains(t, joined, "GROUP1_RES_B", "second tool result of dropped group must be dropped with it")
	assert.Contains(t, joined, "GROUP2_PLAN", "newer tool group must survive")
	assert.Contains(t, joined, "GROUP2_RES", "newer tool group result must survive")

	assertTrimWarnLogged(t, logHandler, ctxWindow, maxTokens, "tool")
}

func TestBudgetedLLMClient_TrimOrder_DropsSupplementaryFromEndBeforeContexts(t *testing.T) {
	ctx := context.Background()
	inner := newRecordingBudgetInnerClient()
	logHandler := &budgetLogCaptureHandler{}

	const (
		ctxWindow = 2700
		maxTokens = 1024
	)
	// Budget = 2700 - 1024 - 1024 = 652 tokens.
	client := NewBudgetedLLMClient(inner, PromptBudgetConfig{
		ContextWindow:     ctxWindow,
		DefaultNumPredict: maxTokens,
	}, slog.New(logHandler))

	userContent := "### 補足情報\n" +
		"<supplementary index=\"1\">\nSUPP_1 " + strings.Repeat("あ", 200) + "\n</supplementary>\n" +
		"<supplementary index=\"2\">\nSUPP_2 " + strings.Repeat("い", 500) + "\n</supplementary>\n" +
		"<supplementary index=\"3\">\nSUPP_3 " + strings.Repeat("う", 500) + "\n</supplementary>\n\n" +
		"### Context\n" +
		"<context index=\"1\" title=\"First\">\nCTX_1 " + strings.Repeat("え", 150) + "\n</context>\n\n" +
		"<context index=\"2\" title=\"Second\">\nCTX_2 " + strings.Repeat("お", 150) + "\n</context>\n\n" +
		"### Query\nWhat does Article 5 state?\n(Language: ja)"

	msgs := []domain.Message{
		{Role: "system", Content: "Answer in Japanese."},
		{Role: "user", Content: userContent},
	}

	_, err := client.Chat(ctx, msgs, maxTokens)
	require.NoError(t, err)
	require.Equal(t, 1, inner.chatCalls)
	require.Len(t, inner.lastMessages, 2)

	gotUser := inner.lastMessages[1].Content
	assert.Contains(t, gotUser, "SUPP_1", "earlier supplementary block must survive")
	assert.NotContains(t, gotUser, "SUPP_3", "trailing supplementary block must be dropped first")
	assert.NotContains(t, gotUser, "SUPP_2", "second trailing supplementary block must be dropped")
	assert.Contains(t, gotUser, "CTX_1", "context blocks must remain untouched when dropping supplementary suffices")
	assert.Contains(t, gotUser, "CTX_2", "context blocks must remain untouched when dropping supplementary suffices")
	assert.Contains(t, gotUser, "What does Article 5 state?", "user question must remain intact")

	assertTrimWarnLogged(t, logHandler, ctxWindow, maxTokens, "supplementary")
}

func TestBudgetedLLMClient_TrimOrder_DropsContextsFromEndPreservingOriginalIndices(t *testing.T) {
	ctx := context.Background()
	inner := newRecordingBudgetInnerClient()
	logHandler := &budgetLogCaptureHandler{}

	const (
		ctxWindow = 2750
		maxTokens = 1024
	)
	// Budget = 2750 - 1024 - 1024 = 702 tokens.
	client := NewBudgetedLLMClient(inner, PromptBudgetConfig{
		ContextWindow:     ctxWindow,
		DefaultNumPredict: maxTokens,
	}, slog.New(logHandler))

	// Use non-sequential original index attributes (2, 5, 9, 12) to verify
	// surviving blocks keep their exact original index values without renumbering.
	userContent := "### Context\n" +
		"<context index=\"2\" title=\"Article Two\" published=\"2026-04-01T09:00:00Z\">\nCTX_2 " + strings.Repeat("あ", 250) + "\n</context>\n\n" +
		"<context index=\"5\" title=\"Article Five\" published=\"2026-04-01T10:00:00Z\">\nCTX_5 " + strings.Repeat("い", 250) + "\n</context>\n\n" +
		"<context index=\"9\" title=\"Article Nine\" published=\"2026-04-01T11:00:00Z\">\nCTX_9 " + strings.Repeat("う", 500) + "\n</context>\n\n" +
		"<context index=\"12\" title=\"Article Twelve\" published=\"2026-04-01T12:00:00Z\">\nCTX_12 " + strings.Repeat("え", 500) + "\n</context>\n\n" +
		"### Query\nWhich clause regulates transit fees?\n(Language: ja)"

	msgs := []domain.Message{
		{Role: "system", Content: "Answer in Japanese with [n] citations."},
		{Role: "user", Content: userContent},
	}

	_, err := client.Chat(ctx, msgs, maxTokens)
	require.NoError(t, err)
	require.Equal(t, 1, inner.chatCalls)
	require.Len(t, inner.lastMessages, 2)

	gotUser := inner.lastMessages[1].Content
	assert.Contains(t, gotUser, `<context index="2"`, "surviving context must preserve original index=2")
	assert.Contains(t, gotUser, "CTX_2")
	assert.Contains(t, gotUser, `<context index="5"`, "surviving context must preserve original index=5 without renumbering")
	assert.Contains(t, gotUser, "CTX_5")
	assert.NotContains(t, gotUser, `<context index="1"`, "surviving contexts must not be renumbered to index=1")
	assert.NotContains(t, gotUser, "CTX_9", "lower-ranked context must be dropped from the end")
	assert.NotContains(t, gotUser, "CTX_12", "lowest-ranked context must be dropped from the end")
	assert.Contains(t, gotUser, "Which clause regulates transit fees?", "user question must remain intact")

	assertTrimWarnLogged(t, logHandler, ctxWindow, maxTokens, "context")
}

func TestBudgetedLLMClient_TrimOrder_FullCascadeAcrossAllStages(t *testing.T) {
	ctx := context.Background()
	inner := newRecordingBudgetInnerClient()
	logHandler := &budgetLogCaptureHandler{}

	const (
		ctxWindow = 2560
		maxTokens = 1024
	)
	// Budget = 2560 - 1024 - 1024 = 512 tokens.
	client := NewBudgetedLLMClient(inner, PromptBudgetConfig{
		ContextWindow:     ctxWindow,
		DefaultNumPredict: maxTokens,
	}, slog.New(logHandler))

	userContent := "### 補足情報\n" +
		"<supplementary index=\"1\">\nSUPP_DROP " + strings.Repeat("あ", 300) + "\n</supplementary>\n\n" +
		"### Context\n" +
		"<context index=\"1\" title=\"Primary\">\nCTX_KEEP " + strings.Repeat("い", 200) + "\n</context>\n\n" +
		"<context index=\"2\" title=\"Secondary\">\nCTX_DROP " + strings.Repeat("う", 400) + "\n</context>\n\n" +
		"### Query\nSummarize the primary clause.\n(Language: ja)"

	msgs := []domain.Message{
		{Role: "system", Content: "Research analyst."},
		{Role: "user", Content: "HIST_DROP_U " + strings.Repeat("え", 400)},
		{Role: "assistant", Content: "HIST_DROP_A " + strings.Repeat("お", 400)},
		{Role: "user", Content: userContent},
	}

	_, err := client.Chat(ctx, msgs, maxTokens)
	require.NoError(t, err)
	require.Equal(t, 1, inner.chatCalls)
	require.Len(t, inner.lastMessages, 2, "all history must be dropped before touching user blocks")

	gotUser := inner.lastMessages[1].Content
	assert.NotContains(t, gotUser, "SUPP_DROP", "supplementary must be dropped before contexts")
	assert.NotContains(t, gotUser, "CTX_DROP", "trailing context must be dropped")
	assert.Contains(t, gotUser, `<context index="1"`, "top context must survive with original index")
	assert.Contains(t, gotUser, "CTX_KEEP")
	assert.Contains(t, gotUser, "Summarize the primary clause.")

	assertTrimWarnLogged(t, logHandler, ctxWindow, maxTokens, "history", "supplementary", "context")
}

func TestBudgetedLLMClient_AllMethodsTrimOverBudget(t *testing.T) {
	ctx := context.Background()
	const (
		ctxWindow = 3072
		maxTokens = 1024
	)
	// Budget = 1024 tokens.

	t.Run("ChatStream_trims_and_warns_before_calling_inner", func(t *testing.T) {
		inner := newRecordingBudgetInnerClient()
		logHandler := &budgetLogCaptureHandler{}
		client := NewBudgetedLLMClient(inner, PromptBudgetConfig{
			ContextWindow:     ctxWindow,
			DefaultNumPredict: maxTokens,
		}, slog.New(logHandler))

		msgs := []domain.Message{
			{Role: "system", Content: "System prompt."},
			{Role: "user", Content: "OLD_TURN " + strings.Repeat("あ", 1600)},
			{Role: "assistant", Content: "OLD_REPLY"},
			{Role: "user", Content: "### Query\nStream this answer."},
		}

		ch, errCh, err := client.ChatStream(ctx, msgs, maxTokens)
		require.NoError(t, err)
		require.NotNil(t, ch)
		require.NotNil(t, errCh)
		assert.Equal(t, 1, inner.chatStreamCalls)
		assert.NotContains(t, joinMessageContentsForTest(inner.lastMessages), "OLD_TURN")
		assert.Contains(t, joinMessageContentsForTest(inner.lastMessages), "Stream this answer.")
		assertTrimWarnLogged(t, logHandler, ctxWindow, maxTokens, "history")
	})

	t.Run("Generate_trims_supplementary_and_warns", func(t *testing.T) {
		inner := newRecordingBudgetInnerClient()
		logHandler := &budgetLogCaptureHandler{}
		client := NewBudgetedLLMClient(inner, PromptBudgetConfig{
			ContextWindow:     ctxWindow,
			DefaultNumPredict: maxTokens,
		}, slog.New(logHandler))

		prompt := "### 補足情報\n<supplementary index=\"1\">\nDROP_SUPP " + strings.Repeat("あ", 1500) + "\n</supplementary>\n\n" +
			"### Context\n<context index=\"1\" title=\"T\">\nKEEP_CTX\n</context>\n\n" +
			"### Query\nGenerate answer."

		_, err := client.Generate(ctx, prompt, maxTokens)
		require.NoError(t, err)
		assert.Equal(t, 1, inner.generateCalls)
		assert.NotContains(t, inner.lastPrompt, "DROP_SUPP")
		assert.Contains(t, inner.lastPrompt, "KEEP_CTX")
		assert.Contains(t, inner.lastPrompt, "Generate answer.")
		assertTrimWarnLogged(t, logHandler, ctxWindow, maxTokens, "supplementary")
	})

	t.Run("GenerateStream_trims_contexts_and_warns", func(t *testing.T) {
		inner := newRecordingBudgetInnerClient()
		logHandler := &budgetLogCaptureHandler{}
		client := NewBudgetedLLMClient(inner, PromptBudgetConfig{
			ContextWindow:     ctxWindow,
			DefaultNumPredict: maxTokens,
		}, slog.New(logHandler))

		prompt := "### Context\n" +
			"<context index=\"1\" title=\"T1\">\nKEEP_CTX_1\n</context>\n\n" +
			"<context index=\"2\" title=\"T2\">\nDROP_CTX_2 " + strings.Repeat("あ", 1500) + "\n</context>\n\n" +
			"### Query\nGenerate streamed answer."

		ch, errCh, err := client.GenerateStream(ctx, prompt, maxTokens)
		require.NoError(t, err)
		require.NotNil(t, ch)
		require.NotNil(t, errCh)
		assert.Equal(t, 1, inner.generateStreamCall)
		assert.Contains(t, inner.lastPrompt, "KEEP_CTX_1")
		assert.NotContains(t, inner.lastPrompt, "DROP_CTX_2")
		assert.Contains(t, inner.lastPrompt, "Generate streamed answer.")
		assertTrimWarnLogged(t, logHandler, ctxWindow, maxTokens, "context")
	})
}

func TestBudgetedLLMClient_IrreducibleExceedsBudget_ReturnsTypedErrorWithoutCallingInner(t *testing.T) {
	ctx := context.Background()
	const (
		ctxWindow = 2048
		maxTokens = 512
	)
	// Budget = 512 tokens.

	hugeText := strings.Repeat("あ", 1000) // ~750 tokens > 512

	t.Run("Chat_oversized_system_prompt", func(t *testing.T) {
		inner := newRecordingBudgetInnerClient()
		client := NewBudgetedLLMClient(inner, PromptBudgetConfig{
			ContextWindow:     ctxWindow,
			DefaultNumPredict: maxTokens,
		}, slog.New(slog.DiscardHandler))

		_, err := client.Chat(ctx, []domain.Message{
			{Role: "system", Content: hugeText},
			{Role: "user", Content: "Short question?"},
		}, maxTokens)
		require.Error(t, err)
		require.ErrorIs(t, err, ErrPromptBudgetExceeded, "error must match ErrPromptBudgetExceeded via errors.Is, got: %v", err)
		assert.Zero(t, inner.totalCalls(), "inner client must not be called when irreducible prompt exceeds budget")
	})

	t.Run("Chat_oversized_user_question", func(t *testing.T) {
		inner := newRecordingBudgetInnerClient()
		client := NewBudgetedLLMClient(inner, PromptBudgetConfig{
			ContextWindow:     ctxWindow,
			DefaultNumPredict: maxTokens,
		}, slog.New(slog.DiscardHandler))

		_, err := client.Chat(ctx, []domain.Message{
			{Role: "system", Content: "Short system."},
			{Role: "user", Content: "### Query\n" + hugeText},
		}, maxTokens)
		require.ErrorIs(t, err, ErrPromptBudgetExceeded)
		assert.Zero(t, inner.totalCalls())
	})

	t.Run("ChatStream_oversized_irreducible", func(t *testing.T) {
		inner := newRecordingBudgetInnerClient()
		client := NewBudgetedLLMClient(inner, PromptBudgetConfig{
			ContextWindow:     ctxWindow,
			DefaultNumPredict: maxTokens,
		}, slog.New(slog.DiscardHandler))

		ch, errCh, err := client.ChatStream(ctx, []domain.Message{
			{Role: "system", Content: hugeText},
			{Role: "user", Content: "Question?"},
		}, maxTokens)
		require.ErrorIs(t, err, ErrPromptBudgetExceeded)
		assert.Nil(t, ch)
		assert.Nil(t, errCh)
		assert.Zero(t, inner.totalCalls())
	})

	t.Run("ChatWithTools_oversized_irreducible", func(t *testing.T) {
		inner := newRecordingBudgetInnerClient()
		client := NewBudgetedLLMClient(inner, PromptBudgetConfig{
			ContextWindow:     ctxWindow,
			DefaultNumPredict: maxTokens,
		}, slog.New(slog.DiscardHandler))

		_, err := client.ChatWithTools(ctx, []domain.Message{
			{Role: "system", Content: hugeText},
			{Role: "user", Content: "Question?"},
		}, nil, maxTokens)
		require.ErrorIs(t, err, ErrPromptBudgetExceeded)
		assert.Zero(t, inner.totalCalls())
	})

	t.Run("Generate_oversized_irreducible", func(t *testing.T) {
		inner := newRecordingBudgetInnerClient()
		client := NewBudgetedLLMClient(inner, PromptBudgetConfig{
			ContextWindow:     ctxWindow,
			DefaultNumPredict: maxTokens,
		}, slog.New(slog.DiscardHandler))

		_, err := client.Generate(ctx, hugeText, maxTokens)
		require.ErrorIs(t, err, ErrPromptBudgetExceeded)
		assert.Zero(t, inner.totalCalls())
	})

	t.Run("GenerateStream_oversized_irreducible", func(t *testing.T) {
		inner := newRecordingBudgetInnerClient()
		client := NewBudgetedLLMClient(inner, PromptBudgetConfig{
			ContextWindow:     ctxWindow,
			DefaultNumPredict: maxTokens,
		}, slog.New(slog.DiscardHandler))

		ch, errCh, err := client.GenerateStream(ctx, hugeText, maxTokens)
		require.ErrorIs(t, err, ErrPromptBudgetExceeded)
		assert.Nil(t, ch)
		assert.Nil(t, errCh)
		assert.Zero(t, inner.totalCalls())
	})

	t.Run("non_positive_remaining_budget_rejects_without_calling_inner", func(t *testing.T) {
		inner := newRecordingBudgetInnerClient()
		client := NewBudgetedLLMClient(inner, PromptBudgetConfig{
			ContextWindow:     2048,
			DefaultNumPredict: 512,
		}, slog.New(slog.DiscardHandler))

		// maxTokens=1024 + safety margin 1024 == 2048 -> budget == 0.
		_, err := client.Chat(ctx, []domain.Message{
			{Role: "user", Content: "hi"},
		}, 1024)
		require.ErrorIs(t, err, ErrPromptBudgetExceeded)
		assert.Zero(t, inner.totalCalls())
	})
}

func TestBudgetedLLMClient_RealisticProductionOverflow(t *testing.T) {
	ctx := context.Background()
	const (
		ctxWindow = 12288
		maxTokens = 3072
	)
	// Budget = 12288 - 3072 - 1024 = 8192 tokens.

	// Build a production-shaped prompt using the real XMLPromptBuilder (alpha-v2):
	// system prompt + 6 long Japanese history messages (~3000 runes each) +
	// article chunks + supplementary info + Japanese question.
	history := make([]domain.Message, 6)
	for i := 0; i < 6; i++ {
		role := "user"
		if i%2 == 1 {
			role = "assistant"
		}
		marker := fmt.Sprintf("HIST_MSG_%d:", i+1)
		body := strings.Repeat("国際貿易協定の関税条項および適用除外規定に関する詳細な分析と経緯の説明。", 85) // ~2975 runes
		history[i] = domain.Message{
			Role:    role,
			Content: marker + body,
		}
	}

	contexts := make([]PromptContext, 5)
	for i := range contexts {
		contexts[i] = PromptContext{
			ChunkID:     fmt.Sprintf("chunk-%d", i+1),
			Title:       fmt.Sprintf("通商条約解説レポート 第%d報", i+1),
			URL:         fmt.Sprintf("https://example.com/trade-report-%d", i+1),
			PublishedAt: fmt.Sprintf("2026-04-0%dT09:00:00Z", i+1),
			Score:       0.95 - float32(i)*0.05,
			ChunkText:   fmt.Sprintf("CHUNK_%d: 第12条は対象品目の上限税率を15%%とし、緊急輸入制限の発動要件を定めている。", i+1) + strings.Repeat("関連条項の補足説明。", 25),
		}
	}

	const question = "第12条の具体的な適用条件と例外規定を教えてください。"
	builder := NewXMLPromptBuilder()
	msgs, err := builder.Build(PromptInput{
		Query:               question,
		Locale:              "ja",
		PromptVersion:       "alpha-v2",
		Contexts:            contexts,
		ConversationHistory: history,
		ArticleContext: &ArticleContext{
			ArticleID: "00000000-0000-4000-8000-000000001068",
			Title:     "通商条約解説レポート",
			Truncated: false,
		},
		IntentType: IntentArticleScoped,
		SupplementaryInfo: []string{
			"補足1: 2026年改定議定書により発効日は2026-07-01に変更された。",
			"補足2: 経過措置対象は2026-12-31まで猶予される。",
		},
	})
	require.NoError(t, err)
	require.Len(t, msgs, 8, "expected 1 system + 6 history + 1 final user message")

	inner := newRecordingBudgetInnerClient()
	logHandler := &budgetLogCaptureHandler{}
	client := NewBudgetedLLMClient(inner, PromptBudgetConfig{
		ContextWindow:     ctxWindow,
		DefaultNumPredict: maxTokens,
	}, slog.New(logHandler))

	resp, err := client.Chat(ctx, msgs, maxTokens)
	require.NoError(t, err)
	require.NotNil(t, resp)
	require.Equal(t, 1, inner.chatCalls)

	sent := inner.lastMessages
	require.GreaterOrEqual(t, len(sent), 2)
	assert.Less(t, len(sent), len(msgs), "oldest history turns must be dropped to fit 8192-token budget")
	assert.Equal(t, msgs[0], sent[0], "system prompt must remain completely intact")
	assert.Contains(t, sent[len(sent)-1].Content, question, "final user question must remain intact")

	joined := joinMessageContentsForTest(sent)
	assert.NotContains(t, joined, "HIST_MSG_1:", "oldest history turn must be dropped first")
	assert.NotContains(t, joined, "HIST_MSG_2:", "oldest assistant history turn must be dropped before newer content")
	assert.Contains(t, sent[len(sent)-1].Content, "CHUNK_1:", "article chunks must survive after dropping overflow history")

	entry := assertTrimWarnLogged(t, logHandler, ctxWindow, maxTokens, "history")
	assert.Equal(t, int64(8192), attrInt64ForTest(t, entry.attrs, "budget_tokens"))
}

func joinMessageContentsForTest(msgs []domain.Message) string {
	var sb strings.Builder
	for _, m := range msgs {
		sb.WriteString(m.Content)
		sb.WriteByte('\n')
	}
	return sb.String()
}
