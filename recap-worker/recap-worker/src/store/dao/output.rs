use crate::error::{RecapError, Result};
use chrono::{DateTime, Duration, Utc};
use serde_json::Value;
use sqlx::types::Json;
use sqlx::{PgPool, Row};
use std::collections::HashMap;
use uuid::Uuid;

use super::super::models::{
    ClusterEvidence, ClusterWithEvidence, GenreWithSummary, RecapJob, RecapSearchHit,
};

pub(crate) struct RecapDao;

impl RecapDao {
    /// 最終セクションを保存する。
    #[allow(dead_code)]
    pub async fn save_final_section(
        pool: &PgPool,
        section: &crate::store::models::RecapFinalSection,
    ) -> Result<i64> {
        let bullets_json = serde_json::to_value(&section.bullets_ja)
            .map_err(|e| RecapError::Db(format!("failed to serialize bullets: {e}")))?;

        let row = sqlx::query(
            r"
            INSERT INTO recap_final_sections
                (job_id, genre, title_ja, bullets_ja, model_name)
            VALUES ($1, $2, $3, $4, $5)
            ON CONFLICT (job_id, genre) DO UPDATE SET
                title_ja = EXCLUDED.title_ja,
                bullets_ja = EXCLUDED.bullets_ja,
                model_name = EXCLUDED.model_name,
                updated_at = NOW()
            RETURNING id
            ",
        )
        .bind(section.job_id)
        .bind(&section.genre)
        .bind(&section.title_ja)
        .bind(bullets_json)
        .bind(&section.model_name)
        .fetch_one(pool)
        .await
        .map_err(|e| RecapError::Db(format!("failed to insert final section: {e}")))?;

        Ok(row.get("id"))
    }

