package augur

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"

	augurv2 "alt/gen/proto/alt/augur/v2"
	"alt/gen/proto/alt/augur/v2/augurv2connect"

	"rag-orchestrator/internal/domain"
	"rag-orchestrator/internal/domain/authcontext"
	"rag-orchestrator/internal/infra/metrics"
	"rag-orchestrator/internal/usecase"

	"connectrpc.com/connect"
	"github.com/google/uuid"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// userIDHeader carries the authenticated caller's UUID across the
// alt-backend → rag-orchestrator hop. alt-backend validates the JWT and sets
// this header before forwarding.
//
// Trust boundary: extractUserID only validates that the header is
// UUID-shaped; proving the caller is really alt-backend is the listener's
// job. With PEER_IDENTITY_MODE=mtls (cmd/server/main.go,
// connect.CreateMTLSConnectServer) every RPC first passes
// middleware.PeerIdentityMiddleware.Require over a
// RequireAndVerifyClientCert TLS listener, so this header is only reachable
// from an allowlisted, CA-verified peer. With PEER_IDENTITY_MODE=disabled
// (explicit opt-out) the listener is plaintext h2c and any process with
// network reach can forge this header — that mode relies on network policy
// alone (see .claude/rules/security-boundaries.md "識別ヘッダの信頼").
const userIDHeader = "X-Alt-User-Id"

// tenantIDHeader carries the caller's tenant uuid. alt-backend already sets
// this on every augur RPC (Wave 4-A, ADR-000853/855) so
// augur.conversation_linked.v1 can be stamped with a physical tenant_id
// instead of trusting a session lookup. Unlike userIDHeader this is
// best-effort: a missing/invalid header only skips the conversation-linked
// emit for that turn (see emitConversationLinked) — chat persistence and
// delivery are unaffected, so older callers that predate tenant propagation
// keep working.
const tenantIDHeader = "X-Alt-Tenant-Id"

// augurConversationLinkedEventType is the canonical wire event_type
// (canonical contract §6.4.1) used both as the AppendKnowledgeEvent
// event_type and as the metrics.IncEmitterFailure label.
const augurConversationLinkedEventType = "augur.conversation_linked.v1"

// sanitizeUTF8 removes invalid UTF-8 sequences from a string.
// This is necessary because Ollama LLM may return chunks containing
// invalid UTF-8, which causes protobuf serialization to fail with
// "string field contains invalid UTF-8" errors.
func sanitizeUTF8(s string) string {
	return strings.ToValidUTF8(s, "")
}

// Handler implements augurv2connect.AugurServiceHandler
type Handler struct {
	answerUsecase       usecase.AnswerWithRAGUsecase
	retrieveUsecase     usecase.RetrieveContextUsecase
	conversationUsecase usecase.AugurConversationUsecase
	eventEmitter        usecase.KnowledgeEventEmitter
	logger              *slog.Logger
	generations         *generations
}

// Ensure Handler implements the interface
var _ augurv2connect.AugurServiceHandler = (*Handler)(nil)

// NewHandler creates a new AugurService handler. eventEmitter publishes
// augur.conversation_linked.v1 into knowledge-sovereign so Knowledge
// Loop's Surface Planner v2 can pick up the linkage. Pass
// usecase.NoopKnowledgeEventEmitter{} when emit is intentionally disabled
// (tests, or production until alt-deploy services.yaml registers
// rag-orchestrator as a knowledge-sovereign pacticipant).
func NewHandler(
	answerUsecase usecase.AnswerWithRAGUsecase,
	retrieveUsecase usecase.RetrieveContextUsecase,
	conversationUsecase usecase.AugurConversationUsecase,
	eventEmitter usecase.KnowledgeEventEmitter,
	logger *slog.Logger,
) *Handler {
	if eventEmitter == nil {
		eventEmitter = usecase.NoopKnowledgeEventEmitter{}
	}
	return &Handler{
		answerUsecase:       answerUsecase,
		retrieveUsecase:     retrieveUsecase,
		conversationUsecase: conversationUsecase,
		eventEmitter:        eventEmitter,
		logger:              logger,
		generations:         newGenerations(),
	}
}

// Shutdown ends every running answer and returns once they are saved. Call it before the database closes.
func (h *Handler) Shutdown(ctx context.Context) error {
	return h.generations.shutdown(ctx)
}

// extractUserID reads the authenticated caller from the X-Alt-User-Id header.
// Empty or malformed values become a connect.CodeUnauthenticated error: chat
// persistence requires a stable user id.
func extractUserID(headers interface{ Get(string) string }) (uuid.UUID, error) {
	raw := strings.TrimSpace(headers.Get(userIDHeader))
	if raw == "" {
		return uuid.Nil, errors.New("missing " + userIDHeader + " header")
	}
	id, err := uuid.Parse(raw)
	if err != nil {
		return uuid.Nil, fmt.Errorf("invalid %s header: %w", userIDHeader, err)
	}
	return id, nil
}

