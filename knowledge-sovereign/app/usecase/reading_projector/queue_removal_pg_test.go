//go:build integration

package reading_projector

import (
	"context"
	"log/slog"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"knowledge-sovereign/driver/sovereign_db"
	"knowledge-sovereign/test_utils/pgtest"
)

func pgDumpReadingTable(ctx context.Context, t *testing.T, db *pgxpool.Pool, table string) []map[string]any {
	t.Helper()
	rows, err := db.Query(ctx, "SELECT * FROM "+table+" ORDER BY user_id, article_id")
	require.NoError(t, err)
	out, err := pgx.CollectRows(rows, pgx.RowToMap)
	require.NoError(t, err)
	return out
}

// Not parallel: a sibling writing to the shared cluster delays when a sequence hole may be abandoned.
func TestProjector_QueueRemovalOnRealPostgresIsTheSameAfterARebuild(t *testing.T) {
	ctx := context.Background()

	tenantID, userID, articleID := uuid.New(), uuid.New(), uuid.New()
	for _, tc := range queueRemovalCases(t, tenantID, userID, articleID) {
		t.Run(tc.name, func(t *testing.T) {
			db := pgtest.NewDB(t)
			repo := sovereign_db.NewRepository(db)
			for _, evt := range tc.events {
				_, err := db.Exec(ctx, `INSERT INTO knowledge_events
					(occurred_at, tenant_id, user_id, actor_type, actor_id, event_type, aggregate_type, aggregate_id, dedupe_key, payload)
					VALUES ($1, $2, $3, 'user', '', $4, 'reading_session', $5, $6, $7)`,
					evt.OccurredAt, evt.TenantID, evt.UserID, evt.EventType, evt.AggregateID, evt.EventID.String(), []byte(evt.Payload))
				require.NoError(t, err)
			}
			logger := slog.New(&pgReadingRecordingHandler{})
			pgReadingDrainFromCheckpointZero(ctx, t, NewProjector(repo, logger, Config{}))

			queue := pgDumpReadingTable(ctx, t, db, "reading_queue_items")
			sources := pgDumpReadingTable(ctx, t, db, "reading_sources")
			require.Len(t, queue, 1)
			assert.Equal(t, tc.wantRemoved, queue[0]["removed_reason"])
			assert.Equal(t, tc.wantRemoved != "", queue[0]["removed_at"] != nil)

			_, err := repo.RebuildProjection(ctx, sovereign_db.RebuildTargetReading)
			require.NoError(t, err)
			require.Empty(t, pgDumpReadingTable(ctx, t, db, "reading_queue_items"))
			pgReadingDrainFromCheckpointZero(ctx, t, NewProjector(repo, logger, Config{}))
			assert.Equal(t, queue, pgDumpReadingTable(ctx, t, db, "reading_queue_items"))
			assert.Equal(t, sources, pgDumpReadingTable(ctx, t, db, "reading_sources"))
		})
	}
}
