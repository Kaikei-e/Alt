package job

import (
	"alt/adapter/augur_adapter"
	"alt/domain"
	"alt/orchestrator/gateway/rag_gateway"
	"alt/orchestrator/port/rag_integration_port"
	"alt/utils/logger"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
)

// fakeRagClient implements augur_adapter.RagClientInterface by embedding it
// as a nil interface value, so any endpoint this test doesn't override
// panics loudly if AugurAdapter ever calls it. Only UpsertIndexWithResponse
// is overridden — the sole endpoint the outbox worker's real call path uses
// (see augur_adapter.go's doc comment on UpsertArticle).
type fakeRagClient struct {
	augur_adapter.RagClientInterface
	upsertIndex func(ctx context.Context, body rag_gateway.UpsertIndexJSONRequestBody, reqEditors ...rag_gateway.RequestEditorFn) (*rag_gateway.UpsertIndexResponse, error)
}

func (f *fakeRagClient) UpsertIndexWithResponse(ctx context.Context, body rag_gateway.UpsertIndexJSONRequestBody, reqEditors ...rag_gateway.RequestEditorFn) (*rag_gateway.UpsertIndexResponse, error) {
	return f.upsertIndex(ctx, body, reqEditors...)
}

type stubKnowledgeEventPort struct {
	events []domain.KnowledgeEvent
	err    error
}

func (s *stubKnowledgeEventPort) AppendKnowledgeEvent(_ context.Context, event domain.KnowledgeEvent) (int64, error) {
	s.events = append(s.events, event)
	if s.err != nil {
		return 0, s.err
	}
	return int64(len(s.events)), nil
}

func TestEmitArticleCreatedEvent(t *testing.T) {
	logger.InitLogger()
	t.Run("emits ArticleCreated for valid payload", func(t *testing.T) {
		stub := &stubKnowledgeEventPort{}
		articleID := uuid.New().String()
		userID := uuid.New().String()
		payload, _ := json.Marshal(map[string]any{
			"article_id": articleID,
			"url":        "http://example.com/article",
			"title":      "Test Article",
			"user_id":    userID,
			"updated_at": time.Now().Format(time.RFC3339),
		})

		require.NoError(t, emitArticleCreatedEvent(context.Background(), stub, payload))

		require.Len(t, stub.events, 1)
		ev := stub.events[0]
		assert.Equal(t, domain.EventArticleCreated, ev.EventType)
		assert.Equal(t, articleID, ev.AggregateID)
		assert.Equal(t, "article-created:"+articleID, ev.DedupeKey)
		assert.Equal(t, domain.ActorService, ev.ActorType)
		assert.Equal(t, "outbox-worker", ev.ActorID)
	})

	t.Run("occurred_at is the enqueue-time updated_at, not processing-time wall clock", func(t *testing.T) {
		stub := &stubKnowledgeEventPort{}
		updatedAt := time.Now().UTC().Add(-3 * time.Hour).Truncate(time.Second)
		payload, _ := json.Marshal(map[string]any{
			"article_id": uuid.New().String(),
			"url":        "http://example.com/article",
			"title":      "Test Article",
			"user_id":    uuid.New().String(),
			"updated_at": updatedAt.Format(time.RFC3339),
		})

		require.NoError(t, emitArticleCreatedEvent(context.Background(), stub, payload))
		require.Len(t, stub.events, 1)
		// occurred_at must equal the article-upsert fact's own timestamp so the
		// event replays identically on reprocess (reproject-safe / no business
		// fact time.Now()).
		assert.Equal(t, updatedAt, stub.events[0].OccurredAt.UTC(),
			"occurred_at must be derived from enqueue-time updated_at, not re-stamped at processing time")
	})

	t.Run("panics when port is nil (wiring bug must be loud, not silent)", func(t *testing.T) {
		assert.Panics(t, func() {
			_ = emitArticleCreatedEvent(context.Background(), nil, []byte(`{"article_id":"x"}`))
		})
	})

	t.Run("skips on invalid user_id", func(t *testing.T) {
		stub := &stubKnowledgeEventPort{}
		payload, _ := json.Marshal(map[string]any{
			"article_id": uuid.New().String(),
			"url":        "http://example.com",
			"title":      "Test",
			"user_id":    "not-a-uuid",
		})

		require.NoError(t, emitArticleCreatedEvent(context.Background(), stub, payload))

		assert.Empty(t, stub.events)
	})

	t.Run("returns an error for a payload it cannot read", func(t *testing.T) {
		stub := &stubKnowledgeEventPort{}

		require.Error(t, emitArticleCreatedEvent(context.Background(), stub, []byte(`{"article_id":`)))

		assert.Empty(t, stub.events)
	})

	t.Run("returns append error so the caller can withhold PROCESSED", func(t *testing.T) {
		stub := &stubKnowledgeEventPort{err: assert.AnError}
		payload, _ := json.Marshal(map[string]any{
			"article_id": uuid.New().String(),
			"url":        "http://example.com",
			"title":      "Test",
			"user_id":    uuid.New().String(),
		})

		err := emitArticleCreatedEvent(context.Background(), stub, payload)
		require.Error(t, err, "append failure must surface so processOutboxEvents can withhold PROCESSED")
		assert.Len(t, stub.events, 1) // event was attempted
	})
}