// extractTenantID reads the caller's tenant id from tenantIDHeader.
// Best-effort by design (see the header's doc comment): the zero value plus
// ok=false means "skip the conversation-linked emit," not "reject the RPC."
func extractTenantID(headers interface{ Get(string) string }) (id uuid.UUID, ok bool) {
	raw := strings.TrimSpace(headers.Get(tenantIDHeader))
	if raw == "" {
		return uuid.Nil, false
	}
	parsed, err := uuid.Parse(raw)
	if err != nil {
		return uuid.Nil, false
	}
	return parsed, true
}

// firstUserMessage returns the first user-role message in the request.
// Used to derive a conversation title when minting a new conversation.
func firstUserMessage(msgs []*augurv2.ChatMessage) string {
	for _, m := range msgs {
		if m.GetRole() == "user" && strings.TrimSpace(m.GetContent()) != "" {
			return m.GetContent()
		}
	}
	return ""
}

// StreamChat implements streaming RAG chat
func (h *Handler) StreamChat(
	ctx context.Context,
	req *connect.Request[augurv2.StreamChatRequest],
	stream *connect.ServerStream[augurv2.StreamChatResponse],
) error {
	userID, err := extractUserID(req.Header())
	if err != nil {
		h.logger.Warn("augur stream chat rejected", slog.String("error", err.Error()))
		return connect.NewError(connect.CodeUnauthenticated, err)
	}
	tenantID, hasTenantID := extractTenantID(req.Header())

	if jwtToken := req.Header().Get("X-Alt-Backend-Token"); jwtToken != "" {
		ctx = authcontext.WithJWT(ctx, jwtToken)
	}

	// Extract last user message as query and build conversation history
	var query string
	var conversationHistory []domain.Message
	for i := len(req.Msg.GetMessages()) - 1; i >= 0; i-- {
		if req.Msg.GetMessages()[i].GetRole() == "user" && query == "" {
			query = req.Msg.GetMessages()[i].GetContent()
		}
	}

	if query == "" {
		h.logger.Warn("no user message found in request")
		return connect.NewError(connect.CodeInvalidArgument, errors.New("no user message found"))
	}
	if runes := []rune(query); len(runes) > 4000 {
		query = string(runes[:4000])
	}

	// Resolve persisted conversation row. Zero UUID = new conversation.
	var requestedConvID uuid.UUID
	if raw := strings.TrimSpace(req.Msg.GetConversationId()); raw != "" {
		parsed, parseErr := uuid.Parse(raw)
		if parseErr != nil {
			return connect.NewError(connect.CodeInvalidArgument, parseErr)
		}
		requestedConvID = parsed
	}

	firstMsg := firstUserMessage(req.Msg.GetMessages())
	if firstMsg == "" {
		firstMsg = query
	}
	// The answer is finished and saved even if the reader leaves, so nothing
	// below may use the request ctx except to notice that they left.
	genCtx, finish, err := h.generations.start(ctx, userID)
	if err != nil {
		h.logger.Warn("augur stream chat refused", slog.String("error", err.Error()))
		return err
	}
	defer finish()

	persistCtx, persistCancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer persistCancel()

	conv, err := h.conversationUsecase.EnsureConversation(persistCtx, userID, requestedConvID, firstMsg)
	if err != nil {
		h.logger.Error("failed to ensure conversation", slog.String("error", err.Error()))
		return connect.NewError(connect.CodeInternal, err)
	}

	// Build conversation history (all messages except the last user message)
	// Limit to last 6 messages (3 turns) for efficiency
	allMsgs := req.Msg.GetMessages()
	if len(allMsgs) > 1 {
		var fallbackContents map[string]struct{}
		// Reloaded conversations carry persisted fallback prose as ordinary assistant messages; strip them before windowing.
		if requestedConvID != uuid.Nil {
			storedMsgs, listErr := h.conversationUsecase.ListMessages(genCtx, conv.ID)
			if listErr != nil {
				h.logger.Error("failed to load conversation messages for fallback history filter",
					slog.String("conversation_id", conv.ID.String()),
					slog.String("error", listErr.Error()))
				return connect.NewError(connect.CodeInternal, listErr)
			}
			fallbackContents = make(map[string]struct{})
			for _, m := range storedMsgs {
				if m.Role == "assistant" && m.Fallback != nil {
					fallbackContents[m.Content] = struct{}{}
				}
			}
		}

		filtered := make([]domain.Message, 0, len(allMsgs)-1)
		for _, msg := range allMsgs[:len(allMsgs)-1] {
			if msg.GetRole() != "user" && msg.GetRole() != "assistant" {
				continue
			}
			if msg.GetRole() == "assistant" {
				if _, isFallback := fallbackContents[msg.GetContent()]; isFallback {
					continue
				}
			}
			filtered = append(filtered, domain.Message{
				Role:    msg.GetRole(),
				Content: msg.GetContent(),
			})
		}
		start := 0
		if len(filtered) > 6 {
			start = len(filtered) - 6
		}
		conversationHistory = filtered[start:]
	}

	if err := h.conversationUsecase.AppendUserTurn(persistCtx, conv.ID, query); err != nil {
		h.logger.Error("failed to persist user turn", slog.String("error", err.Error()))
		return connect.NewError(connect.CodeInternal, err)
	}

	h.logger.Info("starting augur stream chat",
		slog.String("query", truncateForLog(query, 100)),
		slog.Int("history_turns", len(conversationHistory)),
		slog.String("conversation_id", conv.ID.String()))

	// Derive thread ID for the in-memory ConversationStore (separate from
	// persisted conversation id — it feeds RAG context continuity, not history).
	threadID := deriveThreadID(userID, req.Msg.GetMessages())

	// Build input for AnswerWithRAGUsecase
	locale := detectLocale(usecase.ParseQueryIntent(query).UserQuestion)
	input := usecase.AnswerWithRAGInput{
		Query:               query,
		UserID:              userID.String(),
		ConversationID:      threadID,
		Locale:              locale,
		ConversationHistory: conversationHistory,
	}

	// Stream answer using AnswerWithRAGUsecase
	events := h.answerUsecase.Stream(genCtx, input)

	var (
		assistantBuffer    strings.Builder
		lastCitations      []domain.AugurCitation
		authoritativeSaved bool
		fallbackSeen       bool
		// clientStreamClosed marks that nothing further may be written to the
		// wire: a terminal frame (fallback, error, clarification) was delivered,
		// or the reader left. The loop keeps draining after it so the terminal
		// Done event, the only carrier of the final answer and its fallback
		// reason, still reaches persistence.
		clientStreamClosed bool
		sendErr            error
		drainTimer         *time.Timer
		drainTimeout       <-chan time.Time
	)
	send := func(msg *augurv2.StreamChatResponse) {
		if clientStreamClosed {
			return
		}
		if sendErr = stream.Send(msg); sendErr != nil {
			clientStreamClosed = true
			h.logger.Warn("failed to send event, finishing the answer unread",
				slog.String("conversation_id", conv.ID.String()),
				slog.String("error", sendErr.Error()))
		}
	}

	// Emit a leading meta event so the client can learn the persisted
	// conversation id before any content deltas arrive.
	send(&augurv2.StreamChatResponse{
		Kind: "meta",
		Payload: &augurv2.StreamChatResponse_Meta{
			Meta: &augurv2.MetaPayload{
				ConversationId: conv.ID.String(),
			},
		},
	})

	readerLeft := ctx.Done()
	defer func() {
		if drainTimer != nil {
			drainTimer.Stop()
		}
	}()

	// One stream telemetry record, finalized by the deferred close below so
	// every exit path (success, fallback, abort, transport error) lands in the
	// histograms rather than only the happy one.
	tel := newStreamTelemetry()
	defer tel.finish()

	defer func() {
		if authoritativeSaved || fallbackSeen {
			return
		}
		if strings.TrimSpace(assistantBuffer.String()) == "" {
			return
		}
		flushCtx, flushCancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer flushCancel()
		// Partial-flush path: only meta-derived preview citations are known
		// here. Related citations are computed at done-event time, so a
		// partial turn persists with an empty related set rather than a
		// stale guess.
		if err := h.conversationUsecase.AppendAssistantTurn(flushCtx, conv.ID, assistantBuffer.String(), lastCitations, nil); err != nil {
			h.logger.Error("failed to flush partial assistant turn", slog.String("error", err.Error()))
		}
	}()

loop:
	for {
		select {
		case <-readerLeft:
			h.logger.Info("reader left, finishing the answer unread",
				slog.String("conversation_id", conv.ID.String()))
			readerLeft = nil
			clientStreamClosed = true
		case <-genCtx.Done():
			break loop
		case <-drainTimeout:
			h.logger.Warn("timed out waiting for done event after fallback",
				slog.String("conversation_id", conv.ID.String()))
			break loop
		case event, ok := <-events:
			// A pipeline that was cut off ends with an empty Done, which would read as a finished answer.
			if !ok || genCtx.Err() != nil {
				break loop
			}

			if event.Kind == usecase.StreamEventKindDelta {
				if delta, ok := event.Payload.(string); ok {
					if delta != "" {
						tel.markFirstContent()
					}
					assistantBuffer.WriteString(sanitizeUTF8(delta))
				}
			}
			if event.Kind == usecase.StreamEventKindFallback {
				fallbackSeen = true
				if drainTimer == nil {
					drainTimer = time.NewTimer(usecase.DoneSendTimeout)
					drainTimeout = drainTimer.C
				}
			}
			tel.observeEvent(event)

			protoEvent, shouldContinue, donePayload := h.convertStreamEvent(event)
			if protoEvent != nil {
				// Echo the persisted id on every meta event the usecase emits.
				if meta := protoEvent.GetMeta(); meta != nil {
					meta.ConversationId = conv.ID.String()
					if len(meta.GetCitations()) > 0 {
						lastCitations = citationsFromProto(meta.GetCitations())
					}
				}
				send(protoEvent)
			}

			// Persist the terminal assistant turn — including empty-answer fallbacks,
			// which synthesize the reader-facing fallback explanation in the usecase.
			if donePayload != nil {
				output, _ := event.Payload.(*usecase.AnswerWithRAGOutput)
				h.persistAssistantTurn(conv, requestedConvID, userID, tenantID, hasTenantID, donePayload, output, &authoritativeSaved)
			}

			if !shouldContinue {
				if event.Kind == usecase.StreamEventKindDone {
					break loop
				}
				// Terminal for the client, but the Done event is still on its
				// way; keep reading so persistence sees it.
				clientStreamClosed = true
			}
		}
	}

	if genCtx.Err() != nil && !authoritativeSaved {
		// The deferred flush must not store the same text again as a finished answer.
		authoritativeSaved = true
		tel.outcome = metrics.OutcomeCancelled
		h.saveInterruptedTurn(conv.ID, assistantBuffer.String(), lastCitations, genCtx.Err())
		return connect.NewError(connect.CodeUnavailable, errors.New("the answer was interrupted"))
	}
	if sendErr != nil {
		return connect.NewError(connect.CodeInternal, sendErr)
	}
	h.logger.Info("augur stream chat completed")
	return nil
}

