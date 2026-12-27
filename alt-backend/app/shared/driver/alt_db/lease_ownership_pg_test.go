//go:build integration

package alt_db

import (
	"context"
	"testing"
	"time"

	"alt/domain"
	"alt/test_utils/pgtest"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/require"
)

func rowJSON(t *testing.T, pool *pgxpool.Pool, table string) string {
	t.Helper()
	var row string
	require.NoError(t, pool.QueryRow(context.Background(), "SELECT to_jsonb(r)::text FROM "+table+" r").Scan(&row))
	return row
}

func expireLeases(t *testing.T, pool *pgxpool.Pool, table string) {
	t.Helper()
	_, err := pool.Exec(context.Background(), "UPDATE "+table+" SET next_attempt_at = clock_timestamp()")
	require.NoError(t, err)
}

// A claims, the lease runs out, B claims, A writes late.
func TestLeaseOwnership_OutboxEvents(t *testing.T) {
	ctx := context.Background()
	reason := "late"
	closeRow := func(repo *OutboxRepository, e OutboxEvent, status string) error {
		return repo.UpdateOutboxEventStatus(ctx, e.ID, e.LeaseExpiresAt, status, &reason)
	}
	claim := func(t *testing.T, repo *OutboxRepository) OutboxEvent {
		t.Helper()
		events, err := repo.FetchAndLockPendingOutboxEvents(ctx, 1)
		require.NoError(t, err)
		require.Len(t, events, 1)
		return events[0]
	}
	setup := func(t *testing.T) (*pgxpool.Pool, *OutboxRepository) {
		t.Helper()
		pool := pgtest.NewDB(t)
		_, err := pool.Exec(ctx, `INSERT INTO outbox_events (event_type, payload) VALUES ('ARTICLE_UPSERT', '{}')`)
		require.NoError(t, err)
		return pool, &OutboxRepository{pool: pool}
	}

	for _, status := range []string{"PROCESSED", "FAILED", "PENDING"} {
		t.Run("holder writes "+status, func(t *testing.T) {
			pool, repo := setup(t)
			require.NoError(t, closeRow(repo, claim(t, repo), status))
			require.Contains(t, rowJSON(t, pool, "outbox_events"), `"status": "`+status+`"`)
		})
		for name, holderDone := range map[string]bool{"working": false, "done": true} {
			t.Run("late "+status+" while the new holder is "+name, func(t *testing.T) {
				pool, repo := setup(t)
				late := claim(t, repo)
				expireLeases(t, pool, "outbox_events")
				holder := claim(t, repo)
				require.Equal(t, late.ID, holder.ID)
				if holderDone {
					require.NoError(t, closeRow(repo, holder, "PROCESSED"))
				}
				before := rowJSON(t, pool, "outbox_events")

				err := closeRow(repo, late, status)

				require.JSONEq(t, before, rowJSON(t, pool, "outbox_events"))
				require.ErrorIs(t, err, ErrLeaseLost)
			})
		}
	}
}

