//go:build integration

package datahubapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"alt/dataplane/gateway/datahub_capability_gateway"
	"alt/dataplane/usecase/outbox_usecase"
	"alt/dataplane/usecase/push_delivery_usecase"
	"alt/domain"
	"alt/gen/proto/services/datahub/v1/datahubv1connect"
	"alt/orchestrator/gateway/push_dispatch_gateway"
	"alt/orchestrator/job"
	"alt/orchestrator/port/push_dispatch_port"
	"alt/orchestrator/port/rag_integration_port"
	"alt/orchestrator/usecase/push_dispatch_usecase"
	"alt/shared/driver/alt_db"
	"alt/shared/gateway/datahub_gateway"
	"alt/test_utils/pgtest"
	"alt/utils/logger"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/require"
)

// These run the real worker and the real dispatcher against the real provider
// and a real PostgreSQL. A lease runs out while the first holder is still at
// work, a second holder takes the row, and the first one reports afterwards.

// serveQueues starts the provider's two queues on top of pool.
func serveQueues(t *testing.T, pool *pgxpool.Pool) (datahubv1connect.DataHubServiceClient, *alt_db.AltDBRepository) {
	t.Helper()
	db := alt_db.NewAltDBRepositoryWithPool(pool)
	h := newTestHandler(func(h *Handler) {
		h.outboxUsecase = outbox_usecase.NewOutboxUsecase(datahub_capability_gateway.NewOutboxGateway(db))
		h.pushDeliveries = push_delivery_usecase.NewPushDeliveryUsecase(datahub_capability_gateway.NewPushDeliveryGateway(db))
		h.logger = slog.Default()
	})
	mux := http.NewServeMux()
	mux.Handle(datahubv1connect.NewDataHubServiceHandler(h))
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	return datahubv1connect.NewDataHubServiceClient(server.Client(), server.URL), db
}

type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// captureLogs collects what the job and the dispatcher log, as one JSON object per line.
func captureLogs(t *testing.T) *lockedBuffer {
	t.Helper()
	logs := &lockedBuffer{}
	previousDefault, previousLogger := slog.Default(), logger.Logger
	captured := slog.New(slog.NewJSONHandler(logs, nil))
	slog.SetDefault(captured)
	logger.Logger = captured
	t.Cleanup(func() {
		slog.SetDefault(previousDefault)
		logger.Logger = previousLogger
	})
	return logs
}

func countLogs(t *testing.T, logs *lockedBuffer, level, message string) int {
	t.Helper()
	n := 0
	dec := json.NewDecoder(bytes.NewBufferString(logs.String()))
	for {
		var entry map[string]any
		err := dec.Decode(&entry)
		if err == io.EOF {
			return n
		}
		require.NoError(t, err)
		if entry["level"] == level && entry["msg"] == message {
			n++
		}
	}
}

func expireLease(t *testing.T, pool *pgxpool.Pool, table string) {
	t.Helper()
	_, err := pool.Exec(context.Background(), "UPDATE "+table+" SET next_attempt_at = clock_timestamp()")
	require.NoError(t, err)
}

// requireNamedClaims fails when a worker of this build closed a row without
// saying which claim it was closing, which would leave only the state to guard it.
func requireNamedClaims(t *testing.T, logs *lockedBuffer) {
	t.Helper()
	require.Zero(t, countLogs(t, logs, "WARN", "queue row closed without naming its claim"))
}

type ragStub struct {
	upserts  int
	onUpsert func() error
}

func (r *ragStub) UpsertArticle(context.Context, rag_integration_port.UpsertArticleInput) error {
	r.upserts++
	if r.onUpsert != nil {
		return r.onUpsert()
	}
	return nil
}

type knowledgeStub struct{}

func (knowledgeStub) AppendKnowledgeEvent(context.Context, domain.KnowledgeEvent) (int64, error) {
	return 1, nil
}

func enqueueArticle(t *testing.T, pool *pgxpool.Pool) string {
	t.Helper()
	id := uuid.NewString()
	payload, err := json.Marshal(map[string]string{
		"article_id": id,
		"url":        "https://example.com/" + id,
		"title":      "Example article",
		"body":       "Example body.",
		"user_id":    uuid.NewString(),
		"updated_at": time.Now().Format(time.RFC3339),
	})
	require.NoError(t, err)
	var eventID uuid.UUID
	require.NoError(t, pool.QueryRow(context.Background(),
		`INSERT INTO outbox_events (event_type, payload) VALUES ('ARTICLE_UPSERT', $1) RETURNING id`,
		string(payload)).Scan(&eventID))
	return eventID.String()
}

