use crate::error::{RecapError, Result};
use chrono::{DateTime, NaiveDate, Utc};
use serde_json::Value;
use sqlx::types::Json;
use sqlx::{PgPool, Row};
use uuid::Uuid;

use crate::store::models::{MorningLetter, MorningLetterSource};

pub(crate) struct RecapDao;

impl RecapDao {
    /// Morning Letter: Overnight Updatesのグループを保存する。
    pub async fn save_morning_article_groups(
        pool: &PgPool,
        groups: &[(Uuid, Uuid, bool)],
    ) -> Result<()> {
        if groups.is_empty() {
            return Ok(());
        }

        let mut tx = pool.begin().await.map_err(|e| {
            RecapError::Db(format!(
                "failed to begin transaction for morning groups: {e}"
            ))
        })?;

        for (group_id, article_id, is_primary) in groups {
            sqlx::query(
                r"
                INSERT INTO morning_article_groups (group_id, article_id, is_primary)
                VALUES ($1, $2, $3)
                ON CONFLICT (group_id, article_id) DO NOTHING
                ",
            )
            .bind(group_id)
            .bind(article_id)
            .bind(is_primary)
            .execute(&mut *tx)
            .await
            .map_err(|e| RecapError::Db(format!("failed to insert morning article group: {e}")))?;
        }

        tx.commit()
            .await
            .map_err(|e| RecapError::Db(format!("failed to commit morning groups: {e}")))?;

        Ok(())
    }

    /// Morning Letter: 指定された日時以降に作成された記事グループを取得する。
    pub async fn get_morning_article_groups(
        pool: &PgPool,
        since: DateTime<Utc>,
    ) -> Result<Vec<(Uuid, Uuid, bool, DateTime<Utc>)>> {
        let rows = sqlx::query(
            r"
            SELECT group_id, article_id, is_primary, created_at
            FROM morning_article_groups
            WHERE created_at > $1
            ORDER BY created_at ASC
            ",
        )
        .bind(since)
        .fetch_all(pool)
        .await
        .map_err(|e| RecapError::Db(format!("failed to fetch morning article groups: {e}")))?;

        let mut results = Vec::with_capacity(rows.len());
        for row in rows {
            results.push((
                row.try_get("group_id")?,
                row.try_get("article_id")?,
                row.try_get("is_primary")?,
                row.try_get("created_at")?,
            ));
        }

        Ok(results)
    }

    /// Append a new Morning Letter version row with the next `generation_revision`
    /// for `(target_date, edition_timezone)` and return its `id`.
    /// Retries once on a unique constraint violation from a concurrent writer.
    pub(crate) async fn save_morning_letter(pool: &PgPool, letter: &MorningLetter) -> Result<Uuid> {
        match Self::insert_morning_letter_once(pool, letter).await {
            Ok(id) => Ok(id),
            Err(err) if is_unique_violation(&err) => Self::insert_morning_letter_once(pool, letter)
                .await
                .map_err(|e| {
                    RecapError::Db(format!("failed to insert morning letter on retry: {e}"))
                }),
            Err(e) => Err(RecapError::Db(format!(
                "failed to insert morning letter: {e}"
            ))),
        }
    }

    async fn insert_morning_letter_once(
        pool: &PgPool,
        letter: &MorningLetter,
    ) -> std::result::Result<Uuid, sqlx::Error> {
        let row = sqlx::query(
            r"
            INSERT INTO morning_letters (
                id, target_date, edition_timezone, source_recap_job_id,
                is_degraded, schema_version, generation_revision,
                result_jsonb, model, generation_metadata_jsonb, created_at
            ) VALUES (
                $1,
                $2,
                $3,
                $4,
                $5,
                $6,
                (
                    SELECT COALESCE(MAX(generation_revision), 0) + 1
                    FROM morning_letters
                    WHERE target_date = $2 AND edition_timezone = $3
                ),
                $7,
                $8,
                $9,
                $10
            )
            RETURNING id
            ",
        )
        .bind(letter.id)
        .bind(letter.target_date)
        .bind(&letter.edition_timezone)
        .bind(letter.source_recap_job_id)
        .bind(letter.is_degraded)
        .bind(letter.schema_version)
        .bind(Json(&letter.result_jsonb))
        .bind(&letter.model)
        .bind(Json(&letter.generation_metadata_jsonb))
        .bind(letter.created_at)
        .fetch_one(pool)
        .await?;

        row.try_get::<Uuid, _>("id")
    }