// successRagIntegration is a RagIntegrationPort that always succeeds
// UpsertArticle, counting the calls: an upsert is the 10-30s embedding run,
// so "how many times was it called" is the cost this worker is spending.
type successRagIntegration struct{ upserts int }

func (s *successRagIntegration) RetrieveContext(_ context.Context, _ string, _ []string, _ string) ([]rag_integration_port.RagContext, error) {
	return nil, nil
}

func (s *successRagIntegration) UpsertArticle(_ context.Context, _ rag_integration_port.UpsertArticleInput) error {
	s.upserts++
	return nil
}

func (s *successRagIntegration) Answer(_ context.Context, _ rag_integration_port.AnswerInput) (<-chan string, error) {
	return nil, nil
}

// TestProcessOutboxEvents_RagOK_SovereignAppendFails_DoesNotMarkProcessed pins
// the ACK-before-all-side-effects defect: RAG success used to mark the shared
// ARTICLE_UPSERT row PROCESSED before emitArticleCreatedEvent ran, and append
// failures were WARN/non-fatal. The observed Trail article:<uuid> titles came
// from that silent loss (PROCESSED outbox + no ArticleCreated → blank Home
// title/url → Trail SQL falls back to item_key).
func TestProcessOutboxEvents_RagOK_SovereignAppendFails_DoesNotMarkProcessed(t *testing.T) {
	logger.InitLogger()

	eventID := uuid.New().String()
	repo := &mockOutboxRepo{events: []domain.OutboxEvent{outboxUpsertEventFixture(eventID)}}
	rag := &successRagIntegration{}
	knowledgePort := &stubKnowledgeEventPort{err: fmt.Errorf("sovereign AppendKnowledgeEvent: unavailable")}

	err := processOutboxEvents(context.Background(), repo, rag, knowledgePort, newOutboxRetryTracker())
	require.ErrorIs(t, err, errNothingDelivered)

	assert.Equal(t, "PENDING", repo.statusOf(eventID),
		"RAG OK + sovereign append failure must release for retry, not leave terminal PROCESSED without ArticleCreated")
	require.Len(t, knowledgePort.events, 1, "ArticleCreated append must still be attempted")
}

// TestProcessOutboxEvents_RagOK_SovereignAppendOK_MarksProcessed is the
// complementary happy path: both side effects durable → PROCESSED.
func TestProcessOutboxEvents_RagOK_SovereignAppendOK_MarksProcessed(t *testing.T) {
	logger.InitLogger()

	eventID := uuid.New().String()
	repo := &mockOutboxRepo{events: []domain.OutboxEvent{outboxUpsertEventFixture(eventID)}}
	rag := &successRagIntegration{}
	knowledgePort := &stubKnowledgeEventPort{}

	err := processOutboxEvents(context.Background(), repo, rag, knowledgePort, newOutboxRetryTracker())
	require.NoError(t, err)

	assert.Equal(t, "PROCESSED", repo.statusOf(eventID))
	require.Len(t, knowledgePort.events, 1)
	assert.Equal(t, domain.EventArticleCreated, knowledgePort.events[0].EventType)
}