    /// 生成済みリキャップ出力を保存する。
    ///
    /// `executor` は `&PgPool` と `&mut Transaction<'_, Postgres>` の両方を
    /// 受け付ける (`sqlx::postgres::PgExecutor`) — `persist_genre_output` が
    /// これと `upsert_genre` を同一トランザクションで実行するため。
    #[allow(dead_code)]
    pub async fn upsert_recap_output<'e, E>(
        executor: E,
        output: &crate::store::models::RecapOutput,
    ) -> Result<()>
    where
        E: sqlx::postgres::PgExecutor<'e>,
    {
        let tags_json = serde_json::to_value(&output.tags).unwrap_or_default();
        sqlx::query(
            r"
            INSERT INTO recap_outputs
                (job_id, genre, response_id, title_ja, summary_ja, bullets_ja, body_json, tags)
            VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
            ON CONFLICT (job_id, genre) DO UPDATE SET
                response_id = EXCLUDED.response_id,
                title_ja = EXCLUDED.title_ja,
                summary_ja = EXCLUDED.summary_ja,
                bullets_ja = EXCLUDED.bullets_ja,
                body_json = EXCLUDED.body_json,
                tags = EXCLUDED.tags,
                updated_at = NOW()
            ",
        )
        .bind(output.job_id)
        .bind(&output.genre)
        .bind(&output.response_id)
        .bind(&output.title_ja)
        .bind(&output.summary_ja)
        .bind(Json(output.bullets_ja.clone()))
        .bind(Json(output.body_json.clone()))
        .bind(Json(tags_json))
        .execute(executor)
        .await
        .map_err(|e| RecapError::Db(format!("failed to upsert recap_outputs record: {e}")))?;

        Ok(())
    }

    /// 指定されたjob_idとgenreのrecap_outputからbody_jsonを取得する。
    pub(crate) async fn get_recap_output_body_json(
        pool: &PgPool,
        job_id: Uuid,
        genre: &str,
    ) -> Result<Option<Value>> {
        let row = sqlx::query(
            r"
            SELECT body_json FROM recap_outputs
            WHERE job_id = $1 AND genre = $2
            ",
        )
        .bind(job_id)
        .bind(genre)
        .fetch_optional(pool)
        .await
        .map_err(|e| RecapError::Db(format!("failed to fetch recap output body_json: {e}")))?;

        if let Some(row) = row {
            let body_json: Json<Value> = row.try_get("body_json")?;
            Ok(Some(body_json.0))
        } else {
            Ok(None)
        }
    }

    /// Get the latest completed recap job for a given window
    pub(crate) async fn get_latest_completed_job(
        pool: &PgPool,
        window_days: i32,
    ) -> Result<Option<RecapJob>> {
        let row = sqlx::query(
            r"
            SELECT ro.job_id, MAX(ro.created_at) AS created_at
            FROM recap_outputs ro
            JOIN recap_jobs rj ON ro.job_id = rj.job_id
            WHERE rj.window_days = $1 AND rj.status = 'completed'
            GROUP BY ro.job_id
            ORDER BY MAX(ro.created_at) DESC
            LIMIT 1
            ",
        )
        .bind(window_days)
        .fetch_optional(pool)
        .await
        .map_err(|e| RecapError::Db(format!("failed to fetch latest completed job: {e}")))?;

        match row {
            Some(row) => {
                let job_id: Uuid = row.try_get("job_id")?;
                let created_at: DateTime<Utc> = row.try_get("created_at")?;

                let window_duration = Duration::days(i64::from(window_days));
                let window_end = created_at;
                let window_start = window_end - window_duration;

                let total_articles = match sqlx::query(
                    r"
                    SELECT COUNT(*) AS article_count
                    FROM recap_job_articles
                    WHERE job_id = $1
                    ",
                )
                .bind(job_id)
                .fetch_one(pool)
                .await
                {
                    Ok(article_row) => match article_row.try_get::<i64, _>("article_count") {
                        Ok(article_count) => i32::try_from(article_count).unwrap_or(i32::MAX),
                        Err(get_err) => {
                            tracing::warn!(
                                "Failed to read article count for job {}: {}. Falling back to 0.",
                                job_id,
                                get_err
                            );
                            0
                        }
                    },
                    Err(err) => {
                        tracing::warn!(
                            "Failed to count recap job articles for job {}: {}. Falling back to 0.",
                            job_id,
                            err
                        );
                        0
                    }
                };

                Ok(Some(RecapJob {
                    job_id,
                    started_at: created_at,
                    window_start,
                    window_end,
                    total_articles: Some(total_articles),
                }))
            }
            None => Ok(None),
        }
    }

    pub(crate) async fn get_job_completed_at(
        pool: &PgPool,
        job_id: Uuid,
    ) -> Result<Option<chrono::DateTime<chrono::Utc>>> {
        let row = sqlx::query(
            r"
            SELECT MAX(created_at) AS completed_at
            FROM recap_outputs
            WHERE job_id = $1
            ",
        )
        .bind(job_id)
        .fetch_one(pool)
        .await?;

        Ok(row.try_get("completed_at")?)
    }

    /// Get all genres for a job with their summaries.
    ///
    /// Selects the structured `title_ja` / `bullets_ja` columns alongside
    /// the legacy `summary_ja` so Morning Letter can ground on real bullets
    /// instead of trying to JSON-parse editorial prose.
    pub(crate) async fn get_genres_by_job(
        pool: &PgPool,
        job_id: Uuid,
    ) -> Result<Vec<GenreWithSummary>> {
        let rows = sqlx::query(
            r"
            WITH assigned AS (
                SELECT refine_decision->>'final_genre' AS genre, COUNT(*) AS article_count
                FROM recap_genre_learning_results
                WHERE job_id = $1
                GROUP BY 1
            )
            SELECT ro.genre AS genre_name, ro.summary_ja, ro.title_ja, ro.bullets_ja,
                   COALESCE(a.article_count, 0) AS article_count
            FROM recap_outputs ro
            LEFT JOIN assigned a
                ON a.genre = regexp_replace(ro.genre, '_[0-9]{3}$', '')
            WHERE ro.job_id = $1
            ORDER BY ro.genre
            ",
        )
        .bind(job_id)
        .fetch_all(pool)
        .await
        .map_err(|e| RecapError::Db(format!("failed to fetch genres by job: {e}")))?;

        let mut genres = Vec::new();
        for row in rows {
            genres.push(GenreWithSummary {
                genre_name: row.try_get("genre_name")?,
                summary_ja: row.try_get("summary_ja").ok(),
                title_ja: row.try_get("title_ja").ok(),
                bullets_ja: row.try_get("bullets_ja").ok(),
                article_count: row.try_get("article_count")?,
            });
        }

        Ok(genres)
    }

    /// Load all clusters grouped by genre in a single query.
    pub(crate) async fn get_clusters_by_job(
        pool: &PgPool,
        job_id: Uuid,
    ) -> Result<HashMap<String, Vec<ClusterWithEvidence>>> {
        let rows = sqlx::query(
            r"
            WITH latest_runs AS (
                SELECT id, genre
                FROM (
                    SELECT id,
                           genre,
                           ROW_NUMBER() OVER (PARTITION BY genre ORDER BY started_at DESC) AS rn
                    FROM recap_subworker_runs
                    WHERE job_id = $1 AND status = 'succeeded'
                ) ranked
                WHERE rn = 1
            )
            SELECT
                lr.genre,
                c.id AS cluster_row_id,
                c.cluster_id,
                c.top_terms,
                ce.article_id AS evidence_article_id,
                ce.title AS evidence_title,
                ce.source_url AS evidence_source_url,
                ce.published_at AS evidence_published_at,
                ce.lang AS evidence_lang,
                ce.rank AS evidence_rank,
                ra.title AS article_title,
                ra.source_url AS article_source_url,
                ra.published_at AS article_published_at,
                ra.lang_hint AS article_lang_hint
            FROM latest_runs lr
            JOIN recap_subworker_clusters c ON c.run_id = lr.id
            LEFT JOIN recap_cluster_evidence ce ON ce.cluster_row_id = c.id
            LEFT JOIN recap_job_articles ra
                ON ra.job_id = $1 AND ra.article_id = ce.article_id
            ORDER BY lr.genre, c.cluster_id, ce.rank NULLS LAST
            ",
        )
        .bind(job_id)
        .fetch_all(pool)
        .await
        .map_err(|e| RecapError::Db(format!("failed to fetch cluster bundle: {e}")))?;

        let mut clusters_by_row = process_cluster_rows(rows)?;

        let missing: Vec<i64> = clusters_by_row
            .iter()
            .filter(|(_, entry)| entry.1.evidence.is_empty())
            .map(|(cluster_row_id, _)| *cluster_row_id)
            .collect();

        if !missing.is_empty() {
            let fallback = fetch_evidence_from_sentences(pool, job_id, &missing).await?;

            for (cluster_row_id, evidence) in fallback {
                if let Some(entry) = clusters_by_row.get_mut(&cluster_row_id) {
                    entry.1.evidence = evidence;
                }
            }
        }

        let mut genre_map: HashMap<String, Vec<ClusterWithEvidence>> = HashMap::new();
        for (_, (genre, cluster)) in clusters_by_row {
            genre_map.entry(genre).or_default().push(cluster);
        }

        for clusters in genre_map.values_mut() {
            clusters.sort_by_key(|c| c.cluster_id);
        }

        Ok(genre_map)
    }

    /// Search across all completed recap jobs for genres whose clusters contain the given term in top_terms.
    pub(crate) async fn search_recaps_by_term(
        pool: &PgPool,
        term: &str,
        limit: i32,
    ) -> Result<Vec<RecapSearchHit>> {
        const MAX_SEARCH_SCAN_ROWS: i64 = 1000;
        let pattern = escape_ilike_pattern(term);
        let clamped_limit = i64::from(limit).clamp(1, MAX_SEARCH_SCAN_ROWS);
        let rows = sqlx::query(
            r#"
            SELECT sub.job_id, sub.kicked_at, sub.window_days,
                   sub.genre, sub.summary_ja, sub.output_tags, sub.top_terms
            FROM (
                SELECT DISTINCT ON (rj.job_id, ro.genre)
                    rj.job_id,
                    rj.kicked_at,
                    rj.window_days,
                    ro.genre,
                    ro.summary_ja,
                    ro.tags AS output_tags,
                    c.top_terms
                FROM recap_jobs rj
                JOIN recap_outputs ro ON rj.job_id = ro.job_id
                JOIN recap_subworker_runs sr
                    ON rj.job_id = sr.job_id AND ro.genre = sr.genre AND sr.status = 'succeeded'
                JOIN recap_subworker_clusters c ON c.run_id = sr.id
                WHERE rj.status = 'completed'
                  AND EXISTS (
                    SELECT 1 FROM jsonb_array_elements_text(c.top_terms) AS t
                    WHERE t ILIKE $1 ESCAPE '\'
                  )
                ORDER BY rj.job_id, ro.genre, rj.kicked_at DESC
            ) sub
            ORDER BY sub.kicked_at DESC, sub.job_id ASC, sub.genre COLLATE "C" ASC
            LIMIT $2
            "#,
        )
        .bind(&pattern)
        .bind(MAX_SEARCH_SCAN_ROWS)
        .fetch_all(pool)
        .await
        .map_err(|e| RecapError::Db(format!("failed to search recaps by term: {e}")))?;

        let mut hits = Vec::new();
        for row in rows {
            let top_terms_json: Json<Value> = row.try_get("top_terms")?;
            let top_terms: Vec<String> =
                serde_json::from_value(top_terms_json.0).unwrap_or_default();
            let tags: Vec<String> = row
                .try_get::<Option<Json<Value>>, _>("output_tags")
                .ok()
                .flatten()
                .and_then(|j| serde_json::from_value(j.0).ok())
                .unwrap_or_default();
            hits.push(RecapSearchHit {
                job_id: row.try_get("job_id")?,
                executed_at: row.try_get("kicked_at")?,
                window_days: row.try_get::<Option<i32>, _>("window_days")?.unwrap_or(7),
                genre: row.try_get("genre")?,
                summary_ja: row.try_get("summary_ja").ok(),
                top_terms,
                tags,
            });
        }

        // Sort by date descending with deterministic tie-break and apply limit
        hits.sort_by(|a, b| {
            b.executed_at
                .cmp(&a.executed_at)
                .then_with(|| a.job_id.cmp(&b.job_id))
                .then_with(|| a.genre.cmp(&b.genre))
        });
        hits.truncate(usize::try_from(clamped_limit).unwrap_or(0));

        Ok(hits)
    }

    /// Fetch all completed recap genres for Meilisearch indexing.
    /// Optionally filter by `since` timestamp for incremental indexing.
    pub(crate) async fn fetch_indexable_genres(
        pool: &PgPool,
        since: Option<DateTime<Utc>>,
        limit: i32,
    ) -> Result<Vec<RecapSearchHit>> {
        let limit = limit.clamp(1, 1000);
        let rows = if let Some(since_ts) = since {
            sqlx::query(
                r#"
                SELECT sub.job_id, sub.kicked_at, sub.window_days,
                       sub.genre, sub.summary_ja, sub.output_tags, sub.top_terms
                FROM (
                    SELECT DISTINCT ON (rj.job_id, ro.genre)
                        rj.job_id,
                        rj.kicked_at,
                        rj.window_days,
                        ro.genre,
                        ro.summary_ja,
                        ro.tags AS output_tags,
                        c.top_terms
                    FROM recap_jobs rj
                    JOIN recap_outputs ro ON rj.job_id = ro.job_id
                    JOIN recap_subworker_runs sr
                        ON rj.job_id = sr.job_id AND ro.genre = sr.genre AND sr.status = 'succeeded'
                    JOIN recap_subworker_clusters c ON c.run_id = sr.id
                    WHERE rj.status = 'completed'
                      AND rj.kicked_at >= $1
                    ORDER BY rj.job_id, ro.genre, rj.kicked_at DESC
                ) sub
                ORDER BY sub.kicked_at ASC, sub.job_id ASC, sub.genre COLLATE "C" ASC
                LIMIT $2
                "#,
            )
            .bind(since_ts)
            .bind(limit)
            .fetch_all(pool)
            .await
            .map_err(|e| {
                RecapError::Db(format!(
                    "failed to fetch indexable genres (incremental): {e}"
                ))
            })?
        } else {
            sqlx::query(
                r#"
                SELECT sub.job_id, sub.kicked_at, sub.window_days,
                       sub.genre, sub.summary_ja, sub.output_tags, sub.top_terms
                FROM (
                    SELECT DISTINCT ON (rj.job_id, ro.genre)
                        rj.job_id,
                        rj.kicked_at,
                        rj.window_days,
                        ro.genre,
                        ro.summary_ja,
                        ro.tags AS output_tags,
                        c.top_terms
                    FROM recap_jobs rj
                    JOIN recap_outputs ro ON rj.job_id = ro.job_id
                    JOIN recap_subworker_runs sr
                        ON rj.job_id = sr.job_id AND ro.genre = sr.genre AND sr.status = 'succeeded'
                    JOIN recap_subworker_clusters c ON c.run_id = sr.id
                    WHERE rj.status = 'completed'
                    ORDER BY rj.job_id, ro.genre, rj.kicked_at DESC
                ) sub
                ORDER BY sub.kicked_at ASC, sub.job_id ASC, sub.genre COLLATE "C" ASC
                LIMIT $1
                "#,
            )
            .bind(limit)
            .fetch_all(pool)
            .await
            .map_err(|e| {
                RecapError::Db(format!("failed to fetch indexable genres (backfill): {e}"))
            })?
        };

        let mut hits = Vec::new();
        for row in rows {
            let top_terms_json: Json<Value> = row.try_get("top_terms")?;
            let top_terms: Vec<String> =
                serde_json::from_value(top_terms_json.0).unwrap_or_default();
            let tags: Vec<String> = row
                .try_get::<Option<Json<Value>>, _>("output_tags")
                .ok()
                .flatten()
                .and_then(|j| serde_json::from_value(j.0).ok())
                .unwrap_or_default();
            hits.push(RecapSearchHit {
                job_id: row.try_get("job_id")?,
                executed_at: row.try_get("kicked_at")?,
                window_days: row.try_get::<Option<i32>, _>("window_days")?.unwrap_or(7),
                genre: row.try_get("genre")?,
                summary_ja: row.try_get("summary_ja").ok(),
                top_terms,
                tags,
            });
        }

        sort_indexable_hits(&mut hits);
        Ok(hits)
    }

    /// `recap_subworker_sentences.id` を `(article_id -> Vec<id>)` に集約して返す。
    /// citation reconciliation 用。run の cluster に属する全文の DB id を 1 query で取得。
    pub(crate) async fn get_sentence_ids_by_run(
        pool: &PgPool,
        run_id: i64,
    ) -> Result<HashMap<String, Vec<i64>>> {
        let rows = sqlx::query(
            r"
            SELECT s.id, s.source_article_id
            FROM recap_subworker_sentences s
            JOIN recap_subworker_clusters c ON c.id = s.cluster_row_id
            WHERE c.run_id = $1
            ORDER BY s.id
            ",
        )
        .bind(run_id)
        .fetch_all(pool)
        .await
        .map_err(|e| {
            RecapError::Db(format!(
                "failed to fetch recap_subworker_sentences for run: {e}"
            ))
        })?;

        let mut grouped: HashMap<String, Vec<i64>> = HashMap::new();
        for row in rows {
            let id: i64 = row.try_get("id")?;
            let article_id: String = row.try_get("source_article_id")?;
            grouped.entry(article_id).or_default().push(id);
        }
        Ok(grouped)
    }
}

