use std::collections::BTreeMap;

use sqlx::PgPool;
use tracing::info;
use uuid::Uuid;

use crate::error::{RecapError, Result};

const RUNS_PER_BATCH: i64 = 10;
const ROWS_PER_BATCH: i64 = 10_000;

/// 24 hours is what the job statistics read; graded runs stay because grading cannot be redone.
const EXPIRED_RUNS_SQL: &str = r"
    WITH ranked AS (
        SELECT job_id,
               ROW_NUMBER() OVER (
                   PARTITION BY trigger_source, window_days ORDER BY kicked_at DESC, id DESC
               ) AS recency
        FROM recap_jobs
    ),
    on_screen AS (
        SELECT DISTINCT ON (trigger_source, window_days) job_id
        FROM recap_jobs j
        WHERE status = 'completed'
          AND (EXISTS (SELECT 1 FROM recap_outputs o WHERE o.job_id = j.job_id)
               OR EXISTS (SELECT 1 FROM recap_card_snapshots s WHERE s.job_id = j.job_id))
        ORDER BY trigger_source, window_days, kicked_at DESC, id DESC
    )
    SELECT j.job_id
    FROM recap_jobs j
    JOIN ranked r ON r.job_id = j.job_id
    WHERE r.recency > $1
      AND j.status NOT IN ('pending', 'running')
      AND j.kicked_at < NOW() - INTERVAL '24 hours'
      AND NOT EXISTS (SELECT 1 FROM on_screen v WHERE v.job_id = j.job_id)
      AND NOT EXISTS (SELECT 1 FROM recap_eval_windows w WHERE w.snapshot_job_id = j.job_id)
      AND NOT EXISTS (
          SELECT 1 FROM recap_card_ratings g JOIN recap_cards c ON c.id = g.card_id
          WHERE c.job_id = j.job_id
      )
    ORDER BY j.kicked_at
    LIMIT $2
    FOR UPDATE OF j SKIP LOCKED
";

/// Runs without a `recap_jobs` row; one whose newest row is recent may still be written, so it waits.
const ORPHANED_RUNS_SQL: &str = r"
    SELECT t.job_id
    FROM (
        SELECT job_id, MAX(created_at) AS newest FROM recap_genre_learning_results GROUP BY 1
        UNION ALL
        SELECT job_id, MAX(started_at) FROM recap_subworker_runs GROUP BY 1
        UNION ALL
        SELECT job_id, MAX(created_at) FROM recap_outputs GROUP BY 1
        UNION ALL
        SELECT job_id, NULL FROM recap_sections GROUP BY 1
        UNION ALL
        SELECT job_id, MAX(created_at) FROM recap_final_sections GROUP BY 1
        UNION ALL
        SELECT job_id, MAX(created_at) FROM recap_system_metrics WHERE job_id IS NOT NULL GROUP BY 1
        UNION ALL
        SELECT recap_job_id, MAX(created_at) FROM classification_job_queue GROUP BY 1
    ) t
    WHERE NOT EXISTS (SELECT 1 FROM recap_jobs j WHERE j.job_id = t.job_id)
    GROUP BY t.job_id
    HAVING COALESCE(MAX(t.newest), '-infinity') < NOW() - INTERVAL '24 hours'
";

macro_rules! by_job {
    ($table:literal) => {
        (
            $table,
            concat!("DELETE FROM ", $table, " WHERE job_id = ANY($1)"),
        )
    };
}

/// Every table that holds rows of a run, children before parents.
pub(crate) const RUN_TABLES: &[(&str, &str)] = &[
    (
        "recap_cluster_evidence",
        "DELETE FROM recap_cluster_evidence WHERE cluster_row_id IN (
            SELECT c.id FROM recap_subworker_clusters c
            JOIN recap_subworker_runs r ON r.id = c.run_id WHERE r.job_id = ANY($1))",
    ),
    (
        "recap_subworker_sentences",
        "DELETE FROM recap_subworker_sentences WHERE cluster_row_id IN (
            SELECT c.id FROM recap_subworker_clusters c
            JOIN recap_subworker_runs r ON r.id = c.run_id WHERE r.job_id = ANY($1))",
    ),
    (
        "recap_subworker_clusters",
        "DELETE FROM recap_subworker_clusters WHERE run_id IN (
            SELECT id FROM recap_subworker_runs WHERE job_id = ANY($1))",
    ),
    (
        "recap_subworker_diagnostics",
        "DELETE FROM recap_subworker_diagnostics WHERE run_id IN (
            SELECT id FROM recap_subworker_runs WHERE job_id = ANY($1))",
    ),
    (
        "recap_run_diagnostics",
        "DELETE FROM recap_run_diagnostics WHERE run_id IN (
            SELECT id FROM recap_subworker_runs WHERE job_id = ANY($1))",
    ),
    by_job!("recap_subworker_runs"),
    by_job!("recap_genre_learning_results"),
    by_job!("recap_outputs"),
    by_job!("recap_sections"),
    by_job!("recap_final_sections"),
    by_job!("recap_system_metrics"),
    (
        "classification_job_queue",
        "DELETE FROM classification_job_queue WHERE recap_job_id = ANY($1)",
    ),
    by_job!("recap_job_articles"),
    by_job!("recap_preprocess_metrics"),
    by_job!("recap_stage_state"),
    by_job!("recap_job_stage_logs"),
    by_job!("recap_failed_tasks"),
    by_job!("recap_job_status_history"),
    by_job!("recap_card_rejections"),
    by_job!("recap_card_job_stats"),
    by_job!("recap_cards"),
    by_job!("recap_card_candidates"),
    by_job!("recap_card_snapshots"),
    by_job!("recap_jobs"),
];

