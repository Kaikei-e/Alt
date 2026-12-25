//! Which runs a retention sweep keeps and which it removes, checked on the migrated recap-db schema.

use std::collections::{BTreeMap, BTreeSet};
use std::sync::Arc;

use prometheus::Registry;
use sqlx::postgres::PgPoolOptions;
use sqlx::{AssertSqlSafe, Executor, PgPool, Row};
use uuid::Uuid;

use super::jobs::tests::{AllFailedPersistStage, UnreachableFetch, build_custom_test_scheduler};
use crate::observability::metrics::Metrics;
use crate::scheduler::Scheduler;
use crate::store::dao::UnifiedDao;

const HOUR: i64 = 60;
const DAY: i64 = 24 * HOUR;
const LAST_SUCCESS_METRIC: &str = "recap_retention_last_success_timestamp_seconds";

/// Copies every migrated table, index and foreign key into a throwaway schema,
/// so a sweep of the whole database cannot touch rows of tests running beside it.
async fn with_migrated_schema<F, Fut>(test: F) -> anyhow::Result<()>
where
    F: FnOnce(PgPool) -> Fut,
    Fut: Future<Output = anyhow::Result<()>>,
{
    use futures::FutureExt;

    let Ok(database_url) = std::env::var("DATABASE_URL") else {
        return Ok(());
    };
    let admin = PgPoolOptions::new()
        .max_connections(1)
        .connect(&database_url)
        .await?;
    let schema = format!("retention_test_{}", Uuid::new_v4().simple());
    admin
        .execute(AssertSqlSafe(format!(
            r"
            CREATE SCHEMA {schema};
            DO $$
            DECLARE
                foreign_keys TEXT[];
                statement TEXT;
            BEGIN
                SELECT array_agg(format('ALTER TABLE %s ADD CONSTRAINT %I %s',
                                        conrelid::regclass, conname, pg_get_constraintdef(oid)))
                INTO foreign_keys
                FROM pg_constraint
                WHERE contype = 'f' AND connamespace = 'public'::regnamespace;
                FOR statement IN
                    SELECT format('CREATE TABLE {schema}.%I (LIKE public.%I INCLUDING ALL)', tablename, tablename)
                    FROM pg_tables WHERE schemaname = 'public'
                LOOP
                    EXECUTE statement;
                END LOOP;
                PERFORM set_config('search_path', '{schema}', true);
                FOREACH statement IN ARRAY foreign_keys LOOP
                    EXECUTE statement;
                END LOOP;
            END $$;
            "
        )))
        .await?;

    let search_path = format!("SET search_path TO {schema}");
    let outcome = std::panic::AssertUnwindSafe(async {
        let pool = PgPoolOptions::new()
            .max_connections(2)
            .after_connect(move |conn, _| {
                let sql = search_path.clone();
                Box::pin(async move {
                    conn.execute(AssertSqlSafe(sql)).await?;
                    Ok(())
                })
            })
            .connect(&database_url)
            .await?;
        let result = test(pool.clone()).await;
        pool.close().await;
        result
    })
    .catch_unwind()
    .await;

    admin
        .execute(AssertSqlSafe(format!("DROP SCHEMA {schema} CASCADE")))
        .await?;
    match outcome {
        Ok(result) => result,
        Err(panic) => std::panic::resume_unwind(panic),
    }
}

fn scheduler_on(pool: &PgPool) -> (Scheduler, Arc<Registry>) {
    let registry = Arc::new(Registry::new());
    let metrics = Arc::new(Metrics::new(Arc::clone(&registry)).expect("metrics"));
    let scheduler = build_custom_test_scheduler(
        Arc::new(UnifiedDao::new(pool.clone())),
        metrics,
        Arc::new(UnreachableFetch),
        Arc::new(AllFailedPersistStage),
        false,
        None,
    );
    (scheduler, registry)
}

fn gauge(registry: &Registry, name: &str) -> Option<f64> {
    registry
        .gather()
        .iter()
        .find(|family| family.name() == name)
        .map(|family| family.get_metric()[0].get_gauge().get_value())
}

async fn run_sql(pool: &PgPool, sql: String) -> anyhow::Result<()> {
    pool.execute(AssertSqlSafe(sql)).await?;
    Ok(())
}