fn process_cluster_rows(
    rows: Vec<sqlx::postgres::PgRow>,
) -> Result<HashMap<i64, (String, ClusterWithEvidence)>> {
    let mut clusters_by_row: HashMap<i64, (String, ClusterWithEvidence)> = HashMap::new();

    for row in rows {
        let genre: String = row.try_get("genre")?;
        let cluster_row_id: i64 = row.try_get("cluster_row_id")?;
        let cluster_id: i32 = row.try_get("cluster_id")?;
        let top_terms_json: Json<Value> = row.try_get("top_terms")?;
        let top_terms: Option<Vec<String>> = serde_json::from_value(top_terms_json.0).ok();

        let entry = clusters_by_row.entry(cluster_row_id).or_insert_with(|| {
            (
                genre.clone(),
                ClusterWithEvidence {
                    cluster_id,
                    top_terms: top_terms.clone(),
                    evidence: Vec::new(),
                },
            )
        });

        if let Some(article_id) = row.try_get::<Option<String>, _>("evidence_article_id")? {
            let title = row
                .try_get::<Option<String>, _>("evidence_title")?
                .or_else(|| {
                    row.try_get::<Option<String>, _>("article_title")
                        .ok()
                        .flatten()
                })
                .unwrap_or_default();
            let source_url = row
                .try_get::<Option<String>, _>("evidence_source_url")?
                .or_else(|| {
                    row.try_get::<Option<String>, _>("article_source_url")
                        .ok()
                        .flatten()
                })
                .unwrap_or_default();
            let published_at = row
                .try_get::<Option<DateTime<Utc>>, _>("evidence_published_at")?
                .or_else(|| {
                    row.try_get::<Option<DateTime<Utc>>, _>("article_published_at")
                        .ok()
                        .flatten()
                })
                .unwrap_or_else(|| Utc::now());
            let lang = row
                .try_get::<Option<String>, _>("evidence_lang")?
                .or_else(|| {
                    row.try_get::<Option<String>, _>("article_lang_hint")
                        .ok()
                        .flatten()
                });

            entry.1.evidence.push(ClusterEvidence {
                article_id,
                title,
                source_url,
                published_at,
                lang,
            });
        }
    }

    Ok(clusters_by_row)
}

