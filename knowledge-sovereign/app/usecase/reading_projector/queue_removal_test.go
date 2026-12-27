package reading_projector

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"knowledge-sovereign/driver/sovereign_db"
)

type queueRemovalCase struct {
	name        string
	events      []sovereign_db.KnowledgeEvent
	wantRemoved string
}

// queueRemovalCases is shared by the fake-backed test and the real PostgreSQL one.
func queueRemovalCases(t *testing.T, tenantID, userID, articleID uuid.UUID) []queueRemovalCase {
	t.Helper()
	t0 := time.Date(2026, 11, 18, 9, 0, 0, 0, time.UTC)
	aggregateID := "article:" + articleID.String()

	queued := func(seq int64, at time.Time) sovereign_db.KnowledgeEvent {
		return readingEvt(t, seq, eventReadingQueued, at, tenantID, userID, aggregateID, map[string]any{
			"article_id":           articleID.String(),
			"queued_at":            at.Format(time.RFC3339),
			"expires_at":           at.Add(48 * time.Hour).Format(time.RFC3339),
			"queue_policy_version": 1,
		})
	}
	unqueued := func(seq int64, at time.Time) sovereign_db.KnowledgeEvent {
		return readingEvt(t, seq, eventReadingUnqueue, at, tenantID, userID, aggregateID, map[string]any{
			"article_id": articleID.String(),
		})
	}
	// A one-minute read of a 1,500-character article down to its end.
	readUntil := func(seq int64, endedAt time.Time) sovereign_db.KnowledgeEvent {
		return readingEvt(t, seq, eventSessionEnded, endedAt, tenantID, userID, aggregateID, map[string]any{
			"article_id":        articleID.String(),
			"active_dwell_ms":   60_000,
			"body_length_chars": 1500,
			"reached_end":       true,
		})
	}

	return []queueRemovalCase{
		{
			name:   "queued while reading, closed two seconds later",
			events: []sovereign_db.KnowledgeEvent{queued(1, t0), readUntil(2, t0.Add(2*time.Second))},
		},
		{
			name:   "queued after reading, the session report arrives late",
			events: []sovereign_db.KnowledgeEvent{queued(1, t0), readUntil(2, t0.Add(-time.Hour))},
		},
		{
			name: "queued again after removal, the earlier session report arrives late",
			events: []sovereign_db.KnowledgeEvent{
				queued(1, t0),
				unqueued(2, t0.Add(10*time.Minute)),
				queued(3, t0.Add(20*time.Minute)),
				readUntil(4, t0.Add(15*time.Minute)),
			},
		},
		{
			name:        "queued, then read from the start",
			events:      []sovereign_db.KnowledgeEvent{queued(1, t0), readUntil(2, t0.Add(4*time.Hour))},
			wantRemoved: "read",
		},
		{
			name:        "queued and opened in the same second",
			events:      []sovereign_db.KnowledgeEvent{queued(1, t0), readUntil(2, t0.Add(time.Minute))},
			wantRemoved: "read",
		},
		{
			name:        "removed by hand from a device whose clock is behind",
			events:      []sovereign_db.KnowledgeEvent{queued(1, t0), unqueued(2, t0.Add(-5*time.Minute))},
			wantRemoved: "unqueued",
		},
	}
}

func TestReadingProjector_OnlyAReadingStartedAfterQueueingLeavesTheQueue(t *testing.T) {
	tenantID, userID, articleID := uuid.New(), uuid.New(), uuid.New()
	key := queueKey{userID: userID, articleID: articleID}

	for _, tc := range queueRemovalCases(t, tenantID, userID, articleID) {
		t.Run(tc.name, func(t *testing.T) {
			repo := newFakeReadingRepo(tc.events)
			require.NoError(t, NewProjector(repo, nil, Config{}).RunBatch(context.Background()))

			row, ok := repo.queue[key]
			require.True(t, ok)
			assert.Equal(t, tc.wantRemoved, row.removedReason)
			assert.Equal(t, tc.wantRemoved != "", row.removedAt != nil)
			if tc.wantRemoved != "unqueued" {
				assert.Contains(t, repo.sources, key, "the reading itself still counts")
			}
		})
	}
}