async fn add_run(
    pool: &PgPool,
    trigger: &str,
    window_days: i32,
    status: &str,
    age_minutes: i64,
) -> anyhow::Result<Uuid> {
    let job = Uuid::new_v4();
    run_sql(
        pool,
        format!(
            r"
            INSERT INTO recap_jobs (job_id, trigger_source, window_days, status, kicked_at, updated_at)
            VALUES ('{job}', '{trigger}', {window_days}, '{status}',
                    NOW() - make_interval(mins => {age_minutes}), NOW() - make_interval(mins => {age_minutes}));
            INSERT INTO recap_job_status_history (job_id, status) VALUES ('{job}', '{status}');
            "
        ),
    )
    .await?;
    Ok(job)
}

/// Rows of the tables that have no foreign key to `recap_jobs`, so they can outlive their run.
async fn add_unparented_rows(pool: &PgPool, job: Uuid, age_minutes: i64) -> anyhow::Result<()> {
    let at = format!("NOW() - make_interval(mins => {age_minutes})");
    run_sql(
        pool,
        format!(
            r"
            INSERT INTO recap_genre_learning_results
                (job_id, article_id, coarse_candidates, refine_decision, tag_profile, timestamps, created_at)
            SELECT '{job}', 'article-' || n, '[]', '{{}}', '{{}}', '{{}}', {at} FROM generate_series(1, 3) n;
            INSERT INTO recap_outputs
                (job_id, genre, response_id, title_ja, summary_ja, bullets_ja, body_json, created_at)
            VALUES ('{job}', 'ai', 'r', 't', 's', '[]', '{{}}', {at});
            INSERT INTO recap_sections (job_id, genre, response_id) VALUES ('{job}', 'ai', 'r');
            INSERT INTO recap_final_sections
                (job_id, genre, response_id, title_ja, summary_ja, bullets_ja, created_at)
            VALUES ('{job}', 'ai', 'r', 't', 's', '[]', {at});
            INSERT INTO recap_system_metrics (job_id, metric_type, metrics, created_at)
            VALUES ('{job}', 'clustering', '{{}}', {at});
            INSERT INTO classification_job_queue (recap_job_id, chunk_idx, status, texts, created_at)
            VALUES ('{job}', 0, 'completed', '[]', {at});
            WITH run AS (
                INSERT INTO recap_subworker_runs (job_id, genre, status, started_at)
                VALUES ('{job}', 'ai', 'succeeded', {at}) RETURNING id
            ), cluster AS (
                INSERT INTO recap_subworker_clusters (run_id, cluster_id, size, top_terms, stats)
                SELECT id, 0, 1, '[]', '{{}}' FROM run RETURNING id
            ), sentence AS (
                INSERT INTO recap_subworker_sentences (cluster_row_id, source_article_id, sentence_text)
                SELECT id, 'article-1', 'sentence' FROM cluster
            ), evidence AS (
                INSERT INTO recap_cluster_evidence (cluster_row_id, article_id)
                SELECT id, 'article-1' FROM cluster
            ), diagnostic AS (
                INSERT INTO recap_subworker_diagnostics (run_id, metric, value)
                SELECT id, 'm', '1' FROM run
            )
            INSERT INTO recap_run_diagnostics (run_id) SELECT id FROM run;
            "
        ),
    )
    .await
}

async fn add_batch_run(pool: &PgPool, status: &str, age_minutes: i64) -> anyhow::Result<Uuid> {
    let job = add_run(pool, "system", 3, status, age_minutes).await?;
    add_unparented_rows(pool, job, age_minutes).await?;
    run_sql(
        pool,
        format!(
            r"
            INSERT INTO recap_job_articles (job_id, article_id, fulltext_html, normalized_hash)
            VALUES ('{job}', 'article-1', 'body', 'h');
            INSERT INTO recap_preprocess_metrics
                (job_id, total_articles_fetched, articles_processed, articles_dropped_empty,
                 articles_html_cleaned, total_characters)
            VALUES ('{job}', 1, 1, 0, 0, 4);
            INSERT INTO recap_stage_state (job_id, stage, state) VALUES ('{job}', 'fetch', '{{}}');
            INSERT INTO recap_job_stage_logs (job_id, stage, status) VALUES ('{job}', 'fetch', 'completed');
            INSERT INTO recap_failed_tasks (job_id, stage) VALUES ('{job}', 'fetch');
            "
        ),
    )
    .await?;
    Ok(job)
}