// TestProcessOutboxEvents_SovereignAppendFailsThenSucceeds_RetriesAndAcks
// proves the release path is reclaimable: a failed append leaves the row
// retryable, and a later tick with a healthy sovereign marks PROCESSED.
func TestProcessOutboxEvents_SovereignAppendFailsThenSucceeds_RetriesAndAcks(t *testing.T) {
	logger.InitLogger()

	eventID := uuid.New().String()
	repo := &mockOutboxRepo{events: []domain.OutboxEvent{outboxUpsertEventFixture(eventID)}}
	rag := &successRagIntegration{}
	knowledgePort := &stubKnowledgeEventPort{err: fmt.Errorf("sovereign AppendKnowledgeEvent: unavailable")}
	retries := newOutboxRetryTracker()

	require.ErrorIs(t, processOutboxEvents(context.Background(), repo, rag, knowledgePort, retries), errNothingDelivered)
	assert.Equal(t, "PENDING", repo.statusOf(eventID))
	require.Len(t, knowledgePort.events, 1)

	knowledgePort.err = nil
	require.NoError(t, processOutboxEvents(context.Background(), repo, rag, knowledgePort, retries))
	assert.Equal(t, "PROCESSED", repo.statusOf(eventID))
	require.Len(t, knowledgePort.events, 2, "retry must attempt ArticleCreated again (dedupe-safe upstream)")
}

// mockOutboxRepo is an in-memory stand-in for datahub_gateway.OutboxGateway,
// which reaches alt-data-hub over Connect-RPC in production (ADR-000954
// Wave 3). It records what the worker asked for, not how the provider stored
// it: Release is a distinct method from MarkProcessed, so the assertions below
// distinguish "gave up on this event" from "handed it back untouched" — which
// a single status-string setter could not.
type mockOutboxRepo struct {
	mu            sync.Mutex
	events        []domain.OutboxEvent
	statusUpdates []outboxStatusUpdate
}

type outboxStatusUpdate struct {
	id     string
	status string
}

func (m *mockOutboxRepo) ClaimBatch(_ context.Context, _ int) ([]domain.OutboxEvent, error) {
	return m.events, nil
}

func (m *mockOutboxRepo) MarkProcessed(_ context.Context, event domain.OutboxEvent, status domain.OutboxEventStatus, _ string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.statusUpdates = append(m.statusUpdates, outboxStatusUpdate{id: event.ID, status: string(status)})
	return nil
}

func (m *mockOutboxRepo) Release(_ context.Context, event domain.OutboxEvent) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.statusUpdates = append(m.statusUpdates, outboxStatusUpdate{id: event.ID, status: string(domain.OutboxPending)})
	return nil
}

// statusOf returns the most recently written status for id, or "" if never written.
func (m *mockOutboxRepo) statusOf(id string) string {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, u := range slices.Backward(m.statusUpdates) {
		if u.id == id {
			return u.status
		}
	}
	return ""
}

// blockingRagIntegration simulates the local embedder still working when the
// job context dies: UpsertArticle only returns once the caller's context is
// done, the same way a 500KB+ article with 100+ chunks legitimately can.
//
// It returns the error augur_adapter produces for that case — transient —
// rather than a bare ctx.Err(), so tests driving this stub describe the real
// classification instead of a taxonomy no implementation returns.
type blockingRagIntegration struct {
	started chan struct{}
}

func (b *blockingRagIntegration) RetrieveContext(_ context.Context, _ string, _ []string, _ string) ([]rag_integration_port.RagContext, error) {
	return nil, nil
}

func (b *blockingRagIntegration) UpsertArticle(ctx context.Context, _ rag_integration_port.UpsertArticleInput) error {
	close(b.started)
	<-ctx.Done()
	return fmt.Errorf("%w: failed to call UpsertIndex: %w", rag_integration_port.ErrRagUpsertTransient, ctx.Err())
}

func (b *blockingRagIntegration) Answer(_ context.Context, _ rag_integration_port.AnswerInput) (<-chan string, error) {
	return nil, nil
}

// alwaysFailRagIntegration returns a fixed error from every UpsertArticle
// call, standing in for augur_adapter having already classified a real
// rag-orchestrator response (see augur_adapter_test.go for that
// classification itself).
type alwaysFailRagIntegration struct {
	err error
}

func (a *alwaysFailRagIntegration) RetrieveContext(_ context.Context, _ string, _ []string, _ string) ([]rag_integration_port.RagContext, error) {
	return nil, nil
}

func (a *alwaysFailRagIntegration) UpsertArticle(_ context.Context, _ rag_integration_port.UpsertArticleInput) error {
	return a.err
}

func (a *alwaysFailRagIntegration) Answer(_ context.Context, _ rag_integration_port.AnswerInput) (<-chan string, error) {
	return nil, nil
}

