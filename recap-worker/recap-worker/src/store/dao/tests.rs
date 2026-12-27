//! DAO integration tests
//!
//! These tests need the migrated database that `scripts/with-recap-db.sh` provides.

use super::JobStatus;
use super::compat::RecapDao;
use super::impls::UnifiedDao;
use crate::store::models::{
    CoarseCandidateRecord, DiagnosticEntry, GenreEvaluationMetric, GenreEvaluationRun,
    GenreLearningRecord, LearningTimestamps, NewSubworkerRun, PersistedCluster, PersistedGenre,
    PersistedSentence, RecapOutput, RefineDecisionRecord, TagProfileRecord, TagSignalRecord,
};
use chrono::Utc;
use serde_json::Value;
use sqlx::postgres::PgPoolOptions;
use sqlx::{Executor, PgPool, Row};
use uuid::Uuid;

async fn setup_subworker_tables(pool: &PgPool) -> anyhow::Result<()> {
    pool.execute(
        r"
        CREATE TABLE IF NOT EXISTS recap_subworker_runs (
            id BIGSERIAL PRIMARY KEY,
            job_id UUID NOT NULL,
            genre TEXT NOT NULL,
            status TEXT NOT NULL,
            cluster_count INT NOT NULL DEFAULT 0,
            started_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
            finished_at TIMESTAMPTZ,
            request_payload JSONB NOT NULL DEFAULT '{}'::JSONB,
            response_payload JSONB,
            error_message TEXT
        );

        CREATE TABLE IF NOT EXISTS recap_subworker_clusters (
            id BIGSERIAL PRIMARY KEY,
            run_id BIGINT NOT NULL REFERENCES recap_subworker_runs(id) ON DELETE CASCADE,
            cluster_id INT NOT NULL,
            size INT NOT NULL,
            label TEXT,
            top_terms JSONB NOT NULL,
            stats JSONB NOT NULL,
            UNIQUE (run_id, cluster_id)
        );

        CREATE TABLE IF NOT EXISTS recap_subworker_sentences (
            id BIGSERIAL PRIMARY KEY,
            cluster_row_id BIGINT NOT NULL REFERENCES recap_subworker_clusters(id) ON DELETE CASCADE,
            source_article_id TEXT NOT NULL,
            paragraph_idx INT,
            sentence_id INT NOT NULL,
            sentence_text TEXT NOT NULL,
            lang TEXT NOT NULL DEFAULT 'unknown',
            score REAL NOT NULL,
            UNIQUE (cluster_row_id, source_article_id, sentence_id)
        );

        CREATE TABLE IF NOT EXISTS recap_cluster_evidence (
            id BIGSERIAL PRIMARY KEY,
            cluster_row_id BIGINT NOT NULL REFERENCES recap_subworker_clusters(id) ON DELETE CASCADE,
            article_id TEXT NOT NULL,
            title TEXT,
            source_url TEXT,
            published_at TIMESTAMPTZ,
            lang TEXT,
            rank SMALLINT NOT NULL DEFAULT 0,
            created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
            UNIQUE (cluster_row_id, article_id)
        );

        CREATE TABLE IF NOT EXISTS recap_subworker_diagnostics (
            run_id BIGINT NOT NULL REFERENCES recap_subworker_runs(id) ON DELETE CASCADE,
            metric TEXT NOT NULL,
            value JSONB NOT NULL,
            PRIMARY KEY (run_id, metric)
        );
        ",
    )
    .await?;
    Ok(())
}

async fn setup_learning_tables(pool: &PgPool) -> anyhow::Result<()> {
    pool.execute(
        r"
        CREATE TABLE IF NOT EXISTS recap_genre_learning_results (
            job_id UUID NOT NULL,
            article_id TEXT NOT NULL,
            coarse_candidates JSONB NOT NULL,
            refine_decision JSONB NOT NULL,
            tag_profile JSONB NOT NULL,
            graph_context JSONB NOT NULL DEFAULT '[]'::JSONB,
            feedback JSONB,
            telemetry JSONB,
            timestamps JSONB NOT NULL,
            created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
            updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
            PRIMARY KEY (job_id, article_id)
        );

        CREATE TABLE IF NOT EXISTS tag_label_graph (
            window_label TEXT NOT NULL,
            genre TEXT NOT NULL,
            tag TEXT NOT NULL,
            weight REAL NOT NULL,
            sample_size INTEGER NOT NULL DEFAULT 0,
            last_observed_at TIMESTAMPTZ,
            updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
            PRIMARY KEY (window_label, genre, tag)
        );
        ",
    )
    .await?;
    Ok(())
}

async fn setup_recap_tables(pool: &PgPool) -> anyhow::Result<()> {
    pool.execute(
        r"
        CREATE TABLE IF NOT EXISTS recap_sections (
            job_id UUID NOT NULL,
            genre TEXT NOT NULL,
            response_id TEXT,
            PRIMARY KEY (job_id, genre)
        );

        CREATE TABLE IF NOT EXISTS recap_outputs (
            job_id UUID NOT NULL,
            genre TEXT NOT NULL,
            response_id TEXT NOT NULL,
            title_ja TEXT NOT NULL,
            summary_ja TEXT NOT NULL,
            bullets_ja JSONB NOT NULL,
            body_json JSONB NOT NULL,
            tags JSONB NOT NULL DEFAULT '[]'::jsonb,
            created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
            updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
            PRIMARY KEY (job_id, genre)
        );
        ",
    )
    .await?;
    Ok(())
}

async fn setup_evaluation_tables(pool: &PgPool) -> anyhow::Result<()> {
    pool.execute(
        r"
        CREATE TABLE IF NOT EXISTS recap_genre_evaluation_runs (
            run_id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
            dataset_path TEXT NOT NULL,
            total_items INTEGER NOT NULL,
            macro_precision DOUBLE PRECISION NOT NULL,
            macro_recall DOUBLE PRECISION NOT NULL,
            macro_f1 DOUBLE PRECISION NOT NULL,
            summary_tp INTEGER NOT NULL,
            summary_fp INTEGER NOT NULL,
            summary_fn INTEGER NOT NULL,
            created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
        );

        CREATE TABLE IF NOT EXISTS recap_genre_evaluation_metrics (
            run_id UUID NOT NULL REFERENCES recap_genre_evaluation_runs(run_id) ON DELETE CASCADE,
            genre TEXT NOT NULL,
            tp INTEGER NOT NULL,
            fp INTEGER NOT NULL,
            fn_count INTEGER NOT NULL,
            precision DOUBLE PRECISION NOT NULL,
            recall DOUBLE PRECISION NOT NULL,
            f1_score DOUBLE PRECISION NOT NULL,
            PRIMARY KEY (run_id, genre)
        );
        ",
    )
    .await?;
    pool.execute(include_str!(
        "../../../../../recap-migration-atlas/migrations/20251126000000_add_evaluation_metrics.sql"
    ))
    .await?;
    Ok(())
}

async fn setup_job_tables(pool: &PgPool) -> anyhow::Result<()> {
    pool.execute(
        r"
        CREATE TABLE IF NOT EXISTS recap_jobs (
            job_id UUID PRIMARY KEY,
            status TEXT NOT NULL DEFAULT 'pending',
            last_stage TEXT,
            kicked_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
            updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
            note TEXT,
            window_days INTEGER NOT NULL
        );

        CREATE TABLE IF NOT EXISTS recap_job_stage_logs (
            id BIGSERIAL PRIMARY KEY,
            job_id UUID NOT NULL REFERENCES recap_jobs(job_id) ON DELETE CASCADE,
            stage TEXT NOT NULL,
            status TEXT NOT NULL,
            started_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
            finished_at TIMESTAMPTZ,
            message TEXT
        );
        ",
    )
    .await?;
    Ok(())
}

async fn setup_schema(pool: &PgPool) -> anyhow::Result<()> {
    setup_subworker_tables(pool).await?;
    setup_learning_tables(pool).await?;
    setup_recap_tables(pool).await?;
    setup_evaluation_tables(pool).await?;
    Ok(())
}

#[tokio::test]
async fn upsert_genre_inserts() -> anyhow::Result<()> {
    let Ok(database_url) = std::env::var("DATABASE_URL") else {
        return Ok(());
    };
    let pool = PgPoolOptions::new()
        .max_connections(1)
        .connect(&database_url)
        .await?;
    setup_schema(&pool).await?;
    let dao = UnifiedDao::new(pool.clone());
    let record = PersistedGenre::new(Uuid::new_v4(), "ai");

    dao.upsert_genre(&record).await?;

    let row =
        sqlx::query(r"SELECT job_id, genre, response_id FROM recap_sections WHERE job_id = $1")
            .bind(record.job_id)
            .fetch_one(&pool)
            .await?;

    let job_id: Uuid = row.get("job_id");
    let genre: String = row.get("genre");
    let response_id: Option<String> = row.get("response_id");

    assert_eq!(job_id, record.job_id);
    assert_eq!(genre, record.genre);
    assert!(response_id.is_none());
    Ok(())
}