// saveInterruptedTurn stores an answer cut off by its deadline or by shutdown, marked so that later questions do not build on it.
func (h *Handler) saveInterruptedTurn(convID uuid.UUID, partial string, citations []domain.AugurCitation, cause error) {
	h.logger.Warn("answer interrupted before it finished",
		slog.String("conversation_id", convID.String()),
		slog.String("cause", cause.Error()))
	saveCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := h.conversationUsecase.AppendFallbackAssistantTurn(
		saveCtx, convID, partial, citations, nil, usecase.FallbackCodeLLMStreamFailed, "interrupted: "+cause.Error()); err != nil {
		h.logger.Error("failed to persist interrupted assistant turn", slog.String("error", err.Error()))
	}
}

// persistAssistantTurn writes the terminal answer, degraded or not.
//
// Fallback turns are always persisted via AppendFallbackAssistantTurn (using
// canned fallback prose when Done.Answer is empty); non-fallback empty Done
// events (e.g. clarification) are skipped and logged at Info.
func (h *Handler) persistAssistantTurn(
	conv *domain.AugurConversation,
	requestedConvID uuid.UUID,
	userID uuid.UUID,
	tenantID uuid.UUID,
	hasTenantID bool,
	done *augurv2.DonePayload,
	output *usecase.AnswerWithRAGOutput,
	authoritativeSaved *bool,
) {
	isFallback := output != nil && output.Fallback
	fallbackCode, fallbackReason := "", ""
	if isFallback {
		fallbackCode = string(output.FallbackCategory)
		fallbackReason = output.Reason
	}

	if strings.TrimSpace(done.GetAnswer()) == "" {
		if !isFallback {
			reason := "done event produced no answer text"
			if output != nil && output.Reason != "" {
				reason = output.Reason
			}
			h.logger.Info("assistant_turn_skipped",
				slog.String("conversation_id", conv.ID.String()),
				slog.String("reason", reason))
			return
		}
		metrics.IncEmptyFallback(fallbackCode)
	}

	flushCtx, flushCancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer flushCancel()

	citations := citationsFromProto(done.GetCitations())
	related := citationsFromProto(done.GetRelatedCitations())

	var err error
	if isFallback {
		err = h.conversationUsecase.AppendFallbackAssistantTurn(
			flushCtx, conv.ID, done.GetAnswer(), citations, related, fallbackCode, fallbackReason)
	} else {
		err = h.conversationUsecase.AppendAssistantTurn(flushCtx, conv.ID, done.GetAnswer(), citations, related)
	}
	if err != nil {
		h.logger.Error("failed to persist assistant turn",
			slog.String("error", err.Error()),
			slog.Bool("fallback", isFallback))
		return
	}

	// Only the turn that mints a brand-new conversation can "link" it — a
	// continuing conversation was already linked (or deliberately never was)
	// on its first turn, and dedupe_key would just make repeat emits a no-op.
	if requestedConvID == uuid.Nil {
		h.emitConversationLinked(flushCtx, tenantID, hasTenantID, userID, conv, citations)
	}
	*authoritativeSaved = true
}