func outboxStatus(t *testing.T, pool *pgxpool.Pool, id string) string {
	t.Helper()
	var status string
	require.NoError(t, pool.QueryRow(context.Background(),
		`SELECT status FROM outbox_events WHERE id = $1`, id).Scan(&status))
	return status
}

func TestLeaseTakeover_ALateOutboxWorkerDoesNotReopenADeliveredArticle(t *testing.T) {
	for name, lateOutcome := range map[string]error{
		"the late upsert timed out":    fmt.Errorf("%w: timed out", rag_integration_port.ErrRagUpsertTransient),
		"the late upsert was rejected": errors.New("RAG UpsertIndex returned status 400"),
		"the late upsert went through": nil,
	} {
		t.Run(name, func(t *testing.T) {
			pool := pgtest.NewDB(t)
			logs := captureLogs(t)
			client, _ := serveQueues(t, pool)
			eventID := enqueueArticle(t, pool)

			holderRAG := &ragStub{}
			holder := job.OutboxWorkerJob(datahub_gateway.NewOutboxGateway(client), holderRAG, knowledgeStub{})
			lateRAG := &ragStub{onUpsert: func() error {
				expireLease(t, pool, "outbox_events")
				require.NoError(t, holder(context.Background()))
				require.Equal(t, "PROCESSED", outboxStatus(t, pool, eventID))
				return lateOutcome
			}}
			late := job.OutboxWorkerJob(datahub_gateway.NewOutboxGateway(client), lateRAG, knowledgeStub{})

			require.NoError(t, late(context.Background()))
			expireLease(t, pool, "outbox_events")
			require.NoError(t, holder(context.Background()))

			require.Equal(t, "PROCESSED", outboxStatus(t, pool, eventID))
			require.Equal(t, 1, holderRAG.upserts, "a delivered article must not be delivered again")
			require.Equal(t, 1, countLogs(t, logs, "WARN", "outbox lease lost, leaving the event to its new holder"))
			require.Equal(t, 1, countLogs(t, logs, "INFO", "Successfully processed outbox event"),
				"only the worker whose write landed reports success")
			requireNamedClaims(t, logs)
		})
	}
}

func TestLeaseTakeover_ALateOutboxWorkerDoesNotDisturbTheOneStillWorking(t *testing.T) {
	for name, lateOutcome := range map[string]error{
		"the late upsert timed out":    fmt.Errorf("%w: timed out", rag_integration_port.ErrRagUpsertTransient),
		"the late upsert was rejected": errors.New("RAG UpsertIndex returned status 400"),
		"the late upsert went through": nil,
	} {
		t.Run(name, func(t *testing.T) {
			pool := pgtest.NewDB(t)
			logs := captureLogs(t)
			client, _ := serveQueues(t, pool)
			eventID := enqueueArticle(t, pool)

			holderWorking, lateDone, holderDone := make(chan struct{}), make(chan struct{}), make(chan error, 1)
			holderRAG := &ragStub{}
			holderRAG.onUpsert = func() error {
				if holderRAG.upserts == 1 {
					close(holderWorking)
					<-lateDone
				}
				return nil
			}
			holder := job.OutboxWorkerJob(datahub_gateway.NewOutboxGateway(client), holderRAG, knowledgeStub{})
			lateRAG := &ragStub{onUpsert: func() error {
				expireLease(t, pool, "outbox_events")
				go func() { holderDone <- holder(context.Background()) }()
				<-holderWorking
				return lateOutcome
			}}
			late := job.OutboxWorkerJob(datahub_gateway.NewOutboxGateway(client), lateRAG, knowledgeStub{})

			lateErr := late(context.Background())
			statusWhileHolderWorks := outboxStatus(t, pool, eventID)
			close(lateDone)
			require.NoError(t, <-holderDone)
			require.NoError(t, lateErr)
			expireLease(t, pool, "outbox_events")
			require.NoError(t, holder(context.Background()))

			require.Equal(t, "PROCESSING", statusWhileHolderWorks, "the row is still the new holder's")
			require.Equal(t, "PROCESSED", outboxStatus(t, pool, eventID))
			require.Equal(t, 1, holderRAG.upserts, "a delivered article must not be delivered again")
			require.Equal(t, 1, countLogs(t, logs, "WARN", "outbox lease lost, leaving the event to its new holder"))
			requireNamedClaims(t, logs)
		})
	}
}