func TestLeaseOwnership_PushDeliveries(t *testing.T) {
	ctx := context.Background()
	writes := map[string]func(*PushRepository, domain.PushDelivery) error{
		"sent": func(repo *PushRepository, d domain.PushDelivery) error {
			return repo.MarkPushDeliverySent(ctx, d.ID, d.Attempts, 201)
		},
		"pending": func(repo *PushRepository, d domain.PushDelivery) error {
			return repo.ReleasePushDelivery(ctx, d.ID, d.Attempts, time.Now(), "late")
		},
		"dead": func(repo *PushRepository, d domain.PushDelivery) error {
			return repo.MarkPushDeliveryDead(ctx, d.ID, d.Attempts, 400, "late")
		},
	}
	claim := func(t *testing.T, repo *PushRepository, lockedBy string) domain.PushDelivery {
		t.Helper()
		deliveries, err := repo.ClaimPushDeliveryBatch(ctx, lockedBy, 1, time.Minute)
		require.NoError(t, err)
		require.Len(t, deliveries, 1)
		return deliveries[0]
	}
	setup := func(t *testing.T) (*pgxpool.Pool, *PushRepository) {
		t.Helper()
		pool := pgtest.NewDB(t)
		repo := NewPushRepository(pool)
		userID := "8f14e45f-ceea-467a-9d0c-1a2b3c4d5e6f"
		subscriptionFor(t, repo, userID, allKindsOn())
		delivered, _, err := repo.EnqueueNotification(ctx, enqueueFor(userID, domain.NotificationKindRecapReady, []byte(`{}`)))
		require.NoError(t, err)
		require.Equal(t, 1, delivered)
		return pool, repo
	}

	for state, write := range writes {
		t.Run("holder writes "+state, func(t *testing.T) {
			pool, repo := setup(t)
			require.NoError(t, write(repo, claim(t, repo, "dispatcher-a")))
			require.Contains(t, rowJSON(t, pool, "push_deliveries"), `"state": "`+state+`"`)
		})
		for name, holderDone := range map[string]bool{"working": false, "done": true} {
			t.Run("late "+state+" while the new holder is "+name, func(t *testing.T) {
				pool, repo := setup(t)
				late := claim(t, repo, "dispatcher-a")
				expireLeases(t, pool, "push_deliveries")
				holder := claim(t, repo, "dispatcher-b")
				require.Equal(t, late.ID, holder.ID)
				if holderDone {
					require.NoError(t, writes["sent"](repo, holder))
				}
				before := rowJSON(t, pool, "push_deliveries")

				err := write(repo, late)

				require.JSONEq(t, before, rowJSON(t, pool, "push_deliveries"))
				require.ErrorIs(t, err, ErrLeaseLost)
			})
		}
	}
}

// A harvester or notifier built before claims were named sends no mark. It must
// still be able to close its row, and still not reopen a closed one.
func TestLeaseOwnership_CallersThatDoNotNameTheirClaim(t *testing.T) {
	ctx := context.Background()
	pool := pgtest.NewDB(t)
	outbox, push := &OutboxRepository{pool: pool}, NewPushRepository(pool)

	_, err := pool.Exec(ctx, `INSERT INTO outbox_events (event_type, payload) VALUES ('ARTICLE_UPSERT', '{}')`)
	require.NoError(t, err)
	events, err := outbox.FetchAndLockPendingOutboxEvents(ctx, 1)
	require.NoError(t, err)
	require.Len(t, events, 1)
	require.NoError(t, outbox.UpdateOutboxEventStatus(ctx, events[0].ID, time.Time{}, "PROCESSED", nil))
	require.ErrorIs(t, outbox.UpdateOutboxEventStatus(ctx, events[0].ID, time.Time{}, "PENDING", nil), ErrLeaseLost)
	require.Contains(t, rowJSON(t, pool, "outbox_events"), `"status": "PROCESSED"`)

	userID := "8f14e45f-ceea-467a-9d0c-1a2b3c4d5e6f"
	subscriptionFor(t, push, userID, allKindsOn())
	_, _, err = push.EnqueueNotification(ctx, enqueueFor(userID, domain.NotificationKindRecapReady, []byte(`{}`)))
	require.NoError(t, err)
	deliveries, err := push.ClaimPushDeliveryBatch(ctx, "dispatcher-a", 1, time.Minute)
	require.NoError(t, err)
	require.Len(t, deliveries, 1)
	require.NoError(t, push.MarkPushDeliverySent(ctx, deliveries[0].ID, 0, 201))
	require.ErrorIs(t, push.ReleasePushDelivery(ctx, deliveries[0].ID, 0, time.Now(), "late"), ErrLeaseLost)
	require.Contains(t, rowJSON(t, pool, "push_deliveries"), `"state": "sent"`)
}