// outboxUpsertEventFixture mirrors the raw map payload save_article_driver.go
// actually enqueues (snake_case keys), not the Go-native UpsertArticleInput
// struct, so it also exercises emitArticleCreatedEvent's payload parsing.
func outboxUpsertEventFixture(id string) domain.OutboxEvent {
	payload, _ := json.Marshal(map[string]any{
		"article_id": id,
		"url":        "https://example.com/" + id,
		"title":      "Test Article",
		"body":       "heavy article body",
		"user_id":    uuid.New().String(),
		"updated_at": time.Now().Format(time.RFC3339),
	})
	return domain.OutboxEvent{
		ID:        id,
		EventType: "ARTICLE_UPSERT",
		Payload:   payload,
		Status:    domain.OutboxProcessing,
	}
}

// TestProcessOutboxEvents_CancelMidProcessing_ReleasesInFlightEventForRetry is
// a worker-layer unit test: GIVEN the transient error a canceled UpsertArticle
// produces, the row must end PENDING — not PROCESSING (invisible to the
// PENDING-only claim query) and not FAILED (invisible to it forever).
// blockingRagIntegration stands in for any RagIntegrationPort implementation
// raising that kind of error; it does not by itself prove augur_adapter
// classifies a caller-side cancellation this way, which is why the
// adapter-level and integration tests exist as a separate, non-bypassable
// check on that classification.
func TestProcessOutboxEvents_CancelMidProcessing_ReleasesInFlightEventForRetry(t *testing.T) {
	logger.InitLogger()

	eventID := uuid.New().String()
	repo := &mockOutboxRepo{events: []domain.OutboxEvent{outboxUpsertEventFixture(eventID)}}
	rag := &blockingRagIntegration{started: make(chan struct{})}
	knowledgePort := &stubKnowledgeEventPort{}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- processOutboxEvents(ctx, repo, rag, knowledgePort, newOutboxRetryTracker())
	}()

	select {
	case <-rag.started:
	case <-time.After(5 * time.Second):
		t.Fatal("UpsertArticle was never called")
	}
	cancel()

	select {
	case err := <-done:
		require.ErrorIs(t, err, errNothingDelivered)
	case <-time.After(5 * time.Second):
		t.Fatal("processOutboxEvents did not return promptly after context cancellation")
	}

	assert.Equal(t, "PENDING", repo.statusOf(eventID), "in-flight event must be released for retry, not stuck PROCESSING nor terminally FAILED")
}

// TestProcessOutboxEvents_JobCanceledMidUpsert_ThroughRealAdapter_ReleasesForRetry
// is the integration check the test above cannot be: it wires the real
// augur_adapter.AugurAdapter (not a stub that bypasses its classification), so
// it pins what the harvester actually does when SIGTERM cancels the job
// context mid-upsert during a redeploy.
//
// That row must come back as PENDING. Ending it FAILED — the pre-fix
// behavior — took it out of the PENDING-only claim query for good: nothing
// re-claims a FAILED row, outbox-prune does not delete it, and there is no
// requeue path, so whichever article was mid-upsert stayed out of the RAG
// index permanently, once per deploy.
func TestProcessOutboxEvents_JobCanceledMidUpsert_ThroughRealAdapter_ReleasesForRetry(t *testing.T) {
	logger.InitLogger()

	eventID := uuid.New().String()
	repo := &mockOutboxRepo{events: []domain.OutboxEvent{outboxUpsertEventFixture(eventID)}}
	knowledgePort := &stubKnowledgeEventPort{}

	started := make(chan struct{})
	client := &fakeRagClient{
		upsertIndex: func(ctx context.Context, _ rag_gateway.UpsertIndexJSONRequestBody, _ ...rag_gateway.RequestEditorFn) (*rag_gateway.UpsertIndexResponse, error) {
			close(started)
			<-ctx.Done() // the job timeout fires while the HTTP call is in flight
			return nil, ctx.Err()
		},
	}
	rag := augur_adapter.NewAugurAdapter(client)

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- processOutboxEvents(ctx, repo, rag, knowledgePort, newOutboxRetryTracker())
	}()

	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("UpsertArticle was never called")
	}
	cancel()

	select {
	case err := <-done:
		require.ErrorIs(t, err, errNothingDelivered)
	case <-time.After(5 * time.Second):
		t.Fatal("processOutboxEvents did not return promptly after context cancellation")
	}

	assert.Equal(t, "PENDING", repo.statusOf(eventID),
		"a job-context cancellation mid-upsert, classified by the real adapter, must release the row for retry — a FAILED row is claimed by nobody, pruned by nothing and requeued by no path")
}

