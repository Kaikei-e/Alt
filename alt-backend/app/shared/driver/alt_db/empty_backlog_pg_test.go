//go:build integration

package alt_db

import (
	"fmt"
	"testing"
	"time"

	"alt/test_utils/pgtest"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/require"
)

// seedArticles writes n articles, two per minute so that id has to break
// created_at ties, and summarizes and tags all but every gap-th one. Some of
// those left over are deleted, so they are not backlog either. Rows are as
// wide as real ones, because the planner's choice of scan depends on it.
func seedArticles(t *testing.T, pool *pgxpool.Pool, n, gap int) {
	t.Helper()
	ctx := t.Context()
	feedID := seedCooccurrenceFeed(t, pool, "backlog")

	_, err := pool.Exec(ctx, `
		INSERT INTO articles (title, content, url, user_id, feed_id, created_at, deleted_at)
		SELECT i::text, repeat('x', 900), 'https://example.com/' || i, $1, $2,
		       timestamp '2026-01-01' + (i / 2) * interval '1 minute',
		       CASE WHEN i % (11 * $3) = 0 THEN now() END
		FROM generate_series(1, $4) i`, uuid.New(), feedID, gap, n)
	require.NoError(t, err)

	_, err = pool.Exec(ctx, `
		INSERT INTO article_summaries (article_id, article_title, summary_japanese, user_id)
		SELECT id, title, repeat('x', 900), user_id FROM articles WHERE title::int % $1 <> 0`, gap)
	require.NoError(t, err)

	_, err = pool.Exec(ctx, `
		WITH tag AS (INSERT INTO feed_tags (feed_id, tag_name) VALUES ($1, 'tag') RETURNING id)
		INSERT INTO article_tags (article_id, feed_tag_id)
		SELECT a.id, tag.id FROM articles a, tag WHERE a.title::int % $2 <> 0`, feedID, gap)
	require.NoError(t, err)

	_, err = pool.Exec(ctx, `VACUUM ANALYZE articles, article_summaries, article_tags`)
	require.NoError(t, err)
}

func expectedBacklog(t *testing.T, pool *pgxpool.Pool, gap int) []string {
	t.Helper()
	var ids []string
	require.NoError(t, pool.QueryRow(t.Context(), `
		SELECT array_agg(id::text ORDER BY created_at DESC, id DESC) FROM articles
		WHERE deleted_at IS NULL AND title::int % $1 = 0`, gap).Scan(&ids))
	return ids
}

// oneConnection makes block counts readable: a backend publishes its own statistics when told to.
func oneConnection(t *testing.T, pool *pgxpool.Pool) *pgxpool.Pool {
	t.Helper()
	cfg := pool.Config()
	cfg.MinConns, cfg.MaxConns = 0, 1
	one, err := pgxpool.NewWithConfig(t.Context(), cfg)
	require.NoError(t, err)
	t.Cleanup(one.Close)
	return one
}

func blocksTouched(t *testing.T, pool *pgxpool.Pool) int64 {
	t.Helper()
	_, err := pool.Exec(t.Context(), `SELECT pg_stat_force_next_flush()`)
	require.NoError(t, err)
	var blocks int64
	require.NoError(t, pool.QueryRow(t.Context(), `
		SELECT sum(heap_blks_read + heap_blks_hit + idx_blks_read + idx_blks_hit)::bigint
		FROM pg_statio_user_tables WHERE relname IN ('articles', 'article_summaries')`).Scan(&blocks))
	return blocks
}

func TestListUnsummarizedArticlesPG_EmptyBacklogDoesNotCostALookupPerArticle(t *testing.T) {
	const articles = 5000
	pool := oneConnection(t, pgtest.NewDB(t))
	seedArticles(t, pool, articles, 10)
	// The planner's statistics still promise a backlog that has just been cleared, as they do in production.
	_, err := pool.Exec(t.Context(), `
		INSERT INTO article_summaries (article_id, article_title, summary_japanese, user_id)
		SELECT id, title, 'summary', user_id FROM articles ON CONFLICT DO NOTHING`)
	require.NoError(t, err)
	repo := &InternalRepository{pool: pool}
	afterEveryArticle := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)

	for name, cursor := range map[string]*time.Time{"first page": nil, "next page": &afterEveryArticle} {
		t.Run(name, func(t *testing.T) {
			before := blocksTouched(t, pool)
			got, _, _, err := repo.ListUnsummarizedArticles(t.Context(), cursor, uuid.Max.String(), 40)
			require.NoError(t, err)
			require.Empty(t, got)
			require.Less(t, blocksTouched(t, pool)-before, int64(articles))
		})
	}
}

func TestBacklogPagesPG_ReturnEveryArticleOnceNewestFirst(t *testing.T) {
	const gap, limit = 7, 25
	pool := pgtest.NewDB(t)
	seedArticles(t, pool, 1000, gap)
	want := expectedBacklog(t, pool, gap)
	require.Greater(t, len(want), 2*limit)
	repo := &InternalRepository{pool: pool}

	unsummarized := func(at *time.Time, id string) ([]string, *time.Time, string, error) {
		rows, nextAt, nextID, err := repo.ListUnsummarizedArticles(t.Context(), at, id, limit)
		ids := make([]string, 0, len(rows))
		for _, a := range rows {
			ids = append(ids, a.ID)
		}
		return ids, nextAt, nextID, err
	}
	untagged := func(at *time.Time, id string) ([]string, *time.Time, string, error) {
		rows, nextAt, nextID, _, err := repo.ListUntaggedArticles(t.Context(), at, id, limit)
		ids := make([]string, 0, len(rows))
		for _, a := range rows {
			ids = append(ids, a.ID)
		}
		return ids, nextAt, nextID, err
	}

	for name, page := range map[string]func(*time.Time, string) ([]string, *time.Time, string, error){
		"unsummarized": unsummarized, "untagged": untagged,
	} {
		t.Run(name, func(t *testing.T) {
			var got []string
			ids, at, id, err := page(nil, "")
			for require.NoError(t, err); len(ids) > 0; require.NoError(t, err) {
				got = append(got, ids...)
				ids, at, id, err = page(at, id)
			}
			require.Equal(t, want, got)
		})
	}
}

func TestListUntaggedArticlesPG_TotalCountIsTheWholeBacklogAtAnyLimit(t *testing.T) {
	const gap = 100
	pool := pgtest.NewDB(t)
	seedArticles(t, pool, 1000, gap)
	want := len(expectedBacklog(t, pool, gap))
	repo := &InternalRepository{pool: pool}

	for _, limit := range []int{1, want - 1, want, want + 1, 500} {
		t.Run(fmt.Sprintf("limit %d", limit), func(t *testing.T) {
			_, _, _, total, err := repo.ListUntaggedArticles(t.Context(), nil, "", limit)
			require.NoError(t, err)
			require.EqualValues(t, want, total)
		})
	}
}
