//go:build integration

package alt_db

import (
	"context"
	"io/fs"
	"os"
	"testing"
	"time"

	"alt/test_utils/pgtest"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// loseConstraints leaves a migrated database in the state production was found in after a dump was loaded twice.
func loseConstraints(t *testing.T, pool *pgxpool.Pool) {
	t.Helper()
	_, err := pool.Exec(t.Context(), `
		ALTER TABLE article_summaries DROP CONSTRAINT article_summaries_pkey;
		DROP INDEX idx_article_summaries_unique_article;
		ALTER TABLE article_tags DROP CONSTRAINT article_tags_article_id_fkey;
		ALTER TABLE declined_domains DROP CONSTRAINT declined_domains_pkey;
		ALTER TABLE feed_links DROP CONSTRAINT feed_links_url_key;`)
	require.NoError(t, err)
}

// restoreConstraints applies the migrations under test like Atlas does, one transaction per file.
func restoreConstraints(t *testing.T, pool *pgxpool.Pool) error {
	t.Helper()
	migrations := os.DirFS("../../../../../migrations-atlas/migrations")
	files, err := fs.Glob(migrations, "*_lost_constraints.sql")
	require.NoError(t, err)
	for _, file := range files {
		sql, err := fs.ReadFile(migrations, file)
		require.NoError(t, err)
		if err := pgx.BeginFunc(t.Context(), pool, func(tx pgx.Tx) error {
			_, err := tx.Exec(t.Context(), string(sql))
			return err
		}); err != nil {
			return err
		}
	}
	return nil
}

func queryLines(t *testing.T, pool *pgxpool.Pool, sql string) []string {
	t.Helper()
	rows, err := pool.Query(t.Context(), sql)
	require.NoError(t, err)
	lines, err := pgx.CollectRows(rows, pgx.RowTo[string])
	require.NoError(t, err)
	return lines
}

func constraintsAndIndexes(t *testing.T, pool *pgxpool.Pool) []string {
	t.Helper()
	return queryLines(t, pool, `
		SELECT conrelid::regclass || ' ' || conname || ' ' || pg_get_constraintdef(oid)
		FROM pg_constraint WHERE connamespace = 'public'::regnamespace
		UNION ALL
		SELECT indexdef FROM pg_indexes WHERE schemaname = 'public'
		ORDER BY 1`)
}

func TestLostConstraintsPG_DamagedDatabaseEndsUpLikeANewOne(t *testing.T) {
	pool := pgtest.NewDB(t)
	asInstalled := constraintsAndIndexes(t, pool)
	loseConstraints(t, pool)
	require.NotEqual(t, asInstalled, constraintsAndIndexes(t, pool))

	require.NoError(t, restoreConstraints(t, pool))

	assert.Equal(t, asInstalled, constraintsAndIndexes(t, pool))
}

func TestLostConstraintsPG_NewDatabaseStaysAsItIs(t *testing.T) {
	pool := pgtest.NewDB(t)
	_, err := pool.Exec(t.Context(), `
		INSERT INTO feed_links (url) VALUES ('https://example.com/a'), ('https://example.com/b');
		INSERT INTO user_feed_subscriptions (user_id, feed_link_id, daily_cap) SELECT gen_random_uuid(), id, 5 FROM feed_links;
		INSERT INTO feed_link_availability (feed_link_id, is_active, consecutive_failures) SELECT id, false, 7 FROM feed_links;
		INSERT INTO declined_domains (user_id, domain) SELECT gen_random_uuid(), 'example.com' FROM generate_series(1, 2)`)
	require.NoError(t, err)
	const everyRow = `
		SELECT l::text || s::text || a::text FROM feed_links l
		JOIN user_feed_subscriptions s ON s.feed_link_id = l.id JOIN feed_link_availability a ON a.feed_link_id = l.id
		UNION ALL SELECT d::text FROM declined_domains d ORDER BY 1`
	catalog, rows := constraintsAndIndexes(t, pool), queryLines(t, pool, everyRow)
	require.Len(t, rows, 4)

	require.NoError(t, restoreConstraints(t, pool))

	assert.Equal(t, catalog, constraintsAndIndexes(t, pool))
	assert.Equal(t, rows, queryLines(t, pool, everyRow))
}

func TestLostConstraintsPG_ReaderKeepsEverythingOfADoubledFeed(t *testing.T) {
	pool := pgtest.NewDB(t)
	loseConstraints(t, pool)
	ctx := t.Context()
	const doubled, other = "https://example.com/doubled", "https://example.com/other"
	most, fewer, single := uuid.New(), uuid.New(), uuid.New()
	onBoth, onFewerOnly := uuid.New(), uuid.New()
	early, late := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC), time.Date(2026, 2, 1, 0, 0, 0, 0, time.UTC)

	for id, url := range map[uuid.UUID]string{most: doubled, fewer: doubled, single: other} {
		_, err := pool.Exec(ctx, `INSERT INTO feed_links (id, url) VALUES ($1, $2)`, id, url)
		require.NoError(t, err)
	}
	for link, titles := range map[uuid.UUID][]string{most: {"m1", "m2", "m3"}, fewer: {"f1"}, single: {"s1"}} {
		for _, title := range titles {
			_, err := pool.Exec(ctx, `INSERT INTO feeds (title, description, website_url, pub_date, feed_link_id)
				VALUES ($1, '', 'https://example.com/entry/' || $1, now(), $2)`, title, link)
			require.NoError(t, err)
		}
	}
	for _, s := range []struct {
		reader, link uuid.UUID
		since        time.Time
		dailyCap     *int
	}{{onBoth, most, late, nil}, {onBoth, fewer, early, new(4)}, {onFewerOnly, fewer, late, nil}, {onFewerOnly, single, late, nil}} {
		_, err := pool.Exec(ctx, `INSERT INTO user_feed_subscriptions (user_id, feed_link_id, created_at, daily_cap)
			VALUES ($1, $2, $3, $4)`, s.reader, s.link, s.since, s.dailyCap)
		require.NoError(t, err)
	}
	_, err := pool.Exec(ctx, `INSERT INTO feed_link_availability (feed_link_id, is_active, consecutive_failures)
		VALUES ($1, false, 9), ($2, true, 0)`, most, fewer)
	require.NoError(t, err)

	require.NoError(t, restoreConstraints(t, pool))

	subscriptions := &SubscriptionRepository{pool: pool}
	for reader, want := range map[uuid.UUID]map[string]time.Time{
		onBoth:      {doubled: early},
		onFewerOnly: {doubled: late, other: late},
	} {
		sources, err := subscriptions.FetchSubscriptions(ctx, reader)
		require.NoError(t, err)
		assert.Len(t, sources, 2, "the list shows each feed once")
		got := map[string]time.Time{}
		for _, source := range sources {
			if source.IsSubscribed {
				got[source.URL] = source.CreatedAt.UTC()
			}
			if source.URL == doubled {
				assert.Equal(t, most.String(), source.ID, "the row with the most entries stays")
			}
			if source.URL == doubled && reader == onBoth {
				assert.Equal(t, new(4), source.DailyCap, "the cap the reader set stays")
			}
		}
		assert.Equal(t, want, got)
	}
	assert.Equal(t, []string{doubled + " f1", doubled + " m1", doubled + " m2", doubled + " m3", other + " s1"},
		queryLines(t, pool, `SELECT l.url || ' ' || f.title FROM feeds f JOIN feed_links l ON l.id = f.feed_link_id ORDER BY 1`))

	links, err := (&FeedRepository{pool: pool}).FetchRSSFeedURLs(ctx)
	require.NoError(t, err)
	collected := make([]string, 0, len(links))
	for _, link := range links {
		collected = append(collected, link.URL)
	}
	assert.ElementsMatch(t, []string{doubled, other}, collected, "a feed collected under either row stays collected, once")
}