const FINISHED_ADMIN_JOBS_SQL: &str = r"
    DELETE FROM admin_jobs WHERE job_id IN (
        SELECT job_id FROM (
            SELECT job_id,
                   ROW_NUMBER() OVER (PARTITION BY kind ORDER BY started_at DESC, job_id) AS recency
            FROM admin_jobs
            WHERE status <> 'running'
        ) finished
        WHERE recency > $1
    )
";

/// Rows that name no run and expire by time. `$1` is the batch size.
const TIMED_TABLES: &[(&str, &str)] = &[
    (
        "morning_article_groups",
        "DELETE FROM morning_article_groups WHERE ctid = ANY(ARRAY(
            SELECT ctid FROM morning_article_groups
            WHERE created_at < LEAST(
                (SELECT MIN(kicked_at) FROM recap_jobs WHERE trigger_source = 'morning'),
                NOW() - INTERVAL '24 hours')
            LIMIT $1))",
    ),
    (
        "log_errors",
        "DELETE FROM log_errors WHERE ctid = ANY(ARRAY(
            SELECT ctid FROM log_errors WHERE timestamp < NOW() - INTERVAL '7 days' LIMIT $1))",
    ),
    (
        "recap_card_embeddings",
        "DELETE FROM recap_card_embeddings WHERE ctid = ANY(ARRAY(
            SELECT ctid FROM recap_card_embeddings WHERE created_at < NOW() - INTERVAL '60 days' LIMIT $1))",
    ),
];

type DeletedRows = BTreeMap<&'static str, u64>;

/// Every batch commits on its own, so a sweep that stops halfway leaves only whole runs behind.
pub(super) async fn prune_old_runs(pool: &PgPool, keep_runs: u32) -> Result<u64> {
    let mut deleted = DeletedRows::new();
    let outcome = sweep(pool, i64::from(keep_runs), &mut deleted).await;
    for (table, rows) in &deleted {
        info!(table, rows, keep_runs, "retention deleted rows");
    }
    outcome.map(|()| deleted.values().sum())
}

async fn sweep(pool: &PgPool, keep_runs: i64, deleted: &mut DeletedRows) -> Result<()> {
    while delete_expired_runs(pool, keep_runs, deleted).await? {}

    let orphans: Vec<Uuid> = sqlx::query_scalar(ORPHANED_RUNS_SQL)
        .fetch_all(pool)
        .await
        .map_err(|e| RecapError::Db(format!("failed to list runs without a parent: {e}")))?;
    for jobs in orphans.chunks(usize::try_from(RUNS_PER_BATCH).unwrap_or(1)) {
        let mut tx = pool.begin().await?;
        let batch = delete_runs(&mut tx, jobs).await?;
        tx.commit().await?;
        add(deleted, batch);
    }

    let rows = sqlx::query(FINISHED_ADMIN_JOBS_SQL)
        .bind(keep_runs)
        .execute(pool)
        .await
        .map_err(|e| RecapError::Db(format!("failed to delete from admin_jobs: {e}")))?
        .rows_affected();
    add(deleted, [("admin_jobs", rows)]);

    for (table, sql) in TIMED_TABLES {
        loop {
            let rows = sqlx::query(*sql)
                .bind(ROWS_PER_BATCH)
                .execute(pool)
                .await
                .map_err(|e| RecapError::Db(format!("failed to delete from {table}: {e}")))?
                .rows_affected();
            if rows == 0 {
                break;
            }
            add(deleted, [(*table, rows)]);
        }
    }
    Ok(())
}

async fn delete_expired_runs(
    pool: &PgPool,
    keep_runs: i64,
    deleted: &mut DeletedRows,
) -> Result<bool> {
    let mut tx = pool.begin().await?;
    let jobs: Vec<Uuid> = sqlx::query_scalar(EXPIRED_RUNS_SQL)
        .bind(keep_runs)
        .bind(RUNS_PER_BATCH)
        .fetch_all(&mut *tx)
        .await
        .map_err(|e| RecapError::Db(format!("failed to list expired runs: {e}")))?;
    if jobs.is_empty() {
        return Ok(false);
    }
    let batch = delete_runs(&mut tx, &jobs).await?;
    tx.commit().await?;
    add(deleted, batch);
    Ok(true)
}

async fn delete_runs(
    conn: &mut sqlx::PgConnection,
    jobs: &[Uuid],
) -> Result<Vec<(&'static str, u64)>> {
    let mut rows = Vec::with_capacity(RUN_TABLES.len());
    for (table, sql) in RUN_TABLES {
        let result = sqlx::query(*sql)
            .bind(jobs)
            .execute(&mut *conn)
            .await
            .map_err(|e| RecapError::Db(format!("failed to delete from {table}: {e}")))?;
        rows.push((*table, result.rows_affected()));
    }
    Ok(rows)
}

fn add(deleted: &mut DeletedRows, batch: impl IntoIterator<Item = (&'static str, u64)>) {
    for (table, rows) in batch.into_iter().filter(|(_, rows)| *rows > 0) {
        *deleted.entry(table).or_default() += rows;
    }
}