func TestProcessOutboxEvents_CancelMidBatch_ResetsUnattemptedClaimedEventsToPending(t *testing.T) {
	logger.InitLogger()

	blockedID := uuid.New().String()
	unattemptedID1 := uuid.New().String()
	unattemptedID2 := uuid.New().String()

	repo := &mockOutboxRepo{events: []domain.OutboxEvent{
		outboxUpsertEventFixture(blockedID),
		outboxUpsertEventFixture(unattemptedID1),
		outboxUpsertEventFixture(unattemptedID2),
	}}
	rag := &blockingRagIntegration{started: make(chan struct{})}
	knowledgePort := &stubKnowledgeEventPort{}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- processOutboxEvents(ctx, repo, rag, knowledgePort, newOutboxRetryTracker())
	}()

	select {
	case <-rag.started:
	case <-time.After(5 * time.Second):
		t.Fatal("UpsertArticle was never called")
	}
	cancel()

	select {
	case err := <-done:
		require.ErrorIs(t, err, errNothingDelivered)
	case <-time.After(5 * time.Second):
		t.Fatal("processOutboxEvents did not return promptly after context cancellation")
	}

	assert.Equal(t, "PENDING", repo.statusOf(blockedID), "in-flight event must be released for retry, not stuck PROCESSING nor terminally FAILED")
	assert.Equal(t, "PENDING", repo.statusOf(unattemptedID1), "unattempted claimed event must be released back to PENDING")
	assert.Equal(t, "PENDING", repo.statusOf(unattemptedID2), "unattempted claimed event must be released back to PENDING")
}

// TestProcessOutboxEvents_TransientRagFailure_ReleasesForRetry pins the fix
// for the finding this file exists to regression-test: a transient RAG
// failure (5xx / transport, classified by augur_adapter and signaled via
// rag_integration_port.ErrRagUpsertTransient) used to take the same terminal
// branch as a permanent one, so a downstream outage permanently dropped
// every article it touched. It must instead go back to PENDING so the next
// tick tries again.
func TestProcessOutboxEvents_TransientRagFailure_ReleasesForRetry(t *testing.T) {
	logger.InitLogger()

	eventID := uuid.New().String()
	repo := &mockOutboxRepo{events: []domain.OutboxEvent{outboxUpsertEventFixture(eventID)}}
	rag := &alwaysFailRagIntegration{err: fmt.Errorf("%w: RAG UpsertIndex returned status 500", rag_integration_port.ErrRagUpsertTransient)}
	knowledgePort := &stubKnowledgeEventPort{}

	err := processOutboxEvents(context.Background(), repo, rag, knowledgePort, newOutboxRetryTracker())

	require.ErrorIs(t, err, errNothingDelivered)
	assert.Equal(t, "PENDING", repo.statusOf(eventID),
		"a transient RAG failure must be released for retry, not marked terminally FAILED")
}

// TestProcessOutboxEvents_NonTransientRagFailure_StaysFailed is the other
// half of the taxonomy: an error augur_adapter did not mark transient (a 4xx,
// or any RagIntegrationPort implementation that returns a plain error) keeps
// the pre-fix terminal behavior, because retrying it cannot succeed.
func TestProcessOutboxEvents_NonTransientRagFailure_StaysFailed(t *testing.T) {
	logger.InitLogger()

	eventID := uuid.New().String()
	repo := &mockOutboxRepo{events: []domain.OutboxEvent{outboxUpsertEventFixture(eventID)}}
	rag := &alwaysFailRagIntegration{err: fmt.Errorf("RAG UpsertIndex returned non-OK status: 400")}
	knowledgePort := &stubKnowledgeEventPort{}

	err := processOutboxEvents(context.Background(), repo, rag, knowledgePort, newOutboxRetryTracker())

	require.ErrorIs(t, err, errNothingDelivered)
	assert.Equal(t, "FAILED", repo.statusOf(eventID), "a non-transient RAG failure must stay terminally FAILED")
}

// TestProcessOutboxEvents_TransientRagFailure_ExhaustsRetriesThenFails proves
// the retry path is bounded: a downstream outage that outlives
// maxOutboxUpsertAttempts still ends the row at FAILED instead of retrying
// forever and starving newer PENDING rows behind it in claim order (the
// worker claims oldest-first).
func TestProcessOutboxEvents_TransientRagFailure_ExhaustsRetriesThenFails(t *testing.T) {
	logger.InitLogger()

	eventID := uuid.New().String()
	repo := &mockOutboxRepo{events: []domain.OutboxEvent{outboxUpsertEventFixture(eventID)}}
	rag := &alwaysFailRagIntegration{err: fmt.Errorf("%w: RAG UpsertIndex returned status 503", rag_integration_port.ErrRagUpsertTransient)}
	knowledgePort := &stubKnowledgeEventPort{}
	retries := newOutboxRetryTracker()

	for attempt := 1; attempt <= maxOutboxUpsertAttempts; attempt++ {
		require.ErrorIs(t, processOutboxEvents(context.Background(), repo, rag, knowledgePort, retries), errNothingDelivered)
		if attempt < maxOutboxUpsertAttempts {
			require.Equal(t, "PENDING", repo.statusOf(eventID), "attempt %d of %d must still be retried", attempt, maxOutboxUpsertAttempts)
		}
	}

	assert.Equal(t, "FAILED", repo.statusOf(eventID),
		"a persistently failing transient error must end FAILED once attempts are exhausted, not retry forever")
}

