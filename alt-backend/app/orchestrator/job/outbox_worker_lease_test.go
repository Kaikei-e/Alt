package job

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"testing"

	"alt/domain"
	"alt/orchestrator/port/rag_integration_port"
	"alt/utils/logger"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
)

// takenOverRepo refuses every write to the events another worker has claimed.
type takenOverRepo struct {
	*mockOutboxRepo
	lost map[string]error
}

func (r *takenOverRepo) MarkProcessed(ctx context.Context, event domain.OutboxEvent, status domain.OutboxEventStatus, errMsg string) error {
	if err := r.lost[event.ID]; err != nil {
		return err
	}
	return r.mockOutboxRepo.MarkProcessed(ctx, event, status, errMsg)
}

func (r *takenOverRepo) Release(ctx context.Context, event domain.OutboxEvent) error {
	if err := r.lost[event.ID]; err != nil {
		return err
	}
	return r.mockOutboxRepo.Release(ctx, event)
}

func TestProcessOutboxEvents_CountsOnlyOutcomesThatReachedTheRow(t *testing.T) {
	const lostMessage = "outbox lease lost, leaving the event to its new holder"
	transient := &alwaysFailRagIntegration{err: rag_integration_port.ErrRagUpsertTransient}
	rejected := &alwaysFailRagIntegration{err: errors.New("RAG UpsertIndex returned status 400")}

	tests := []struct {
		name     string
		rag      rag_integration_port.ArticleUpsertPort
		writeErr error
		// counter is where the one event that is still ours shows up.
		counter string
		level   string
		message string
		// otherCounter is where the unwritten event shows up, if anywhere.
		otherCounter string
		tickErr      error
	}{
		{name: "delivered, lease lost", rag: &alwaysFailRagIntegration{}, writeErr: domain.ErrLeaseLost,
			counter: "alt_harvester_outbox_events_processed_total", level: "WARN", message: lostMessage},
		{name: "released, lease lost", rag: transient, writeErr: domain.ErrLeaseLost, tickErr: errNothingDelivered,
			counter: "alt_harvester_outbox_events_retried_total", level: "WARN", message: lostMessage},
		{name: "failed, lease lost", rag: rejected, writeErr: domain.ErrLeaseLost, tickErr: errNothingDelivered,
			counter: "alt_harvester_outbox_events_failed_total", level: "WARN", message: lostMessage},
		{name: "delivered, provider unreachable", rag: &alwaysFailRagIntegration{}, writeErr: errors.New("connection refused"),
			counter: "alt_harvester_outbox_events_processed_total", level: "ERROR", message: "Failed to update outbox event status"},
		{name: "released, provider unreachable", rag: transient, writeErr: errors.New("connection refused"), tickErr: errNothingDelivered,
			counter: "alt_harvester_outbox_events_retried_total", level: "ERROR", message: "Failed to release outbox event for retry",
			otherCounter: "alt_harvester_outbox_events_release_failed_total"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var logs bytes.Buffer
			previousLogger := logger.Logger
			logger.Logger = slog.New(slog.NewTextHandler(&logs, nil))
			reader := sdkmetric.NewManualReader()
			previousProvider := otel.GetMeterProvider()
			otel.SetMeterProvider(sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader)))
			outboxMeterOnce = sync.Once{}
			t.Cleanup(func() {
				logger.Logger = previousLogger
				otel.SetMeterProvider(previousProvider)
				outboxMeterOnce = sync.Once{}
			})

			unwritten, ours := uuid.NewString(), uuid.NewString()
			repo := &takenOverRepo{
				mockOutboxRepo: &mockOutboxRepo{events: []domain.OutboxEvent{
					outboxUpsertEventFixture(unwritten), outboxUpsertEventFixture(ours),
				}},
				lost: map[string]error{unwritten: tt.writeErr},
			}

			err := processOutboxEvents(context.Background(), repo, tt.rag, &stubKnowledgeEventPort{}, newOutboxRetryTracker())
			require.ErrorIs(t, err, tt.tickErr)

			assert.Empty(t, repo.statusOf(unwritten))
			assert.NotEmpty(t, repo.statusOf(ours), "the rest of the batch still runs")
			assert.Equal(t, 1, strings.Count(logs.String(), "level="+tt.level+` msg="`+tt.message+`"`), logs.String())

			var rm metricdata.ResourceMetrics
			require.NoError(t, reader.Collect(context.Background(), &rm))
			for _, name := range []string{
				"alt_harvester_outbox_events_processed_total",
				"alt_harvester_outbox_events_retried_total",
				"alt_harvester_outbox_events_failed_total",
				"alt_harvester_outbox_events_release_failed_total",
			} {
				var want int64
				if name == tt.counter || name == tt.otherCounter {
					want = 1
				}
				assert.Equal(t, want, sumCounterValue(rm, name), name)
			}
		})
	}
}

func TestProcessOutboxEvents_CancelledTickReleasesPastALostLease(t *testing.T) {
	logger.InitLogger()
	first, second := uuid.NewString(), uuid.NewString()
	repo := &takenOverRepo{
		mockOutboxRepo: &mockOutboxRepo{events: []domain.OutboxEvent{
			outboxUpsertEventFixture(first), outboxUpsertEventFixture(second),
		}},
		lost: map[string]error{first: domain.ErrLeaseLost},
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	err := processOutboxEvents(ctx, repo, &alwaysFailRagIntegration{}, &stubKnowledgeEventPort{}, newOutboxRetryTracker())
	require.ErrorIs(t, err, errNothingDelivered)

	assert.Empty(t, repo.statusOf(first))
	assert.Equal(t, string(domain.OutboxPending), repo.statusOf(second))
}