type pushSenderStub struct {
	calls  int
	onSend func() push_dispatch_port.SendOutcome
}

func (s *pushSenderStub) Send(context.Context, push_dispatch_port.SendRequest) (push_dispatch_port.SendOutcome, error) {
	s.calls++
	return s.onSend(), nil
}

func TestLeaseTakeover_ALateDispatcherDoesNotCauseASecondPush(t *testing.T) {
	pool := pgtest.NewDB(t)
	logs := captureLogs(t)
	client, db := serveQueues(t, pool)
	ctx := context.Background()

	userID := uuid.NewString()
	_, err := db.UpsertPushSubscription(ctx, domain.PushSubscription{
		UserID: userID, Endpoint: "https://push.example/endpoint/" + uuid.NewString(),
		P256dh: "p256dh", Auth: "auth", VAPIDKeyFingerprint: "pgtest",
		Preferences: domain.NotificationPreferences{RecapReady: true},
	})
	require.NoError(t, err)
	occurred := time.Now().Add(-time.Hour)
	delivered, _, err := db.EnqueueNotification(ctx, domain.NotificationEnqueue{
		DedupeKey: "recap:" + uuid.NewString(), UserID: userID, Kind: domain.NotificationKindRecapReady,
		Payload: []byte(`{"kind":"recap_ready","url":"/recap"}`), OccurredAt: occurred, ExpiresAt: occurred.Add(24 * time.Hour),
	})
	require.NoError(t, err)
	require.Equal(t, 1, delivered)

	dispatcher := func(name string, sender push_dispatch_port.SenderPort) *push_dispatch_usecase.Usecase {
		return push_dispatch_usecase.New(
			push_dispatch_gateway.NewDeliveryGateway(datahub_gateway.NewPushDeliveryGateway(client), name),
			push_dispatch_gateway.NewSubscriptionGateway(datahub_gateway.NewPushSubscriptionGateway(client)),
			sender)
	}

	lateSending, lateMayAnswer := make(chan struct{}), make(chan struct{})
	type result struct {
		stats push_dispatch_usecase.Stats
		err   error
	}
	lateDone := make(chan result, 1)
	late := dispatcher("dispatcher-a", &pushSenderStub{onSend: func() push_dispatch_port.SendOutcome {
		close(lateSending)
		<-lateMayAnswer
		return push_dispatch_port.SendOutcome{StatusCode: http.StatusServiceUnavailable, Retryable: true}
	}})
	go func() {
		stats, err := late.DispatchBatch(ctx, 10)
		lateDone <- result{stats, err}
	}()
	<-lateSending
	expireLease(t, pool, "push_deliveries")

	var lateResult result
	accepted := &pushSenderStub{}
	accepted.onSend = func() push_dispatch_port.SendOutcome {
		if accepted.calls == 1 {
			close(lateMayAnswer)
			lateResult = <-lateDone
		}
		return push_dispatch_port.SendOutcome{StatusCode: http.StatusCreated}
	}
	holder := dispatcher("dispatcher-b", accepted)
	stats, err := holder.DispatchBatch(ctx, 10)
	require.NoError(t, err)
	require.NoError(t, lateResult.err)
	expireLease(t, pool, "push_deliveries")
	again, err := holder.DispatchBatch(ctx, 10)
	require.NoError(t, err)

	require.Equal(t, 1, accepted.calls, "the device must not get the same notification twice")
	require.Zero(t, again.Claimed)
	require.Equal(t, 1, stats.Sent)
	require.Zero(t, lateResult.stats.Released, "the late dispatcher released nothing")
	var state string
	require.NoError(t, pool.QueryRow(ctx, `SELECT state FROM push_deliveries`).Scan(&state))
	require.Equal(t, string(domain.NotificationSent), state)
	require.Equal(t, 1, countLogs(t, logs, "WARN", "push_delivery_lease_lost"))
	requireNamedClaims(t, logs)
}