// emitConversationLinked publishes augur.conversation_linked.v1 the moment a
// brand-new Augur conversation resolves at least one ARTICLE citation.
// Canonical contract §6.4.1: AugurConversationLinked fixes the
// (conversation_id, article-derived entry_key, linked_at) tuple so Surface
// Planner v2 can compute augur_link_id. Skips silently (no metric bump) when
// preconditions for a *meaningful* event aren't met — tenant unknown or no
// article in scope — since those aren't emit attempts, just turns this
// event type doesn't apply to. Only an actual EmitAugurConversationLinked
// call that fails bumps metrics.IncEmitterFailure, per the port's
// warn-and-continue contract.
func (h *Handler) emitConversationLinked(
	ctx context.Context,
	tenantID uuid.UUID,
	hasTenantID bool,
	userID uuid.UUID,
	conv *domain.AugurConversation,
	citations []domain.AugurCitation,
) {
	if !hasTenantID {
		h.logger.Warn("skipping augur.conversation_linked.v1 emit: missing/invalid "+tenantIDHeader,
			slog.String("conversation_id", conv.ID.String()))
		return
	}
	var articleID string
	for _, c := range citations {
		if c.Kind == domain.CitationKindArticle && c.RefID != "" {
			articleID = c.RefID
			break
		}
	}
	if articleID == "" {
		return
	}

	input := usecase.AugurConversationLinkedInput{
		UserID:         userID,
		TenantID:       tenantID,
		EntryKey:       "article:" + articleID,
		LensModeID:     "default",
		ConversationID: conv.ID,
		LinkedAt:       conv.CreatedAt.UnixMilli(),
	}
	err := h.eventEmitter.EmitAugurConversationLinked(ctx, input)
	if err != nil {
		// No persisted retry queue exists yet for augur.conversation_linked.v1
		// (review MED finding, handler.go:383 — a transactional outbox is a
		// separate schema-migration change). Until then, every field the
		// event payload needs is logged here so an operator can manually
		// replay it from rask rather than losing it silently.
		h.logger.Warn("failed to emit augur.conversation_linked.v1",
			slog.String("error", err.Error()),
			slog.String("conversation_id", conv.ID.String()),
			slog.String("user_id", input.UserID.String()),
			slog.String("tenant_id", input.TenantID.String()),
			slog.String("entry_key", input.EntryKey),
			slog.String("lens_mode_id", input.LensModeID),
			slog.Int64("linked_at", input.LinkedAt))
		metrics.IncEmitterFailure(augurConversationLinkedEventType)
	}
}