// doubledRows are rows the second load of the dump left behind.
const doubledRows = `
	INSERT INTO declined_domains (id, user_id, domain, created_at) VALUES
		('00000000-0000-0000-0000-00000000000a', '00000000-0000-0000-0000-000000000001', 'a.example.com', '2026-01-01'),
		('00000000-0000-0000-0000-00000000000a', '00000000-0000-0000-0000-000000000001', 'a.example.com', '2026-01-01');
	INSERT INTO feed_links (url) VALUES ('https://example.com/doubled'), ('https://example.com/doubled');`

func TestLostConstraintsPG_KeepsOneOfEachDoubledRow(t *testing.T) {
	pool := pgtest.NewDB(t)
	loseConstraints(t, pool)
	_, err := pool.Exec(t.Context(), doubledRows)
	require.NoError(t, err)

	require.NoError(t, restoreConstraints(t, pool))

	assert.Equal(t, []string{"00000000-0000-0000-0000-00000000000a a.example.com"},
		queryLines(t, pool, `SELECT id::text || ' ' || domain FROM declined_domains`))
	assert.Equal(t, []string{"https://example.com/doubled"}, queryLines(t, pool, `SELECT url FROM feed_links`))
}

func TestLostConstraintsPG_UnexpectedRowsStopTheMigrationAndNothingChanges(t *testing.T) {
	const article = `
		INSERT INTO feeds (id, title, description, website_url, pub_date, feed_link_id)
			SELECT '00000000-0000-0000-0000-0000000000f1', 'f', '', 'https://example.com/f', now(), id FROM feed_links LIMIT 1;
		INSERT INTO articles (id, title, content, url, user_id, feed_id) VALUES ('00000000-0000-0000-0000-0000000000a1',
			'a', 'text', 'https://example.com/a', '00000000-0000-0000-0000-000000000001', '00000000-0000-0000-0000-0000000000f1');`

	for name, tc := range map[string]struct{ insert, wantErr string }{
		"rows that differ under one id": {
			insert: `INSERT INTO declined_domains (id, user_id, domain, created_at) VALUES
				('00000000-0000-0000-0000-00000000000a', '00000000-0000-0000-0000-000000000001', 'b.example.com', '2026-01-01')`,
			wantErr: "declined_domains has 1 ids whose rows differ",
		},
		"two summaries of one article": {
			insert: article + `INSERT INTO article_summaries (article_id, article_title, summary_japanese, user_id)
				SELECT id, title, 'summary', gen_random_uuid() FROM articles, generate_series(1, 2)`,
			wantErr: "idx_article_summaries_unique_article",
		},
		"a tag without its article": {
			insert: article + `INSERT INTO feed_tags (feed_id, tag_name) VALUES ('00000000-0000-0000-0000-0000000000f1', 'tag');
				INSERT INTO article_tags (article_id, feed_tag_id) SELECT gen_random_uuid(), id FROM feed_tags`,
			wantErr: "article_tags has 1 rows without an article",
		},
	} {
		t.Run(name, func(t *testing.T) {
			pool := pgtest.NewDB(t)
			loseConstraints(t, pool)
			_, err := pool.Exec(t.Context(), doubledRows+tc.insert)
			require.NoError(t, err)
			const everyRow = `SELECT d::text FROM declined_domains d UNION ALL SELECT l::text FROM feed_links l
				UNION ALL SELECT f.id::text || f.feed_link_id FROM feeds f ORDER BY 1`
			catalog, rows := constraintsAndIndexes(t, pool), queryLines(t, pool, everyRow)

			require.ErrorContains(t, restoreConstraints(t, pool), tc.wantErr)

			assert.Equal(t, catalog, constraintsAndIndexes(t, pool))
			assert.Equal(t, rows, queryLines(t, pool, everyRow))
		})
	}
}

func TestLostConstraintsPG_TwoSessionsRegisterOneFeedLink(t *testing.T) {
	pool := pgtest.NewDB(t)
	loseConstraints(t, pool)
	require.NoError(t, restoreConstraints(t, pool))
	ctx := t.Context()
	const url = "https://example.com/feed"

	first, err := pool.Begin(ctx)
	require.NoError(t, err)
	defer func() { _ = first.Rollback(context.Background()) }()
	_, err = first.Exec(ctx, `INSERT INTO feed_links (url) VALUES ($1)`, url)
	require.NoError(t, err)

	second := make(chan error, 1)
	go func() { second <- (&FeedRepository{pool: pool}).RegisterRSSFeedLink(ctx, url) }()
	require.Eventually(t, func() bool {
		var waiting bool
		err := pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM pg_stat_activity
			WHERE datname = current_database() AND wait_event_type = 'Lock')`).Scan(&waiting)
		return err == nil && waiting
	}, 10*time.Second, 5*time.Millisecond, "the second session must wait for the first")
	require.NoError(t, first.Commit(ctx))

	require.NoError(t, <-second, "the feed is registered, so the second reader sees no error")
	assert.Equal(t, []string{url}, queryLines(t, pool, `SELECT url FROM feed_links`))
}
