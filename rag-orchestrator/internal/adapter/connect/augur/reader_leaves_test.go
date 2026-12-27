package augur_test

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	augurv2 "alt/gen/proto/alt/augur/v2"
	"alt/gen/proto/alt/augur/v2/augurv2connect"

	"rag-orchestrator/internal/adapter/connect/augur"
	"rag-orchestrator/internal/domain"
	"rag-orchestrator/internal/usecase"

	"connectrpc.com/connect"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// answerScript plays the answer pipeline. Like the real one it stops when its context ends, and always closes with one Done.
type answerScript func(ctx context.Context, question string, emit func(usecase.StreamEvent)) *usecase.AnswerWithRAGOutput

func (s answerScript) Execute(context.Context, usecase.AnswerWithRAGInput) (*usecase.AnswerWithRAGOutput, error) {
	panic("not used by StreamChat")
}

func (s answerScript) Stream(ctx context.Context, input usecase.AnswerWithRAGInput) <-chan usecase.StreamEvent {
	events := make(chan usecase.StreamEvent, 4)
	go func() {
		defer close(events)
		out := s(ctx, input.Query, func(ev usecase.StreamEvent) {
			select {
			case <-ctx.Done():
			case events <- ev:
			}
		})
		select {
		case events <- usecase.StreamEvent{Kind: usecase.StreamEventKindDone, Payload: out}:
		case <-time.After(usecase.DoneSendTimeout):
		}
	}()
	return events
}

func delta(text string) usecase.StreamEvent {
	return usecase.StreamEvent{Kind: usecase.StreamEventKindDelta, Payload: text}
}

// twoPartAnswer writes the first half, waits for the gate, then finishes.
func twoPartAnswer(gate <-chan struct{}) answerScript {
	return func(ctx context.Context, _ string, emit func(usecase.StreamEvent)) *usecase.AnswerWithRAGOutput {
		emit(delta("first half, "))
		select {
		case <-ctx.Done():
			return &usecase.AnswerWithRAGOutput{}
		case <-gate:
		}
		emit(delta("second half"))
		return &usecase.AnswerWithRAGOutput{Answer: "first half, second half"}
	}
}

// conversationStore is an in-memory conversation table.
type conversationStore struct {
	mu       sync.Mutex
	convs    []domain.AugurConversation
	messages []domain.AugurMessage
}

func (s *conversationStore) CreateConversation(ctx context.Context, conv *domain.AugurConversation) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.convs = append(s.convs, *conv)
	return ctx.Err()
}

func (s *conversationStore) GetConversation(_ context.Context, id, userID uuid.UUID) (*domain.AugurConversation, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, c := range s.convs {
		if c.ID == id && c.UserID == userID {
			return &c, nil
		}
	}
	return nil, nil
}

func (s *conversationStore) AppendMessage(ctx context.Context, msg *domain.AugurMessage) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.messages = append(s.messages, *msg)
	return nil
}

func (s *conversationStore) ListMessages(ctx context.Context, conversationID uuid.UUID) ([]domain.AugurMessage, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []domain.AugurMessage
	for _, m := range s.messages {
		if m.ConversationID == conversationID {
			out = append(out, m)
		}
	}
	return out, ctx.Err()
}

func (s *conversationStore) ListSummaries(context.Context, uuid.UUID, int, *time.Time, *uuid.UUID) ([]domain.AugurConversationSummary, error) {
	return nil, nil
}

func (s *conversationStore) DeleteConversation(context.Context, uuid.UUID, uuid.UUID) error {
	return nil
}

func (s *conversationStore) saved() []domain.AugurMessage {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]domain.AugurMessage(nil), s.messages...)
}

func (s *conversationStore) answers() []domain.AugurMessage {
	var out []domain.AugurMessage
	for _, m := range s.saved() {
		if m.Role == "assistant" {
			out = append(out, m)
		}
	}
	return out
}

func newChatHandler(answer usecase.AnswerWithRAGUsecase) (*augur.Handler, *conversationStore) {
	store := &conversationStore{}
	return augur.NewHandler(answer, nil, usecase.NewAugurConversationUsecase(store, nil), nil, slog.New(slog.DiscardHandler)), store
}

func chatServer(t *testing.T, answer usecase.AnswerWithRAGUsecase) (augurv2connect.AugurServiceClient, *conversationStore) {
	t.Helper()
	handler, store := newChatHandler(answer)
	mux := http.NewServeMux()
	mux.Handle(augurv2connect.NewAugurServiceHandler(handler))
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	return augurv2connect.NewAugurServiceClient(server.Client(), server.URL), store
}

