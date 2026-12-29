//go:build integration

package sovereign_db

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"knowledge-sovereign/test_utils/pgtest"
)

func TestGetKnowledgeEventLastOccurrenceAges_ReadsOnlyMatchingIndexEntries(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	db := pgtest.NewDB(t)

	newest := time.Date(2026, 3, 20, 0, 0, 0, 0, time.UTC)
	pgExec(ctx, t, db, `INSERT INTO knowledge_events
		(occurred_at, tenant_id, actor_type, event_type, aggregate_type, aggregate_id, dedupe_key, payload)
		SELECT $1::timestamptz - n * interval '10 seconds', $2, 'service',
		       CASE WHEN n > 59000 THEN 'reading.quiet_producer.v1' WHEN n % 2 = 0 THEN 'reading.busy_producer_a.v1' ELSE 'reading.busy_producer_b.v1' END,
		       'article', 'a', 'k' || n, '{}'::jsonb
		FROM generate_series(0, 59999) AS n`, newest, uuid.New())
	pgExec(ctx, t, db, `ANALYZE knowledge_events`)

	const busyA, busyB, quiet = "reading.busy_producer_a.v1", "reading.busy_producer_b.v1", "reading.quiet_producer.v1"
	watched := []string{busyA, busyB, quiet, "reading.never_seen.v1"}
	rows, err := db.Query(ctx, "EXPLAIN (ANALYZE, COSTS OFF, TIMING OFF) "+knowledgeEventLastOccurrenceAgesQuery, watched)
	require.NoError(t, err)
	lines, err := pgx.CollectRows(rows, pgx.RowTo[string])
	require.NoError(t, err)
	assert.NotContains(t, strings.Join(lines, "\n"), "Rows Removed by Filter")

	ages, err := NewRepository(db).GetKnowledgeEventLastOccurrenceAges(ctx, watched)
	require.NoError(t, err)
	require.Len(t, ages, 3)
	assert.InDelta(t, 10, ages[busyB]-ages[busyA], 1)
	assert.InDelta(t, 59001*10, ages[quiet]-ages[busyA], 1)
}