    /// Persist provenance sources for a newly inserted Morning Letter version.
    pub(crate) async fn save_morning_letter_sources(
        pool: &PgPool,
        sources: &[MorningLetterSource],
    ) -> Result<()> {
        if sources.is_empty() {
            return Ok(());
        }

        let mut tx = pool.begin().await.map_err(|e| {
            RecapError::Db(format!(
                "failed to begin transaction for morning letter sources: {e}"
            ))
        })?;

        for source in sources {
            sqlx::query(
                r"
                INSERT INTO morning_letter_sources (
                    letter_id, section_key, article_id, source_type, position
                ) VALUES ($1, $2, $3, $4, $5)
                ",
            )
            .bind(source.letter_id)
            .bind(&source.section_key)
            .bind(source.article_id)
            .bind(&source.source_type)
            .bind(source.position)
            .execute(&mut *tx)
            .await
            .map_err(|e| RecapError::Db(format!("failed to insert morning letter source: {e}")))?;
        }

        tx.commit()
            .await
            .map_err(|e| RecapError::Db(format!("failed to commit morning letter sources: {e}")))?;

        Ok(())
    }

    /// Fetch a specific Morning Letter version row by its primary-key `id`.
    pub(crate) async fn get_morning_letter_by_id(
        pool: &PgPool,
        id: Uuid,
    ) -> Result<Option<MorningLetter>> {
        let row = sqlx::query(
            r"
            SELECT
                id, target_date, edition_timezone, source_recap_job_id,
                is_degraded, schema_version, generation_revision,
                result_jsonb, model, generation_metadata_jsonb, created_at
            FROM morning_letters
            WHERE id = $1
            ",
        )
        .bind(id)
        .fetch_optional(pool)
        .await
        .map_err(|e| RecapError::Db(format!("failed to fetch morning letter by id: {e}")))?;

        match row {
            Some(row) => Ok(Some(map_row_to_morning_letter(row)?)),
            None => Ok(None),
        }
    }

    /// Fetch the newest Morning Letter for the specified date. An edition the
    /// model wrote wins over the extracts that stand in when writing fails.
    pub(crate) async fn get_morning_letter_by_date(
        pool: &PgPool,
        date: NaiveDate,
    ) -> Result<Option<MorningLetter>> {
        let row = sqlx::query(
            r"
            SELECT
                id, target_date, edition_timezone, source_recap_job_id,
                is_degraded, schema_version, generation_revision,
                result_jsonb, model, generation_metadata_jsonb, created_at
            FROM morning_letters
            WHERE target_date = $1
            ORDER BY (model IS DISTINCT FROM 'extractive-fallback') DESC,
                     generation_revision DESC
            LIMIT 1
            ",
        )
        .bind(date)
        .fetch_optional(pool)
        .await
        .map_err(|e| RecapError::Db(format!("failed to fetch morning letter by date: {e}")))?;

        match row {
            Some(row) => Ok(Some(map_row_to_morning_letter(row)?)),
            None => Ok(None),
        }
    }

