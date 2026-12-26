//go:build integration

package alt_db

import (
	"regexp"
	"testing"
	"time"

	"alt/orchestrator/driver/models"
	"alt/test_utils/pgtest"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func TestDatabaseLogPG_RecordsFailuresWithoutArticleBodies(t *testing.T) {
	const body = "CANARY-ARTICLE-BODY"
	pool, serverLog := pgtest.NewDeployedDB(t)
	ctx := t.Context()

	for _, stmt := range []string{
		`CREATE EXTENSION IF NOT EXISTS pg_stat_statements`,
		`CREATE FUNCTION misbehave() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN
			PERFORM pg_sleep(0.3);
			IF NEW.title = 'broken' THEN RAISE EXCEPTION 'synthetic write failure'; END IF;
			RETURN NEW;
		END $$`,
		`CREATE TRIGGER misbehave BEFORE INSERT ON feeds FOR EACH ROW EXECUTE FUNCTION misbehave()`,
	} {
		_, err := pool.Exec(ctx, stmt)
		require.NoError(t, err)
	}
	feedLink := uuid.NewString()
	_, err := pool.Exec(ctx, `INSERT INTO feed_links (id, url) VALUES ($1, 'https://example.com/rss')`, feedLink)
	require.NoError(t, err)

	repo := &FeedRepository{pool: pool}
	write := func(title string) error {
		_, err := repo.RegisterMultipleFeedsWithState(ctx, []models.Feed{{
			Title: title, Description: body, WebsiteURL: "https://example.com/" + title,
			PubDate: time.Now(), CreatedAt: time.Now(), UpdatedAt: time.Now(), FeedLinkID: &feedLink,
		}})
		return err
	}
	require.NoError(t, write("slow"))
	require.ErrorContains(t, write("broken"), "synthetic write failure")

	require.Eventually(t, func() bool {
		return regexp.MustCompile(`ERROR:  synthetic write failure`).MatchString(serverLog())
	}, 10*time.Second, 50*time.Millisecond, "the failure itself must stay in the log")
	log := serverLog()
	require.NotContains(t, log, body)

	queryID := regexp.MustCompile(`\] (-?[1-9]\d*) ERROR:  synthetic write failure`).FindStringSubmatch(log)
	require.NotNil(t, queryID, "the failure must name its statement by query id")
	var statement string
	var slowest float64
	require.NoError(t, pool.QueryRow(ctx,
		`SELECT query, max_exec_time FROM pg_stat_statements WHERE queryid = $1::bigint AND toplevel`,
		queryID[1]).Scan(&statement, &slowest))
	require.Contains(t, statement, "INSERT INTO feeds")
	require.NotContains(t, statement, body)
	require.GreaterOrEqual(t, slowest, 300.0, "a slow statement must be findable without a slow-statement log")
}
