package usecase

import (
	"context"
	"log/slog"
	"strings"
	"time"

	"rag-orchestrator/internal/domain"

	"github.com/google/uuid"
)

// DoneSendTimeout bounds how long the deferred terminal Done event waits for
// a full events channel to drain before giving up and logging the drop.
const DoneSendTimeout = 5 * time.Second

// Stream streams a RAG answer using Server-Sent Events.
//
// Invariant: every invocation emits exactly one terminal StreamEventKindDone
// event with a non-nil *AnswerWithRAGOutput payload as the LAST event before
// the channel is closed. The Done is fired by a deferred closure so that all
// return paths (success, fallback, error, clarification) honour the contract
// without each call site having to remember to emit it. The handler persists
// non-empty answers and all fallback turns; non-fallback empty Done events
// (clarification, pre-generation hard errors) are skipped.
func (u *answerWithRAGUsecase) Stream(ctx context.Context, input AnswerWithRAGInput) <-chan StreamEvent {
	events := make(chan StreamEvent, 4)
	go func() {
		defer close(events)

		// Single source of truth for the terminal Done event. Code paths mutate
		// this; the deferred emit below guarantees one — and only one — Done
		// reaches the handler.
		finalOutput := &AnswerWithRAGOutput{}
		defer func() {
			// Blocking send (not gated on the request ctx, which may already be
			// cancelled) so the "always exactly one Done" invariant holds even
			// when the buffered channel is momentarily full. A timeout bounds
			// the wait in case the handler has stopped draining the channel.
			select {
			case events <- StreamEvent{Kind: StreamEventKindDone, Payload: finalOutput}:
			case <-time.After(DoneSendTimeout):
				u.logger.Error("stream_done_event_dropped",
					slog.String("reason", "events channel not drained within timeout"))
			}
		}()

		if strings.TrimSpace(input.Query) == "" {
			u.sendStreamEvent(ctx, events, StreamEvent{
				Kind:    StreamEventKindError,
				Payload: "query is required",
			})
			finalOutput.Reason = "query is required"
			return
		}
		if strings.TrimSpace(input.UserID) == "" {
			u.sendStreamEvent(ctx, events, StreamEvent{
				Kind:    StreamEventKindError,
				Payload: "user_id is required",
			})
			finalOutput.Reason = "user_id is required"
			return
		}
		if _, err := uuid.Parse(strings.TrimSpace(input.UserID)); err != nil {
			u.sendStreamEvent(ctx, events, StreamEvent{
				Kind:    StreamEventKindError,
				Payload: "invalid user_id",
			})
			finalOutput.Reason = "invalid user_id"
			return
		}
		ctx = domain.WithUserID(ctx, input.UserID)

		// 1. Check Cache (Simulated Stream)
		cacheKey := u.generateCacheKey(input)
		if val, ok := u.cache.Get(cacheKey); ok {
			u.logger.InfoContext(ctx, "streaming cached answer", slog.String("key", cacheKey))
			cloned := cloneAnswerOutput(val)
			cloned.Debug.CacheHit = true
			u.sendStreamEvent(ctx, events, StreamEvent{
				Kind: StreamEventKindMeta,
				Payload: StreamMeta{
					Contexts: cloned.Contexts,
					Debug:    cloned.Debug,
				},
			})
			u.sendStreamEvent(ctx, events, StreamEvent{
				Kind:    StreamEventKindDelta,
				Payload: cloned.Answer,
			})
			finalOutput = cloned
			return
		}

		// 2. Send immediate thinking event (Cloudflare 524 prevention)
		// This ensures HTTP response starts before long-running retrieval.
		// Cloudflare has a 60-second idle timeout on streaming connections.
		// Without this, buildPrompt (which can take 50+ seconds for retrieval + reranking)
		// would leave the stream idle, risking RST_STREAM with INTERNAL_ERROR.
		if !u.sendStreamEvent(ctx, events, StreamEvent{
			Kind:    StreamEventKindThinking,
			Payload: "", // Empty thinking = "processing started"
		}) {
			return
		}

		// 3. Prepare Context (query planning + retrieval + reranking)
		// Run buildPrompt in a goroutine with a heartbeat ticker to keep data
		// flowing through Cloudflare Tunnel. Without this, Cloudflare's 30-second
		// Proxy Write Timeout kills the connection during retrieval + reranking.
		if !u.sendStreamEvent(ctx, events, StreamEvent{
			Kind:    StreamEventKindProgress,
			Payload: "planning",
		}) {
			return
		}

		type buildResult struct {
			data *promptBuildResult
			err  error
		}
		buildCh := make(chan buildResult, 1)
		go func() {
			data, buildErr := u.buildPrompt(ctx, input)
			buildCh <- buildResult{data: data, err: buildErr}
		}()

		var promptData *promptBuildResult
		heartbeat := time.NewTicker(u.heartbeatInterval)
		defer heartbeat.Stop()
	waitBuild:
		for {
			select {
			case <-ctx.Done():
				return
			case result := <-buildCh:
				if result.err != nil {
					u.emitFallback(ctx, events, finalOutput, classifyRetrievalFallback(result.err), result.err.Error(), "")
					return
				}
				promptData = result.data
				break waitBuild
			case <-heartbeat.C:
				u.sendStreamEvent(ctx, events, StreamEvent{
					Kind:    StreamEventKindHeartbeat,
					Payload: "",
				})
			}
		}

		// Clarification check: if the planner determined the query needs
		// user clarification, short-circuit before generation.
		if promptData.plannerOutput != nil && promptData.plannerOutput.NeedsClarification {
			u.sendStreamEvent(ctx, events, StreamEvent{
				Kind: StreamEventKindClarification,
				Payload: StreamClarification{
					Message: promptData.plannerOutput.ClarificationMsg,
					Options: promptData.plannerOutput.EntityFocus,
				},
			})
			// Clarification has no assistant answer to persist; deferred Done
			// fires with empty Answer so the handler skips persistence.
			finalOutput.Reason = "clarification requested"
			return
		}

		if !u.sendStreamEvent(ctx, events, StreamEvent{
			Kind:    StreamEventKindProgress,
			Payload: "generating",
		}) {
			return
		}

		debug := AnswerDebug{
			RetrievalSetID:        promptData.retrievalSetID,
			PromptVersion:         u.promptVersion,
			ExpandedQueries:       promptData.expandedQueries,
			StrategyUsed:          promptData.strategyUsed,
			IntentType:            string(promptData.intentType),
			SubIntentType:         string(promptData.subIntentType),
			RetrievalQuality:      string(promptData.retrievalQuality),
			RetryCount:            promptData.retryCount,
			ToolsUsed:             promptData.toolsUsed,
			RetrievalPolicy:       promptData.retrievalPolicy,
			GeneralRetrievalGated: promptData.generalGated,
			BM25HitCount:          promptData.bm25HitCount,
			ContextScoreKinds:     contextScoreKinds(promptData.contexts),
			PreRerankOrder:        promptData.preRerankOrder,
			RerankApplied:         promptData.rerankApplied,
			LowConfidence:         promptData.lowConfidence,
			AgenticDegraded:       promptData.agenticDegraded,
		}
		if promptData.plannerOutput != nil {
			debug.PlannerOperation = string(promptData.plannerOutput.Operation)
			debug.PlannerConfidence = promptData.plannerOutput.Confidence
		}
		meta := StreamMeta{
			Contexts: promptData.contexts,
			Debug:    debug,
		}
		if !u.sendStreamEvent(ctx, events, StreamEvent{Kind: StreamEventKindMeta, Payload: meta}) {
			return
		}

		profile := deriveAcceptanceProfile(input, promptData)
		// Route every acceptance profile through the hybrid streaming path so
		// default, detail, and synthesis all emit provisional deltas while
		// preserving each profile's acceptance and retry semantics.
		finalOutput = u.streamHybridLongForm(ctx, events, input, promptData, profile, heartbeat, cacheKey)
	}()

	return events
}