    /// Morning Letter のソース (provenance) を取得する。
    pub(crate) async fn get_morning_letter_sources(
        pool: &PgPool,
        letter_id: Uuid,
    ) -> Result<Vec<MorningLetterSource>> {
        let rows = sqlx::query(
            r"
            SELECT letter_id, section_key, article_id, source_type, position
            FROM morning_letter_sources
            WHERE letter_id = $1
            ORDER BY section_key, position
            ",
        )
        .bind(letter_id)
        .fetch_all(pool)
        .await
        .map_err(|e| RecapError::Db(format!("failed to fetch morning letter sources: {e}")))?;

        let mut sources = Vec::with_capacity(rows.len());
        for row in rows {
            sources.push(MorningLetterSource {
                letter_id: row.try_get("letter_id")?,
                section_key: row.try_get("section_key")?,
                article_id: row.try_get("article_id")?,
                source_type: row.try_get("source_type")?,
                position: row.try_get("position")?,
            });
        }
        Ok(sources)
    }

    /// Fetch the edition readers saw on the newest date before `before` in the
    /// same edition timezone, or `None` when none exists.
    pub(crate) async fn get_previous_morning_letter(
        pool: &PgPool,
        edition_timezone: &str,
        before: NaiveDate,
    ) -> Result<Option<MorningLetter>> {
        let row = sqlx::query(
            r"
            SELECT
                id, target_date, edition_timezone, source_recap_job_id,
                is_degraded, schema_version, generation_revision,
                result_jsonb, model, generation_metadata_jsonb, created_at
            FROM morning_letters
            WHERE edition_timezone = $1 AND target_date < $2
            ORDER BY target_date DESC,
                     (model IS DISTINCT FROM 'extractive-fallback') DESC,
                     generation_revision DESC
            LIMIT 1
            ",
        )
        .bind(edition_timezone)
        .bind(before)
        .fetch_optional(pool)
        .await
        .map_err(|e| RecapError::Db(format!("failed to fetch previous morning letter: {e}")))?;

        match row {
            Some(row) => Ok(Some(map_row_to_morning_letter(row)?)),
            None => Ok(None),
        }
    }

    /// Fetch the newest date's Morning Letter, preferring a written edition.
    pub(crate) async fn get_latest_morning_letter(pool: &PgPool) -> Result<Option<MorningLetter>> {
        let row = sqlx::query(
            r"
            SELECT
                id, target_date, edition_timezone, source_recap_job_id,
                is_degraded, schema_version, generation_revision,
                result_jsonb, model, generation_metadata_jsonb, created_at
            FROM morning_letters
            ORDER BY target_date DESC,
                     (model IS DISTINCT FROM 'extractive-fallback') DESC,
                     generation_revision DESC
            LIMIT 1
            ",
        )
        .fetch_optional(pool)
        .await
        .map_err(|e| RecapError::Db(format!("failed to fetch latest morning letter: {e}")))?;

        match row {
            Some(row) => Ok(Some(map_row_to_morning_letter(row)?)),
            None => Ok(None),
        }
    }
}

fn is_unique_violation(err: &sqlx::Error) -> bool {
    matches!(
        err,
        sqlx::Error::Database(db_err) if db_err.code().as_deref() == Some("23505")
    )
}

fn map_row_to_morning_letter(row: sqlx::postgres::PgRow) -> Result<MorningLetter> {
    let result_jsonb: Value = row.try_get::<Json<Value>, _>("result_jsonb").map(|j| j.0)?;
    let generation_metadata_jsonb: Value = row
        .try_get::<Json<Value>, _>("generation_metadata_jsonb")
        .map(|j| j.0)?;

    Ok(MorningLetter {
        id: row.try_get("id")?,
        target_date: row.try_get("target_date")?,
        edition_timezone: row.try_get("edition_timezone")?,
        source_recap_job_id: row.try_get("source_recap_job_id")?,
        is_degraded: row.try_get("is_degraded")?,
        schema_version: row.try_get("schema_version")?,
        generation_revision: row.try_get("generation_revision")?,
        result_jsonb,
        model: row.try_get("model")?,
        generation_metadata_jsonb,
        created_at: row.try_get("created_at")?,
    })
}