// convertStreamEvent converts usecase.StreamEvent to augurv2.StreamChatResponse.
// The third return value is the DonePayload when the event is a terminal done
// event, so the caller can persist the assistant turn.
func (h *Handler) convertStreamEvent(event usecase.StreamEvent) (*augurv2.StreamChatResponse, bool, *augurv2.DonePayload) {
	switch event.Kind {
	case usecase.StreamEventKindDelta:
		delta, ok := event.Payload.(string)
		if !ok {
			return nil, true, nil
		}
		return &augurv2.StreamChatResponse{
			Kind: "delta",
			Payload: &augurv2.StreamChatResponse_Delta{
				Delta: sanitizeUTF8(delta),
			},
		}, true, nil

	case usecase.StreamEventKindMeta:
		meta, ok := event.Payload.(usecase.StreamMeta)
		if !ok {
			return nil, true, nil
		}
		citations := h.convertContextsToCitations(meta.Contexts)
		return &augurv2.StreamChatResponse{
			Kind: "meta",
			Payload: &augurv2.StreamChatResponse_Meta{
				Meta: &augurv2.MetaPayload{
					Citations: citations,
				},
			},
		}, true, nil

	case usecase.StreamEventKindDone:
		output, ok := event.Payload.(*usecase.AnswerWithRAGOutput)
		if !ok {
			return nil, false, nil
		}
		citations := h.convertCitationsToProtoCitations(output.Citations)
		related := h.convertCitationsToProtoCitations(output.RelatedCitations)
		done := &augurv2.DonePayload{
			Answer:           sanitizeUTF8(output.Answer),
			Citations:        citations,
			Intent:           output.Debug.IntentType,
			Strategy:         output.Debug.StrategyUsed,
			RelatedCitations: related,
		}
		return &augurv2.StreamChatResponse{
			Kind: "done",
			Payload: &augurv2.StreamChatResponse_Done{
				Done: done,
			},
		}, false, done

	case usecase.StreamEventKindFallback:
		reason, _ := event.Payload.(string)
		return &augurv2.StreamChatResponse{
			Kind: "fallback",
			Payload: &augurv2.StreamChatResponse_FallbackCode{
				FallbackCode: sanitizeUTF8(reason),
			},
		}, false, nil

	case usecase.StreamEventKindError:
		errMsg, _ := event.Payload.(string)
		return &augurv2.StreamChatResponse{
			Kind: "error",
			Payload: &augurv2.StreamChatResponse_ErrorMessage{
				ErrorMessage: sanitizeUTF8(errMsg),
			},
		}, false, nil

	case usecase.StreamEventKindThinking:
		thinking, ok := event.Payload.(string)
		if !ok {
			return nil, true, nil
		}
		return &augurv2.StreamChatResponse{
			Kind: "thinking",
			Payload: &augurv2.StreamChatResponse_ThinkingDelta{
				ThinkingDelta: sanitizeUTF8(thinking),
			},
		}, true, nil

	case usecase.StreamEventKindHeartbeat:
		return &augurv2.StreamChatResponse{
			Kind: "heartbeat",
			Payload: &augurv2.StreamChatResponse_Delta{
				Delta: "",
			},
		}, true, nil

	case usecase.StreamEventKindClarification:
		clarification, ok := event.Payload.(usecase.StreamClarification)
		if !ok {
			return nil, true, nil
		}
		return &augurv2.StreamChatResponse{
			Kind: "clarification",
			Payload: &augurv2.StreamChatResponse_Delta{
				Delta: sanitizeUTF8(clarification.Message),
			},
		}, false, nil

	case usecase.StreamEventKindProgress:
		progress, ok := event.Payload.(string)
		if !ok {
			return nil, true, nil
		}
		return &augurv2.StreamChatResponse{
			Kind: "progress",
			Payload: &augurv2.StreamChatResponse_Delta{
				Delta: sanitizeUTF8(progress),
			},
		}, true, nil

	default:
		h.logger.Warn("unknown stream event kind", slog.String("kind", string(event.Kind)))
		return nil, true, nil
	}
}