/// A cards run whose single card continues the card of `previous`. Returns (job, card).
async fn add_cards_run(
    pool: &PgPool,
    trigger: &str,
    age_minutes: i64,
    previous: Option<(Uuid, Uuid)>,
) -> anyhow::Result<(Uuid, Uuid)> {
    let job = add_run(pool, trigger, 3, "completed", age_minutes).await?;
    let card = Uuid::new_v4();
    let quoted = |id: Option<Uuid>| id.map_or("NULL".to_string(), |id| format!("'{id}'"));
    let previous_job = quoted(previous.map(|(job, _)| job));
    let previous_card = quoted(previous.map(|(_, card)| card));
    run_sql(
        pool,
        format!(
            r"
            INSERT INTO recap_card_snapshots (job_id, from_ts, to_ts, feed_ids, previous_job_id, params_version, params)
            VALUES ('{job}', NOW(), NOW(), '{{}}', {previous_job}, 'v1', '{{}}');
            INSERT INTO recap_card_candidates (id, job_id, rank, cluster_fingerprint, size)
            VALUES (gen_random_uuid(), '{job}', 1, 'f', 1);
            INSERT INTO recap_cards (id, job_id, rank, story_id, continues_card_id, headline_ja, what_ja, member_feed_ids)
            VALUES ('{card}', '{job}', 1, gen_random_uuid(), {previous_card}, 'h', 'w', '{{}}');
            INSERT INTO recap_card_job_stats
                (job_id, items_fetched, items_after_noise, items_after_dedup, clusters, candidates,
                 cards_selected, params_version, params)
            VALUES ('{job}', 1, 1, 1, 1, 1, 1, 'v1', '{{}}');
            INSERT INTO recap_card_rejections (id, job_id, candidate_id, stage, reason, attempt)
            VALUES (gen_random_uuid(), '{job}', gen_random_uuid(), 'gate', 'filler', 1);
            "
        ),
    )
    .await?;
    Ok((job, card))
}

/// Row counts of every table that names a run, per run.
async fn rows_per_run(pool: &PgPool) -> anyhow::Result<BTreeMap<(String, Uuid), i64>> {
    let tables: Vec<(String, String)> = sqlx::query_as(
        r"
        SELECT table_name::text, column_name::text FROM information_schema.columns
        WHERE table_schema = current_schema()
          AND column_name IN ('job_id', 'recap_job_id')
          AND table_name <> 'admin_jobs'
        ",
    )
    .fetch_all(pool)
    .await?;
    let mut rows = BTreeMap::new();
    for (table, column) in tables {
        let sql = format!("SELECT {column}, COUNT(*) FROM {table} GROUP BY 1");
        for (job, count) in sqlx::query_as::<_, (Uuid, i64)>(AssertSqlSafe(sql))
            .fetch_all(pool)
            .await?
        {
            rows.insert((table.clone(), job), count);
        }
    }
    Ok(rows)
}

fn tables_naming(rows: &BTreeMap<(String, Uuid), i64>, jobs: &BTreeSet<Uuid>) -> BTreeSet<String> {
    rows.keys()
        .filter(|(_, job)| jobs.contains(job))
        .map(|(table, _)| table.clone())
        .collect()
}

async fn count(pool: &PgPool, from: &str) -> anyhow::Result<i64> {
    let sql = format!("SELECT COUNT(*) AS n FROM {from}");
    Ok(sqlx::query(AssertSqlSafe(sql))
        .fetch_one(pool)
        .await?
        .try_get("n")?)
}