// TestProcessOutboxEvents_TransientRagFailure_SurvivesRealisticRedeployWindow
// pins the fix for defect 1: the original 3-attempt budget against a 5s tick
// interval covered only ~10s, so any real redeploy (observed 20-60s) still
// reproduced the incident this fix exists to prevent. This simulates one
// tick per outboxWorkerTickInterval of continuous transient failure across a
// 60s window and asserts the row is still retryable at the end, not
// terminally FAILED.
func TestProcessOutboxEvents_TransientRagFailure_SurvivesRealisticRedeployWindow(t *testing.T) {
	logger.InitLogger()

	eventID := uuid.New().String()
	repo := &mockOutboxRepo{events: []domain.OutboxEvent{outboxUpsertEventFixture(eventID)}}
	rag := &alwaysFailRagIntegration{err: fmt.Errorf("%w: RAG UpsertIndex returned status 503", rag_integration_port.ErrRagUpsertTransient)}
	knowledgePort := &stubKnowledgeEventPort{}
	retries := newOutboxRetryTracker()

	const observedWorstCaseRedeploy = 60 * time.Second
	ticksInWindow := int(observedWorstCaseRedeploy / outboxWorkerTickInterval)

	for tick := 0; tick < ticksInWindow; tick++ {
		require.ErrorIs(t, processOutboxEvents(context.Background(), repo, rag, knowledgePort, retries), errNothingDelivered)
	}

	assert.Equal(t, "PENDING", repo.statusOf(eventID),
		"a %s outage (%d ticks) must not exhaust the %d-attempt retry budget", observedWorstCaseRedeploy, ticksInWindow, maxOutboxUpsertAttempts)
}

// TestProcessOutboxEvents_ArticleCreatedFailure_ExhaustsRetryBudgetThenFails
// puts the ArticleCreated leg on the same attempt budget as the RAG leg.
//
// The release after a failed append used to be unconditional, so a
// knowledge-sovereign outage pinned the same rows at the front of the
// oldest-first claim forever: every tick re-claimed them, and (before the
// skip below) re-ran their embeddings, while newer articles queued behind an
// event that would never make progress until sovereign came back.
func TestProcessOutboxEvents_ArticleCreatedFailure_ExhaustsRetryBudgetThenFails(t *testing.T) {
	logger.InitLogger()

	eventID := uuid.New().String()
	repo := &mockOutboxRepo{events: []domain.OutboxEvent{outboxUpsertEventFixture(eventID)}}
	rag := &successRagIntegration{}
	knowledgePort := &stubKnowledgeEventPort{err: fmt.Errorf("sovereign AppendKnowledgeEvent: unavailable")}
	retries := newOutboxRetryTracker()

	for attempt := 1; attempt <= maxOutboxUpsertAttempts; attempt++ {
		require.ErrorIs(t, processOutboxEvents(context.Background(), repo, rag, knowledgePort, retries), errNothingDelivered)
		if attempt < maxOutboxUpsertAttempts {
			require.Equal(t, "PENDING", repo.statusOf(eventID), "attempt %d of %d must still be retried", attempt, maxOutboxUpsertAttempts)
		}
	}

	assert.Equal(t, "FAILED", repo.statusOf(eventID),
		"a sovereign outage outliving the attempt budget must end the row, not hold the head of the claim queue indefinitely")
}