// selectFallbackReason chooses a specific fallback reason based on intent type and quality flags.
func selectFallbackReason(intentType IntentType, flags []string) string {
	if intentType == IntentCausalExplanation {
		return "十分に一貫した根拠が取れなかったため、因果関係を断定できません。より具体的な質問をお試しください。"
	}
	if hasQualityFlag(flags, "low_keyword_coverage") {
		return "answer quality insufficient: low keyword coverage"
	}
	return "answer quality insufficient: short answer with quality issues"
}

// hasQualityFlag checks if a specific flag is present in the quality flags list.
func hasQualityFlag(flags []string, flag string) bool {
	for _, f := range flags {
		if f == flag {
			return true
		}
	}
	return false
}

type answerFieldEndState int

const (
	answerFieldEndNo answerFieldEndState = iota
	answerFieldEndYes
	answerFieldEndNeedMore
)

// classifyAnswerFieldEnd inspects the bytes after a candidate closing quote.
// A real JSON field end is followed by optional whitespace and `,` or `}`.
// Empty or whitespace-only tails are indeterminate at chunk boundaries, so the
// parser must retain the quote until more bytes arrive instead of emitting it
// and leaking the subsequent JSON fields.
func classifyAnswerFieldEnd(tail string) answerFieldEndState {
	for _, r := range tail {
		switch r {
		case ' ', '\t', '\n', '\r':
			continue
		case ',', '}':
			return answerFieldEndYes
		default:
			return answerFieldEndNo
		}
	}
	return answerFieldEndNeedMore
}

