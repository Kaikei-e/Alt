package usecase_test

import (
	"context"
	"log/slog"
	"testing"

	"rag-orchestrator/internal/domain"
	"rag-orchestrator/internal/usecase"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

const testStreamUserID = "11111111-1111-4111-8111-111111111111"

// collectStreamEvents drains a StreamEvent channel and returns all events.
func collectStreamEvents(ch <-chan usecase.StreamEvent) []usecase.StreamEvent {
	var events []usecase.StreamEvent
	for e := range ch {
		events = append(events, e)
	}
	return events
}

// findEvent returns the first event matching the kind.
func findEvent(events []usecase.StreamEvent, kind usecase.StreamEventKind) *usecase.StreamEvent {
	for _, e := range events {
		if e.Kind == kind {
			return &e
		}
	}
	return nil
}

// findEvents returns all events matching the kind.
func findEvents(events []usecase.StreamEvent, kind usecase.StreamEventKind) []usecase.StreamEvent {
	var matches []usecase.StreamEvent
	for _, e := range events {
		if e.Kind == kind {
			matches = append(matches, e)
		}
	}
	return matches
}

// setupStreamTest creates the standard test fixtures for stream parser tests.
func setupStreamTest(t *testing.T) (*mockRetrieveContextUsecase, *mockLLMClient, usecase.AnswerWithRAGUsecase, uuid.UUID) {
	t.Helper()
	mockRetrieve := new(mockRetrieveContextUsecase)
	mockLLM := new(mockLLMClient)
	builder := usecase.NewXMLPromptBuilder()
	testLogger := slog.New(slog.DiscardHandler)

	uc := usecase.NewAnswerWithRAGUsecase(mockRetrieve, builder, mockLLM, usecase.NewOutputValidator(0), 10, 512, 6000, "alpha-v1", "ja", testLogger, testPromptBudgetOpt())

	chunkID := uuid.New()
	mockRetrieve.On("Execute", mock.Anything, mock.Anything).Return(&usecase.RetrieveContextOutput{
		Contexts: []usecase.ContextItem{
			{
				ChunkID:         chunkID,
				ChunkText:       "Test chunk about AI",
				URL:             "http://example.com/article",
				Title:           "AI Research",
				PublishedAt:     "2025-12-25T00:00:00Z",
				Score:           0.9,
				DocumentVersion: 1,
			},
		},
	}, nil)

	return mockRetrieve, mockLLM, uc, chunkID
}

// makeLLMStream creates chunk and error channels populated with the given response chunks.
func makeLLMStream(chunks []domain.LLMStreamChunk) (<-chan domain.LLMStreamChunk, <-chan error) {
	chunkCh := make(chan domain.LLMStreamChunk, len(chunks))
	errCh := make(chan error)
	for _, c := range chunks {
		chunkCh <- c
	}
	close(chunkCh)
	close(errCh)
	return chunkCh, errCh
}

func TestStreamParser_FullJSONInSingleChunk(t *testing.T) {
	_, mockLLM, uc, chunkID := setupStreamTest(t)

	response := `{"answer": "This is the answer about AI.", "citations": [{"chunk_id":"` + chunkID.String() + `","reason":"relevant"}], "fallback": false, "reason": ""}`
	chunkCh, errCh := makeLLMStream([]domain.LLMStreamChunk{
		{Response: response, Done: false},
		{Done: true},
	})
	mockLLM.On("ChatStream", mock.Anything, mock.Anything, mock.Anything).Return(chunkCh, errCh, nil)

	events := collectStreamEvents(uc.Stream(context.Background(), usecase.AnswerWithRAGInput{Query: "what is AI?", UserID: testStreamUserID}))

	// Should have delta events containing the answer text
	deltas := findEvents(events, usecase.StreamEventKindDelta)
	assert.NotEmpty(t, deltas, "should have delta events")

	// Combine deltas to reconstruct full streamed answer
	var fullAnswer string
	for _, d := range deltas {
		fullAnswer += d.Payload.(string)
	}
	assert.Equal(t, "This is the answer about AI.", fullAnswer)

	// Should have done event
	doneEvt := findEvent(events, usecase.StreamEventKindDone)
	assert.NotNil(t, doneEvt, "should have done event")
}

func TestStreamParser_JSONChunkedAcrossMultipleTokens(t *testing.T) {
	_, mockLLM, uc, chunkID := setupStreamTest(t)

	// Simulate token-by-token streaming of a multi-sentence JSON answer long
	// enough to flush multiple provisional deltas before validation.
	expectedAnswer := "AI research advances through iterative benchmarks and careful evaluation of model outputs. Streaming provisional sentences early lets readers start reading without waiting for the entire response to finish."
	chunks := []domain.LLMStreamChunk{
		{Response: `{"answer": "AI research advances through `},
		{Response: `iterative benchmarks and careful evaluation of model outputs. `},
		{Response: `Streaming provisional sentences early lets readers start reading `},
		{Response: `without waiting for the entire response to finish.", "citations`},
		{Response: `": [{"chunk_id":"` + chunkID.String() + `"}], "fall`},
		{Response: `back": false, "reason": ""}`},
		{Done: true},
	}
	chunkCh, errCh := makeLLMStream(chunks)
	mockLLM.On("ChatStream", mock.Anything, mock.Anything, mock.Anything).Return(chunkCh, errCh, nil)

	events := collectStreamEvents(uc.Stream(context.Background(), usecase.AnswerWithRAGInput{Query: "AI research", UserID: testStreamUserID}))

	validatingIdx := -1
	doneIdx := -1
	var deltaIndices []int
	var fullAnswer string
	for i, evt := range events {
		switch evt.Kind {
		case usecase.StreamEventKindDelta:
			deltaIndices = append(deltaIndices, i)
			fullAnswer += evt.Payload.(string)
		case usecase.StreamEventKindProgress:
			if evt.Payload == "validating" && validatingIdx == -1 {
				validatingIdx = i
			}
		case usecase.StreamEventKindDone:
			doneIdx = i
		default:
		}
	}

	assert.GreaterOrEqual(t, len(deltaIndices), 2, "should progressively emit multiple provisional delta events")
	require.NotEqual(t, -1, validatingIdx, "should emit progress=validating")
	for _, idx := range deltaIndices {
		assert.Less(t, idx, validatingIdx, "provisional deltas must arrive before progress=validating")
		assert.Less(t, idx, doneIdx, "no delta may arrive after done")
	}
	assert.Equal(t, expectedAnswer, fullAnswer)

	doneEvt := findEvent(events, usecase.StreamEventKindDone)
	require.NotNil(t, doneEvt, "should have done event")
	doneOut := doneEvt.Payload.(*usecase.AnswerWithRAGOutput)
	assert.Equal(t, expectedAnswer, doneOut.Answer)
}

func TestStreamParser_ClosingQuoteAtChunkBoundary_NoJSONTailLeak(t *testing.T) {
	_, mockLLM, uc, chunkID := setupStreamTest(t)

	expectedAnswer := "AI research systems stream answers incrementally without leaking trailing JSON metadata."
	// Closing quote of "answer" lands at the exact end of chunk 2.
	chunks := []domain.LLMStreamChunk{
		{Response: `{"answer":"AI research systems stream answers incrementally `},
		{Response: `without leaking trailing JSON metadata."`},
		{Response: `,"citations":[{"chunk_id":"` + chunkID.String() + `","reason":"relevant"}],"fallback":false,"reason":""}`},
		{Done: true},
	}
	chunkCh, errCh := makeLLMStream(chunks)
	mockLLM.On("ChatStream", mock.Anything, mock.Anything, mock.Anything).Return(chunkCh, errCh, nil)

	events := collectStreamEvents(uc.Stream(context.Background(), usecase.AnswerWithRAGInput{Query: "AI research", UserID: testStreamUserID}))

	deltas := findEvents(events, usecase.StreamEventKindDelta)
	require.NotEmpty(t, deltas)
	var fullAnswer string
	for _, d := range deltas {
		fullAnswer += d.Payload.(string)
	}

	assert.NotContains(t, fullAnswer, `"citations"`, "JSON tail must not leak into streamed deltas")
	assert.NotContains(t, fullAnswer, `"fallback"`, "JSON tail must not leak into streamed deltas")
	assert.Equal(t, expectedAnswer, fullAnswer)

	doneEvt := findEvent(events, usecase.StreamEventKindDone)
	require.NotNil(t, doneEvt)
	doneOut := doneEvt.Payload.(*usecase.AnswerWithRAGOutput)
	assert.False(t, doneOut.Fallback)
	assert.Equal(t, expectedAnswer, doneOut.Answer)
}

func TestStreamParser_EscapedCharactersInAnswer(t *testing.T) {
	_, mockLLM, uc, _ := setupStreamTest(t)

	// JSON with escaped characters: newlines, quotes, backslashes
	response := `{"answer": "Line 1\nLine 2\n\"quoted\" and C:\\path", "citations": [], "fallback": false, "reason": ""}`
	chunkCh, errCh := makeLLMStream([]domain.LLMStreamChunk{
		{Response: response, Done: false},
		{Done: true},
	})
	mockLLM.On("ChatStream", mock.Anything, mock.Anything, mock.Anything).Return(chunkCh, errCh, nil)

	events := collectStreamEvents(uc.Stream(context.Background(), usecase.AnswerWithRAGInput{Query: "test", UserID: testStreamUserID}))

	deltas := findEvents(events, usecase.StreamEventKindDelta)
	var fullAnswer string
	for _, d := range deltas {
		fullAnswer += d.Payload.(string)
	}

	assert.Contains(t, fullAnswer, "Line 1\nLine 2")
	assert.Contains(t, fullAnswer, "\"quoted\"")
	assert.Contains(t, fullAnswer, "C:\\path")
}

func TestStreamParser_EscapeSplitAcrossChunks(t *testing.T) {
	_, mockLLM, uc, _ := setupStreamTest(t)

	// The escape sequence \n is split across two chunks: "\" in one, "n" in the next.
	// The streaming parser correctly handles this by buffering the backslash.
	chunks := []domain.LLMStreamChunk{
		{Response: `{"answer": "Line 1\`},
		{Response: `nLine 2", "citations": [], "fallback": false, "reason": ""}`},
		{Done: true},
	}
	chunkCh, errCh := makeLLMStream(chunks)
	mockLLM.On("ChatStream", mock.Anything, mock.Anything, mock.Anything).Return(chunkCh, errCh, nil)

	events := collectStreamEvents(uc.Stream(context.Background(), usecase.AnswerWithRAGInput{Query: "test escape split", UserID: testStreamUserID}))

	deltas := findEvents(events, usecase.StreamEventKindDelta)
	var fullAnswer string
	for _, d := range deltas {
		fullAnswer += d.Payload.(string)
	}
	// The streaming parser unescapes JSON sequences inline, so \n becomes actual newline
	assert.Contains(t, fullAnswer, "Line 1")
	assert.Contains(t, fullAnswer, "Line 2")

	// Verify the done event completed successfully (answer was validated)
	doneEvt := findEvent(events, usecase.StreamEventKindDone)
	assert.NotNil(t, doneEvt, "stream should complete successfully despite split escape")
}

func TestStreamParser_FallbackResponse(t *testing.T) {
	_, mockLLM, uc, _ := setupStreamTest(t)

	response := `{"answer": "", "citations": [], "fallback": true, "reason": "insufficient context"}`
	chunkCh, errCh := makeLLMStream([]domain.LLMStreamChunk{
		{Response: response, Done: false},
		{Done: true},
	})
	mockLLM.On("ChatStream", mock.Anything, mock.Anything, mock.Anything).Return(chunkCh, errCh, nil)

	events := collectStreamEvents(uc.Stream(context.Background(), usecase.AnswerWithRAGInput{Query: "test", UserID: testStreamUserID}))

	fallbackEvt := findEvent(events, usecase.StreamEventKindFallback)
	assert.NotNil(t, fallbackEvt, "fallback response should emit fallback event")
}

func TestStreamParser_EmptyQuery(t *testing.T) {
	_, _, uc, _ := setupStreamTest(t)

	events := collectStreamEvents(uc.Stream(context.Background(), usecase.AnswerWithRAGInput{Query: "", UserID: testStreamUserID}))

	errorEvt := findEvent(events, usecase.StreamEventKindError)
	assert.NotNil(t, errorEvt, "empty query should emit error event")
	assert.Equal(t, "query is required", errorEvt.Payload)
}

func TestStreamParser_WhitespaceQuery(t *testing.T) {
	_, _, uc, _ := setupStreamTest(t)

	events := collectStreamEvents(uc.Stream(context.Background(), usecase.AnswerWithRAGInput{Query: "   ", UserID: testStreamUserID}))

	errorEvt := findEvent(events, usecase.StreamEventKindError)
	assert.NotNil(t, errorEvt, "whitespace-only query should emit error event")
}

func TestStreamParser_LLMStreamSetupError(t *testing.T) {
	_, mockLLM, uc, _ := setupStreamTest(t)

	mockLLM.On("ChatStream", mock.Anything, mock.Anything, mock.Anything).Return(nil, nil, assert.AnError)

	events := collectStreamEvents(uc.Stream(context.Background(), usecase.AnswerWithRAGInput{Query: "test", UserID: testStreamUserID}))

	fallbackEvt := findEvent(events, usecase.StreamEventKindFallback)
	assert.NotNil(t, fallbackEvt, "LLM stream setup failure should produce fallback")
}

func TestStreamParser_LLMStreamError(t *testing.T) {
	_, mockLLM, uc, _ := setupStreamTest(t)

	chunkCh := make(chan domain.LLMStreamChunk)
	errCh := make(chan error, 1)
	errCh <- assert.AnError
	close(chunkCh)
	close(errCh)

	mockLLM.On("ChatStream", mock.Anything, mock.Anything, mock.Anything).Return((<-chan domain.LLMStreamChunk)(chunkCh), (<-chan error)(errCh), nil)

	events := collectStreamEvents(uc.Stream(context.Background(), usecase.AnswerWithRAGInput{Query: "test", UserID: testStreamUserID}))

	fallbackEvt := findEvent(events, usecase.StreamEventKindFallback)
	assert.NotNil(t, fallbackEvt, "LLM stream error should produce fallback")
}

func TestStreamParser_ThinkingEventsForwarded(t *testing.T) {
	_, mockLLM, uc, chunkID := setupStreamTest(t)

	response := `{"answer": "Answer text", "citations": [{"chunk_id":"` + chunkID.String() + `"}], "fallback": false, "reason": ""}`
	chunks := []domain.LLMStreamChunk{
		{Thinking: "Let me think about this...", Response: ""},
		{Thinking: "Analyzing the context...", Response: ""},
		{Response: response},
		{Done: true},
	}
	chunkCh, errCh := makeLLMStream(chunks)
	mockLLM.On("ChatStream", mock.Anything, mock.Anything, mock.Anything).Return(chunkCh, errCh, nil)

	events := collectStreamEvents(uc.Stream(context.Background(), usecase.AnswerWithRAGInput{Query: "test thinking", UserID: testStreamUserID}))

	thinkingEvents := findEvents(events, usecase.StreamEventKindThinking)
	// First thinking event is the pre-retrieval one, then the two LLM thinking events
	assert.GreaterOrEqual(t, len(thinkingEvents), 3, "should forward thinking events from LLM plus initial thinking")
}

func TestStreamParser_EventSequence(t *testing.T) {
	_, mockLLM, uc, chunkID := setupStreamTest(t)

	response := `{"answer": "The answer", "citations": [{"chunk_id":"` + chunkID.String() + `"}], "fallback": false, "reason": ""}`
	chunkCh, errCh := makeLLMStream([]domain.LLMStreamChunk{
		{Response: response},
		{Done: true},
	})
	mockLLM.On("ChatStream", mock.Anything, mock.Anything, mock.Anything).Return(chunkCh, errCh, nil)

	events := collectStreamEvents(uc.Stream(context.Background(), usecase.AnswerWithRAGInput{Query: "test sequence", UserID: testStreamUserID}))

	// Verify event sequence order
	var kinds []usecase.StreamEventKind
	for _, e := range events {
		kinds = append(kinds, e.Kind)
	}

	// Expected sequence: thinking → progress(searching) → progress(generating) → meta → delta(s) → done
	assert.Equal(t, usecase.StreamEventKindThinking, kinds[0], "first should be thinking")

	// Find positions of key events
	progressIdx := -1
	metaIdx := -1
	deltaIdx := -1
	doneIdx := -1
	for i, k := range kinds {
		switch k {
		case usecase.StreamEventKindProgress:
			if progressIdx == -1 {
				progressIdx = i
			}
		case usecase.StreamEventKindMeta:
			metaIdx = i
		case usecase.StreamEventKindDelta:
			if deltaIdx == -1 {
				deltaIdx = i
			}
		case usecase.StreamEventKindDone:
			doneIdx = i
		default:
		}
	}

	assert.Positive(t, progressIdx, "progress should come after thinking")
	assert.Greater(t, metaIdx, progressIdx, "meta should come after progress")
	assert.Greater(t, deltaIdx, metaIdx, "delta should come after meta")
	assert.Greater(t, doneIdx, deltaIdx, "done should be last")
}

func TestStreamParser_UnescapedQuoteInAnswer(t *testing.T) {
	_, mockLLM, uc, chunkID := setupStreamTest(t)

	// Simulate Ollama structured output bug: model generates HTML with unescaped
	// quotes inside the answer field. The closing " of answer comes before
	// ,"citations" — the parser must NOT stop at the embedded unescaped ".
	//
	// Bug example from real logs:
	//   {"answer":"...`<meta property="og:title"...","citations":[...]}
	// The parser was stopping at the " after property= treating it as end of answer.
	response := `{"answer":"OGタグは<meta property="og:title" content="タイトル">で設定します。","citations":[{"chunk_id":"` + chunkID.String() + `"}],"fallback":false,"reason":""}`
	chunkCh, errCh := makeLLMStream([]domain.LLMStreamChunk{
		{Response: response, Done: false},
		{Done: true},
	})
	mockLLM.On("ChatStream", mock.Anything, mock.Anything, mock.Anything).Return(chunkCh, errCh, nil)

	events := collectStreamEvents(uc.Stream(context.Background(), usecase.AnswerWithRAGInput{Query: "OGタグとは", UserID: testStreamUserID}))

	deltas := findEvents(events, usecase.StreamEventKindDelta)
	var fullAnswer string
	for _, d := range deltas {
		fullAnswer += d.Payload.(string)
	}

	// The full answer should contain the complete text, not be truncated at the first unescaped quote
	assert.Contains(t, fullAnswer, "OGタグは")
	assert.Contains(t, fullAnswer, "で設定します。", "answer should not be truncated at the unescaped quote")
}

func TestStreamParser_UnescapedQuoteChunked(t *testing.T) {
	_, mockLLM, uc, chunkID := setupStreamTest(t)

	// Same bug but split across chunks — the unescaped " arrives at a chunk boundary
	chunks := []domain.LLMStreamChunk{
		{Response: `{"answer":"HTMLの<meta property=`},
		{Response: `"og:title" content=`},
		{Response: `"タイトル">です。","citations":[{"chunk_id":"`},
		{Response: chunkID.String() + `"}],"fallback":false,"reason":""}`},
		{Done: true},
	}
	chunkCh, errCh := makeLLMStream(chunks)
	mockLLM.On("ChatStream", mock.Anything, mock.Anything, mock.Anything).Return(chunkCh, errCh, nil)

	events := collectStreamEvents(uc.Stream(context.Background(), usecase.AnswerWithRAGInput{Query: "HTMLタグ", UserID: testStreamUserID}))

	deltas := findEvents(events, usecase.StreamEventKindDelta)
	var fullAnswer string
	for _, d := range deltas {
		fullAnswer += d.Payload.(string)
	}

	assert.Contains(t, fullAnswer, "です。", "chunked answer should not be truncated at unescaped quote boundary")
}

func TestStreamParser_ContextCancellation(t *testing.T) {
	_, mockLLM, uc, _ := setupStreamTest(t)

	// Create a slow stream that blocks
	chunkCh := make(chan domain.LLMStreamChunk) // unbuffered, will block
	errCh := make(chan error)
	mockLLM.On("ChatStream", mock.Anything, mock.Anything, mock.Anything).Return((<-chan domain.LLMStreamChunk)(chunkCh), (<-chan error)(errCh), nil)

	ctx, cancel := context.WithCancel(context.Background())

	eventCh := uc.Stream(ctx, usecase.AnswerWithRAGInput{Query: "test cancel", UserID: testStreamUserID})

	// Read the initial thinking event
	first := <-eventCh
	assert.Equal(t, usecase.StreamEventKindThinking, first.Kind, "first event should still be the Cloudflare-524 thinking event")

	// Cancel context
	cancel()

	// The channel must still drain and close (this range terminates only when
	// Stream's internal goroutine closes it) — a stuck goroutine would hang
	// this test until the package-level `go test` timeout fails it.
	events := collectStreamEvents(eventCh)
	require.NotEmpty(t, events, "cancellation must still yield the terminal Done event")

	// Invariant (see rag_answer_stream.go): exactly one Done event, and it is
	// always the last event emitted before the channel closes.
	lastEvent := events[len(events)-1]
	assert.Equal(t, usecase.StreamEventKindDone, lastEvent.Kind, "last event on cancellation must be Done")
	doneEvents := findEvents(events, usecase.StreamEventKindDone)
	assert.Len(t, doneEvents, 1, "exactly one Done event must be emitted per invariant")

	// Cancellation short-circuits before any answer content is produced, so
	// the Done payload must reflect "nothing was produced", not a real answer.
	output, ok := lastEvent.Payload.(*usecase.AnswerWithRAGOutput)
	require.True(t, ok, "Done payload must be *AnswerWithRAGOutput")
	assert.Empty(t, output.Answer, "cancelled stream must not report a synthesized answer")

	// No content should have been emitted after the cancellation point.
	assert.Empty(t, findEvents(events, usecase.StreamEventKindDelta), "cancelled stream must not emit delta content")
}
