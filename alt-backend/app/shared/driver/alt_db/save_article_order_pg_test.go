//go:build integration

package alt_db

import (
	"context"
	"strings"
	"testing"
	"time"

	"alt/test_utils/pgtest"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// SavedAt in specs/tla/article-outbox-rag: updated_at follows commit order, although created_at does not.
func TestSaveArticleForUserPG_SaveTimeFollowsCommitOrder(t *testing.T) {
	for name, saveAgain := range map[string]bool{"new article": false, "existing article": true} {
		t.Run(name, func(t *testing.T) {
			pool := pgtest.NewDB(t)
			repo := &ArticleRepository{pool: pool}
			ctx := t.Context()
			const url = "https://example.com/overlapping"
			user := uuid.New()
			if saveAgain {
				_, _, err := repo.SaveArticleForUser(ctx, url, "t", strings.Repeat("0", 120), user)
				require.NoError(t, err)
			}

			first, err := pool.Begin(ctx)
			require.NoError(t, err)
			defer func() { _ = first.Rollback(context.Background()) }()
			_, _, err = repo.UpsertArticleWithTx(ctx, first, "t", strings.Repeat("1", 120), url, user, nil)
			require.NoError(t, err)

			saved := make(chan error, 1)
			go func() {
				_, _, err := repo.SaveArticleForUser(ctx, url, "t", strings.Repeat("2", 120), user)
				saved <- err
			}()
			require.Eventually(t, func() bool {
				var waiting bool
				err := pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM pg_stat_activity
					WHERE datname = current_database() AND wait_event_type = 'Lock')`).Scan(&waiting)
				return assert.NoError(t, err) && waiting
			}, 10*time.Second, 5*time.Millisecond, "the second save must wait for the first")
			firstEnds := time.Now()
			require.NoError(t, first.Commit(ctx))
			require.NoError(t, <-saved)

			var updatedAt string
			var createdAt time.Time
			require.NoError(t, pool.QueryRow(ctx, `SELECT payload->>'updated_at', created_at FROM outbox_events
				WHERE payload->>'body' = $1`, strings.Repeat("2", 120)).Scan(&updatedAt, &createdAt))
			savedAt, err := time.Parse(time.RFC3339, updatedAt)
			require.NoError(t, err)
			require.True(t, savedAt.After(firstEnds), "saved at %s, but the first save was still open at %s", savedAt, firstEnds)
			require.True(t, createdAt.Before(firstEnds), "created_at is the time of BEGIN, so it cannot order the two saves")
		})
	}
}