async fn fetch_evidence_from_sentences(
    pool: &PgPool,
    job_id: Uuid,
    cluster_row_ids: &[i64],
) -> Result<HashMap<i64, Vec<ClusterEvidence>>> {
    if cluster_row_ids.is_empty() {
        return Ok(HashMap::new());
    }

    let rows = sqlx::query(
        r"
        WITH ranked AS (
            SELECT
                s.cluster_row_id,
                s.source_article_id,
                MAX(ra.title) AS title,
                MAX(ra.source_url) AS source_url,
                MAX(ra.published_at) AS published_at,
                MAX(ra.lang_hint) AS lang_hint,
                ROW_NUMBER() OVER (
                    PARTITION BY s.cluster_row_id
                    ORDER BY MAX(ra.published_at) DESC NULLS LAST, s.source_article_id
                ) AS rn
            FROM recap_subworker_sentences s
            LEFT JOIN recap_job_articles ra
                ON ra.job_id = $1 AND ra.article_id = s.source_article_id
            WHERE s.cluster_row_id = ANY($2)
            GROUP BY s.cluster_row_id, s.source_article_id
        )
        SELECT *
        FROM ranked
        WHERE rn <= 10
        ORDER BY cluster_row_id, rn
        ",
    )
    .bind(job_id)
    .bind(cluster_row_ids)
    .fetch_all(pool)
    .await
    .map_err(|e| RecapError::Db(format!("failed to fetch fallback evidence: {e}")))?;

    let mut grouped: HashMap<i64, Vec<ClusterEvidence>> = HashMap::new();
    for row in rows {
        let cluster_row_id: i64 = row.try_get("cluster_row_id")?;
        let title = row
            .try_get::<Option<String>, _>("title")
            .unwrap_or(None)
            .unwrap_or_default();
        let source_url = row
            .try_get::<Option<String>, _>("source_url")
            .unwrap_or(None)
            .unwrap_or_default();
        let published_at = row
            .try_get::<Option<DateTime<Utc>>, _>("published_at")
            .unwrap_or(None)
            .unwrap_or_else(|| Utc::now());
        let lang = row
            .try_get::<Option<String>, _>("lang_hint")
            .unwrap_or(None);

        grouped
            .entry(cluster_row_id)
            .or_default()
            .push(ClusterEvidence {
                article_id: row.try_get::<String, _>("source_article_id")?,
                title,
                source_url,
                published_at,
                lang,
            });
    }

    Ok(grouped)
}

