package usecase_test

import (
	"context"
	"log/slog"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"rag-orchestrator/internal/domain"
	"rag-orchestrator/internal/usecase"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

const testHybridDefaultUserID = "11111111-1111-4111-8111-111111111111"

// buildLongJapaneseAnswer returns a ~700-rune multi-sentence Japanese answer
// with paragraph breaks and natural sentence boundaries for token-by-token
// hybrid streaming tests.
func buildLongJapaneseAnswer() string {
	return strings.Join([]string{
		"ストリーミング配信の応答改善により、利用者は最初の段落を1秒未満で読み始められるようになりました[1]。従来の既定プロファイルでは、モデルから最初のトークンが約480ミリ秒で届いているにもかかわらず、完了まで約13秒間すべての本文を内部に溜め込んでいました[1]。その結果、記事指定の質問では画面が長いあいだ待機表示のまま止まり、実際の生成速度よりもはるかに遅く感じられていました。",
		"新しいハイブリッド方式では、既定プロファイルを含むすべての受容プロファイルが段落および文末の境界で暫定デルタを逐次送出します[2]。検証フェーズに入る前に本文が複数回に分けて届くため、体感の初動速度が大きく向上します[2]。生成された本文に品質上の問題がない場合は、暫定デルタの連結結果がそのまま最終回答と一致し、末尾で全文を二重送信することもありません。",
		"一方で、検証の結果として再試行が必要になった場合には、検証完了の直後にrefining進捗を通知して以降のデルタ送出を停止します[1]。再生成が完了した段階でdoneイベントに確定版の本文を載せて返すことで、フロントエンドは暫定表示を確定回答へ安全に置き換えられます[2]。このように初動の速さと検証後の品質保証を両立できます。",
		"さらに、JSONの閉じ引用符がチャンク境界に一致した場合でも、後続のcitations配列などの制御文字列が本文へ漏れ出さないように増分パーサーが境界を保留して判定します[1]。これにより、単一トークン単位の細かい配信であっても本文の欠損や破損を防ぎ、記事指定の応答品質と表示の安定性を一貫して維持できます[2]。",
	}, "\n\n")
}

// splitIntoRuneChunks splits s into chunks of at most chunkRunes runes each.
func splitIntoRuneChunks(s string, chunkRunes int) []string {
	runes := []rune(s)
	var out []string
	for i := 0; i < len(runes); i += chunkRunes {
		end := i + chunkRunes
		if end > len(runes) {
			end = len(runes)
		}
		out = append(out, string(runes[i:end]))
	}
	return out
}

func setupHybridDefaultTest(t *testing.T) (*mockRetrieveContextUsecase, *mockLLMClient, usecase.AnswerWithRAGUsecase, uuid.UUID, uuid.UUID) {
	t.Helper()
	mockRetrieve := new(mockRetrieveContextUsecase)
	mockLLM := new(mockLLMClient)
	testLogger := slog.New(slog.DiscardHandler)

	uc := usecase.NewAnswerWithRAGUsecase(
		mockRetrieve,
		usecase.NewXMLPromptBuilder(),
		mockLLM,
		usecase.NewOutputValidator(0),
		10, 512, 6000,
		"alpha-v1", "ja",
		testLogger,
		testPromptBudgetOpt(),
		usecase.WithHeartbeatInterval(10*time.Millisecond),
		usecase.WithQueryClassifier(usecase.NewQueryClassifier(nil, 0)),
	)

	firstChunkID := uuid.New()
	secondChunkID := uuid.New()
	mockRetrieve.On("Execute", mock.Anything, mock.Anything).Return(&usecase.RetrieveContextOutput{
		Contexts: []usecase.ContextItem{
			{
				ChunkID:         firstChunkID,
				ChunkText:       "ストリーミング配信の応答改善と増分パーサーの境界処理に関する記事本文。",
				URL:             "https://example.com/streaming-1",
				Title:           "Streaming Delivery Improvement",
				PublishedAt:     "2026-04-01T00:00:00Z",
				Score:           0.92,
				DocumentVersion: 1,
			},
			{
				ChunkID:         secondChunkID,
				ChunkText:       "ハイブリッド方式では暫定デルタと検証後の確定置換を両立します。",
				URL:             "https://example.com/streaming-2",
				Title:           "Hybrid Streaming Design",
				PublishedAt:     "2026-04-02T00:00:00Z",
				Score:           0.88,
				DocumentVersion: 1,
			},
		},
	}, nil)

	return mockRetrieve, mockLLM, uc, firstChunkID, secondChunkID
}

// startGatedTokenStream launches a fake ChatStream that emits prefixCount
// chunks immediately, then waits until releaseTail is closed before sending
// the remaining chunks and Done=true. This proves the first provisional delta
// is emitted while generation is still in flight (well before chunk.Done).
func startGatedTokenStream(chunks []string, prefixCount int) (<-chan domain.LLMStreamChunk, <-chan error, chan struct{}) {
	chunkCh := make(chan domain.LLMStreamChunk)
	errCh := make(chan error)
	releaseTail := make(chan struct{})

	go func() {
		defer close(chunkCh)
		defer close(errCh)
		for i, c := range chunks {
			if i == prefixCount {
				<-releaseTail
			}
			chunkCh <- domain.LLMStreamChunk{Response: c}
		}
		chunkCh <- domain.LLMStreamChunk{Done: true}
	}()

	return chunkCh, errCh, releaseTail
}

// collectWithEarlyDeltaGate reads stream events while gating the producer tail
// until the first content delta arrives (or timeout expires). It always
// releases the gate and drains the channel so goroutines never leak.
func collectWithEarlyDeltaGate(
	t *testing.T,
	eventCh <-chan usecase.StreamEvent,
	releaseTail chan struct{},
	earlyTimeout time.Duration,
) (events []usecase.StreamEvent, gotEarlyDelta bool) {
	t.Helper()
	released := false
	releaseOnce := func() {
		if !released {
			released = true
			close(releaseTail)
		}
	}
	defer releaseOnce()

	timer := time.NewTimer(earlyTimeout)
	defer timer.Stop()

	for !released {
		select {
		case evt, ok := <-eventCh:
			if !ok {
				return events, gotEarlyDelta
			}
			events = append(events, evt)
			if evt.Kind == usecase.StreamEventKindDelta {
				gotEarlyDelta = true
				releaseOnce()
			}
		case <-timer.C:
			// Producer is still holding the remaining ~75% of chunks;
			// release now so the stream finishes cleanly and we can inspect all events.
			releaseOnce()
		}
	}

	for evt := range eventCh {
		events = append(events, evt)
	}
	return events, gotEarlyDelta
}

func assertDefaultHybridInvariants(
	t *testing.T,
	events []usecase.StreamEvent,
	gotEarlyDelta bool,
	expectedAnswer string,
) *usecase.AnswerWithRAGOutput {
	t.Helper()

	assert.True(t, gotEarlyDelta, "first content delta must arrive early before remaining token chunks are emitted")

	var (
		deltas        []string
		deltaIndices  []int
		validatingIdx = -1
		refiningIdx   = -1
		doneIdx       = -1
		doneCount     = 0
		doneOut       *usecase.AnswerWithRAGOutput
	)
	for i, evt := range events {
		switch evt.Kind {
		case usecase.StreamEventKindDelta:
			deltas = append(deltas, evt.Payload.(string))
			deltaIndices = append(deltaIndices, i)
		case usecase.StreamEventKindProgress:
			if stage, ok := evt.Payload.(string); ok {
				if stage == "validating" && validatingIdx == -1 {
					validatingIdx = i
				}
				if stage == "refining" && refiningIdx == -1 {
					refiningIdx = i
				}
			}
		case usecase.StreamEventKindDone:
			doneCount++
			doneIdx = i
			if out, ok := evt.Payload.(*usecase.AnswerWithRAGOutput); ok {
				doneOut = out
			}
		default:
		}
	}

	require.GreaterOrEqual(t, len(deltas), 2, "expected at least two provisional content deltas for ~700-rune answer")
	assert.Less(t, utf8.RuneCountInString(deltas[0]), utf8.RuneCountInString(expectedAnswer)/2,
		"first delta should be an early prefix, not the bulk of the answer")

	require.NotEqual(t, -1, validatingIdx, "expected progress=validating event")
	for _, idx := range deltaIndices {
		assert.Less(t, idx, validatingIdx, "all content deltas must arrive before progress=validating (no full-answer re-send at the end)")
		assert.Less(t, idx, doneIdx, "no content delta may arrive after done")
	}

	assert.Equal(t, -1, refiningIdx, "accepted answer must not emit spurious progress=refining")
	require.Equal(t, 1, doneCount, "exactly one Done event must be emitted")
	assert.Equal(t, len(events)-1, doneIdx, "Done must be the final event in the stream")
	require.NotNil(t, doneOut, "Done payload must be *AnswerWithRAGOutput")
	assert.False(t, doneOut.Fallback, "accepted answer must not be a fallback")

	concatenated := strings.Join(deltas, "")
	assert.Equal(t, expectedAnswer, doneOut.Answer, "done.answer must equal expected answer")
	assert.Equal(t, doneOut.Answer, concatenated, "concatenated provisional deltas must equal done.answer when no retry happens")

	return doneOut
}

func TestStream_DefaultProfile_StreamsProvisionalDeltasTokenByToken(t *testing.T) {
	_, mockLLM, uc, firstChunkID, secondChunkID := setupHybridDefaultTest(t)

	answer := buildLongJapaneseAnswer()
	require.GreaterOrEqual(t, utf8.RuneCountInString(answer), 600, "test fixture should be ~700 runes")

	jsonPayload := `{"answer":"` + strings.ReplaceAll(answer, "\n", `\n`) + `","citations":[{"chunk_id":"` +
		firstChunkID.String() + `","reason":"first"},{"chunk_id":"` +
		secondChunkID.String() + `","reason":"second"}],"fallback":false,"reason":""}`
	chunks := splitIntoRuneChunks(jsonPayload, 6)
	require.Greater(t, len(chunks), 80)

	// Hold back ~75% of chunks until the first delta is emitted.
	prefixCount := len(chunks) / 4
	chunkCh, errCh, releaseTail := startGatedTokenStream(chunks, prefixCount)
	mockLLM.On("ChatStream", mock.Anything, mock.Anything, mock.Anything).Return(chunkCh, errCh, nil)

	// Plain Japanese query that maps to IntentGeneral -> default acceptance profile.
	events, gotEarlyDelta := collectWithEarlyDeltaGate(
		t,
		uc.Stream(context.Background(), usecase.AnswerWithRAGInput{
			Query:  "ストリーミング配信の応答改善をまとめて",
			UserID: testHybridDefaultUserID,
		}),
		releaseTail,
		300*time.Millisecond,
	)

	doneOut := assertDefaultHybridInvariants(t, events, gotEarlyDelta, answer)
	assert.Equal(t, string(usecase.IntentGeneral), doneOut.Debug.IntentType)
	assert.Len(t, doneOut.Citations, 2)
	mockLLM.AssertNotCalled(t, "Chat", mock.Anything, mock.Anything, mock.Anything)
}

func TestStream_ArticleScopedDefaultProfile_StreamsProvisionalDeltas(t *testing.T) {
	_, mockLLM, uc, firstChunkID, secondChunkID := setupHybridDefaultTest(t)

	answer := buildLongJapaneseAnswer()
	jsonPayload := `{"answer":"` + strings.ReplaceAll(answer, "\n", `\n`) + `","citations":[{"chunk_id":"` +
		firstChunkID.String() + `","reason":"first"},{"chunk_id":"` +
		secondChunkID.String() + `","reason":"second"}],"fallback":false,"reason":""}`
	chunks := splitIntoRuneChunks(jsonPayload, 6)

	prefixCount := len(chunks) / 4
	chunkCh, errCh, releaseTail := startGatedTokenStream(chunks, prefixCount)
	mockLLM.On("ChatStream", mock.Anything, mock.Anything, mock.Anything).Return(chunkCh, errCh, nil)

	// Article-scoped query without detail sub-intent -> default acceptance profile.
	articleQuery := "Regarding the article: Streaming Architecture [articleId: 22222222-2222-4222-8222-222222222222]\n\nQuestion:\nこの記事の要点をまとめて"
	events, gotEarlyDelta := collectWithEarlyDeltaGate(
		t,
		uc.Stream(context.Background(), usecase.AnswerWithRAGInput{
			Query:  articleQuery,
			UserID: testHybridDefaultUserID,
		}),
		releaseTail,
		300*time.Millisecond,
	)

	doneOut := assertDefaultHybridInvariants(t, events, gotEarlyDelta, answer)
	assert.Equal(t, string(usecase.IntentArticleScoped), doneOut.Debug.IntentType)
	mockLLM.AssertNotCalled(t, "Chat", mock.Anything, mock.Anything, mock.Anything)
}

func TestStream_DefaultProfile_PreservesAcceptanceSemantics_NoSpuriousRefining(t *testing.T) {
	t.Run("zero citations and short answer accepted without retry or refining", func(t *testing.T) {
		_, mockLLM, uc, _, _ := setupHybridDefaultTest(t)

		// Short (~60 runes, < 240 detail acceptMinRunes) with zero citations (minCitations=0).
		// On default profile this is accepted immediately, even though shouldRetryGeneratedAnswer
		// sees len(Citations)==0; stream MUST NOT emit a spurious progress=refining event.
		answer := "ストリーミング配信では暫定デルタを文末ごとに送出し、初動の待機時間を大幅に短縮します。最終確定は完了イベントで行います。"
		jsonPayload := `{"answer":"` + answer + `","citations":[],"fallback":false,"reason":""}`
		chunks := splitIntoRuneChunks(jsonPayload, 6)
		llmChunks := make([]domain.LLMStreamChunk, 0, len(chunks)+1)
		for _, c := range chunks {
			llmChunks = append(llmChunks, domain.LLMStreamChunk{Response: c})
		}
		llmChunks = append(llmChunks, domain.LLMStreamChunk{Done: true})

		chunkCh, errCh := makeLLMStream(llmChunks)
		mockLLM.On("ChatStream", mock.Anything, mock.Anything, mock.Anything).Return(chunkCh, errCh, nil)

		events := collectStreamEvents(uc.Stream(context.Background(), usecase.AnswerWithRAGInput{
			Query:  "ストリーミング配信の応答改善をまとめて",
			UserID: testHybridDefaultUserID,
		}))

		validatingIdx := -1
		refiningIdx := -1
		var deltaIndices []int
		var deltaText strings.Builder
		for i, evt := range events {
			switch evt.Kind {
			case usecase.StreamEventKindDelta:
				deltaIndices = append(deltaIndices, i)
				deltaText.WriteString(evt.Payload.(string))
			case usecase.StreamEventKindProgress:
				if evt.Payload == "validating" && validatingIdx == -1 {
					validatingIdx = i
				}
				if evt.Payload == "refining" && refiningIdx == -1 {
					refiningIdx = i
				}
			default:
			}
		}

		require.NotEmpty(t, deltaIndices, "expected provisional delta(s)")
		require.NotEqual(t, -1, validatingIdx, "expected progress=validating")
		for _, idx := range deltaIndices {
			assert.Less(t, idx, validatingIdx, "deltas must be emitted before validating, not re-sent at the end")
		}
		assert.Equal(t, -1, refiningIdx, "accepted zero-citation default answer must not emit spurious progress=refining")

		doneCount, doneOut := countDone(events)
		assert.Equal(t, 1, doneCount)
		require.NotNil(t, doneOut)
		assert.False(t, doneOut.Fallback)
		assert.Equal(t, answer, doneOut.Answer)
		assert.Equal(t, doneOut.Answer, deltaText.String())
		mockLLM.AssertNotCalled(t, "Chat", mock.Anything, mock.Anything, mock.Anything)
	})

	t.Run("recovered truncated JSON accepted on default profile", func(t *testing.T) {
		_, mockLLM, uc, _, _ := setupHybridDefaultTest(t)

		// Missing closing JSON fields -> OutputValidator recovers with Reason="recovered_from_truncated_json".
		// Default profile has rejectTruncatedJSON=false, so this must be accepted without retry.
		answer := "ストリーミング配信の応答改善によって初動表示が速くなりました。全文を待たずに最初の文から順次表示されます。"
		truncatedPayload := `{"answer":"` + answer + `","citations":[{"chunk_id":"unterminated`
		chunks := splitIntoRuneChunks(truncatedPayload, 6)
		llmChunks := make([]domain.LLMStreamChunk, 0, len(chunks)+1)
		for _, c := range chunks {
			llmChunks = append(llmChunks, domain.LLMStreamChunk{Response: c})
		}
		llmChunks = append(llmChunks, domain.LLMStreamChunk{Done: true})

		chunkCh, errCh := makeLLMStream(llmChunks)
		mockLLM.On("ChatStream", mock.Anything, mock.Anything, mock.Anything).Return(chunkCh, errCh, nil)

		events := collectStreamEvents(uc.Stream(context.Background(), usecase.AnswerWithRAGInput{
			Query:  "ストリーミング配信の応答改善をまとめて",
			UserID: testHybridDefaultUserID,
		}))

		validatingIdx := -1
		refiningIdx := -1
		var deltaIndices []int
		for i, evt := range events {
			if evt.Kind == usecase.StreamEventKindDelta {
				deltaIndices = append(deltaIndices, i)
			}
			if evt.Kind == usecase.StreamEventKindProgress {
				if evt.Payload == "validating" && validatingIdx == -1 {
					validatingIdx = i
				}
				if evt.Payload == "refining" && refiningIdx == -1 {
					refiningIdx = i
				}
			}
		}

		require.NotEmpty(t, deltaIndices)
		require.NotEqual(t, -1, validatingIdx)
		for _, idx := range deltaIndices {
			assert.Less(t, idx, validatingIdx, "all deltas must precede progress=validating")
		}
		assert.Equal(t, -1, refiningIdx, "accepted truncated-JSON default answer must not emit progress=refining")

		doneCount, doneOut := countDone(events)
		assert.Equal(t, 1, doneCount)
		require.NotNil(t, doneOut)
		assert.False(t, doneOut.Fallback)
		assert.Equal(t, answer, doneOut.Answer)
		mockLLM.AssertNotCalled(t, "Chat", mock.Anything, mock.Anything, mock.Anything)
	})
}

func TestStream_DefaultProfile_CorrectiveRetry_EmitsRefiningAndReplacesViaDone(t *testing.T) {
	_, mockLLM, uc, firstChunkID, _ := setupHybridDefaultTest(t)

	// Initial answer triggers context_insufficiency_disclaimer (<= 260 runes, starts with Japanese disclaimer),
	// which causes answerAccepted=false and triggers corrective retry on the default profile (maxRetries=1).
	provisionalDisclaimer := "提供されたコンテキストには十分な情報がありません。ストリーミング配信の詳細は確認できませんでした。"
	initialJSON := `{"answer":"` + provisionalDisclaimer + `","citations":[],"fallback":false,"reason":""}`
	chunks := splitIntoRuneChunks(initialJSON, 6)
	llmChunks := make([]domain.LLMStreamChunk, 0, len(chunks)+1)
	for _, c := range chunks {
		llmChunks = append(llmChunks, domain.LLMStreamChunk{Response: c})
	}
	llmChunks = append(llmChunks, domain.LLMStreamChunk{Done: true})
	chunkCh, errCh := makeLLMStream(llmChunks)
	mockLLM.On("ChatStream", mock.Anything, mock.Anything, mock.Anything).Return(chunkCh, errCh, nil)

	retriedAnswer := "ストリーミング配信の応答改善により、暫定デルタを段落ごとに送出して初動待ち時間を短縮しました[1]。"
	retriedJSON := `{"answer":"` + retriedAnswer + `","citations":[{"chunk_id":"` + firstChunkID.String() + `","reason":"grounded"}],"fallback":false,"reason":""}`
	mockLLM.On("Chat", mock.Anything, mock.Anything, mock.Anything).
		Return(&domain.LLMResponse{Text: retriedJSON, Done: true}, nil)

	events := collectStreamEvents(uc.Stream(context.Background(), usecase.AnswerWithRAGInput{
		Query:  "ストリーミング配信の応答改善をまとめて",
		UserID: testHybridDefaultUserID,
	}))

	validatingIdx := -1
	refiningIdx := -1
	doneIdx := -1
	doneCount := 0
	var doneOut *usecase.AnswerWithRAGOutput
	var deltaIndices []int
	var provisionalBuilder strings.Builder

	for i, evt := range events {
		switch evt.Kind {
		case usecase.StreamEventKindDelta:
			deltaIndices = append(deltaIndices, i)
			provisionalBuilder.WriteString(evt.Payload.(string))
		case usecase.StreamEventKindProgress:
			if evt.Payload == "validating" && validatingIdx == -1 {
				validatingIdx = i
			}
			if evt.Payload == "refining" && refiningIdx == -1 {
				refiningIdx = i
			}
		case usecase.StreamEventKindDone:
			doneCount++
			doneIdx = i
			doneOut = evt.Payload.(*usecase.AnswerWithRAGOutput)
		default:
		}
	}

	require.NotEmpty(t, deltaIndices, "initial attempt must stream provisional delta(s) before validating")
	require.NotEqual(t, -1, validatingIdx, "expected progress=validating")
	require.NotEqual(t, -1, refiningIdx, "corrective retry on default profile must emit progress=refining")
	assert.Greater(t, refiningIdx, validatingIdx, "progress=refining must come after progress=validating")

	for _, idx := range deltaIndices {
		assert.Less(t, idx, validatingIdx, "no deltas may arrive after progress=validating")
		assert.Less(t, idx, refiningIdx, "zero deltas may arrive after progress=refining (no full-answer re-send)")
	}
	assert.Equal(t, provisionalDisclaimer, provisionalBuilder.String(),
		"provisional deltas should carry only the initial draft, not the retried answer")

	require.Equal(t, 1, doneCount, "exactly one Done event must be emitted")
	assert.Equal(t, len(events)-1, doneIdx, "Done must be the final event")
	require.NotNil(t, doneOut)
	assert.False(t, doneOut.Fallback)
	assert.Equal(t, retriedAnswer, doneOut.Answer, "done.answer must be the retried text")
	assert.Equal(t, 1, doneOut.Debug.RetryCount)
	mockLLM.AssertNumberOfCalls(t, "Chat", 1)
}

func TestStream_DefaultProfile_CorrectiveRetryRespectsMaxRetriesOne(t *testing.T) {
	_, mockLLM, uc, _, _ := setupHybridDefaultTest(t)

	disclaimer := `{"answer":"提供されたコンテキストには十分な情報がありません。回答を作成できません。","citations":[],"fallback":false,"reason":""}`
	chunkCh, errCh := makeLLMStream([]domain.LLMStreamChunk{
		{Response: disclaimer},
		{Done: true},
	})
	mockLLM.On("ChatStream", mock.Anything, mock.Anything, mock.Anything).Return(chunkCh, errCh, nil)
	mockLLM.On("Chat", mock.Anything, mock.Anything, mock.Anything).
		Return(&domain.LLMResponse{Text: disclaimer, Done: true}, nil)

	events := collectStreamEvents(uc.Stream(context.Background(), usecase.AnswerWithRAGInput{
		Query:  "ストリーミング配信の応答改善をまとめて",
		UserID: testHybridDefaultUserID,
	}))

	validatingIdx := -1
	refiningIdx := -1
	for i, evt := range events {
		if evt.Kind == usecase.StreamEventKindProgress {
			if evt.Payload == "validating" && validatingIdx == -1 {
				validatingIdx = i
			}
			if evt.Payload == "refining" && refiningIdx == -1 {
				refiningIdx = i
			}
		}
		if evt.Kind == usecase.StreamEventKindDelta && refiningIdx != -1 {
			assert.Fail(t, "unexpected delta after progress=refining")
		}
	}

	require.NotEqual(t, -1, validatingIdx)
	require.Greater(t, refiningIdx, validatingIdx, "progress=refining must follow progress=validating")
	mockLLM.AssertNumberOfCalls(t, "Chat", 1)

	fallbackEvt := findEvent(events, usecase.StreamEventKindFallback)
	require.NotNil(t, fallbackEvt)
	assert.Equal(t, usecase.FallbackCodeAnswerRejected, fallbackEvt.Payload)

	doneCount, doneOut := countDone(events)
	assert.Equal(t, 1, doneCount)
	require.NotNil(t, doneOut)
	assert.True(t, doneOut.Fallback)
}

func TestStream_DetailAndSynthesisProfiles_UnchangedHybridSemantics(t *testing.T) {
	t.Run("detail profile retries up to maxRetries=2 when short", func(t *testing.T) {
		_, mockLLM, uc, _, _ := setupHybridDefaultTest(t)

		short := `{"answer":"短い回答です。","citations":[],"fallback":false,"reason":""}`
		chunkCh, errCh := makeLLMStream([]domain.LLMStreamChunk{
			{Response: short},
			{Done: true},
		})
		mockLLM.On("ChatStream", mock.Anything, mock.Anything, mock.Anything).Return(chunkCh, errCh, nil)
		mockLLM.On("Chat", mock.Anything, mock.Anything, mock.Anything).
			Return(&domain.LLMResponse{Text: short, Done: true}, nil)

		events := collectStreamEvents(uc.Stream(context.Background(), usecase.AnswerWithRAGInput{
			Query:  "ストリーミング配信の応答改善について詳しく教えて",
			UserID: testHybridDefaultUserID,
		}))

		mockLLM.AssertNumberOfCalls(t, "Chat", 2)
		doneCount, doneOut := countDone(events)
		assert.Equal(t, 1, doneCount)
		require.NotNil(t, doneOut)
		assert.True(t, doneOut.Fallback)
	})

	t.Run("synthesis profile retries up to maxRetries=2 when under 420 runes", func(t *testing.T) {
		_, mockLLM, uc, firstChunkID, secondChunkID := setupHybridDefaultTest(t)

		// ~300 runes with 2 citations (>= detail 240 runes / 2 citations, but < synthesis 420 runes / 3 citations).
		// Synthesis keeps strictLongForm=true, acceptMinRunes=420, maxRetries=2.
		mediumAnswer := strings.Repeat("ストリーミング配信と応答改善の全体像について複数の観点を整理しました。", 8)
		require.GreaterOrEqual(t, utf8.RuneCountInString(mediumAnswer), 240)
		require.Less(t, utf8.RuneCountInString(mediumAnswer), 420)
		twoCitations := `{"answer":"` + mediumAnswer + `","citations":[{"chunk_id":"` +
			firstChunkID.String() + `","reason":"one"},{"chunk_id":"` +
			secondChunkID.String() + `","reason":"two"}],"fallback":false,"reason":""}`
		chunkCh, errCh := makeLLMStream([]domain.LLMStreamChunk{
			{Response: twoCitations},
			{Done: true},
		})
		mockLLM.On("ChatStream", mock.Anything, mock.Anything, mock.Anything).Return(chunkCh, errCh, nil)
		mockLLM.On("Chat", mock.Anything, mock.Anything, mock.Anything).
			Return(&domain.LLMResponse{Text: twoCitations, Done: true}, nil)

		events := collectStreamEvents(uc.Stream(context.Background(), usecase.AnswerWithRAGInput{
			Query:  "ストリーミング配信と応答改善の全体像",
			UserID: testHybridDefaultUserID,
		}))

		mockLLM.AssertNumberOfCalls(t, "Chat", 2)
		doneCount, doneOut := countDone(events)
		assert.Equal(t, 1, doneCount)
		require.NotNil(t, doneOut)
		assert.True(t, doneOut.Fallback)
	})
}

// TestStream_DefaultProfile_DoneAnswerReconcilesMarkers pins that the streamed
// answer goes through the same marker reconciliation as the validated one:
// done.answer must not keep an out-of-range [n] or a number that points past
// the citation list.
func TestStream_DefaultProfile_DoneAnswerReconcilesMarkers(t *testing.T) {
	_, mockLLM, uc, _, secondChunkID := setupHybridDefaultTest(t)

	base := buildLongJapaneseAnswer()
	streamed := strings.ReplaceAll(base, "[1]", "[9]")
	expected := strings.ReplaceAll(strings.ReplaceAll(base, "[1]", ""), "[2]", "[1]")

	jsonPayload := `{"answer":"` + strings.ReplaceAll(streamed, "\n", `\n`) + `","citations":[{"chunk_id":"` +
		secondChunkID.String() + `","reason":"second"}],"fallback":false,"reason":""}`
	chunks := splitIntoRuneChunks(jsonPayload, 6)
	chunkCh, errCh, releaseTail := startGatedTokenStream(chunks, len(chunks))
	close(releaseTail)
	mockLLM.On("ChatStream", mock.Anything, mock.Anything, mock.Anything).Return(chunkCh, errCh, nil)

	var doneOut *usecase.AnswerWithRAGOutput
	for evt := range uc.Stream(context.Background(), usecase.AnswerWithRAGInput{
		Query:  "ストリーミング配信の応答改善をまとめて",
		UserID: testHybridDefaultUserID,
	}) {
		if evt.Kind == usecase.StreamEventKindDone {
			doneOut, _ = evt.Payload.(*usecase.AnswerWithRAGOutput)
		}
	}

	require.NotNil(t, doneOut)
	require.False(t, doneOut.Fallback)
	assert.NotContains(t, doneOut.Answer, "[9]", "out-of-range marker must not reach done.answer")
	assert.Equal(t, expected, doneOut.Answer)
	require.Len(t, doneOut.Citations, 1)
	assert.Equal(t, secondChunkID.String(), doneOut.Citations[0].ChunkID, "[1] in done.answer must point at the first citation")
}