// TestProcessOutboxEvents_ArticleCreatedRetry_DoesNotReUpsertToRag pins the
// other half of that fix: a row released only because the ArticleCreated
// append failed has already delivered its RAG upsert, so retrying it must
// retry the append alone. Re-running the 10-30s embedding for an index entry
// that is already there is what made a sovereign outage cost the whole batch
// its tick.
func TestProcessOutboxEvents_ArticleCreatedRetry_DoesNotReUpsertToRag(t *testing.T) {
	logger.InitLogger()

	eventID := uuid.New().String()
	repo := &mockOutboxRepo{events: []domain.OutboxEvent{outboxUpsertEventFixture(eventID)}}
	rag := &successRagIntegration{}
	knowledgePort := &stubKnowledgeEventPort{err: fmt.Errorf("sovereign AppendKnowledgeEvent: unavailable")}
	retries := newOutboxRetryTracker()

	require.ErrorIs(t, processOutboxEvents(context.Background(), repo, rag, knowledgePort, retries), errNothingDelivered)
	require.Equal(t, "PENDING", repo.statusOf(eventID))
	require.Equal(t, 1, rag.upserts)

	knowledgePort.err = nil
	require.NoError(t, processOutboxEvents(context.Background(), repo, rag, knowledgePort, retries))

	assert.Equal(t, "PROCESSED", repo.statusOf(eventID))
	assert.Equal(t, 1, rag.upserts,
		"the RAG upsert already succeeded on the first tick; the retry exists for the ArticleCreated append alone")
	assert.Len(t, knowledgePort.events, 2, "the append must be retried (dedupe-safe upstream)")
}

// releaseFailingOutboxRepo simulates the release-to-PENDING RPC itself
// failing (e.g. alt-data-hub unreachable at the exact moment of the release
// call) — as opposed to the UpsertArticle RPC failing, which is what the
// other fixtures in this file simulate.
type releaseFailingOutboxRepo struct {
	*mockOutboxRepo
}

func (r *releaseFailingOutboxRepo) Release(_ context.Context, _ domain.OutboxEvent) error {
	return fmt.Errorf("release rpc: connection refused")
}

// sumCounterValue collects every int64 Sum data point recorded under name,
// regardless of attributes, across an already-Collect()ed ResourceMetrics.
func sumCounterValue(rm metricdata.ResourceMetrics, name string) int64 {
	var total int64
	for _, sm := range rm.ScopeMetrics {
		for _, m := range sm.Metrics {
			if m.Name != name {
				continue
			}
			sum, ok := m.Data.(metricdata.Sum[int64])
			if !ok {
				continue
			}
			for _, dp := range sum.DataPoints {
				total += dp.Value
			}
		}
	}
	return total
}

// TestHandleUpsertFailure_ReleaseRPCFailure_NotCountedAsRetried pins the fix
// for defect 3: outboxRetriedCounter must not report a retry for a row whose
// Release RPC itself failed — that row is a PROCESSING zombie invisible to
// both the PENDING claim query and a FAILED-status audit, not a row the next
// tick will actually reprocess. It reads the real OTel counters through a
// ManualReader wired into the package's own meter (not a proxy assertion),
// so a mutation that increments outboxRetriedCounter unconditionally again
// turns this test red on the counter value itself.
func TestHandleUpsertFailure_ReleaseRPCFailure_NotCountedAsRetried(t *testing.T) {
	logger.InitLogger()

	reader := sdkmetric.NewManualReader()
	prevProvider := otel.GetMeterProvider()
	otel.SetMeterProvider(sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader)))
	outboxMeterOnce = sync.Once{}
	t.Cleanup(func() {
		otel.SetMeterProvider(prevProvider)
		outboxMeterOnce = sync.Once{}
	})

	eventID := uuid.New().String()
	repo := &releaseFailingOutboxRepo{mockOutboxRepo: &mockOutboxRepo{
		events: []domain.OutboxEvent{outboxUpsertEventFixture(eventID)},
	}}
	rag := &alwaysFailRagIntegration{err: fmt.Errorf("%w: RAG UpsertIndex returned status 503", rag_integration_port.ErrRagUpsertTransient)}
	knowledgePort := &stubKnowledgeEventPort{}

	err := processOutboxEvents(context.Background(), repo, rag, knowledgePort, newOutboxRetryTracker())
	require.ErrorIs(t, err, errNothingDelivered)

	var rm metricdata.ResourceMetrics
	require.NoError(t, reader.Collect(context.Background(), &rm))

	assert.Equal(t, int64(0), sumCounterValue(rm, "alt_harvester_outbox_events_retried_total"),
		"a failed Release RPC must not be counted as a successful retry")
	assert.Equal(t, int64(1), sumCounterValue(rm, "alt_harvester_outbox_events_release_failed_total"),
		"a failed Release RPC must surface on its own counter so the PROCESSING zombie it leaves behind is observable")
}