pub(crate) fn sort_indexable_hits(hits: &mut [RecapSearchHit]) {
    hits.sort_by(|a, b| {
        a.executed_at
            .cmp(&b.executed_at)
            .then_with(|| a.job_id.cmp(&b.job_id))
            .then_with(|| a.genre.cmp(&b.genre))
    });
}

/// Escape SQL `ILIKE` metacharacters (`\`, `%`, `_`) and wrap in `%...%`.
pub(crate) fn escape_ilike_pattern(term: &str) -> String {
    let mut escaped = String::with_capacity(term.len() + 2);
    escaped.push('%');
    for ch in term.chars() {
        match ch {
            '\\' | '%' | '_' => {
                escaped.push('\\');
                escaped.push(ch);
            }
            _ => escaped.push(ch),
        }
    }
    escaped.push('%');
    escaped
}

#[cfg(test)]
mod tests {
    use super::{RecapDao, escape_ilike_pattern, sort_indexable_hits};
    use crate::store::models::RecapSearchHit;
    use chrono::{DateTime, Utc};
    use sqlx::postgres::PgPoolOptions;
    use std::sync::{Arc, Mutex};
    use tokio::io::{AsyncReadExt, AsyncWriteExt};
    use tokio::net::TcpListener;
    use uuid::Uuid;

    #[test]
    fn escape_ilike_pattern_wraps_plain_term() {
        assert_eq!(escape_ilike_pattern("rust"), "%rust%");
    }

    #[test]
    fn escape_ilike_pattern_escapes_wildcards_and_backslash() {
        assert_eq!(
            escape_ilike_pattern(r"100%_match\test"),
            r"%100\%\_match\\test%"
        );
    }

    fn write_pg_msg(buf: &mut Vec<u8>, tag: u8, body: &[u8]) {
        buf.push(tag);
        let len = u32::try_from(body.len() + 4).expect("msg len fits u32");
        buf.extend_from_slice(&len.to_be_bytes());
        buf.extend_from_slice(body);
    }

    fn write_param_status(buf: &mut Vec<u8>, key: &[u8], val: &[u8]) {
        let mut body = Vec::with_capacity(key.len() + val.len() + 2);
        body.extend_from_slice(key);
        body.push(0);
        body.extend_from_slice(val);
        body.push(0);
        write_pg_msg(buf, b'S', &body);
    }

    fn write_row_description(buf: &mut Vec<u8>, cols: &[(&[u8], u32, i16)]) {
        let mut body = Vec::new();
        body.extend_from_slice(&i16::try_from(cols.len()).unwrap().to_be_bytes());
        for (name, oid, typlen) in cols {
            body.extend_from_slice(name);
            body.push(0);
            body.extend_from_slice(&0_i32.to_be_bytes()); // table oid
            body.extend_from_slice(&0_i16.to_be_bytes()); // column attr
            body.extend_from_slice(&oid.to_be_bytes()); // type oid
            body.extend_from_slice(&typlen.to_be_bytes()); // type size
            body.extend_from_slice(&(-1_i32).to_be_bytes()); // type modifier
            body.extend_from_slice(&1_i16.to_be_bytes()); // binary format
        }
        write_pg_msg(buf, b'T', &body);
    }