func question(userID uuid.UUID, text string) *connect.Request[augurv2.StreamChatRequest] {
	req := connect.NewRequest(&augurv2.StreamChatRequest{
		Messages: []*augurv2.ChatMessage{{Role: "user", Content: text}},
	})
	req.Header().Set("X-Alt-User-Id", userID.String())
	return req
}

// askAndLeave asks, reads until a frame of the given kind, then disconnects. It returns the conversation id.
func askAndLeave(t *testing.T, client augurv2connect.AugurServiceClient, userID uuid.UUID, text, leaveAt string) string {
	t.Helper()
	ctx, leave := context.WithCancel(t.Context())
	defer leave()
	stream, err := client.StreamChat(ctx, question(userID, text))
	require.NoError(t, err)
	var conversationID string
	for stream.Receive() {
		if id := stream.Msg().GetMeta().GetConversationId(); id != "" {
			conversationID = id
		}
		if stream.Msg().GetKind() == leaveAt {
			return conversationID
		}
	}
	t.Fatalf("stream ended before a %q frame: %v", leaveAt, stream.Err())
	return ""
}

func reopen(t *testing.T, client augurv2connect.AugurServiceClient, userID uuid.UUID, conversationID string) []*augurv2.ChatMessage {
	t.Helper()
	req := connect.NewRequest(&augurv2.GetConversationRequest{Id: conversationID})
	req.Header().Set("X-Alt-User-Id", userID.String())
	resp, err := client.GetConversation(t.Context(), req)
	require.NoError(t, err)
	return resp.Msg.GetMessages()
}

func TestStreamChat_ReaderLeavesMidAnswer_ReopeningShowsTheWholeAnswer(t *testing.T) {
	gate := make(chan struct{})
	client, store := chatServer(t, twoPartAnswer(gate))
	userID := uuid.New()

	conversationID := askAndLeave(t, client, userID, "What is the alpha report?", "delta")
	time.Sleep(200 * time.Millisecond)
	close(gate)

	require.Eventually(t, func() bool { return len(store.answers()) > 0 }, 3*time.Second, 10*time.Millisecond)
	messages := reopen(t, client, userID, conversationID)
	require.Len(t, messages, 2)
	assert.Equal(t, "What is the alpha report?", messages[0].GetContent())
	assert.Equal(t, "first half, second half", messages[1].GetContent())
	assert.Nil(t, store.answers()[0].Fallback, "a finished answer is not a degraded one")
}

func TestStreamChat_ReaderLeavesWhilePlanning_ReopeningShowsTheWholeAnswer(t *testing.T) {
	planned := make(chan struct{})
	client, store := chatServer(t, answerScript(func(ctx context.Context, _ string, emit func(usecase.StreamEvent)) *usecase.AnswerWithRAGOutput {
		emit(usecase.StreamEvent{Kind: usecase.StreamEventKindProgress, Payload: "planning"})
		select {
		case <-ctx.Done():
			return &usecase.AnswerWithRAGOutput{}
		case <-planned:
		}
		emit(delta("the answer"))
		return &usecase.AnswerWithRAGOutput{Answer: "the answer"}
	}))
	userID := uuid.New()

	conversationID := askAndLeave(t, client, userID, "What is the alpha report?", "progress")
	time.Sleep(200 * time.Millisecond)
	close(planned)

	require.Eventually(t, func() bool { return len(store.answers()) > 0 }, 3*time.Second, 10*time.Millisecond,
		"the conversation is left with a question and no answer")
	messages := reopen(t, client, userID, conversationID)
	require.Len(t, messages, 2)
	assert.Equal(t, "the answer", messages[1].GetContent())
}

func TestStreamChat_ReaderStays_GetsAndKeepsTheWholeAnswer(t *testing.T) {
	gate := make(chan struct{})
	close(gate)
	client, store := chatServer(t, twoPartAnswer(gate))

	stream, err := client.StreamChat(t.Context(), question(uuid.New(), "What is the alpha report?"))
	require.NoError(t, err)
	var done string
	for stream.Receive() {
		done = stream.Msg().GetDone().GetAnswer()
	}

	require.NoError(t, stream.Err())
	assert.Equal(t, "first half, second half", done)
	require.Len(t, store.answers(), 1)
	assert.Equal(t, "first half, second half", store.answers()[0].Content)
}