#[tokio::test]
async fn upsert_genre_updates_response() -> anyhow::Result<()> {
    let Ok(database_url) = std::env::var("DATABASE_URL") else {
        return Ok(());
    };
    let pool = PgPoolOptions::new()
        .max_connections(1)
        .connect(&database_url)
        .await?;
    setup_schema(&pool).await?;
    let dao = UnifiedDao::new(pool.clone());
    let job_id = Uuid::new_v4();
    let base = PersistedGenre::new(job_id, "science");

    dao.upsert_genre(&base).await?;

    let updated = base.with_response_id(Some("resp-1".to_string()));
    dao.upsert_genre(&updated).await?;

    let row =
        sqlx::query(r"SELECT response_id FROM recap_sections WHERE job_id = $1 AND genre = $2")
            .bind(job_id)
            .bind(&updated.genre)
            .fetch_one(&pool)
            .await?;

    let response_id: Option<String> = row.get("response_id");
    assert_eq!(response_id.as_deref(), Some("resp-1"));
    Ok(())
}

#[tokio::test]
async fn upsert_recap_output_inserts() -> anyhow::Result<()> {
    let Ok(database_url) = std::env::var("DATABASE_URL") else {
        return Ok(());
    };
    let pool = PgPoolOptions::new()
        .max_connections(1)
        .connect(&database_url)
        .await?;
    setup_schema(&pool).await?;
    let dao = UnifiedDao::new(pool.clone());

    let job_id = Uuid::new_v4();
    let output = RecapOutput::new(
        job_id,
        "science",
        "resp-123",
        "サマリータイトル",
        "箇条書き1\n箇条書き2",
        serde_json::json!([
            { "text": "箇条書き1", "sources": [] },
            { "text": "箇条書き2", "sources": [] }
        ]),
        serde_json::json!({
            "title": "サマリータイトル",
            "bullets": ["箇条書き1", "箇条書き2"],
            "language": "ja"
        }),
    );

    dao.upsert_recap_output(&output).await?;

    let row = sqlx::query(
        "SELECT response_id, title_ja, summary_ja, bullets_ja, body_json \
         FROM recap_outputs WHERE job_id = $1 AND genre = $2",
    )
    .bind(job_id)
    .bind("science")
    .fetch_one(&pool)
    .await?;

    let response_id: String = row.get("response_id");
    let title: String = row.get("title_ja");
    let summary: String = row.get("summary_ja");
    let bullets: Value = row.get("bullets_ja");
    let body: Value = row.get("body_json");

    assert_eq!(response_id, "resp-123");
    assert_eq!(title, "サマリータイトル");
    assert_eq!(summary, "箇条書き1\n箇条書き2");
    assert_eq!(bullets[0]["text"], "箇条書き1");
    assert_eq!(body["title"], "サマリータイトル");
    Ok(())
}

#[tokio::test]
async fn completed_stage_log_carries_its_end_time() -> anyhow::Result<()> {
    let Ok(database_url) = std::env::var("DATABASE_URL") else {
        return Ok(());
    };
    let pool = PgPoolOptions::new()
        .max_connections(1)
        .connect(&database_url)
        .await?;
    setup_job_tables(&pool).await?;
    let job_id = Uuid::new_v4();
    sqlx::query("INSERT INTO recap_jobs (job_id) VALUES ($1)")
        .bind(job_id)
        .execute(&pool)
        .await?;

    let dao = UnifiedDao::new(pool.clone());
    for (stage, status) in [("fetch", "completed"), ("dedup", "started")] {
        dao.insert_stage_log(job_id, stage, status, None).await?;
    }

    let ended: Vec<(String, bool)> = sqlx::query_as(
        r"SELECT stage, finished_at IS NOT NULL FROM recap_job_stage_logs
          WHERE job_id = $1 ORDER BY id",
    )
    .bind(job_id)
    .fetch_all(&pool)
    .await?;

    assert_eq!(
        ended,
        [("fetch".to_string(), true), ("dedup".to_string(), false)]
    );
    Ok(())
}

#[tokio::test]
async fn subworker_run_lifecycle() -> anyhow::Result<()> {
    let Ok(database_url) = std::env::var("DATABASE_URL") else {
        return Ok(());
    };
    let pool = PgPoolOptions::new()
        .max_connections(1)
        .connect(&database_url)
        .await?;
    setup_schema(&pool).await?;
    let dao = UnifiedDao::new(pool.clone());

    let job_id = Uuid::new_v4();
    let run = NewSubworkerRun::new(job_id, "ai", serde_json::json!({"articles": 5}));
    let run_id = dao.insert_subworker_run(&run).await?;

    dao.mark_subworker_run_success(run_id, 3, &serde_json::json!({"summary": "done"}))
        .await?;

    let row = sqlx::query(
        "SELECT status, cluster_count, response_payload FROM recap_subworker_runs WHERE id = $1",
    )
    .bind(run_id)
    .fetch_one(&pool)
    .await?;

    let status: String = row.get("status");
    let cluster_count: i32 = row.get("cluster_count");
    let response: Value = row.get::<Value, _>("response_payload");

    assert_eq!(status, "succeeded");
    assert_eq!(cluster_count, 3);
    assert_eq!(response["summary"], "done");

    Ok(())
}

#[tokio::test]
async fn insert_clusters_with_sentences() -> anyhow::Result<()> {
    let Ok(database_url) = std::env::var("DATABASE_URL") else {
        return Ok(());
    };
    let pool = PgPoolOptions::new()
        .max_connections(1)
        .connect(&database_url)
        .await?;
    setup_schema(&pool).await?;
    let dao = UnifiedDao::new(pool.clone());

    let run_id = dao
        .insert_subworker_run(&NewSubworkerRun::new(
            Uuid::new_v4(),
            "security",
            serde_json::json!({}),
        ))
        .await?;

    let clusters = vec![PersistedCluster::new(
        0,
        2,
        Some("GPU不足".to_string()),
        serde_json::json!(["gpu", "supply"]),
        serde_json::json!({"avg_sim": 0.73}),
        vec![
            PersistedSentence::new("art_1", 1, "Sentence A", "ja", Some(0), 0.9),
            PersistedSentence::new("art_1", 2, "Sentence B", "ja", Some(1), 0.8),
            PersistedSentence::new("art_2", 3, "Sentence C", "en", Some(0), 0.7),
        ],
    )];

    dao.insert_clusters(run_id, &clusters).await?;
    dao.insert_clusters(run_id, &clusters).await?;

    let sentences: i64 = sqlx::query_scalar(
        "SELECT COUNT(*) FROM recap_subworker_sentences s \
         JOIN recap_subworker_clusters c ON c.id = s.cluster_row_id WHERE c.run_id = $1",
    )
    .bind(run_id)
    .fetch_one(&pool)
    .await?;
    assert_eq!(sentences, 3);

    let evidence: Vec<(String, Option<String>, i16)> = sqlx::query_as(
        "SELECT ce.article_id, ce.lang, ce.rank FROM recap_cluster_evidence ce \
         JOIN recap_subworker_clusters c ON c.id = ce.cluster_row_id \
         WHERE c.run_id = $1 ORDER BY ce.rank",
    )
    .bind(run_id)
    .fetch_all(&pool)
    .await?;
    assert_eq!(
        evidence,
        vec![
            ("art_1".to_string(), Some("ja".to_string()), 0),
            ("art_2".to_string(), Some("en".to_string()), 1),
        ]
    );

    Ok(())
}

#[tokio::test]
async fn diagnostics_upsert() -> anyhow::Result<()> {
    let Ok(database_url) = std::env::var("DATABASE_URL") else {
        return Ok(());
    };
    let pool = PgPoolOptions::new()
        .max_connections(1)
        .connect(&database_url)
        .await?;
    setup_schema(&pool).await?;
    let dao = UnifiedDao::new(pool.clone());

    let run_id = dao
        .insert_subworker_run(&NewSubworkerRun::new(
            Uuid::new_v4(),
            "business",
            serde_json::json!({}),
        ))
        .await?;

    dao.upsert_diagnostics(
        run_id,
        &[DiagnosticEntry::new(
            "embed_seconds",
            serde_json::json!(1.23),
        )],
    )
    .await?;

    dao.upsert_diagnostics(
        run_id,
        &[DiagnosticEntry::new(
            "embed_seconds",
            serde_json::json!(2.34),
        )],
    )
    .await?;

    let row = sqlx::query(
        "SELECT value FROM recap_subworker_diagnostics WHERE run_id = $1 AND metric = 'embed_seconds'",
    )
    .bind(run_id)
    .fetch_one(&pool)
    .await?;
    let value: Value = row.get("value");
    assert_eq!(value, serde_json::json!(2.34));

    Ok(())
}

