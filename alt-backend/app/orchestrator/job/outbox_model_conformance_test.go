package job

import (
	"alt/adapter/augur_adapter"
	"alt/domain"
	"alt/orchestrator/gateway/rag_gateway"
	"alt/orchestrator/port/rag_integration_port"
	"alt/utils/logger"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// scriptedTick answers each call of one tick as the model scripted it, and fails on any other call.
type scriptedTick struct {
	t      *testing.T
	cancel context.CancelFunc
	rows   int
	script []string
}

func (s *scriptedTick) answer(call string) string {
	s.t.Helper()
	if len(s.script) > 0 && strings.HasPrefix(s.script[0], "timeout") {
		s.cancel()
		s.script = s.script[1:]
	}
	if len(s.script) == 0 {
		s.t.Fatalf("the worker calls %q, the model expects the tick to be over", call)
	}
	got, ok := strings.CutPrefix(s.script[0], call)
	if !ok {
		s.t.Fatalf("the worker calls %q, the model expects %q", call, s.script[0])
	}
	s.script = s.script[1:]
	s.timeoutBeforeNextCall()
	return strings.TrimSpace(got)
}

func (s *scriptedTick) timeoutBeforeNextCall() {
	if len(s.script) > 0 && strings.HasPrefix(s.script[0], "timeout") && strings.HasSuffix(s.script[0], "before") {
		s.cancel()
		s.script = s.script[1:]
	}
}

func (s *scriptedTick) ClaimBatch(context.Context, int) ([]domain.OutboxEvent, error) {
	events := make([]domain.OutboxEvent, 0, s.rows)
	for i := 1; i <= s.rows; i++ {
		events = append(events, modelRow(s.t, strconv.Itoa(i)))
	}
	s.timeoutBeforeNextCall()
	return events, nil
}

func (s *scriptedTick) writeStatus(ctx context.Context, id string, status domain.OutboxEventStatus) error {
	require.NoError(s.t, ctx.Err(), "a status write must outlive the job timeout")
	if s.answer(fmt.Sprintf("write %s %s", id, status)) == "lost" {
		return errors.New("status write lost")
	}
	return nil
}

func (s *scriptedTick) MarkProcessed(ctx context.Context, event domain.OutboxEvent, status domain.OutboxEventStatus, _ string) error {
	return s.writeStatus(ctx, event.ID, status)
}

func (s *scriptedTick) Release(ctx context.Context, event domain.OutboxEvent) error {
	return s.writeStatus(ctx, event.ID, domain.OutboxPending)
}

func (s *scriptedTick) UpsertIndexWithResponse(ctx context.Context, body rag_gateway.UpsertIndexJSONRequestBody, _ ...rag_gateway.RequestEditorFn) (*rag_gateway.UpsertIndexResponse, error) {
	answer := s.answer("upsert " + body.ArticleId)
	if answer == "down" && ctx.Err() != nil {
		return nil, ctx.Err()
	}
	status := map[string]int{"ok": http.StatusOK, "down": http.StatusInternalServerError, "rejected": http.StatusForbidden}[answer]
	return &rag_gateway.UpsertIndexResponse{HTTPResponse: &http.Response{StatusCode: status}}, nil
}

func (s *scriptedTick) AppendKnowledgeEvent(ctx context.Context, event domain.KnowledgeEvent) (int64, error) {
	if s.answer("append "+event.AggregateID) != "ok" {
		return 0, errors.Join(errors.New("sovereign unavailable"), ctx.Err())
	}
	return 1, nil
}

type scriptedRagClient struct {
	augur_adapter.RagClientInterface
	*scriptedTick
}

func (c scriptedRagClient) UpsertIndexWithResponse(ctx context.Context, body rag_gateway.UpsertIndexJSONRequestBody, editors ...rag_gateway.RequestEditorFn) (*rag_gateway.UpsertIndexResponse, error) {
	return c.scriptedTick.UpsertIndexWithResponse(ctx, body, editors...)
}

func modelRow(t *testing.T, id string) domain.OutboxEvent {
	t.Helper()
	payload, err := json.Marshal(map[string]string{
		"article_id": id, "url": "https://example.com/a", "title": "t", "body": "text " + id,
		"user_id": "11111111-2222-3333-4444-555555555555", "updated_at": "2026-01-01T00:00:00Z",
	})
	require.NoError(t, err)
	return domain.OutboxEvent{ID: id, EventType: "ARTICLE_UPSERT", Payload: payload}
}

// trackerFromModel skips attempts, because the model gives up long before maxOutboxUpsertAttempts.
func trackerFromModel(t *testing.T, view string, skipped int) *outboxRetryTracker {
	t.Helper()
	tracker := newOutboxRetryTracker()
	for i, row := range strings.Split(view, ",") {
		id := strconv.Itoa(i + 1)
		attempts, state, _ := strings.Cut(row, " ")
		n, err := strconv.Atoi(attempts)
		require.NoError(t, err)
		tracker.attempts[id] = skipped + n
		tracker.ragUpserted[id] = state == "upserted"
	}
	return tracker
}

func modelView(tracker *outboxRetryTracker, rows, skipped int) string {
	view := make([]string, 0, rows)
	for i := 1; i <= rows; i++ {
		id, state := strconv.Itoa(i), "new"
		if tracker.ragUpserted[id] {
			state = "upserted"
		}
		view = append(view, fmt.Sprintf("%d %s", tracker.attempts[id]%skipped, state))
	}
	return strings.Join(view, ",")
}

// Every tick that specs/tla/article-outbox-rag/WorkerTick.tla allows, on the real worker and adapter.
func TestModelConformance_OutboxTick(t *testing.T) {
	logger.InitLogger()
	raw, err := os.ReadFile("testdata/outbox_tick_vectors.txt")
	require.NoError(t, err)

	skipped, replayed := 0, 0
	for line := range strings.Lines(string(raw)) {
		fields := strings.Split(strings.TrimSpace(line), "|")
		switch fields[0] {
		case "MODEL":
			modelAttempts, err := strconv.Atoi(fields[2])
			require.NoError(t, err)
			skipped = maxOutboxUpsertAttempts - modelAttempts
		case "TICK":
			before, script, after := fields[1], fields[2], fields[3]
			replayed++
			t.Run(before+"/"+script, func(t *testing.T) {
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				tick := &scriptedTick{t: t, cancel: cancel, rows: strings.Count(before, ",") + 1, script: strings.Split(script, ";")}
				tracker := trackerFromModel(t, before, skipped)

				err := processOutboxEvents(ctx, tick, augur_adapter.NewAugurAdapter(scriptedRagClient{scriptedTick: tick}), tick, tracker)
				if strings.Contains(script, string(domain.OutboxProcessed)) {
					require.NoError(t, err)
				} else {
					require.ErrorIs(t, err, errNothingDelivered)
				}

				require.Empty(t, tick.script, "the model expects more calls")
				require.Equal(t, after, modelView(tracker, tick.rows, skipped))
			})
		}
	}
	require.Positive(t, replayed)
}

type refusingRow struct {
	row      domain.OutboxEvent
	statuses []domain.OutboxEventStatus
}

func (r *refusingRow) ClaimBatch(context.Context, int) ([]domain.OutboxEvent, error) {
	return []domain.OutboxEvent{r.row}, nil
}

func (r *refusingRow) MarkProcessed(_ context.Context, _ domain.OutboxEvent, status domain.OutboxEventStatus, _ string) error {
	r.statuses = append(r.statuses, status)
	return nil
}

func (r *refusingRow) Release(context.Context, domain.OutboxEvent) error {
	r.statuses = append(r.statuses, domain.OutboxPending)
	return nil
}

// AttemptsAtClaim in the model: the count must survive from tick to tick, or a row is retried for ever.
func TestModelConformance_AttemptsSurviveTicks(t *testing.T) {
	logger.InitLogger()
	repo := &refusingRow{row: modelRow(t, "1")}
	tick := OutboxWorkerJob(repo, &alwaysFailRagIntegration{err: rag_integration_port.ErrRagUpsertTransient}, &stubKnowledgeEventPort{})
	for range maxOutboxUpsertAttempts {
		require.ErrorIs(t, tick(t.Context()), errNothingDelivered)
	}

	want := make([]domain.OutboxEventStatus, maxOutboxUpsertAttempts)
	for i := range want {
		want[i] = domain.OutboxPending
	}
	want[maxOutboxUpsertAttempts-1] = domain.OutboxFailed
	require.Equal(t, want, repo.statuses)
}

// LeaseRunsOut in the model happens only between ticks, so a tick must end before the claim's lease does.
func TestModelConformance_LeaseOutlastsTick(t *testing.T) {
	const claimLease = 15 * time.Minute // alt_db.outboxClaimLease

	scheduler := NewJobScheduler()
	components := harvesterComponents(nil)
	RegisterHarvesterJobs(scheduler, components, components.Config)
	for _, job := range scheduler.jobs {
		if job.Name == "outbox-worker" {
			require.Less(t, job.Timeout+(outboxClaimBatchSize+1)*statusUpdateTimeout, claimLease)
			return
		}
	}
	t.Fatal("outbox-worker is not registered")
}