/// Seeds every kind of run and returns the ones the sweep must keep and the ones it must remove.
async fn seed_mixed_runs(pool: &PgPool) -> anyhow::Result<(BTreeSet<Uuid>, BTreeSet<Uuid>)> {
    let mut runs: Vec<(Uuid, bool)> = Vec::new();

    for n in 0..25 {
        let job = add_batch_run(pool, "completed", n * DAY + HOUR).await?;
        runs.push((job, n < 20));
    }
    runs.push((add_batch_run(pool, "running", 40 * DAY).await?, true));
    for n in 0..3 {
        let job = add_run(pool, "user", 3, "completed", (90 + n) * DAY).await?;
        runs.push((job, true));
    }
    for n in 0..60 {
        let job = add_run(pool, "morning", 1, "morning_completed", 15 + 30 * n).await?;
        runs.push((job, n < 48));
    }

    let mut previous = None;
    for n in (0..25).rev() {
        let run = add_cards_run(pool, "cards", n * DAY + HOUR, previous).await?;
        runs.push((run.0, n < 20));
        previous = Some(run);
    }
    let (rated_job, rated_card) = add_cards_run(pool, "cards", 200 * DAY, None).await?;
    run_sql(
        pool,
        format!(
            "INSERT INTO recap_card_ratings (id, card_id, score) VALUES (gen_random_uuid(), '{rated_card}', 2)"
        ),
    )
    .await?;
    runs.push((rated_job, true));

    for n in 0..22 {
        let (job, _) = add_cards_run(pool, "cards_replay", (90 + n) * DAY, None).await?;
        runs.push((job, n < 20));
    }
    for n in 0..3 {
        let (job, _) = add_cards_run(pool, "cards_replay", (120 + n) * DAY, None).await?;
        run_sql(
            pool,
            format!(
                "INSERT INTO recap_eval_windows (id, from_ts, to_ts, snapshot_job_id) VALUES (gen_random_uuid(), NOW(), NOW(), '{job}')"
            ),
        )
        .await?;
        runs.push((job, true));
    }

    for n in 0..3 {
        let orphan = Uuid::new_v4();
        add_unparented_rows(pool, orphan, (30 + n) * DAY).await?;
        runs.push((orphan, false));
    }
    let orphan_without_timestamp = Uuid::new_v4();
    run_sql(
        pool,
        format!(
            "INSERT INTO recap_sections (job_id, genre) VALUES ('{orphan_without_timestamp}', 'ai')"
        ),
    )
    .await?;
    runs.push((orphan_without_timestamp, false));
    let being_written = Uuid::new_v4();
    add_unparented_rows(pool, being_written, HOUR).await?;
    runs.push((being_written, true));

    let ids = |keep: bool| {
        runs.iter()
            .filter(|(_, kept)| *kept == keep)
            .map(|(job, _)| *job)
            .collect()
    };
    Ok((ids(true), ids(false)))
}

#[tokio::test]
async fn sweep_keeps_the_newest_twenty_runs_of_each_kind_and_every_row_they_wrote()
-> anyhow::Result<()> {
    with_migrated_schema(|pool| async move {
        let (kept, removed) = seed_mixed_runs(&pool).await?;
        let before = rows_per_run(&pool).await?;
        let every_table: BTreeSet<String> = before.keys().map(|(table, _)| table.clone()).collect();
        assert_eq!(
            tables_naming(&before, &removed),
            every_table,
            "every table that names a run must hold rows of a run the sweep removes"
        );

        scheduler_on(&pool).0.cleanup_old_jobs().await?;

        let after = rows_per_run(&pool).await?;
        let expected: BTreeMap<_, _> = before
            .into_iter()
            .filter(|((_, job), _)| kept.contains(job))
            .collect();
        let left_behind = tables_naming(&after, &removed);
        assert!(
            left_behind.is_empty(),
            "rows of removed runs are left in {left_behind:?}"
        );
        assert_eq!(after, expected, "kept runs must keep every row they wrote");
        for table in [
            "recap_subworker_clusters",
            "recap_subworker_sentences",
            "recap_cluster_evidence",
            "recap_subworker_diagnostics",
            "recap_run_diagnostics",
        ] {
            assert_eq!(
                count(&pool, table).await?,
                count(&pool, "recap_subworker_runs").await?,
                "{table} must hold the rows of the kept subworker runs only"
            );
        }
        assert_eq!(
            count(&pool, "recap_cards WHERE continues_card_id IS NOT NULL").await?,
            20,
            "a kept card still says it continues an earlier one after that one is gone"
        );
        Ok(())
    })
    .await
}

#[tokio::test]
async fn sweep_trims_rows_that_name_no_recap_run() -> anyhow::Result<()> {
    with_migrated_schema(|pool| async move {
        add_run(&pool, "morning", 1, "morning_completed", 30).await?;
        run_sql(
            &pool,
            r"
            INSERT INTO morning_article_groups (group_id, article_id, created_at)
            SELECT gen_random_uuid(), gen_random_uuid(), NOW() - make_interval(hours => h)
            FROM unnest(ARRAY[2, 23, 25, 900]) h;
            INSERT INTO admin_jobs (job_id, kind, status, started_at)
            SELECT gen_random_uuid(), 'graph', 'succeeded', NOW() - make_interval(days => d) FROM generate_series(1, 25) d;
            INSERT INTO admin_jobs (job_id, kind, status, started_at)
            SELECT gen_random_uuid(), 'learning', 'failed', NOW() - make_interval(days => 90 + d) FROM generate_series(1, 3) d;
            INSERT INTO admin_jobs (job_id, kind, status, started_at)
            VALUES (gen_random_uuid(), 'graph', 'running', NOW() - INTERVAL '40 days');
            INSERT INTO log_errors (error_type, timestamp)
            VALUES ('kept', NOW() - INTERVAL '6 days'), ('expired', NOW() - INTERVAL '8 days');
            INSERT INTO recap_card_embeddings (text_hash, model, dim, embedding, created_at)
            VALUES ('kept', 'm', 1, '{0}', NOW() - INTERVAL '59 days'), ('expired', 'm', 1, '{0}', NOW() - INTERVAL '61 days');
            "
            .to_string(),
        )
        .await?;

        scheduler_on(&pool).0.cleanup_old_jobs().await?;

        for (rows, left) in [
            ("morning_article_groups", 2),
            ("admin_jobs WHERE kind = 'graph' AND status = 'succeeded'", 20),
            ("admin_jobs WHERE kind = 'learning'", 3),
            ("admin_jobs WHERE status = 'running'", 1),
            ("log_errors WHERE error_type = 'kept'", 1),
            ("log_errors WHERE error_type = 'expired'", 0),
            ("recap_card_embeddings WHERE text_hash = 'kept'", 1),
            ("recap_card_embeddings WHERE text_hash = 'expired'", 0),
        ] {
            assert_eq!(count(&pool, rows).await?, left, "{rows}");
        }
        Ok(())
    })
    .await
}