#[tokio::test]
async fn upsert_genre_learning_record_inserts() -> anyhow::Result<()> {
    let Ok(database_url) = std::env::var("DATABASE_URL") else {
        return Ok(());
    };
    let pool = PgPoolOptions::new()
        .max_connections(1)
        .connect(&database_url)
        .await?;
    setup_schema(&pool).await?;
    let dao = UnifiedDao::new(pool.clone());

    let job_id = Uuid::new_v4();
    let now = Utc::now();
    let record = GenreLearningRecord::new(
        job_id,
        "article-1",
        vec![CoarseCandidateRecord {
            genre: "tech".to_string(),
            score: 0.9,
            keyword_support: 5,
            classifier_confidence: 0.88,
            tag_overlap_count: Some(1),
            graph_boost: Some(0.1),
            llm_confidence: None,
        }],
        RefineDecisionRecord {
            final_genre: "tech".to_string(),
            confidence: 0.9,
            strategy: "tag_consistency".to_string(),
            llm_trace_id: None,
            notes: None,
        },
        TagProfileRecord {
            top_tags: vec![TagSignalRecord {
                label: "AI".to_string(),
                confidence: 0.8,
                source: Some("tag-generator".to_string()),
                source_ts: Some(now),
            }],
            entropy: 0.0,
        },
        LearningTimestamps::new(now, now),
    );

    dao.upsert_genre_learning_record(&record).await?;

    let row = sqlx::query(
        r"SELECT job_id, article_id FROM recap_genre_learning_results WHERE job_id = $1",
    )
    .bind(job_id)
    .fetch_one(&pool)
    .await?;

    let stored_job_id: Uuid = row.get("job_id");
    let stored_article_id: String = row.get("article_id");

    assert_eq!(stored_job_id, job_id);
    assert_eq!(stored_article_id, "article-1");
    Ok(())
}

#[tokio::test]
async fn save_genre_evaluation_inserts() -> anyhow::Result<()> {
    let Ok(database_url) = std::env::var("DATABASE_URL") else {
        return Ok(());
    };
    let pool = PgPoolOptions::new()
        .max_connections(1)
        .connect(&database_url)
        .await?;
    setup_schema(&pool).await?;
    let dao = UnifiedDao::new(pool.clone());

    let run = GenreEvaluationRun::new(
        "/app/data/golden_classification.json",
        16,
        0.526_315_789_473_684_2,
        0.416_666_666_666_666_63,
        0.465_116_279_069_767_4,
        13,
        35,
        19,
    );

    let metrics = vec![
        GenreEvaluationMetric::new("ai", 2, 0, 0, 1.0, 1.0, 1.0),
        GenreEvaluationMetric::new("business", 1, 1, 2, 0.5, 0.333_333_333_333_333_3, 0.4),
    ];

    dao.save_genre_evaluation(&run, &metrics).await?;

    // Verify run was inserted
    let row = sqlx::query(
        r"SELECT run_id, dataset_path, total_items, macro_precision FROM recap_genre_evaluation_runs WHERE run_id = $1",
    )
    .bind(run.run_id)
    .fetch_one(&pool)
    .await?;

    let stored_run_id: Uuid = row.get("run_id");
    let stored_path: String = row.get("dataset_path");
    let stored_total: i32 = row.get("total_items");
    let stored_macro_precision: f64 = row.get("macro_precision");

    assert_eq!(stored_run_id, run.run_id);
    assert_eq!(stored_path, "/app/data/golden_classification.json");
    assert_eq!(stored_total, 16);
    assert!((stored_macro_precision - 0.526_315_789_473_684_2).abs() < 0.0001);

    // Verify metrics were inserted
    let metric_rows = sqlx::query(
        r"SELECT genre, tp, fp, fn_count, precision, recall, f1_score FROM recap_genre_evaluation_metrics WHERE run_id = $1 ORDER BY genre",
    )
    .bind(run.run_id)
    .fetch_all(&pool)
    .await?;

    assert_eq!(metric_rows.len(), 2);

    let ai_row = &metric_rows[0];
    assert_eq!(ai_row.get::<String, _>("genre"), "ai");
    assert_eq!(ai_row.get::<i32, _>("tp"), 2);
    assert_eq!(ai_row.get::<i32, _>("fp"), 0);
    assert_eq!(ai_row.get::<i32, _>("fn_count"), 0);

    let business_row = &metric_rows[1];
    assert_eq!(business_row.get::<String, _>("genre"), "business");
    assert_eq!(business_row.get::<i32, _>("tp"), 1);
    assert_eq!(business_row.get::<i32, _>("fp"), 1);
    assert_eq!(business_row.get::<i32, _>("fn_count"), 2);

    Ok(())
}

#[tokio::test]
async fn update_job_status_warns_on_nonexistent_job() -> anyhow::Result<()> {
    let Ok(database_url) = std::env::var("DATABASE_URL") else {
        return Ok(());
    };
    let pool = PgPoolOptions::new()
        .max_connections(1)
        .connect(&database_url)
        .await?;
    setup_job_tables(&pool).await?;
    let dao = UnifiedDao::new(pool.clone());

    let nonexistent_job_id = Uuid::new_v4();

    // Should succeed (returns Ok) but log a warning
    let result = dao
        .update_job_status(nonexistent_job_id, JobStatus::Running, Some("test_stage"))
        .await;

    assert!(
        result.is_ok(),
        "update_job_status should return Ok even for non-existent job"
    );

    // Verify no job was created
    let row = sqlx::query("SELECT COUNT(*) as count FROM recap_jobs WHERE job_id = $1")
        .bind(nonexistent_job_id)
        .fetch_one(&pool)
        .await?;
    let count: i64 = row.get("count");
    assert_eq!(count, 0, "No job should be created for non-existent job_id");

    Ok(())
}

#[tokio::test]
async fn update_job_status_updates_existing_job() -> anyhow::Result<()> {
    let Ok(database_url) = std::env::var("DATABASE_URL") else {
        return Ok(());
    };
    let pool = PgPoolOptions::new()
        .max_connections(1)
        .connect(&database_url)
        .await?;
    setup_job_tables(&pool).await?;
    let dao = UnifiedDao::new(pool.clone());

    let job_id = Uuid::new_v4();

    // Insert a job first
    sqlx::query(
        r"
        INSERT INTO recap_jobs (job_id, status, kicked_at, updated_at, window_days)
        VALUES ($1, 'pending', NOW(), NOW(), 3)
        ON CONFLICT (job_id) DO NOTHING
        ",
    )
    .bind(job_id)
    .execute(&pool)
    .await?;

    // Update job status
    let result = dao
        .update_job_status(job_id, JobStatus::Running, Some("fetch"))
        .await;

    assert!(result.is_ok(), "update_job_status should succeed");

    // Verify the update
    let row = sqlx::query("SELECT status, last_stage FROM recap_jobs WHERE job_id = $1")
        .bind(job_id)
        .fetch_one(&pool)
        .await?;
    let status: String = row.get("status");
    let last_stage: Option<String> = row.get("last_stage");

    assert_eq!(status, "running");
    assert_eq!(last_stage, Some("fetch".to_string()));

    Ok(())
}

// ============================================================================
// Job Status History Tests (Immutable Event Sourcing)
// ============================================================================

async fn setup_status_history_tables(pool: &PgPool) -> anyhow::Result<()> {
    pool.execute(
        r"
        CREATE TABLE IF NOT EXISTS recap_job_status_history (
            id BIGSERIAL PRIMARY KEY,
            job_id UUID NOT NULL REFERENCES recap_jobs(job_id) ON DELETE CASCADE,
            status TEXT NOT NULL,
            stage TEXT,
            transitioned_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
            reason TEXT,
            actor TEXT DEFAULT 'system',
            CONSTRAINT chk_status_history CHECK (status IN ('pending', 'running', 'completed', 'failed'))
        );
        CREATE INDEX IF NOT EXISTS idx_job_status_history_job_id ON recap_job_status_history(job_id);
        CREATE INDEX IF NOT EXISTS idx_job_status_history_job_latest ON recap_job_status_history(job_id, id DESC);
        ",
    )
    .await?;
    Ok(())
}