    #[tokio::test]
    #[allow(clippy::too_many_lines)]
    async fn get_latest_completed_job_returns_none_without_fallback_when_no_7day_job_matches() {
        let listener = TcpListener::bind("127.0.0.1:0").await.expect("bind");
        let addr = listener.local_addr().expect("local_addr");
        let parsed_queries: Arc<Mutex<Vec<String>>> = Arc::new(Mutex::new(Vec::new()));
        let queries_for_server = Arc::clone(&parsed_queries);
        let fallback_job_id = Uuid::new_v4();

        let server = tokio::spawn(async move {
            let (mut sock, _) = listener.accept().await.expect("accept");

            // Startup or SSLRequest
            let mut len_buf = [0_u8; 4];
            sock.read_exact(&mut len_buf)
                .await
                .expect("read startup len");
            let first_len = u32::from_be_bytes(len_buf) as usize;
            let mut startup_body = vec![0_u8; first_len - 4];
            sock.read_exact(&mut startup_body)
                .await
                .expect("read startup body");
            if startup_body.len() == 4
                && u32::from_be_bytes(startup_body[..4].try_into().unwrap()) == 80_877_103
            {
                sock.write_all(b"N").await.expect("reject ssl");
                sock.read_exact(&mut len_buf)
                    .await
                    .expect("read startup len");
                let real_len = u32::from_be_bytes(len_buf) as usize;
                let mut real_body = vec![0_u8; real_len - 4];
                sock.read_exact(&mut real_body)
                    .await
                    .expect("read real startup");
            }

            let mut out = Vec::new();
            write_pg_msg(&mut out, b'R', &0_i32.to_be_bytes());
            write_param_status(&mut out, b"server_version", b"16.0");
            write_param_status(&mut out, b"client_encoding", b"UTF8");
            write_param_status(&mut out, b"DateStyle", b"ISO, MDY");
            write_param_status(&mut out, b"TimeZone", b"UTC");
            write_param_status(&mut out, b"integer_datetimes", b"on");
            write_pg_msg(&mut out, b'K', &[0, 0, 0, 1, 0, 0, 0, 2]);
            write_pg_msg(&mut out, b'Z', b"I");
            sock.write_all(&out).await.expect("write auth");

            let mut last_sql = String::new();
            let mut execute_count = 0_usize;

            loop {
                let mut tag_buf = [0_u8; 1];
                if sock.read_exact(&mut tag_buf).await.is_err() {
                    break;
                }
                let tag = tag_buf[0];
                sock.read_exact(&mut len_buf).await.expect("read msg len");
                let msg_len = u32::from_be_bytes(len_buf) as usize;
                let mut body = vec![0_u8; msg_len - 4];
                sock.read_exact(&mut body).await.expect("read msg body");

                let mut reply = Vec::new();
                match tag {
                    b'Q' => {
                        write_pg_msg(&mut reply, b'C', b"SET\0");
                        write_pg_msg(&mut reply, b'Z', b"I");
                    }
                    b'P' => {
                        let stmt_end = body.iter().position(|&b| b == 0).unwrap_or(0);
                        let rest = &body[stmt_end + 1..];
                        let sql_end = rest.iter().position(|&b| b == 0).unwrap_or(rest.len());
                        last_sql = String::from_utf8_lossy(&rest[..sql_end]).into_owned();
                        if last_sql.contains("FROM recap_outputs") {
                            queries_for_server
                                .lock()
                                .expect("mutex")
                                .push(last_sql.clone());
                        }
                        write_pg_msg(&mut reply, b'1', &[]);
                    }
                    b'D' => {
                        if body.first() == Some(&b'S') {
                            if last_sql.contains("$1") {
                                let mut pdesc = Vec::new();
                                pdesc.extend_from_slice(&1_i16.to_be_bytes());
                                pdesc.extend_from_slice(&23_u32.to_be_bytes()); // INT4
                                write_pg_msg(&mut reply, b't', &pdesc);
                            } else {
                                write_pg_msg(&mut reply, b't', &0_i16.to_be_bytes());
                            }
                        }
                        if last_sql.contains("COUNT(*)") {
                            write_row_description(&mut reply, &[(b"article_count", 20, 8)]);
                        } else {
                            write_row_description(
                                &mut reply,
                                &[(b"job_id", 2950, 16), (b"created_at", 1184, 8)],
                            );
                        }
                    }
                    b'B' => {
                        write_pg_msg(&mut reply, b'2', &[]);
                    }
                    b'E' => {
                        execute_count += 1;
                        if execute_count == 1 {
                            // First query (window_days = $1): 0 rows
                            write_pg_msg(&mut reply, b'C', b"SELECT 0\0");
                        } else if last_sql.contains("COUNT(*)") {
                            let mut row = Vec::new();
                            row.extend_from_slice(&1_i16.to_be_bytes());
                            row.extend_from_slice(&8_i32.to_be_bytes());
                            row.extend_from_slice(&0_i64.to_be_bytes());
                            write_pg_msg(&mut reply, b'D', &row);
                            write_pg_msg(&mut reply, b'C', b"SELECT 1\0");
                        } else {
                            // Any second query on recap_outputs (legacy fallback): return a row
                            let mut row = Vec::new();
                            row.extend_from_slice(&2_i16.to_be_bytes());
                            row.extend_from_slice(&16_i32.to_be_bytes());
                            row.extend_from_slice(fallback_job_id.as_bytes());
                            row.extend_from_slice(&8_i32.to_be_bytes());
                            row.extend_from_slice(&0_i64.to_be_bytes());
                            write_pg_msg(&mut reply, b'D', &row);
                            write_pg_msg(&mut reply, b'C', b"SELECT 1\0");
                        }
                    }
                    b'C' => {
                        write_pg_msg(&mut reply, b'3', &[]);
                    }
                    b'S' => {
                        write_pg_msg(&mut reply, b'Z', b"I");
                    }
                    b'X' => break,
                    _ => {}
                }
                if !reply.is_empty() && sock.write_all(&reply).await.is_err() {
                    break;
                }
            }
        });

        let dsn = format!("postgres://recap:recap@{addr}/recap?sslmode=disable");
        let pool = PgPoolOptions::new()
            .max_connections(1)
            .connect(&dsn)
            .await
            .expect("connect mock pg");

        let result = RecapDao::get_latest_completed_job(&pool, 7)
            .await
            .expect("get_latest_completed_job succeeds");

        pool.close().await;
        server.await.expect("mock pg server task");

        let queries = parsed_queries.lock().expect("mutex").clone();
        assert!(
            result.is_none(),
            "get_latest_completed_job(7) must return None when no completed 7-day job exists, got {result:?}"
        );
        assert_eq!(
            queries.len(),
            1,
            "get_latest_completed_job(7) must execute only the window-filtered query without a fallback"
        );
    }

    #[tokio::test]
    async fn get_latest_completed_job_returns_none_when_only_3day_completed_and_7day_failed_exist()
    -> anyhow::Result<()> {
        let Ok(database_url) = std::env::var("DATABASE_URL") else {
            return Ok(());
        };
        let pool = PgPoolOptions::new()
            .max_connections(1)
            .connect(&database_url)
            .await?;

        let completed_3day_job = Uuid::new_v4();
        let failed_7day_job = Uuid::new_v4();

        sqlx::query(
            r"
            INSERT INTO recap_jobs (job_id, status, window_days, kicked_at, updated_at)
            VALUES
                ($1, 'completed', 3, NOW(), NOW()),
                ($2, 'failed', 7, NOW(), NOW())
            ",
        )
        .bind(completed_3day_job)
        .bind(failed_7day_job)
        .execute(&pool)
        .await?;

        for job_id in [completed_3day_job, failed_7day_job] {
            sqlx::query(
                r"
                INSERT INTO recap_outputs (
                    job_id, genre, response_id, title_ja, summary_ja, bullets_ja, body_json, created_at
                )
                VALUES ($1, 'ai', 'resp-1', 't', 's', '[]'::jsonb, '{}'::jsonb, NOW())
                ",
            )
            .bind(job_id)
            .execute(&pool)
            .await?;
        }

        let found = RecapDao::get_latest_completed_job(&pool, 7).await;

        for job_id in [completed_3day_job, failed_7day_job] {
            sqlx::query("DELETE FROM recap_outputs WHERE job_id = $1")
                .bind(job_id)
                .execute(&pool)
                .await
                .expect("cleanup recap_outputs");
            sqlx::query("DELETE FROM recap_jobs WHERE job_id = $1")
                .bind(job_id)
                .execute(&pool)
                .await
                .expect("cleanup recap_jobs");
        }

        let found = found?;
        assert!(
            found.is_none(),
            "must return None for window 7 when only a completed 3-day job and a failed 7-day job exist, got {found:?}"
        );

        Ok(())
    }