// One answer being read and one left behind may run at once; a third is refused so abandoned answers cannot pile up.
func TestStreamChat_AnswersRunningAtOncePerUserAreCapped(t *testing.T) {
	gate := make(chan struct{})
	client, store := chatServer(t, twoPartAnswer(gate))
	userID := uuid.New()

	askAndLeave(t, client, userID, "first", "delta")
	askAndLeave(t, client, userID, "second", "delta")

	refused, err := client.StreamChat(t.Context(), question(userID, "third"))
	require.NoError(t, err)
	require.False(t, refused.Receive(), "a third answer must not start")
	assert.Equal(t, connect.CodeResourceExhausted, connect.CodeOf(refused.Err()))
	assert.Len(t, store.saved(), 2, "a refused question must not leave a conversation behind")

	askAndLeave(t, client, uuid.New(), "someone else", "delta")

	close(gate)
	require.Eventually(t, func() bool { return len(store.answers()) == 3 }, 3*time.Second, 10*time.Millisecond)
	require.Eventually(t, func() bool {
		stream, err := client.StreamChat(t.Context(), question(userID, "fourth"))
		return err == nil && stream.Receive()
	}, 3*time.Second, 10*time.Millisecond, "finished answers must give their place back")
}

// chatCall runs StreamChat without a network so that it can live in a synctest bubble.
type chatCall struct {
	leave    context.CancelFunc
	finished chan struct{}
	rec      *httptest.ResponseRecorder
}

func startChat(t *testing.T, handler *augur.Handler, userID uuid.UUID) *chatCall {
	t.Helper()
	body, err := json.Marshal(map[string]any{"messages": []map[string]string{{"role": "user", "content": "What is the alpha report?"}}})
	require.NoError(t, err)
	framed := binary.BigEndian.AppendUint32([]byte{0}, uint32(len(body)))
	ctx, leave := context.WithCancel(t.Context())
	req := httptest.NewRequestWithContext(ctx, http.MethodPost, augurv2connect.AugurServiceStreamChatProcedure, bytes.NewReader(append(framed, body...)))
	req.Header.Set("Content-Type", "application/connect+json")
	req.Header.Set("X-Alt-User-Id", userID.String())
	call := &chatCall{leave: leave, finished: make(chan struct{}), rec: httptest.NewRecorder()}
	_, httpHandler := augurv2connect.NewAugurServiceHandler(handler)
	go func() {
		defer close(call.finished)
		httpHandler.ServeHTTP(call.rec, req)
	}()
	synctest.Wait()
	return call
}

func requireInterrupted(t *testing.T, store *conversationStore, content string) {
	t.Helper()
	require.Len(t, store.answers(), 1)
	answer := store.answers()[0]
	assert.Contains(t, answer.Content, content)
	require.NotNil(t, answer.Fallback, "a cut-off answer must not be stored as a finished one")
	assert.Equal(t, usecase.FallbackCodeLLMStreamFailed, answer.Fallback.Code)
}

func TestStreamChat_AbandonedAnswerEndsAtItsDeadline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		handler, store := newChatHandler(twoPartAnswer(nil))
		start := time.Now()
		call := startChat(t, handler, uuid.New())
		call.leave()

		<-call.finished

		assert.Equal(t, 10*time.Minute, time.Since(start))
		requireInterrupted(t, store, "first half, ")
	})
}

func TestStreamChat_InterruptedWhilePlanning_IsNotLeftWithoutAnAnswer(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		handler, store := newChatHandler(answerScript(func(ctx context.Context, _ string, _ func(usecase.StreamEvent)) *usecase.AnswerWithRAGOutput {
			<-ctx.Done()
			return &usecase.AnswerWithRAGOutput{}
		}))
		call := startChat(t, handler, uuid.New())
		call.leave()

		<-call.finished

		requireInterrupted(t, store, "please try again")
	})
}

func TestStreamChat_InterruptedReaderIsToldRatherThanShownAFinishedAnswer(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		handler, _ := newChatHandler(twoPartAnswer(nil))
		call := startChat(t, handler, uuid.New())

		select {
		case <-call.finished:
		case <-time.After(time.Hour):
			call.leave()
			t.Fatal("an answer that never ends must be cut off")
		}

		assert.NotContains(t, call.rec.Body.String(), `"done"`)
		assert.Contains(t, call.rec.Body.String(), `"unavailable"`)
	})
}