#[tokio::test]
async fn record_status_transition_creates_immutable_record() -> anyhow::Result<()> {
    let Ok(database_url) = std::env::var("DATABASE_URL") else {
        return Ok(());
    };
    let pool = PgPoolOptions::new()
        .max_connections(1)
        .connect(&database_url)
        .await?;
    setup_job_tables(&pool).await?;
    setup_status_history_tables(&pool).await?;
    let dao = UnifiedDao::new(pool.clone());

    let job_id = Uuid::new_v4();

    // Insert a job first
    sqlx::query(
        r"INSERT INTO recap_jobs (job_id, status, kicked_at, updated_at, window_days)
          VALUES ($1, 'pending', NOW(), NOW(), 3)",
    )
    .bind(job_id)
    .execute(&pool)
    .await?;

    // Record a status transition
    let transition_id = dao
        .record_status_transition(
            job_id,
            JobStatus::Running,
            Some("fetch"),
            None,
            super::types::StatusTransitionActor::System,
        )
        .await?;

    assert!(transition_id > 0, "Should return a valid transition ID");

    // Verify the record was created
    let row = sqlx::query(
        "SELECT job_id, status, stage, actor FROM recap_job_status_history WHERE id = $1",
    )
    .bind(transition_id)
    .fetch_one(&pool)
    .await?;

    let stored_job_id: Uuid = row.get("job_id");
    let stored_status: String = row.get("status");
    let stored_stage: Option<String> = row.get("stage");
    let stored_actor: String = row.get("actor");

    assert_eq!(stored_job_id, job_id);
    assert_eq!(stored_status, "running");
    assert_eq!(stored_stage, Some("fetch".to_string()));
    assert_eq!(stored_actor, "system");

    Ok(())
}

#[tokio::test]
async fn status_history_preserves_all_transitions() -> anyhow::Result<()> {
    let Ok(database_url) = std::env::var("DATABASE_URL") else {
        return Ok(());
    };
    let pool = PgPoolOptions::new()
        .max_connections(1)
        .connect(&database_url)
        .await?;
    setup_job_tables(&pool).await?;
    setup_status_history_tables(&pool).await?;
    let dao = UnifiedDao::new(pool.clone());

    let job_id = Uuid::new_v4();

    // Insert a job
    sqlx::query(
        r"INSERT INTO recap_jobs (job_id, status, kicked_at, updated_at, window_days)
          VALUES ($1, 'pending', NOW(), NOW(), 3)",
    )
    .bind(job_id)
    .execute(&pool)
    .await?;

    // Record multiple transitions
    dao.record_status_transition(
        job_id,
        JobStatus::Running,
        Some("fetch"),
        None,
        super::types::StatusTransitionActor::System,
    )
    .await?;

    dao.record_status_transition(
        job_id,
        JobStatus::Running,
        Some("preprocess"),
        None,
        super::types::StatusTransitionActor::System,
    )
    .await?;

    dao.record_status_transition(
        job_id,
        JobStatus::Failed,
        Some("genre"),
        Some("timeout error"),
        super::types::StatusTransitionActor::System,
    )
    .await?;

    // Get all transitions
    let history = dao.get_status_history(job_id).await?;

    assert_eq!(history.len(), 3, "Should have 3 transitions recorded");
    assert_eq!(history[0].status, JobStatus::Running);
    assert_eq!(history[0].stage.as_deref(), Some("fetch"));
    assert_eq!(history[1].status, JobStatus::Running);
    assert_eq!(history[1].stage.as_deref(), Some("preprocess"));
    assert_eq!(history[2].status, JobStatus::Failed);
    assert_eq!(history[2].stage.as_deref(), Some("genre"));
    assert_eq!(history[2].reason.as_deref(), Some("timeout error"));

    Ok(())
}

#[tokio::test]
async fn update_job_status_with_history_is_atomic() -> anyhow::Result<()> {
    let Ok(database_url) = std::env::var("DATABASE_URL") else {
        return Ok(());
    };
    let pool = PgPoolOptions::new()
        .max_connections(1)
        .connect(&database_url)
        .await?;
    setup_job_tables(&pool).await?;
    setup_status_history_tables(&pool).await?;
    let dao = UnifiedDao::new(pool.clone());

    let job_id = Uuid::new_v4();

    // Insert a job
    sqlx::query(
        r"INSERT INTO recap_jobs (job_id, status, kicked_at, updated_at, window_days)
          VALUES ($1, 'pending', NOW(), NOW(), 3)",
    )
    .bind(job_id)
    .execute(&pool)
    .await?;

    // Update status with history
    dao.update_job_status_with_history(job_id, JobStatus::Completed, Some("persist"), None)
        .await?;

    // Verify recap_jobs was updated
    let job_row = sqlx::query("SELECT status, last_stage FROM recap_jobs WHERE job_id = $1")
        .bind(job_id)
        .fetch_one(&pool)
        .await?;
    let status: String = job_row.get("status");
    let last_stage: Option<String> = job_row.get("last_stage");

    assert_eq!(status, "completed");
    assert_eq!(last_stage, Some("persist".to_string()));

    // Verify history was also recorded
    let history = dao.get_status_history(job_id).await?;
    assert!(
        !history.is_empty(),
        "History should have at least one record"
    );
    assert_eq!(history.last().unwrap().status, JobStatus::Completed);
    assert_eq!(history.last().unwrap().stage.as_deref(), Some("persist"));

    Ok(())
}

#[tokio::test]
async fn update_job_status_with_history_records_error_reason() -> anyhow::Result<()> {
    let Ok(database_url) = std::env::var("DATABASE_URL") else {
        return Ok(());
    };
    let pool = PgPoolOptions::new()
        .max_connections(1)
        .connect(&database_url)
        .await?;
    setup_job_tables(&pool).await?;
    setup_status_history_tables(&pool).await?;
    let dao = UnifiedDao::new(pool.clone());

    let job_id = Uuid::new_v4();

    // Insert a job
    sqlx::query(
        r"INSERT INTO recap_jobs (job_id, status, kicked_at, updated_at, window_days)
          VALUES ($1, 'pending', NOW(), NOW(), 3)",
    )
    .bind(job_id)
    .execute(&pool)
    .await?;

    // Update status with error reason
    let error_reason = "Connection timeout: failed to connect to subworker";
    dao.update_job_status_with_history(
        job_id,
        JobStatus::Failed,
        Some("dispatch"),
        Some(error_reason),
    )
    .await?;

    // Verify history contains the error reason
    let history = dao.get_status_history(job_id).await?;
    assert_eq!(history.len(), 1);
    assert_eq!(history[0].status, JobStatus::Failed);
    assert_eq!(history[0].reason.as_deref(), Some(error_reason));

    Ok(())
}

// ============================================================================
// Notification outbox producer tests
// ============================================================================

/// Mirrors `recap-migration-atlas/migrations/20260808000100_create_notification_outbox.sql`
/// so the suite can run against a database that has not had the migration
/// applied yet, matching the `CREATE TABLE IF NOT EXISTS` convention the rest
/// of this file uses.
async fn setup_notification_outbox_table(pool: &PgPool) -> anyhow::Result<()> {
    // `setup_job_tables` predates the user-scoped recap job, so top up the
    // column the producer reads rather than widening a helper every other
    // test in this file already depends on.
    pool.execute("ALTER TABLE recap_jobs ADD COLUMN IF NOT EXISTS user_id UUID;")
        .await?;
    pool.execute(
        r"
        CREATE TABLE IF NOT EXISTS notification_outbox (
            id              UUID PRIMARY KEY DEFAULT gen_random_uuid(),
            dedupe_key      TEXT NOT NULL UNIQUE,
            user_id         UUID NOT NULL,
            kind            TEXT NOT NULL,
            payload         JSONB NOT NULL,
            occurred_at     TIMESTAMPTZ NOT NULL,
            created_at      TIMESTAMPTZ NOT NULL DEFAULT clock_timestamp(),
            state           TEXT NOT NULL DEFAULT 'pending'
                              CHECK (state IN ('pending', 'forwarding', 'forwarded', 'dead')),
            attempts        INT NOT NULL DEFAULT 0,
            next_attempt_at TIMESTAMPTZ NOT NULL DEFAULT clock_timestamp(),
            locked_by       TEXT,
            last_error      TEXT,
            forwarded_at    TIMESTAMPTZ
        );
        CREATE INDEX IF NOT EXISTS notification_outbox_claim_idx
            ON notification_outbox (next_attempt_at, id)
            WHERE state IN ('pending', 'forwarding');
        ",
    )
    .await?;
    Ok(())
}