    #[test]
    fn sort_indexable_hits_orders_ascending_with_deterministic_tie_break() {
        let older = DateTime::parse_from_rfc3339("2026-04-01T00:00:00Z")
            .unwrap()
            .with_timezone(&Utc);
        let newer = DateTime::parse_from_rfc3339("2026-04-02T00:00:00Z")
            .unwrap()
            .with_timezone(&Utc);
        let job_a = Uuid::from_u128(1);
        let job_b = Uuid::from_u128(2);
        let job_c = Uuid::from_u128(3);

        let make_hit = |job_id: Uuid, executed_at: DateTime<Utc>, genre: &str| RecapSearchHit {
            job_id,
            executed_at,
            window_days: 7,
            genre: genre.to_string(),
            summary_ja: None,
            top_terms: vec![],
            tags: vec![],
        };

        let mut hits = vec![
            make_hit(job_c, newer, "science"),
            make_hit(job_b, older, "world"),
            make_hit(job_a, older, "tech"),
            make_hit(job_a, older, "ai_policy"),
            make_hit(job_a, older, "ai-policy"),
            make_hit(job_a, older, "ai"),
        ];

        sort_indexable_hits(&mut hits);

        let ordered: Vec<(DateTime<Utc>, Uuid, &str)> = hits
            .iter()
            .map(|h| (h.executed_at, h.job_id, h.genre.as_str()))
            .collect();
        assert_eq!(
            ordered,
            vec![
                (older, job_a, "ai"),
                (older, job_a, "ai-policy"),
                (older, job_a, "ai_policy"),
                (older, job_a, "tech"),
                (older, job_b, "world"),
                (newer, job_c, "science"),
            ]
        );
        assert_eq!(hits.last().unwrap().executed_at, newer);
    }

    #[test]
    fn search_and_indexable_queries_enforce_deterministic_tie_break_and_c_collation() {
        let prod_src = include_str!("output.rs")
            .split("#[cfg(test)]")
            .next()
            .expect("production source before #[cfg(test)]");
        let normalized = prod_src.split_whitespace().collect::<Vec<_>>().join(" ");

        assert!(
            normalized.contains(
                r#"ORDER BY sub.kicked_at DESC, sub.job_id ASC, sub.genre COLLATE "C" ASC LIMIT $2"#
            ),
            "search_recaps_by_term SQL must order by (kicked_at DESC, job_id ASC, genre COLLATE \"C\" ASC)"
        );
        assert!(
            normalized.contains(
                r#"ORDER BY sub.kicked_at ASC, sub.job_id ASC, sub.genre COLLATE "C" ASC LIMIT $2"#
            ),
            "fetch_indexable_genres incremental SQL must order by (kicked_at ASC, job_id ASC, genre COLLATE \"C\" ASC)"
        );
        assert!(
            normalized.contains(
                r#"ORDER BY sub.kicked_at ASC, sub.job_id ASC, sub.genre COLLATE "C" ASC LIMIT $1"#
            ),
            "fetch_indexable_genres backfill SQL must order by (kicked_at ASC, job_id ASC, genre COLLATE \"C\" ASC)"
        );
        assert!(
            !normalized.contains("sort_by_key(|b| std::cmp::Reverse(b.executed_at))"),
            "search_recaps_by_term must not re-sort by executed_at without a tie-break"
        );
    }

    const RECAP_SUBWORKER_MIGRATION_SQL: &str = include_str!(
        "../../../../../recap-migration-atlas/migrations/20240101000000_create_recap_subworker_tables.sql"
    );
    const RECAP_JOB_MIGRATION_SQL: &str = include_str!(
        "../../../../../recap-migration-atlas/migrations/20240101000100_create_recap_job_tables.sql"
    );
    const RECAP_OUTPUTS_MIGRATION_SQL: &str = include_str!(
        "../../../../../recap-migration-atlas/migrations/20240101000300_enhance_recap_schema.sql"
    );

