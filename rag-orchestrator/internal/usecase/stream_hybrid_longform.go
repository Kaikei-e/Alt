package usecase

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"rag-orchestrator/internal/domain"
)

// streamHybridLongForm implements the profile-driven hybrid streaming path
// used by every acceptance profile (default, detail, synthesis). It consumes
// ChatStream tokens incrementally, emits paragraph/sentence-level provisional
// deltas via ParagraphFlusher, and runs profile-governed corrective retries
// under the "refining" progress stage before returning the authoritative final
// output for Stream's deferred Done emit.
//
// Non-fallback empty Answer means nothing to persist (e.g. ctx cancellation);
// fallback returns set Fallback=true, FallbackCategory, and Reason so the
// handler can persist the fallback turn.
func (u *answerWithRAGUsecase) streamHybridLongForm(
	ctx context.Context,
	events chan<- StreamEvent,
	input AnswerWithRAGInput,
	promptData *promptBuildResult,
	profile answerAcceptanceProfile,
	heartbeat *time.Ticker,
	cacheKey string,
) *AnswerWithRAGOutput {
	out := &AnswerWithRAGOutput{}
	if !u.sendStreamEvent(ctx, events, StreamEvent{
		Kind:    StreamEventKindProgress,
		Payload: "drafting",
	}) {
		return out
	}

	messages := promptData.messages

	// Start ChatStream in goroutine with heartbeat
	type chatStreamResult struct {
		chunkCh <-chan domain.LLMStreamChunk
		errCh   <-chan error
		err     error
	}
	chatStreamCh := make(chan chatStreamResult, 1)
	go func() {
		ch, ech, setupErr := u.llmClient.ChatStream(ctx, messages, promptData.maxTokens)
		chatStreamCh <- chatStreamResult{chunkCh: ch, errCh: ech, err: setupErr}
	}()

	var chunkCh <-chan domain.LLMStreamChunk
	var errCh <-chan error
waitHybridChatStream:
	for {
		select {
		case <-ctx.Done():
			return out
		case result := <-chatStreamCh:
			if result.err != nil {
				reason := fmt.Sprintf("llm chat stream setup failed: %v", result.err)
				u.emitFallback(ctx, events, out, FallbackCodeLLMUnavailable, reason, "")
				return out
			}
			chunkCh = result.chunkCh
			errCh = result.errCh
			break waitHybridChatStream
		case <-heartbeat.C:
			u.sendStreamEvent(ctx, events, StreamEvent{
				Kind:    StreamEventKindHeartbeat,
				Payload: "",
			})
		}
	}

	// Stream with incremental answer parsing + paragraph flushing
	var builder strings.Builder
	var answerBuilder strings.Builder
	answerParser := &incrementalAnswerParser{}
	hasData := false
	done := false

	// Flush smaller provisional previews so the UI feels live sooner.
	flusher := NewParagraphFlusher(40, 1500*time.Millisecond, 40)
	flushTicker := time.NewTicker(500 * time.Millisecond)
	defer flushTicker.Stop()

	chunkStream := chunkCh
	errStream := errCh

	for chunkStream != nil || errStream != nil {
		select {
		case <-ctx.Done():
			drainLLMStream(chunkStream, errStream)
			return out
		case chunk, ok := <-chunkStream:
			if !ok {
				chunkStream = nil
				continue
			}
			if chunk.Thinking != "" {
				if !u.sendStreamEvent(ctx, events, StreamEvent{
					Kind:    StreamEventKindThinking,
					Payload: chunk.Thinking,
				}) {
					drainLLMStream(chunkStream, errStream)
					return out
				}
			}
			if chunk.Response != "" {
				hasData = true
				builder.WriteString(chunk.Response)

				if strToStream := answerParser.Feed(chunk.Response); strToStream != "" {
					answerBuilder.WriteString(strToStream)
					if flush, ok := flusher.Feed(strToStream); ok {
						if !u.sendStreamEvent(ctx, events, StreamEvent{
							Kind:    StreamEventKindDelta,
							Payload: flush,
						}) {
							drainLLMStream(chunkStream, errStream)
							return out
						}
					}
				}
			}
			if chunk.Done {
				done = true
				chunkStream = nil
			}
		case streamErr, ok := <-errStream:
			if !ok {
				errStream = nil
				continue
			}
			drainLLMStream(chunkStream, errStream)
			reason := fmt.Sprintf("llm stream failed: %v", streamErr)
			u.emitFallback(ctx, events, out, FallbackCodeLLMStreamFailed, reason, strings.TrimSpace(answerBuilder.String()))
			return out
		case <-flushTicker.C:
			// Time-based flush for pending content
			if flush, ok := flusher.TimeFlush(); ok {
				u.sendStreamEvent(ctx, events, StreamEvent{
					Kind:    StreamEventKindDelta,
					Payload: flush,
				})
			}
		case <-heartbeat.C:
			u.sendStreamEvent(ctx, events, StreamEvent{
				Kind:    StreamEventKindHeartbeat,
				Payload: "",
			})
		}
		if done {
			break
		}
	}

	// Drain any remaining flusher content as final provisional delta
	if remaining := flusher.Drain(); remaining != "" {
		u.sendStreamEvent(ctx, events, StreamEvent{
			Kind:    StreamEventKindDelta,
			Payload: remaining,
		})
	}

	if !hasData {
		u.emitFallback(ctx, events, out, FallbackCodeLLMNoOutput, "llm stream produced no data", "")
		return out
	}

	// Validation
	u.sendStreamEvent(ctx, events, StreamEvent{
		Kind:    StreamEventKindProgress,
		Payload: "validating",
	})

	rawResponse := builder.String()
	u.logger.Info("hybrid_stream_validation_starting",
		slog.String("retrieval_set_id", promptData.retrievalSetID),
		slog.Int("raw_response_length", len(rawResponse)),
		slog.String("raw_response_preview", truncate(rawResponse, 500)))

	parsedAnswer, err := u.validator.Validate(rawResponse, promptData.contexts)
	if err != nil {
		reason := fmt.Sprintf("validation failed: %v", err)
		u.logger.Warn("stream_answer_validation_failed",
			slog.String("retrieval_set_id", promptData.retrievalSetID),
			slog.String("error", err.Error()),
			slog.String("llm_raw_response", truncate(rawResponse, 500)))
		u.emitFallback(ctx, events, out, FallbackCodeValidationFailed, reason, strings.TrimSpace(answerBuilder.String()))
		return out
	}

	if parsedAnswer.Fallback {
		u.logger.Warn("stream_answer_fallback_triggered",
			slog.String("retrieval_set_id", promptData.retrievalSetID),
			slog.String("reason", parsedAnswer.Reason),
			slog.Int("contexts_available", len(promptData.contexts)),
			slog.String("llm_raw_response", truncate(rawResponse, 500)))
		u.emitFallback(ctx, events, out, FallbackCodeAnswerDeclined, parsedAnswer.Reason, strings.TrimSpace(answerBuilder.String()))
		return out
	}

	qualityFlags := AssessAnswerQuality(
		parsedAnswer.Answer, input.Query, parsedAnswer.Citations, promptData.intentType, promptData.expandedQueries,
	)
	if len(qualityFlags) > 0 {
		u.logger.Info("stream_answer_quality_flags",
			slog.String("retrieval_set_id", promptData.retrievalSetID),
			slog.Any("flags", qualityFlags))
	}

	if answerBuilder.Len() > 0 {
		// The streamed text keeps the escape form the client already shows, so
		// it replaces the validator's copy; it still needs the same marker
		// reconciliation or an out-of-range [n] reaches done.answer.
		parsedAnswer.Answer, parsedAnswer.Citations = reconcileCitations(
			strings.TrimSpace(answerBuilder.String()), parsedAnswer.Citations, promptData.contexts)
	}

	// Mirror retryValidatedAnswer's entry guard so accepted answers (e.g. a
	// zero-citation default-profile reply) do not emit a spurious refining stage.
	needsRetry := !u.answerAccepted(profile, parsedAnswer, qualityFlags) || parsedAnswer.ShortAnswer
	willRetry := needsRetry &&
		profile.maxRetries > 0 &&
		u.shouldRetryGeneratedAnswer(input.Query, parsedAnswer, promptData, qualityFlags, profile)
	if willRetry {
		u.sendStreamEvent(ctx, events, StreamEvent{
			Kind:    StreamEventKindThinking,
			Payload: "Refining explanation...",
		})
		u.sendStreamEvent(ctx, events, StreamEvent{
			Kind:    StreamEventKindProgress,
			Payload: "refining",
		})
	}

	// Corrective retry if quality is insufficient
	finalPromptData, finalAnswer, finalFlags, retryCount, accepted, retryErr := u.retryValidatedAnswer(
		ctx, input, promptData, parsedAnswer, qualityFlags, profile, promptData.retrievalSetID, 0,
	)
	if retryErr != nil {
		reason := fmt.Sprintf("generation failed: %v", retryErr)
		u.emitFallback(ctx, events, out, FallbackCodeGenerationFailed, reason, strings.TrimSpace(answerBuilder.String()))
		return out
	}

	if !accepted {
		// Classify rejection against the original query's intent so internal
		// retry hints cannot reclassify a non-causal query as causal.
		fallbackReason := selectFallbackReason(promptData.intentType, finalFlags)
		if finalAnswer != nil && finalAnswer.Fallback {
			fallbackReason = finalAnswer.Reason
		}
		u.emitFallback(ctx, events, out, rejectedFallbackCode(promptData), fallbackReason, strings.TrimSpace(answerBuilder.String()))
		return out
	}

	promptData = finalPromptData
	parsedAnswer = finalAnswer
	finalAnswerText := strings.TrimSpace(parsedAnswer.Answer)

	// Build final output
	finalCitations := u.buildCitations(promptData.contexts, parsedAnswer.Citations)
	relatedCitations := u.buildRelatedCitations(ctx, finalCitations, input.Query, input.UserID)
	output := &AnswerWithRAGOutput{
		Answer:           finalAnswerText,
		Citations:        finalCitations,
		RelatedCitations: relatedCitations,
		Contexts:         promptData.contexts,
		Fallback:         false,
		Reason:           "",
		Debug: AnswerDebug{
			RetrievalSetID:        promptData.retrievalSetID,
			PromptVersion:         u.promptVersion,
			ExpandedQueries:       promptData.expandedQueries,
			StrategyUsed:          promptData.strategyUsed,
			IntentType:            string(promptData.intentType),
			SubIntentType:         string(promptData.subIntentType),
			RetrievalQuality:      string(promptData.retrievalQuality),
			RetryCount:            promptData.retryCount + retryCount,
			ToolsUsed:             promptData.toolsUsed,
			RetrievalPolicy:       promptData.retrievalPolicy,
			GeneralRetrievalGated: promptData.generalGated,
			BM25HitCount:          promptData.bm25HitCount,
			ContextScoreKinds:     contextScoreKinds(promptData.contexts),
			PreRerankOrder:        promptData.preRerankOrder,
			RerankApplied:         promptData.rerankApplied,
			LowConfidence:         promptData.lowConfidence,
			AgenticDegraded:       promptData.agenticDegraded,
		},
	}
	if promptData.plannerOutput != nil {
		output.Debug.PlannerOperation = string(promptData.plannerOutput.Operation)
		output.Debug.PlannerConfidence = promptData.plannerOutput.Confidence
		output.Debug.NeedsClarification = promptData.plannerOutput.NeedsClarification
	}

	// Persist conversation state
	if threadKey := conversationThreadKey(input); u.conversationStore != nil && threadKey != "" {
		newState := DeriveStateUpdate(
			u.conversationStore.Get(threadKey),
			threadKey,
			promptData.parsedIntent,
			promptData.plannerOutput,
			output,
		)
		u.conversationStore.Put(newState)
	}
	u.cache.Add(cacheKey, output)

	// The caller (Stream) emits the terminal Done via its deferred closure;
	// returning the output is enough to surface the authoritative answer.
	return output
}