/// The outbox only provides its guarantee when the notification row and the
/// completion share one commit. Asserting that means driving the completion
/// inside a transaction the test controls: both rows must be visible before
/// the commit, and rolling back must take both away. A producer that opened
/// its own connection would leave the outbox row behind here, which is the
/// dual write the outbox pattern exists to remove.
#[tokio::test]
async fn recap_completion_enqueues_outbox_row_in_the_same_transaction() -> anyhow::Result<()> {
    let Ok(database_url) = std::env::var("DATABASE_URL") else {
        return Ok(());
    };
    let pool = PgPoolOptions::new()
        .max_connections(1)
        .connect(&database_url)
        .await?;
    setup_job_tables(&pool).await?;
    setup_status_history_tables(&pool).await?;
    setup_notification_outbox_table(&pool).await?;

    let job_id = Uuid::new_v4();
    let user_id = Uuid::new_v4();
    let dedupe_key = format!("recap:{job_id}");

    sqlx::query(
        r"INSERT INTO recap_jobs (job_id, status, kicked_at, updated_at, user_id, window_days)
          VALUES ($1, 'pending', NOW(), NOW(), $2, 3)",
    )
    .bind(job_id)
    .bind(user_id)
    .execute(&pool)
    .await?;

    let mut tx = pool.begin().await?;
    super::job::RecapDao::update_job_status_with_history_tx(
        &mut tx,
        job_id,
        JobStatus::Completed,
        Some("persist"),
        None,
    )
    .await?;

    let job_row = sqlx::query("SELECT status, updated_at FROM recap_jobs WHERE job_id = $1")
        .bind(job_id)
        .fetch_one(&mut *tx)
        .await?;
    let status: String = job_row.get("status");
    assert_eq!(status, "completed");
    let completed_at: chrono::DateTime<Utc> = job_row.get("updated_at");

    let outbox_row = sqlx::query(
        r"SELECT user_id, kind, payload, occurred_at, state, attempts
          FROM notification_outbox WHERE dedupe_key = $1",
    )
    .bind(&dedupe_key)
    .fetch_one(&mut *tx)
    .await?;

    let outbox_user_id: Uuid = outbox_row.get("user_id");
    assert_eq!(
        outbox_user_id, user_id,
        "the notification belongs to whoever owns the recap"
    );
    let kind: String = outbox_row.get("kind");
    assert_eq!(kind, "recap_ready");
    let state: String = outbox_row.get("state");
    assert_eq!(state, "pending");
    let attempts: i32 = outbox_row.get("attempts");
    assert_eq!(attempts, 0);

    let occurred_at: chrono::DateTime<Utc> = outbox_row.get("occurred_at");
    assert_eq!(
        occurred_at, completed_at,
        "occurred_at must be the completion the row describes, not a second clock read"
    );

    let payload: Value = outbox_row.get("payload");
    assert_eq!(
        payload.get("kind").and_then(Value::as_str),
        Some("recap_ready")
    );
    assert_eq!(payload.get("url").and_then(Value::as_str), Some("/recap"));
    assert_eq!(
        payload.as_object().map(serde_json::Map::len),
        Some(2),
        "the payload is a signal to come and look; recap text must never ride along: {payload}"
    );

    tx.rollback().await?;

    let after_status: String = sqlx::query("SELECT status FROM recap_jobs WHERE job_id = $1")
        .bind(job_id)
        .fetch_one(&pool)
        .await?
        .get("status");
    assert_eq!(
        after_status, "pending",
        "rolling back must undo the completion"
    );

    let orphan_count: i64 =
        sqlx::query("SELECT COUNT(*) as count FROM notification_outbox WHERE dedupe_key = $1")
            .bind(&dedupe_key)
            .fetch_one(&pool)
            .await?
            .get("count");
    assert_eq!(
        orphan_count, 0,
        "a notification survived a rolled-back completion: the enqueue is not in the same transaction"
    );

    sqlx::query("DELETE FROM recap_jobs WHERE job_id = $1")
        .bind(job_id)
        .execute(&pool)
        .await?;
    Ok(())
}

/// A retry of the completion must land on the same `dedupe_key`, so the second
/// commit is a no-op rather than a second notification. Nothing downstream can
/// recover from a per-attempt key: the provider collapses duplicates on the key
/// it is given.
#[tokio::test]
async fn recap_completion_enqueue_is_idempotent_across_retries() -> anyhow::Result<()> {
    let Ok(database_url) = std::env::var("DATABASE_URL") else {
        return Ok(());
    };
    let pool = PgPoolOptions::new()
        .max_connections(1)
        .connect(&database_url)
        .await?;
    setup_job_tables(&pool).await?;
    setup_status_history_tables(&pool).await?;
    setup_notification_outbox_table(&pool).await?;
    let dao = UnifiedDao::new(pool.clone());

    let job_id = Uuid::new_v4();
    let user_id = Uuid::new_v4();
    let dedupe_key = format!("recap:{job_id}");

    sqlx::query(
        r"INSERT INTO recap_jobs (job_id, status, kicked_at, updated_at, user_id, window_days)
          VALUES ($1, 'pending', NOW(), NOW(), $2, 3)",
    )
    .bind(job_id)
    .bind(user_id)
    .execute(&pool)
    .await?;

    dao.update_job_status_with_history(job_id, JobStatus::Completed, Some("persist"), None)
        .await?;
    dao.update_job_status_with_history(job_id, JobStatus::Completed, Some("persist"), None)
        .await?;

    let count: i64 =
        sqlx::query("SELECT COUNT(*) as count FROM notification_outbox WHERE dedupe_key = $1")
            .bind(&dedupe_key)
            .fetch_one(&pool)
            .await?
            .get("count");
    assert_eq!(
        count, 1,
        "a re-run of the completion must not fan out twice"
    );

    sqlx::query("DELETE FROM notification_outbox WHERE dedupe_key = $1")
        .bind(&dedupe_key)
        .execute(&pool)
        .await?;
    sqlx::query("DELETE FROM recap_jobs WHERE job_id = $1")
        .bind(job_id)
        .execute(&pool)
        .await?;
    Ok(())
}

/// A batch recap with no owning user has nobody to notify. Enqueuing anyway
/// would need a user_id the row does not have, and the column is NOT NULL for
/// exactly that reason — so the completion still commits, with no notification.
#[tokio::test]
async fn recap_completion_without_user_enqueues_nothing() -> anyhow::Result<()> {
    let Ok(database_url) = std::env::var("DATABASE_URL") else {
        return Ok(());
    };
    let pool = PgPoolOptions::new()
        .max_connections(1)
        .connect(&database_url)
        .await?;
    setup_job_tables(&pool).await?;
    setup_status_history_tables(&pool).await?;
    setup_notification_outbox_table(&pool).await?;
    let dao = UnifiedDao::new(pool.clone());

    let job_id = Uuid::new_v4();
    let dedupe_key = format!("recap:{job_id}");

    sqlx::query(
        r"INSERT INTO recap_jobs (job_id, status, kicked_at, updated_at, window_days)
          VALUES ($1, 'pending', NOW(), NOW(), 3)",
    )
    .bind(job_id)
    .execute(&pool)
    .await?;

    dao.update_job_status_with_history(job_id, JobStatus::Completed, Some("persist"), None)
        .await?;

    let status: String = sqlx::query("SELECT status FROM recap_jobs WHERE job_id = $1")
        .bind(job_id)
        .fetch_one(&pool)
        .await?
        .get("status");
    assert_eq!(
        status, "completed",
        "the completion itself must still commit"
    );

    let count: i64 =
        sqlx::query("SELECT COUNT(*) as count FROM notification_outbox WHERE dedupe_key = $1")
            .bind(&dedupe_key)
            .fetch_one(&pool)
            .await?
            .get("count");
    assert_eq!(count, 0);

    sqlx::query("DELETE FROM recap_jobs WHERE job_id = $1")
        .bind(job_id)
        .execute(&pool)
        .await?;
    Ok(())
}

/// Only a completion is a reason to notify. A job moving to `running` or
/// `failed` must leave the outbox untouched, otherwise the user is pinged to
/// come and look at a recap that is not there.
#[tokio::test]
async fn non_completion_transitions_enqueue_nothing() -> anyhow::Result<()> {
    let Ok(database_url) = std::env::var("DATABASE_URL") else {
        return Ok(());
    };
    let pool = PgPoolOptions::new()
        .max_connections(1)
        .connect(&database_url)
        .await?;
    setup_job_tables(&pool).await?;
    setup_status_history_tables(&pool).await?;
    setup_notification_outbox_table(&pool).await?;
    let dao = UnifiedDao::new(pool.clone());

    let job_id = Uuid::new_v4();
    let user_id = Uuid::new_v4();
    let dedupe_key = format!("recap:{job_id}");

    sqlx::query(
        r"INSERT INTO recap_jobs (job_id, status, kicked_at, updated_at, user_id, window_days)
          VALUES ($1, 'pending', NOW(), NOW(), $2, 3)",
    )
    .bind(job_id)
    .bind(user_id)
    .execute(&pool)
    .await?;

    dao.update_job_status_with_history(job_id, JobStatus::Running, Some("fetch"), None)
        .await?;
    dao.update_job_status_with_history(job_id, JobStatus::Failed, Some("dispatch"), Some("boom"))
        .await?;

    let count: i64 =
        sqlx::query("SELECT COUNT(*) as count FROM notification_outbox WHERE dedupe_key = $1")
            .bind(&dedupe_key)
            .fetch_one(&pool)
            .await?
            .get("count");
    assert_eq!(count, 0);

    sqlx::query("DELETE FROM recap_jobs WHERE job_id = $1")
        .bind(job_id)
        .execute(&pool)
        .await?;
    Ok(())
}

static DELETE_OLD_JOBS_TEST_MUTEX: tokio::sync::Mutex<()> = tokio::sync::Mutex::const_new(());