    async fn with_isolated_output_schema<F, Fut>(f: F) -> anyhow::Result<()>
    where
        F: FnOnce(sqlx::PgPool) -> Fut,
        Fut: std::future::Future<Output = anyhow::Result<()>>,
    {
        use futures::FutureExt;
        use sqlx::Executor;

        let Ok(database_url) = std::env::var("DATABASE_URL") else {
            return Ok(());
        };
        let admin_pool = PgPoolOptions::new()
            .max_connections(1)
            .connect(&database_url)
            .await?;

        let schema = format!("output_test_{}", Uuid::new_v4().simple());
        admin_pool
            .execute(sqlx::AssertSqlSafe(format!("CREATE SCHEMA {schema}")))
            .await?;

        let search_path_sql = format!("SET search_path TO {schema}, public");
        let outcome = std::panic::AssertUnwindSafe(async {
            let pool = PgPoolOptions::new()
                .max_connections(1)
                .after_connect(move |conn, _meta| {
                    let sql = search_path_sql.clone();
                    Box::pin(async move {
                        conn.execute(sqlx::AssertSqlSafe(sql)).await?;
                        Ok(())
                    })
                })
                .connect(&database_url)
                .await?;

            pool.execute(RECAP_SUBWORKER_MIGRATION_SQL).await?;
            pool.execute(RECAP_JOB_MIGRATION_SQL).await?;
            pool.execute(RECAP_OUTPUTS_MIGRATION_SQL).await?;

            let res = f(pool.clone()).await;
            pool.close().await;
            res
        })
        .catch_unwind()
        .await;

        let cleanup_res = admin_pool
            .execute(sqlx::AssertSqlSafe(format!(
                "DROP SCHEMA IF EXISTS {schema} CASCADE"
            )))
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

    #[tokio::test]
    async fn get_job_completed_at_returns_max_for_requested_job_and_none_when_absent()
    -> anyhow::Result<()> {
        with_isolated_output_schema(|pool| async move {
            let job_a = Uuid::new_v4();
            let job_b = Uuid::new_v4();
            let job_empty = Uuid::new_v4();

            for job_id in [job_a, job_b, job_empty] {
                sqlx::query("INSERT INTO recap_jobs (job_id, kicked_at) VALUES ($1, NOW())")
                    .bind(job_id)
                    .execute(&pool)
                    .await?;
            }

            let a_t1 = DateTime::parse_from_rfc3339("2026-01-26T01:00:00Z")?.with_timezone(&Utc);
            let a_max = DateTime::parse_from_rfc3339("2026-01-26T01:25:00Z")?.with_timezone(&Utc);
            let a_t2 = DateTime::parse_from_rfc3339("2026-01-26T01:10:00Z")?.with_timezone(&Utc);
            let b_t1 = DateTime::parse_from_rfc3339("2026-01-26T03:00:00Z")?.with_timezone(&Utc);
            let b_max = DateTime::parse_from_rfc3339("2026-01-26T04:45:00Z")?.with_timezone(&Utc);

            for (job_id, genre, created_at) in [
                (job_a, "ai", a_t1),
                (job_a, "space", a_max),
                (job_a, "tech", a_t2),
                (job_b, "ai", b_t1),
                (job_b, "world", b_max),
            ] {
                sqlx::query(
                    r"
                    INSERT INTO recap_outputs (
                        job_id, genre, response_id, title_ja, summary_ja, bullets_ja, body_json, created_at
                    )
                    VALUES ($1, $2, 'resp', 't', 's', '[]'::jsonb, '{}'::jsonb, $3)
                    ",
                )
                .bind(job_id)
                .bind(genre)
                .bind(created_at)
                .execute(&pool)
                .await?;
            }

            assert_eq!(
                RecapDao::get_job_completed_at(&pool, job_a).await?,
                Some(a_max)
            );
            assert_eq!(
                RecapDao::get_job_completed_at(&pool, job_b).await?,
                Some(b_max)
            );
            assert_eq!(RecapDao::get_job_completed_at(&pool, job_empty).await?, None);
            Ok(())
        })
        .await
    }

    /// A completed job with one split genre (`tech`: an outdated run, then a run
    /// with two clusters) and one genre too small to cluster (`travel`).
    async fn insert_completed_recap(pool: &sqlx::PgPool) -> anyhow::Result<Uuid> {
        use sqlx::Executor;

        for migration in [
            include_str!(
                "../../../../../recap-migration-atlas/migrations/20251212000000_add_job_state_tracking.sql"
            ),
            include_str!(
                "../../../../../recap-migration-atlas/migrations/20260203000000_add_window_days_to_recap_jobs.sql"
            ),
            include_str!(
                "../../../../../recap-migration-atlas/migrations/20260311000000_add_tags_to_recap_outputs.sql"
            ),
        ] {
            pool.execute(migration).await?;
        }

        let job_id = Uuid::new_v4();
        sqlx::query(
            r"INSERT INTO recap_jobs (job_id, kicked_at, status, window_days)
              VALUES ($1, '2026-12-01T00:00:00Z', 'completed', 3)",
        )
        .bind(job_id)
        .execute(pool)
        .await?;
        for genre in ["tech", "travel"] {
            sqlx::query(
                r"INSERT INTO recap_outputs
                  (job_id, genre, response_id, title_ja, summary_ja, bullets_ja, body_json)
                  VALUES ($1, $2, 'r', 't', 's', '[]', '{}')",
            )
            .bind(job_id)
            .bind(genre)
            .execute(pool)
            .await?;
        }
        for (genre, started_at, clusters) in [
            (
                "tech",
                "2026-12-01T00:10:00Z",
                vec![serde_json::json!(["outdated"])],
            ),
            (
                "tech",
                "2026-12-01T00:20:00Z",
                vec![
                    serde_json::json!(["compiler", "linker"]),
                    serde_json::json!(["battery", "compiler", "charger"]),
                ],
            ),
            ("travel", "2026-12-01T00:20:00Z", vec![]),
        ] {
            let run_id: i64 = sqlx::query_scalar(
                r"INSERT INTO recap_subworker_runs
                  (job_id, genre, status, started_at, request_payload)
                  VALUES ($1, $2, 'succeeded', $3::timestamptz, '{}') RETURNING id",
            )
            .bind(job_id)
            .bind(genre)
            .bind(DateTime::parse_from_rfc3339(started_at)?)
            .fetch_one(pool)
            .await?;
            for (cluster_id, top_terms) in (0i32..).zip(clusters) {
                sqlx::query(
                    r"INSERT INTO recap_subworker_clusters (run_id, cluster_id, size, top_terms, stats)
                      VALUES ($1, $2, 3, $3, '{}')",
                )
                .bind(run_id)
                .bind(cluster_id)
                .bind(top_terms)
                .execute(pool)
                .await?;
            }
        }
        Ok(job_id)
    }

    #[tokio::test]
    async fn indexable_genres_carry_the_terms_of_every_cluster() -> anyhow::Result<()> {
        with_isolated_output_schema(|pool| async move {
            insert_completed_recap(&pool).await?;
            let since = DateTime::parse_from_rfc3339("2026-12-01T00:00:00Z")?.with_timezone(&Utc);

            for since in [None, Some(since)] {
                let indexed: Vec<(String, Vec<String>)> =
                    RecapDao::fetch_indexable_genres(&pool, since, 100)
                        .await?
                        .into_iter()
                        .map(|hit| (hit.genre, hit.top_terms))
                        .collect();
                assert_eq!(
                    indexed,
                    [
                        (
                            "tech".to_string(),
                            ["compiler", "battery", "linker", "charger"]
                                .map(String::from)
                                .to_vec()
                        ),
                        ("travel".to_string(), vec![]),
                    ]
                );
            }

            let later = since + chrono::Duration::seconds(1);
            let newer = RecapDao::fetch_indexable_genres(&pool, Some(later), 100).await?;
            assert!(newer.is_empty());
            Ok(())
        })
        .await
    }

    #[tokio::test]
    async fn term_search_returns_the_terms_of_every_cluster() -> anyhow::Result<()> {
        with_isolated_output_schema(|pool| async move {
            insert_completed_recap(&pool).await?;

            let hits = RecapDao::search_recaps_by_term(&pool, "charg", 10).await?;
            assert_eq!(hits.len(), 1);
            assert_eq!(hits[0].genre, "tech");
            assert_eq!(
                hits[0].top_terms,
                ["compiler", "battery", "linker", "charger"]
            );

            let none = RecapDao::search_recaps_by_term(&pool, "harbor", 10).await?;
            assert!(none.is_empty());
            Ok(())
        })
        .await
    }
}