// TestProcessOutboxEvents_EnqueuedPayloadReachesUpsertIntact pins the wire
// contract between the payload save_article_driver enqueues (snake_case map
// keys) and the body augur_adapter sends to rag-orchestrator, by driving the
// real adapter with the raw bytes rather than a Go-native input struct.
//
// encoding/json's case-insensitive fallback does not cross underscores, so a
// field whose JSON key differs from its Go name by more than case arrives
// empty instead of erroring. rag-orchestrator answers a blank article_id with
// 400, which the outbox classifies terminal — every article stops reaching
// the index, and Augur retrieves nothing. Every other test in this file
// either builds UpsertArticleInput in Go or discards it, so this is the only
// place that boundary is crossed.
func TestProcessOutboxEvents_EnqueuedPayloadReachesUpsertIntact(t *testing.T) {
	logger.InitLogger()

	eventID := uuid.New().String()
	articleID := uuid.New().String()
	userID := uuid.New().String()
	updatedAt := time.Now().UTC().Truncate(time.Second)

	payload, err := json.Marshal(map[string]any{
		"article_id": articleID,
		"url":        "https://example.com/article",
		"title":      "Test Article",
		"body":       "article body",
		"user_id":    userID,
		"updated_at": updatedAt.Format(time.RFC3339),
	})
	require.NoError(t, err)

	repo := &mockOutboxRepo{events: []domain.OutboxEvent{{
		ID:        eventID,
		EventType: "ARTICLE_UPSERT",
		Payload:   payload,
		Status:    domain.OutboxProcessing,
	}}}

	var sent rag_gateway.UpsertIndexJSONRequestBody
	client := &fakeRagClient{
		upsertIndex: func(_ context.Context, body rag_gateway.UpsertIndexJSONRequestBody, _ ...rag_gateway.RequestEditorFn) (*rag_gateway.UpsertIndexResponse, error) {
			sent = body
			return &rag_gateway.UpsertIndexResponse{HTTPResponse: &http.Response{StatusCode: http.StatusOK}}, nil
		},
	}

	require.NoError(t, processOutboxEvents(context.Background(), repo,
		augur_adapter.NewAugurAdapter(client), &stubKnowledgeEventPort{}, newOutboxRetryTracker()))

	assert.Equal(t, articleID, sent.ArticleId,
		"article_id must survive the enqueued-payload round-trip: rag-orchestrator rejects a blank one with 400, and the outbox treats that 4xx as terminal")
	assert.Equal(t, userID, sent.UserId,
		"user_id must survive: it is the only tenant scoping the RAG index has")
	require.NotNil(t, sent.UpdatedAt, "updated_at must survive: it is the article-upsert fact's own timestamp")
	assert.Equal(t, updatedAt, sent.UpdatedAt.UTC())
	assert.Equal(t, "https://example.com/article", sent.Url)
	assert.Equal(t, "Test Article", sent.Title)
	assert.Equal(t, "article body", sent.Body)
	assert.Equal(t, "PROCESSED", repo.statusOf(eventID))
}

func TestProcessOutboxEvents_MissingUserID_FailsLoudly(t *testing.T) {
	logger.InitLogger()

	eventID := uuid.New().String()
	articleID := uuid.New().String()

	// Payload with missing user_id
	payload, err := json.Marshal(map[string]any{
		"article_id": articleID,
		"url":        "https://example.com/article",
		"title":      "Test Article Without Owner",
		"body":       "article body",
		"user_id":    "",
	})
	require.NoError(t, err)

	repo := &mockOutboxRepo{events: []domain.OutboxEvent{{
		ID:        eventID,
		EventType: "ARTICLE_UPSERT",
		Payload:   payload,
		Status:    domain.OutboxProcessing,
	}}}

	called := false
	client := &fakeRagClient{
		upsertIndex: func(_ context.Context, _ rag_gateway.UpsertIndexJSONRequestBody, _ ...rag_gateway.RequestEditorFn) (*rag_gateway.UpsertIndexResponse, error) {
			called = true
			return &rag_gateway.UpsertIndexResponse{HTTPResponse: &http.Response{StatusCode: http.StatusOK}}, nil
		},
	}

	require.ErrorIs(t, processOutboxEvents(context.Background(), repo,
		augur_adapter.NewAugurAdapter(client), &stubKnowledgeEventPort{}, newOutboxRetryTracker()), errNothingDelivered)

	assert.False(t, called, "RAG upsert must never be called for an unowned article")
	assert.Equal(t, "FAILED", repo.statusOf(eventID), "outbox row missing owner must be marked FAILED immediately")
}