async fn setup_delete_old_jobs_tables(pool: &PgPool) -> anyhow::Result<()> {
    pool.execute(
        r"
        CREATE TABLE IF NOT EXISTS recap_jobs (
            job_id UUID PRIMARY KEY,
            status TEXT NOT NULL DEFAULT 'pending',
            last_stage TEXT,
            kicked_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
            updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
            note TEXT,
            trigger_source TEXT NOT NULL DEFAULT 'system',
            window_days INTEGER NOT NULL DEFAULT 7,
            user_id UUID
        );
        ALTER TABLE recap_jobs ADD COLUMN IF NOT EXISTS trigger_source TEXT NOT NULL DEFAULT 'system';
        ALTER TABLE recap_jobs ADD COLUMN IF NOT EXISTS window_days INTEGER NOT NULL DEFAULT 7;
        ALTER TABLE recap_jobs ADD COLUMN IF NOT EXISTS user_id UUID;
        CREATE TABLE IF NOT EXISTS recap_card_snapshots (
            job_id UUID PRIMARY KEY REFERENCES recap_jobs(job_id),
            from_ts TIMESTAMPTZ NOT NULL,
            to_ts TIMESTAMPTZ NOT NULL,
            feed_ids UUID[] NOT NULL DEFAULT '{}',
            read_feed_ids UUID[] NOT NULL DEFAULT '{}',
            previous_job_id UUID,
            previous_cards JSONB NOT NULL DEFAULT '[]',
            params_version TEXT NOT NULL,
            params JSONB NOT NULL,
            created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
        );
        CREATE TABLE IF NOT EXISTS recap_card_candidates (
            id UUID PRIMARY KEY,
            job_id UUID NOT NULL REFERENCES recap_jobs(job_id),
            rank INT NOT NULL
        );
        CREATE TABLE IF NOT EXISTS recap_cards (
            id UUID PRIMARY KEY,
            job_id UUID NOT NULL REFERENCES recap_jobs(job_id),
            rank INT NOT NULL
        );
        CREATE TABLE IF NOT EXISTS recap_card_job_stats (
            job_id UUID PRIMARY KEY REFERENCES recap_jobs(job_id)
        );
        CREATE TABLE IF NOT EXISTS recap_eval_windows (
            id UUID PRIMARY KEY,
            snapshot_job_id UUID NOT NULL REFERENCES recap_jobs(job_id)
        );
        CREATE TABLE IF NOT EXISTS recap_card_rejections (
            id UUID PRIMARY KEY,
            job_id UUID NOT NULL REFERENCES recap_jobs(job_id),
            candidate_id UUID NOT NULL,
            stage TEXT NOT NULL,
            reason TEXT NOT NULL,
            attempt INT NOT NULL,
            created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
        );
        ",
    )
    .await?;
    Ok(())
}

#[tokio::test]
async fn test_delete_old_jobs_preserves_card_snapshots() -> anyhow::Result<()> {
    let Ok(database_url) = std::env::var("DATABASE_URL") else {
        return Ok(());
    };
    let _guard = DELETE_OLD_JOBS_TEST_MUTEX.lock().await;
    let pool = PgPoolOptions::new()
        .max_connections(1)
        .connect(&database_url)
        .await?;

    setup_delete_old_jobs_tables(&pool).await?;

    let old_job_id = Uuid::new_v4();
    let preserved_job_id = Uuid::new_v4();

    // Insert 2 jobs older than 14 days setting every NOT NULL column explicitly
    sqlx::query(
        r"
        INSERT INTO recap_jobs (
            job_id, status, last_stage, kicked_at, updated_at, note, trigger_source, window_days
        )
        VALUES 
            ($1, 'completed', NULL, NOW() - INTERVAL '30 days', NOW() - INTERVAL '30 days', NULL, 'system', 3),
            ($2, 'completed', NULL, NOW() - INTERVAL '30 days', NOW() - INTERVAL '30 days', NULL, 'cards', 3)
        ON CONFLICT (job_id) DO NOTHING
        ",
    )
    .bind(old_job_id)
    .bind(preserved_job_id)
    .execute(&pool)
    .await?;

    // Reference preserved_job_id in recap_card_snapshots with all NOT NULL columns
    sqlx::query(
        r"
        INSERT INTO recap_card_snapshots (job_id, from_ts, to_ts, feed_ids, params_version, params)
        VALUES ($1, NOW() - INTERVAL '30 days', NOW() - INTERVAL '27 days', ARRAY[]::uuid[], 'v1', '{}')
        ON CONFLICT (job_id) DO NOTHING
        ",
    )
    .bind(preserved_job_id)
    .execute(&pool)
    .await?;

    let dao = UnifiedDao::new(pool.clone());

    // Run delete_old_jobs with 14 days retention
    let deleted = dao.delete_old_jobs(14).await?;
    assert!(
        deleted >= 1,
        "delete_old_jobs must delete at least the unreferenced old job"
    );

    // Verify old system job is deleted
    let old_exists: bool =
        sqlx::query_scalar(r"SELECT EXISTS (SELECT 1 FROM recap_jobs WHERE job_id = $1)")
            .bind(old_job_id)
            .fetch_one(&pool)
            .await?;
    assert!(!old_exists, "old system job must be deleted");

    // Verify preserved_job_id still exists
    let preserved_exists: bool =
        sqlx::query_scalar(r"SELECT EXISTS (SELECT 1 FROM recap_jobs WHERE job_id = $1)")
            .bind(preserved_job_id)
            .fetch_one(&pool)
            .await?;
    assert!(
        preserved_exists,
        "job referenced in recap_card_snapshots must be preserved"
    );

    // Clean up
    sqlx::query("DELETE FROM recap_card_snapshots WHERE job_id = $1")
        .bind(preserved_job_id)
        .execute(&pool)
        .await?;
    sqlx::query("DELETE FROM recap_jobs WHERE job_id = $1")
        .bind(preserved_job_id)
        .execute(&pool)
        .await?;
    sqlx::query("DELETE FROM recap_jobs WHERE job_id = $1")
        .bind(old_job_id)
        .execute(&pool)
        .await?;

    Ok(())
}

#[tokio::test]
async fn test_delete_old_jobs_preserves_card_rejections_without_snapshot() -> anyhow::Result<()> {
    let Ok(database_url) = std::env::var("DATABASE_URL") else {
        return Ok(());
    };
    let _guard = DELETE_OLD_JOBS_TEST_MUTEX.lock().await;
    let pool = PgPoolOptions::new()
        .max_connections(1)
        .connect(&database_url)
        .await?;

    setup_delete_old_jobs_tables(&pool).await?;

    let old_job_id = Uuid::new_v4();
    let rejected_job_id = Uuid::new_v4();
    let rejection_id = Uuid::new_v4();

    sqlx::query(
        r"
        INSERT INTO recap_jobs (job_id, status, last_stage, kicked_at, updated_at, note, trigger_source, window_days)
        VALUES
            ($1, 'completed', NULL, NOW() - INTERVAL '30 days', NOW() - INTERVAL '30 days', NULL, 'system', 3),
            ($2, 'failed', 'generate', NOW() - INTERVAL '30 days', NOW() - INTERVAL '30 days', NULL, 'cards', 3)
        ON CONFLICT (job_id) DO NOTHING
        ",
    )
    .bind(old_job_id)
    .bind(rejected_job_id)
    .execute(&pool)
    .await?;

    sqlx::query(
        r"
        INSERT INTO recap_card_rejections (id, job_id, candidate_id, stage, reason, attempt)
        VALUES ($1, $2, $3, 'generate', 'invalid_json', 1)
        ON CONFLICT (id) DO NOTHING
        ",
    )
    .bind(rejection_id)
    .bind(rejected_job_id)
    .bind(Uuid::new_v4())
    .execute(&pool)
    .await?;

    let dao = UnifiedDao::new(pool.clone());
    let deleted = dao.delete_old_jobs(14).await?;
    assert!(
        deleted >= 1,
        "delete_old_jobs must delete at least the unreferenced old job"
    );

    let old_exists: bool =
        sqlx::query_scalar(r"SELECT EXISTS (SELECT 1 FROM recap_jobs WHERE job_id = $1)")
            .bind(old_job_id)
            .fetch_one(&pool)
            .await?;
    assert!(!old_exists, "old unreferenced job must be deleted");

    let rejected_exists: bool =
        sqlx::query_scalar(r"SELECT EXISTS (SELECT 1 FROM recap_jobs WHERE job_id = $1)")
            .bind(rejected_job_id)
            .fetch_one(&pool)
            .await?;
    assert!(
        rejected_exists,
        "job referenced in recap_card_rejections without snapshot must be preserved"
    );

    sqlx::query("DELETE FROM recap_card_rejections WHERE id = $1")
        .bind(rejection_id)
        .execute(&pool)
        .await?;
    sqlx::query("DELETE FROM recap_jobs WHERE job_id IN ($1, $2)")
        .bind(rejected_job_id)
        .bind(old_job_id)
        .execute(&pool)
        .await?;

    Ok(())
}