// incrementalAnswerParser extracts the streamed JSON "answer" field's text
// content as chunks arrive from the LLM. It tolerates unescaped quotes inside
// the field value (a known Ollama structured-output quirk) by only treating a
// quote as the field's end when classifyAnswerFieldEnd confirms the JSON
// structure that follows it.
type incrementalAnswerParser struct {
	pending   strings.Builder
	inAnswer  bool
	isEscaped bool
	completed bool
}

// Feed processes a newly arrived chunk of raw LLM output and returns any
// answer-field text extracted from it (may be empty). Once the field's
// closing quote is found, Done() reports true and subsequent Feed calls are
// no-ops.
func (p *incrementalAnswerParser) Feed(chunk string) string {
	if p.completed {
		return ""
	}
	p.pending.WriteString(chunk)
	pendingStr := p.pending.String()
	processed := 0

	if !p.inAnswer {
		idx := strings.Index(pendingStr, "\"answer\"")
		if idx != -1 {
			remainder := pendingStr[idx+8:]
			startOffset := -1
			for i, r := range remainder {
				if r == ' ' || r == '\n' || r == '\t' || r == '\r' || r == ':' {
					continue
				}
				if r == '"' {
					startOffset = idx + 8 + i + len(string(r))
					break
				}
				break
			}
			if startOffset != -1 {
				p.inAnswer = true
				processed = startOffset
			} else if len(pendingStr) > 20 {
				processed = len(pendingStr) - 20
			}
		} else if len(pendingStr) > 20 {
			processed = len(pendingStr) - 20
		}
	}

	var extracted string
	if p.inAnswer {
		strToScan := pendingStr[processed:]
		var contentBuilder strings.Builder
		advanceBytes := 0
		for i, char := range strToScan {
			charLen := len(string(char))
			if p.isEscaped {
				p.isEscaped = false
				switch char {
				case 'n':
					contentBuilder.WriteRune('\n')
				case 'r':
					contentBuilder.WriteRune('\r')
				case 't':
					contentBuilder.WriteRune('\t')
				case '"':
					contentBuilder.WriteRune('"')
				case '\\':
					contentBuilder.WriteRune('\\')
				default:
					contentBuilder.WriteRune('\\')
					contentBuilder.WriteRune(char)
				}
				advanceBytes = i + charLen
				continue
			}
			if char == '\\' {
				p.isEscaped = true
				advanceBytes = i + charLen
				continue
			}
			if char == '"' {
				tail := strToScan[i+charLen:]
				switch classifyAnswerFieldEnd(tail) {
				case answerFieldEndYes:
					p.inAnswer = false
					p.completed = true
					advanceBytes = i + charLen
					goto scanDone
				case answerFieldEndNeedMore:
					// Hold the quote and any trailing whitespace in pending
					// until the next chunk reveals whether a JSON delimiter follows.
					advanceBytes = i
					goto scanDone
				case answerFieldEndNo:
					contentBuilder.WriteRune('"')
					advanceBytes = i + charLen
					continue
				}
			}
			contentBuilder.WriteRune(char)
			advanceBytes = i + charLen
		}
	scanDone:
		if !p.completed && p.isEscaped {
			advanceBytes -= 1
		}
		extracted = contentBuilder.String()
		processed += advanceBytes
	}

	remaining := pendingStr[processed:]
	p.pending.Reset()
	p.pending.WriteString(remaining)

	return extracted
}

// Done reports whether the answer field's closing quote has been found.
func (p *incrementalAnswerParser) Done() bool {
	return p.completed
}

// drainLLMStream best-effort drains an in-flight ChatStream's channels after
// the consumer has stopped reading them (e.g. on ctx cancellation). If the
// LLMClient implementation doesn't observe ctx and keeps sending, an
// unattended producer goroutine would otherwise block forever on that send.
func drainLLMStream(chunkCh <-chan domain.LLMStreamChunk, errCh <-chan error) {
	go func() {
		for chunkCh != nil || errCh != nil {
			select {
			case _, ok := <-chunkCh:
				if !ok {
					chunkCh = nil
				}
			case _, ok := <-errCh:
				if !ok {
					errCh = nil
				}
			}
		}
	}()
}

func (u *answerWithRAGUsecase) sendStreamEvent(ctx context.Context, events chan<- StreamEvent, event StreamEvent) bool {
	select {
	case <-ctx.Done():
		return false
	case events <- event:
		return true
	}
}