#[tokio::test]
async fn a_long_failure_streak_does_not_remove_the_recap_readers_still_see() -> anyhow::Result<()> {
    with_migrated_schema(|pool| async move {
        let shown = add_batch_run(&pool, "completed", 40 * DAY).await?;
        let superseded = add_batch_run(&pool, "completed", 41 * DAY).await?;
        let without_output = add_run(&pool, "system", 3, "completed", 30 * DAY).await?;
        for n in 0..22 {
            add_run(&pool, "system", 3, "failed", n * DAY + HOUR).await?;
        }

        scheduler_on(&pool).0.cleanup_old_jobs().await?;

        let left: Vec<Uuid> =
            sqlx::query_scalar("SELECT job_id FROM recap_jobs WHERE status = 'completed'")
                .fetch_all(&pool)
                .await?;
        assert_eq!(
            left,
            vec![shown],
            "neither the older {superseded} nor the empty {without_output} is on screen"
        );
        Ok(())
    })
    .await
}

#[tokio::test]
async fn an_interrupted_sweep_reports_failure_and_the_next_one_finishes_it() -> anyhow::Result<()> {
    with_migrated_schema(|pool| async move {
        let mut jobs = Vec::new();
        for n in 0..45 {
            jobs.push(add_batch_run(&pool, "completed", n * DAY + HOUR).await?);
        }
        let blocked = jobs[22];
        run_sql(
            &pool,
            format!(
                r"
                CREATE FUNCTION refuse() RETURNS trigger LANGUAGE plpgsql AS
                $$ BEGIN RAISE EXCEPTION 'delete refused'; END $$;
                CREATE TRIGGER refuse BEFORE DELETE ON recap_jobs
                FOR EACH ROW WHEN (OLD.job_id = '{blocked}') EXECUTE FUNCTION refuse();
                "
            ),
        )
        .await?;
        let before = rows_per_run(&pool).await?;
        let (scheduler, registry) = scheduler_on(&pool);
        assert_eq!(gauge(&registry, LAST_SUCCESS_METRIC), Some(0.0));

        let error = scheduler
            .cleanup_old_jobs()
            .await
            .expect_err("the sweep must fail");
        assert!(format!("{error:#}").contains("delete refused"), "{error:#}");
        assert_eq!(gauge(&registry, LAST_SUCCESS_METRIC), Some(0.0));

        let left: BTreeSet<Uuid> = sqlx::query_scalar("SELECT job_id FROM recap_jobs")
            .fetch_all(&pool)
            .await?
            .into_iter()
            .collect();
        assert!(
            left.contains(&blocked) && left.len() < 45,
            "batches before the failure stay done, {} runs left",
            left.len()
        );
        let whole: BTreeMap<_, _> = before
            .into_iter()
            .filter(|((_, job), _)| left.contains(job))
            .collect();
        assert_eq!(
            rows_per_run(&pool).await?,
            whole,
            "a run is either whole or gone"
        );

        run_sql(&pool, "DROP TRIGGER refuse ON recap_jobs".to_string()).await?;
        scheduler.cleanup_old_jobs().await?;
        assert_eq!(count(&pool, "recap_jobs").await?, 20);
        assert!(gauge(&registry, LAST_SUCCESS_METRIC).is_some_and(|at| at > 0.0));
        Ok(())
    })
    .await
}