#[test]
fn test_delete_old_jobs_sql_excludes_all_non_cascading_references() {
    let normalized = super::job::RecapDao::DELETE_OLD_JOBS_SQL
        .split_whitespace()
        .collect::<Vec<_>>()
        .join(" ");

    assert!(
        normalized.contains("DELETE FROM recap_jobs"),
        "query must target recap_jobs"
    );

    let expected_guards = [
        (
            "recap_card_snapshots",
            "SELECT 1 FROM recap_card_snapshots s WHERE s.job_id = recap_jobs.job_id",
        ),
        (
            "recap_card_candidates",
            "SELECT 1 FROM recap_card_candidates c WHERE c.job_id = recap_jobs.job_id",
        ),
        (
            "recap_cards",
            "SELECT 1 FROM recap_cards rc WHERE rc.job_id = recap_jobs.job_id",
        ),
        (
            "recap_card_job_stats",
            "SELECT 1 FROM recap_card_job_stats js WHERE js.job_id = recap_jobs.job_id",
        ),
        (
            "recap_eval_windows",
            "SELECT 1 FROM recap_eval_windows ew WHERE ew.snapshot_job_id = recap_jobs.job_id",
        ),
        (
            "recap_card_rejections",
            "SELECT 1 FROM recap_card_rejections cr WHERE cr.job_id = recap_jobs.job_id",
        ),
    ];

    for (table, subquery) in expected_guards {
        let compact = format!("NOT EXISTS ({subquery})");
        let spaced = format!("NOT EXISTS ( {subquery} )");
        assert!(
            normalized.contains(&compact) || normalized.contains(&spaced),
            "DELETE_OLD_JOBS_SQL must exclude jobs referenced by {table}: missing `{subquery}` in `{normalized}`"
        );
    }
}

const MORNING_LETTER_INITIAL_MIGRATION_SQL: &str = include_str!(
    "../../../../../recap-migration-atlas/migrations/20260407000000_create_morning_letter_tables.sql"
);
const MORNING_LETTER_APPEND_ONLY_MIGRATION_SQL: &str = include_str!(
    "../../../../../recap-migration-atlas/migrations/20261109000000_append_only_morning_letter_versions.sql"
);

async fn with_isolated_morning_schema<F, Fut>(f: F) -> anyhow::Result<()>
where
    F: FnOnce(PgPool) -> Fut,
    Fut: std::future::Future<Output = anyhow::Result<()>>,
{
    use futures::FutureExt;

    let Ok(database_url) = std::env::var("DATABASE_URL") else {
        eprintln!("skipping: DATABASE_URL not set");
        return Ok(());
    };
    let admin_pool = PgPoolOptions::new()
        .max_connections(1)
        .connect(&database_url)
        .await?;

    let schema = format!("morning_test_{}", Uuid::new_v4().simple());
    let create_schema_sql = format!("CREATE SCHEMA {schema}");
    admin_pool
        .execute(sqlx::AssertSqlSafe(create_schema_sql))
        .await?;

    let search_path_sql = format!("SET search_path TO {schema}, public");
    let outcome = std::panic::AssertUnwindSafe(async {
        let pool = PgPoolOptions::new()
            .max_connections(2)
            .after_connect(move |conn, _meta| {
                let sql = search_path_sql.clone();
                Box::pin(async move {
                    conn.execute(sqlx::AssertSqlSafe(sql)).await?;
                    Ok(())
                })
            })
            .connect(&database_url)
            .await?;

        pool.execute(MORNING_LETTER_INITIAL_MIGRATION_SQL).await?;
        pool.execute(MORNING_LETTER_APPEND_ONLY_MIGRATION_SQL)
            .await?;

        let res = f(pool.clone()).await;
        pool.close().await;
        res
    })
    .catch_unwind()
    .await;

    let drop_schema_sql = format!("DROP SCHEMA IF EXISTS {schema} CASCADE");
    let cleanup_res = admin_pool
        .execute(sqlx::AssertSqlSafe(drop_schema_sql))
        .await;
    admin_pool.close().await;

    match outcome {
        Ok(test_res) => {
            test_res?;
            cleanup_res?;
            Ok(())
        }
        Err(panic_payload) => std::panic::resume_unwind(panic_payload),
    }
}

fn sample_morning_letter(
    id: Uuid,
    target_date: chrono::NaiveDate,
    edition_timezone: &str,
    lead: &str,
    created_at: chrono::DateTime<Utc>,
) -> crate::store::models::MorningLetter {
    let generated_at = created_at.to_rfc3339();
    crate::store::models::MorningLetter {
        id,
        target_date,
        edition_timezone: edition_timezone.to_string(),
        source_recap_job_id: None,
        is_degraded: false,
        schema_version: 1,
        generation_revision: 0,
        result_jsonb: serde_json::json!({
            "lead": lead,
            "sections": [],
            "generated_at": generated_at,
        }),
        model: Some("gemma4-e4b-12k".to_string()),
        generation_metadata_jsonb: serde_json::json!({
            "model": "gemma4-e4b-12k",
            "is_degraded": false,
        }),
        created_at,
    }
}

#[tokio::test]
#[allow(clippy::too_many_lines)]
async fn morning_letter_saves_are_append_only_and_readers_return_highest_revision()
-> anyhow::Result<()> {
    with_isolated_morning_schema(|pool| async move {
        let dao = UnifiedDao::new(pool.clone());

        let earlier_date = chrono::NaiveDate::from_ymd_opt(2099, 11, 8).expect("valid date");
        let target_date = chrono::NaiveDate::from_ymd_opt(2099, 11, 9).expect("valid date");
        let tz = "Asia/Tokyo";

        let ts_earlier_rev1 =
            chrono::DateTime::parse_from_rfc3339("2026-11-08T06:00:00Z")?.with_timezone(&Utc);
        let ts_earlier_rev2 =
            chrono::DateTime::parse_from_rfc3339("2026-11-08T06:30:00Z")?.with_timezone(&Utc);
        let ts_target_rev1 =
            chrono::DateTime::parse_from_rfc3339("2026-11-09T06:00:00Z")?.with_timezone(&Utc);
        let ts_target_rev2 =
            chrono::DateTime::parse_from_rfc3339("2026-11-09T06:30:00Z")?.with_timezone(&Utc);

        let earlier_rev1 = sample_morning_letter(
            Uuid::new_v4(),
            earlier_date,
            tz,
            "Earlier rev 1",
            ts_earlier_rev1,
        );
        let earlier_rev1_id = dao.save_morning_letter(&earlier_rev1).await?;
        assert_eq!(earlier_rev1_id, earlier_rev1.id);

        let earlier_rev2 = sample_morning_letter(
            Uuid::new_v4(),
            earlier_date,
            tz,
            "Earlier rev 2",
            ts_earlier_rev2,
        );
        let earlier_rev2_id = dao.save_morning_letter(&earlier_rev2).await?;
        assert_eq!(earlier_rev2_id, earlier_rev2.id);

        let rev1 = sample_morning_letter(
            Uuid::new_v4(),
            target_date,
            tz,
            "Target rev 1",
            ts_target_rev1,
        );
        let rev1_id = dao.save_morning_letter(&rev1).await?;
        assert_eq!(rev1_id, rev1.id);

        let rev1_article = Uuid::new_v4();
        dao.save_morning_letter_sources(&[crate::store::models::MorningLetterSource {
            letter_id: rev1_id,
            section_key: "overnight".to_string(),
            article_id: rev1_article,
            source_type: "overnight_group".to_string(),
            position: 0,
        }])
        .await?;

        let rev2 = sample_morning_letter(
            Uuid::new_v4(),
            target_date,
            tz,
            "Target rev 2",
            ts_target_rev2,
        );
        let rev2_id = dao.save_morning_letter(&rev2).await?;
        assert_eq!(rev2_id, rev2.id);
        assert_ne!(rev1_id, rev2_id, "second save must insert a distinct row");

        let rev2_article = Uuid::new_v4();
        dao.save_morning_letter_sources(&[crate::store::models::MorningLetterSource {
            letter_id: rev2_id,
            section_key: "overnight".to_string(),
            article_id: rev2_article,
            source_type: "overnight_group".to_string(),
            position: 0,
        }])
        .await?;

        let persisted_rows = sqlx::query(
            r"
            SELECT id, generation_revision, created_at
            FROM morning_letters
            WHERE target_date = $1 AND edition_timezone = $2
            ORDER BY generation_revision ASC
            ",
        )
        .bind(target_date)
        .bind(tz)
        .fetch_all(&pool)
        .await?;

        assert_eq!(persisted_rows.len(), 2, "both revision rows must remain");
        assert_eq!(persisted_rows[0].get::<Uuid, _>("id"), rev1_id);
        assert_eq!(persisted_rows[0].get::<i32, _>("generation_revision"), 1);
        assert_eq!(
            persisted_rows[0].get::<chrono::DateTime<Utc>, _>("created_at"),
            ts_target_rev1
        );
        assert_eq!(persisted_rows[1].get::<Uuid, _>("id"), rev2_id);
        assert_eq!(persisted_rows[1].get::<i32, _>("generation_revision"), 2);
        assert_eq!(
            persisted_rows[1].get::<chrono::DateTime<Utc>, _>("created_at"),
            ts_target_rev2
        );

        let by_id_rev1 = dao
            .get_morning_letter_by_id(rev1_id)
            .await?
            .expect("rev1 letter must be addressable by id");
        assert_eq!(by_id_rev1.id, rev1_id);
        assert_eq!(by_id_rev1.generation_revision, 1);

        let by_date = dao
            .get_morning_letter_by_date(target_date)
            .await?
            .expect("letter for target_date must exist");
        assert_eq!(by_date.id, rev2_id);
        assert_eq!(by_date.generation_revision, 2);
        assert_eq!(by_date.created_at, ts_target_rev2);
        assert_eq!(
            by_date.result_jsonb["generated_at"].as_str(),
            Some(by_date.created_at.to_rfc3339().as_str())
        );

        let latest = dao
            .get_latest_morning_letter()
            .await?
            .expect("latest letter must exist");
        assert_eq!(latest.id, rev2_id);
        assert_eq!(latest.target_date, target_date);
        assert_eq!(latest.generation_revision, 2);

        let previous = dao
            .get_previous_morning_letter(tz, target_date)
            .await?
            .expect("previous letter must exist");
        assert_eq!(previous.id, earlier_rev2_id);
        assert_eq!(previous.target_date, earlier_date);
        assert_eq!(previous.generation_revision, 2);

        let rev1_sources = dao.get_morning_letter_sources(rev1_id).await?;
        assert_eq!(rev1_sources.len(), 1);
        assert_eq!(rev1_sources[0].letter_id, rev1_id);
        assert_eq!(rev1_sources[0].article_id, rev1_article);

        let rev2_sources = dao.get_morning_letter_sources(rev2_id).await?;
        assert_eq!(rev2_sources.len(), 1);
        assert_eq!(rev2_sources[0].letter_id, rev2_id);
        assert_eq!(rev2_sources[0].article_id, rev2_article);

        Ok(())
    })
    .await
}