// uuidLikeRe matches any 8-4-4-4-12 hex pattern (canonical UUID, any version).
// Used as a defensive filter so a citation Title never carries a bare UUID
// that would leak the internal identifier into the UI's visible text.
var uuidLikeRe = regexp.MustCompile(`(?i)^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

// sanitizeCitationTitle strips a Title that is just a UUID (the historical
// label-fallback bug from ADR-926). Empty result lets the FE fall back to the
// URL's domain name or "Untitled source" — never the raw UUID.
func sanitizeCitationTitle(title string) string {
	trimmed := strings.TrimSpace(sanitizeUTF8(title))
	if trimmed == "" || uuidLikeRe.MatchString(trimmed) {
		return ""
	}
	return trimmed
}

// classifyCitation infers the Citation discriminator from the upstream
// usecase Citation. An ArticleID that parses as a UUID makes this an ARTICLE
// citation routed to /articles/<ref_id> on the FE; otherwise an https URL
// makes it a WEB citation; otherwise UNSPECIFIED, which the FE renders as a
// disabled span. The classifier deliberately ignores chunk-level UUIDs in
// ChunkID — only stable article IDs are eligible to become ref_id.
func classifyCitation(c usecase.Citation) (augurv2.CitationKind, string) {
	if c.ArticleID != "" {
		if _, err := uuid.Parse(c.ArticleID); err == nil {
			return augurv2.CitationKind_CITATION_KIND_ARTICLE, c.ArticleID
		}
	}
	if isHTTPURL(c.URL) {
		return augurv2.CitationKind_CITATION_KIND_WEB, ""
	}
	return augurv2.CitationKind_CITATION_KIND_UNSPECIFIED, ""
}

// isHTTPURL accepts only http(s) URLs so a stray UUID parked in c.URL cannot
// quietly become a WEB citation that the FE would then try to render.
func isHTTPURL(s string) bool {
	trimmed := strings.TrimSpace(s)
	return strings.HasPrefix(trimmed, "https://") || strings.HasPrefix(trimmed, "http://")
}

// convertContextsToCitations converts usecase.ContextItem slice to augurv2.Citation slice.
// This feeds the meta event, which is a preview surfaced before the LLM has
// committed to its citations. Related citations are deliberately NOT computed
// here; the done event is the single authoritative source for both lists.
func (h *Handler) convertContextsToCitations(contexts []usecase.ContextItem) []*augurv2.Citation {
	citations := make([]*augurv2.Citation, 0, len(contexts))
	for _, ctx := range contexts {
		kind := augurv2.CitationKind_CITATION_KIND_UNSPECIFIED
		refID := ""
		if ctx.ArticleID != "" {
			if _, err := uuid.Parse(ctx.ArticleID); err == nil {
				kind = augurv2.CitationKind_CITATION_KIND_ARTICLE
				refID = ctx.ArticleID
			}
		}
		if kind == augurv2.CitationKind_CITATION_KIND_UNSPECIFIED && isHTTPURL(ctx.URL) {
			kind = augurv2.CitationKind_CITATION_KIND_WEB
		}
		citations = append(citations, &augurv2.Citation{
			Url:         sanitizeUTF8(ctx.URL),
			Title:       sanitizeCitationTitle(ctx.Title),
			PublishedAt: sanitizeUTF8(ctx.PublishedAt),
			Kind:        kind,
			RefId:       refID,
		})
	}
	return citations
}

// convertCitationsToProtoCitations converts usecase.Citation slice (the LLM's
// final, grounded citations) into the wire form. Kind / RefId are inferred
// from the ArticleID propagated through the retrieval pipeline so the UI can
// route to /articles/<ref_id> instead of the legacy disabled-span fallback.
func (h *Handler) convertCitationsToProtoCitations(citations []usecase.Citation) []*augurv2.Citation {
	result := make([]*augurv2.Citation, 0, len(citations))
	for _, c := range citations {
		kind, refID := classifyCitation(c)
		result = append(result, &augurv2.Citation{
			Url:         sanitizeUTF8(c.URL),
			Title:       sanitizeCitationTitle(c.Title),
			PublishedAt: sanitizeUTF8(c.PublishedAt),
			Kind:        kind,
			RefId:       refID,
		})
	}
	return result
}

// citationsFromProto converts proto citations into domain form for persistence.
func citationsFromProto(cs []*augurv2.Citation) []domain.AugurCitation {
	if len(cs) == 0 {
		return nil
	}
	out := make([]domain.AugurCitation, 0, len(cs))
	for _, c := range cs {
		out = append(out, domain.AugurCitation{
			URL:         c.GetUrl(),
			Title:       c.GetTitle(),
			PublishedAt: c.GetPublishedAt(),
			Kind:        domainCitationKind(c.GetKind()),
			RefID:       c.GetRefId(),
		})
	}
	return out
}

// domainCitationKind translates the wire-format enum into the domain-layer
// string so the domain package does not need to import the generated proto.
func domainCitationKind(k augurv2.CitationKind) domain.CitationKind {
	switch k {
	case augurv2.CitationKind_CITATION_KIND_WEB:
		return domain.CitationKindWeb
	case augurv2.CitationKind_CITATION_KIND_ARTICLE:
		return domain.CitationKindArticle
	case augurv2.CitationKind_CITATION_KIND_SUMMARY:
		return domain.CitationKindSummary
	default:
		return domain.CitationKindUnspecified
	}
}

// protoCitationKind is the inverse of domainCitationKind, used when reading
// stored citations back out for the client.
func protoCitationKind(k domain.CitationKind) augurv2.CitationKind {
	switch k {
	case domain.CitationKindWeb:
		return augurv2.CitationKind_CITATION_KIND_WEB
	case domain.CitationKindArticle:
		return augurv2.CitationKind_CITATION_KIND_ARTICLE
	case domain.CitationKindSummary:
		return augurv2.CitationKind_CITATION_KIND_SUMMARY
	default:
		return augurv2.CitationKind_CITATION_KIND_UNSPECIFIED
	}
}

// domainCitationsToProto rebuilds a wire-format slice from persisted citations
// so GetConversation read paths return the kind / ref_id discriminator the FE
// expects without having to re-classify by hand. Title is passed through the
// same UUID-only filter that the write path applies.
func domainCitationsToProto(cs []domain.AugurCitation) []*augurv2.Citation {
	out := make([]*augurv2.Citation, 0, len(cs))
	for _, c := range cs {
		out = append(out, &augurv2.Citation{
			Url:         sanitizeUTF8(c.URL),
			Title:       sanitizeCitationTitle(c.Title),
			PublishedAt: sanitizeUTF8(c.PublishedAt),
			Kind:        protoCitationKind(c.Kind),
			RefId:       sanitizeUTF8(c.RefID),
		})
	}
	return out
}

// RetrieveContext retrieves relevant context for a query without generating an answer
func (h *Handler) RetrieveContext(
	ctx context.Context,
	req *connect.Request[augurv2.RetrieveContextRequest],
) (*connect.Response[augurv2.RetrieveContextResponse], error) {
	userID, err := extractUserID(req.Header())
	if err != nil {
		h.logger.Warn("retrieve context rejected", slog.String("error", err.Error()))
		return nil, connect.NewError(connect.CodeUnauthenticated, err)
	}

	if jwtToken := req.Header().Get("X-Alt-Backend-Token"); jwtToken != "" {
		ctx = authcontext.WithJWT(ctx, jwtToken)
	}

	query := req.Msg.GetQuery()
	if query == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("query is required"))
	}
	if runes := []rune(query); len(runes) > 4000 {
		query = string(runes[:4000])
	}

	h.logger.Info("retrieving context",
		slog.String("query", truncateForLog(query, 100)),
		slog.Int("limit", int(req.Msg.GetLimit())))

	input := usecase.RetrieveContextInput{
		Query:  query,
		UserID: userID.String(),
	}

	output, err := h.retrieveUsecase.Execute(ctx, input)
	if err != nil {
		h.logger.Error("failed to retrieve context", slog.String("error", err.Error()))
		return nil, connect.NewError(connect.CodeInternal, err)
	}

	contexts := make([]*augurv2.ContextItem, 0, len(output.Contexts))
	for _, c := range output.Contexts {
		contexts = append(contexts, &augurv2.ContextItem{
			Url:         sanitizeUTF8(c.URL),
			Title:       sanitizeUTF8(c.Title),
			PublishedAt: sanitizeUTF8(c.PublishedAt),
			Score:       c.Score,
		})
	}

	limit := int(req.Msg.GetLimit())
	if limit > 0 && limit < len(contexts) {
		contexts = contexts[:limit]
	}

	return connect.NewResponse(&augurv2.RetrieveContextResponse{
		Contexts: contexts,
	}), nil
}

// ListConversations returns the caller's chat history index (most recent first).
func (h *Handler) ListConversations(
	ctx context.Context,
	req *connect.Request[augurv2.ListConversationsRequest],
) (*connect.Response[augurv2.ListConversationsResponse], error) {
	userID, err := extractUserID(req.Header())
	if err != nil {
		return nil, connect.NewError(connect.CodeUnauthenticated, err)
	}

	limit := int(req.Msg.GetPageSize())
	var afterActivity *time.Time
	var afterID *uuid.UUID
	if token := strings.TrimSpace(req.Msg.GetPageToken()); token != "" {
		ts, id, ok := decodePageToken(token)
		if !ok {
			return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("invalid page_token"))
		}
		afterActivity = &ts
		afterID = &id
	}

	summaries, err := h.conversationUsecase.ListConversations(ctx, userID, limit, afterActivity, afterID)
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}

	resp := &augurv2.ListConversationsResponse{
		Conversations: make([]*augurv2.ConversationSummary, 0, len(summaries)),
	}
	for _, s := range summaries {
		msgCount := s.MessageCount
		if msgCount < 0 {
			msgCount = 0
		} else if msgCount > math.MaxInt32 {
			msgCount = math.MaxInt32
		}
		resp.Conversations = append(resp.Conversations, &augurv2.ConversationSummary{
			Id:                 s.ID.String(),
			Title:              sanitizeUTF8(s.Title),
			CreatedAt:          timestamppb.New(s.CreatedAt),
			LastActivityAt:     timestamppb.New(s.LastActivityAt),
			LastMessagePreview: sanitizeUTF8(s.LastMessagePreview),
			MessageCount:       int32(msgCount),
		})
	}
	if len(summaries) > 0 && len(summaries) == limit {
		last := summaries[len(summaries)-1]
		resp.NextPageToken = encodePageToken(last.LastActivityAt, last.ID)
	}
	return connect.NewResponse(resp), nil
}

// GetConversation returns every message of a single conversation.
func (h *Handler) GetConversation(
	ctx context.Context,
	req *connect.Request[augurv2.GetConversationRequest],
) (*connect.Response[augurv2.GetConversationResponse], error) {
	userID, err := extractUserID(req.Header())
	if err != nil {
		return nil, connect.NewError(connect.CodeUnauthenticated, err)
	}
	convID, err := uuid.Parse(strings.TrimSpace(req.Msg.GetId()))
	if err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, err)
	}

	conv, msgs, err := h.conversationUsecase.GetConversation(ctx, userID, convID)
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}
	if conv == nil {
		return nil, connect.NewError(connect.CodeNotFound, nil)
	}

	resp := &augurv2.GetConversationResponse{
		Id:        conv.ID.String(),
		Title:     sanitizeUTF8(conv.Title),
		CreatedAt: timestamppb.New(conv.CreatedAt),
		Messages:  make([]*augurv2.ChatMessage, 0, len(msgs)),
	}
	for _, m := range msgs {
		protoCitations := domainCitationsToProto(m.Citations)
		protoRelated := domainCitationsToProto(m.RelatedCitations)
		resp.Messages = append(resp.Messages, &augurv2.ChatMessage{
			Role:             m.Role,
			Content:          sanitizeUTF8(m.Content),
			CreatedAt:        timestamppb.New(m.CreatedAt),
			Citations:        protoCitations,
			RelatedCitations: protoRelated,
		})
	}
	return connect.NewResponse(resp), nil
}

// DeleteConversation removes a conversation and its messages.
func (h *Handler) DeleteConversation(
	ctx context.Context,
	req *connect.Request[augurv2.DeleteConversationRequest],
) (*connect.Response[augurv2.DeleteConversationResponse], error) {
	userID, err := extractUserID(req.Header())
	if err != nil {
		return nil, connect.NewError(connect.CodeUnauthenticated, err)
	}
	convID, err := uuid.Parse(strings.TrimSpace(req.Msg.GetId()))
	if err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, err)
	}
	if err := h.conversationUsecase.DeleteConversation(ctx, userID, convID); err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}
	return connect.NewResponse(&augurv2.DeleteConversationResponse{}), nil
}

// encodePageToken builds an opaque keyset-pagination token for (last_activity_at, id).
func encodePageToken(last time.Time, id uuid.UUID) string {
	return fmt.Sprintf("%d|%s", last.UnixNano(), id.String())
}

func decodePageToken(token string) (time.Time, uuid.UUID, bool) {
	parts := strings.SplitN(token, "|", 2)
	if len(parts) != 2 {
		return time.Time{}, uuid.Nil, false
	}
	ns, err := parseInt64(parts[0])
	if err != nil {
		return time.Time{}, uuid.Nil, false
	}
	id, err := uuid.Parse(parts[1])
	if err != nil {
		return time.Time{}, uuid.Nil, false
	}
	return time.Unix(0, ns).UTC(), id, true
}

func parseInt64(s string) (int64, error) {
	return strconv.ParseInt(s, 10, 64)
}

// truncateForLog limits query text in Info logs to avoid logging full user
// content. Cuts on rune boundaries so multibyte characters stay valid UTF-8.
func truncateForLog(s string, maxRunes int) string {
	if maxRunes <= 0 {
		return ""
	}
	runes := []rune(s)
	if len(runes) <= maxRunes {
		return s
	}
	return string(runes[:maxRunes]) + "..."
}

// detectLocale determines the response language based on query content.
// Uses Unicode range heuristics: if Japanese characters (Hiragana, Katakana, CJK)
// make up a significant portion, the locale is "ja"; otherwise "en".
// deriveThreadID generates a deterministic thread ID from the caller's
// userID and the first user message in the conversation. userID is mixed
// into the hash so two different users asking the same first question never
// collide on the same ConversationStore thread (data isolation).
func deriveThreadID(userID uuid.UUID, messages []*augurv2.ChatMessage) string {
	for _, msg := range messages {
		if msg.GetRole() == "user" && msg.GetContent() != "" {
			hash := sha256.Sum256([]byte(userID.String() + msg.GetContent()))
			return fmt.Sprintf("thread-%x", hash[:8])
		}
	}
	hash := sha256.Sum256([]byte(userID.String()))
	return fmt.Sprintf("thread-%x", hash[:8])
}

func detectLocale(query string) string {
	if query == "" {
		return "ja"
	}
	jaCount := 0
	total := 0
	for _, r := range query {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			total++
			if unicode.In(r, unicode.Hiragana, unicode.Katakana, unicode.Han) {
				jaCount++
			}
		}
	}
	if total == 0 {
		return "ja"
	}
	if float64(jaCount)/float64(total) > 0.3 {
		return "ja"
	}
	return "en"
}