#[tokio::test]
async fn morning_letter_readers_prefer_a_written_edition_over_an_extract() -> anyhow::Result<()> {
    with_isolated_morning_schema(|pool| async move {
        let dao = UnifiedDao::new(pool.clone());
        let tz = "Asia/Tokyo";
        let day = |d| chrono::NaiveDate::from_ymd_opt(2099, 11, d).expect("valid date");
        let edition = |date, model: &str, is_degraded| {
            let mut letter = sample_morning_letter(Uuid::new_v4(), date, tz, "Lead", Utc::now());
            letter.model = Some(model.to_string());
            letter.is_degraded = is_degraded;
            letter
        };

        dao.save_morning_letter(&edition(day(8), "gemma4-e4b-12k", false))
            .await?;
        // Built on a stale recap: degraded, but still written by the model.
        let written = dao
            .save_morning_letter(&edition(day(8), "gemma4-e4b-12k", true))
            .await?;
        dao.save_morning_letter(&edition(day(8), "extractive-fallback", true))
            .await?;

        let by_date = dao.get_morning_letter_by_date(day(8)).await?;
        assert_eq!(by_date.map(|l| l.id), Some(written));
        let latest = dao.get_latest_morning_letter().await?;
        assert_eq!(latest.map(|l| l.id), Some(written));
        let previous = dao.get_previous_morning_letter(tz, day(9)).await?;
        assert_eq!(previous.map(|l| l.id), Some(written));

        // With nothing written yet, today's extract is still today's edition.
        dao.save_morning_letter(&edition(day(9), "extractive-fallback", true))
            .await?;
        let extract = dao
            .save_morning_letter(&edition(day(9), "extractive-fallback", true))
            .await?;
        let latest = dao.get_latest_morning_letter().await?;
        assert_eq!(latest.map(|l| l.id), Some(extract));

        Ok(())
    })
    .await
}

#[tokio::test]
async fn genres_carry_the_number_of_articles_assigned_to_them() -> anyhow::Result<()> {
    with_isolated_morning_schema(|pool| async move {
        setup_recap_tables(&pool).await?;
        setup_learning_tables(&pool).await?;
        let job_id = Uuid::new_v4();
        for (job, article, genre) in [
            (job_id, "a", "software_dev"),
            (job_id, "b", "software_dev"),
            (job_id, "c", "film_tv"),
            (Uuid::new_v4(), "d", "film_tv"),
        ] {
            sqlx::query(
                r"INSERT INTO recap_genre_learning_results
                  (job_id, article_id, coarse_candidates, refine_decision, tag_profile, timestamps)
                  VALUES ($1, $2, '[]', $3, '{}', '{}')",
            )
            .bind(job)
            .bind(article)
            .bind(serde_json::json!({ "final_genre": genre }))
            .execute(&pool)
            .await?;
        }
        for genre in ["education", "film_tv", "software_dev", "software_dev_002"] {
            sqlx::query(
                r"INSERT INTO recap_outputs
                  (job_id, genre, response_id, title_ja, summary_ja, bullets_ja, body_json)
                  VALUES ($1, $2, 'r', 't', 's', '[]', '{}')",
            )
            .bind(job_id)
            .bind(genre)
            .execute(&pool)
            .await?;
        }

        let counts: Vec<(String, i64)> = UnifiedDao::new(pool.clone())
            .get_genres_by_job(job_id)
            .await?
            .into_iter()
            .map(|g| (g.genre_name, g.article_count))
            .collect();

        assert_eq!(
            counts,
            [
                ("education".to_string(), 0),
                ("film_tv".to_string(), 1),
                ("software_dev".to_string(), 2),
                ("software_dev_002".to_string(), 2),
            ]
        );
        Ok(())
    })
    .await
}

#[tokio::test]
async fn morning_letter_save_retries_once_on_revision_conflict_and_surfaces_repeated_23505()
-> anyhow::Result<()> {
    with_isolated_morning_schema(|pool| async move {
        let dao = UnifiedDao::new(pool.clone());
        let target_date = chrono::NaiveDate::from_ymd_opt(2099, 11, 10).expect("valid date");
        let tz = "Asia/Tokyo";
        let ts1 = chrono::DateTime::parse_from_rfc3339("2026-11-10T06:00:00Z")?.with_timezone(&Utc);
        let ts2 = chrono::DateTime::parse_from_rfc3339("2026-11-10T06:30:00Z")?.with_timezone(&Utc);

        let rev1 = sample_morning_letter(Uuid::new_v4(), target_date, tz, "Rev 1", ts1);
        let rev1_id = dao.save_morning_letter(&rev1).await?;
        assert_eq!(rev1_id, rev1.id);

        // Simulate a concurrent writer that causes the first INSERT attempt for rev2
        // to collide on idx_morning_letters_target_date_tz_revision (SQLSTATE 23505)
        // by forcing generation_revision = 1 on the first sequence tick only.
        // Because sequence progression is non-transactional, the retry attempt sees
        // tick 2 and succeeds with the subquery's computed generation_revision = 2.
        pool.execute(
            r"
            CREATE SEQUENCE retry_inject_seq;
            CREATE FUNCTION force_single_revision_conflict() RETURNS trigger AS $$
            BEGIN
                IF nextval('retry_inject_seq') = 1 THEN
                    NEW.generation_revision := 1;
                END IF;
                RETURN NEW;
            END;
            $$ LANGUAGE plpgsql;
            CREATE TRIGGER trg_force_single_revision_conflict
                BEFORE INSERT ON morning_letters
                FOR EACH ROW EXECUTE FUNCTION force_single_revision_conflict();
            ",
        )
        .await?;

        let rev2 = sample_morning_letter(Uuid::new_v4(), target_date, tz, "Rev 2", ts2);
        let rev2_id = dao.save_morning_letter(&rev2).await?;
        assert_eq!(rev2_id, rev2.id);

        let persisted_rev2 = dao
            .get_morning_letter_by_id(rev2_id)
            .await?
            .expect("rev2 must be persisted after single retry");
        assert_eq!(
            persisted_rev2.generation_revision, 2,
            "single 23505 on revision index must succeed on retry with next revision"
        );

        // Saving a letter whose primary key id already exists hits 23505 on both the
        // initial attempt and the retry, and must surface as an error.
        let duplicate_id_err = dao
            .save_morning_letter(&rev1)
            .await
            .expect_err("repeated 23505 across initial attempt and retry must return Err");
        assert!(
            duplicate_id_err
                .to_string()
                .contains("failed to insert morning letter on retry"),
            "unexpected error message: {duplicate_id_err}"
        );

        Ok(())
    })
    .await
}
