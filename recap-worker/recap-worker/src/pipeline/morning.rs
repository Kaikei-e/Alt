use crate::clients::NewsCreatorClient;
use crate::clients::SubworkerClient;
use crate::clients::alt_backend::{AltBackendClient, AltBackendConfig};
use crate::clients::mtls::{self, MtlsPaths};
use crate::clients::news_creator::models::{
    MorningLetterGenerateRequest, MorningLetterGroupInput, MorningLetterRecapInput,
    RepresentativeSentence,
};
use crate::config::Config;
use crate::pipeline::dedup::{DedupStage, HashDedupStage};
use crate::pipeline::fetch::{AltBackendFetchStage, FetchStage};
use crate::pipeline::preprocess::{PreprocessStage, TextPreprocessStage};
use crate::scheduler::JobContext;
use crate::store::dao::{JobStatus, RecapDao};
use crate::store::models::{GenreWithSummary, MorningLetter, MorningLetterSource};
use crate::util::retry::RetryConfig;
use anyhow::{Context, Result};
use std::sync::Arc;
use uuid::Uuid;

struct RecapContext {
    summaries: Option<Vec<MorningLetterRecapInput>>,
    source_job_id: Option<Uuid>,
    is_degraded: bool,
    degradation_reason: Option<&'static str>,
    window_days: Option<u32>,
}

impl RecapContext {
    fn degraded(reason: &'static str) -> Self {
        Self {
            summaries: None,
            source_job_id: None,
            is_degraded: true,
            degradation_reason: Some(reason),
            window_days: None,
        }
    }
}

pub(crate) type SaveClock = Arc<dyn Fn() -> chrono::DateTime<chrono::Utc> + Send + Sync>;

pub struct MorningPipeline {
    config: Arc<Config>,
    fetch: Arc<dyn FetchStage>,
    preprocess: Arc<dyn PreprocessStage>,
    dedup: Arc<dyn DedupStage>,
    recap_dao: Arc<dyn RecapDao>,
    news_creator_client: Arc<NewsCreatorClient>,
    save_clock: SaveClock,
}

impl MorningPipeline {
    /// # Errors
    /// Returns `Err` when mTLS is enforced but misconfigured, or when the
    /// alt-backend client cannot be constructed — never panics, so a bad
    /// env cannot abort the process under the release `panic = "abort"`
    /// profile.
    ///
    /// `subworker_client` is the same mTLS-aware client `ComponentRegistry::build`
    /// already constructed for the main pipeline; reusing it (instead of
    /// building a second, independent plaintext one) is what keeps
    /// `extract_content` calls under `MTLS_ENFORCE=true` consistent with the
    /// orchestrator pipeline.
    pub(crate) fn new(
        config: Arc<Config>,
        recap_dao: Arc<dyn RecapDao>,
        news_creator_client: Arc<NewsCreatorClient>,
        subworker_client: Arc<SubworkerClient>,
    ) -> Result<Self> {
        let mtls_paths = MtlsPaths::from_env().context("mTLS env configuration (fail-closed)")?;
        let alt_backend_url = if mtls_paths.is_some() {
            std::env::var("ALT_BACKEND_MTLS_URL")
                .unwrap_or_else(|_| config.alt_backend_base_url().to_string())
        } else {
            config.alt_backend_base_url().to_string()
        };
        let alt_backend_config = AltBackendConfig {
            base_url: alt_backend_url,
            connect_timeout: config.alt_backend_connect_timeout(),
            total_timeout: config.alt_backend_total_timeout(),
        };
        let alt_backend_client = Arc::new(
            if let Some(paths) = mtls_paths.as_ref() {
                let client = mtls::build_mtls_client(
                    paths,
                    alt_backend_config.connect_timeout,
                    alt_backend_config.total_timeout,
                )
                .context("failed to build alt-backend mTLS client (fail-closed)")?;
                AltBackendClient::new_with_client(alt_backend_config, client)
            } else {
                AltBackendClient::new(alt_backend_config)
            }
            .context("failed to create alt-backend client")?,
        );

        let retry_config = RetryConfig {
            max_attempts: config.http_max_retries(),
            base_delay_ms: config.http_backoff_base_ms(),
            max_delay_ms: config.http_backoff_cap_ms(),
        };

        let cpu_count = num_cpus::get();
        let max_concurrent = (cpu_count * 3) / 2;

        // Morning Update uses a 1-day window (window_days is now taken from JobContext).
        // Tag fetches are served by alt-backend BatchGetTagsByArticleIDs per
        // ADR-000241 / ADR-000397.
        let fetch = Arc::new(AltBackendFetchStage::new(
            alt_backend_client,
            Arc::clone(&recap_dao),
            retry_config,
        ));

        let preprocess = Arc::new(TextPreprocessStage::new(
            max_concurrent.max(2),
            Arc::clone(&recap_dao),
            Arc::clone(&subworker_client),
        ));

        let dedup = Arc::new(HashDedupStage::with_defaults());

        Ok(Self {
            config,
            fetch,
            preprocess,
            dedup,
            recap_dao,
            news_creator_client,
            save_clock: Arc::new(chrono::Utc::now),
        })
    }

    async fn fetch_and_dedup(
        &self,
        job: &JobContext,
    ) -> Result<crate::pipeline::dedup::DeduplicatedCorpus> {
        let fetched = self.fetch.fetch(job).await?;
        // `fetch` just created the `recap_jobs` row (schema default
        // `status='pending'`). Advance it so the dashboard shows the tick in
        // flight; `Scheduler::run_morning_update` seals it to
        // `morning_completed` / `failed` once `execute_update` returns.
        if let Err(e) = self
            .recap_dao
            .update_job_status_with_history(
                job.job_id,
                JobStatus::Running,
                Some("morning_fetch"),
                None,
            )
            .await
        {
            tracing::warn!(job_id = %job.job_id, error = %e, "failed to mark morning update job running");
        }
        let preprocessed = self.preprocess.preprocess(job, fetched).await?;
        self.dedup.deduplicate(job, preprocessed).await
    }

    async fn persist_overnight_groups(
        &self,
        job_id: Uuid,
        groups: &[(Uuid, Uuid, bool)],
    ) -> Result<()> {
        if !groups.is_empty() {
            self.recap_dao.save_morning_article_groups(groups).await?;
            tracing::info!(job_id = %job_id, groups_count = groups.len(), "persisted morning article groups");
        }
        Ok(())
    }

    pub(crate) async fn execute_update(
        &self,
        job: &JobContext,
        now: chrono::DateTime<chrono::Utc>,
    ) -> Result<(Uuid, chrono::DateTime<chrono::Utc>)> {
        tracing::info!(job_id = %job.job_id, "starting morning update pipeline");

        let deduplicated = self.fetch_and_dedup(job).await?;
        let (groups, overnight_groups) = build_overnight_groups(&deduplicated.articles);

        self.persist_overnight_groups(job.job_id, &groups).await?;

        let recap_ctx = self.load_recap_context(job, now).await;

        let target_date = edition_target_date(now);
        let edition_timezone = "Asia/Tokyo".to_string();
        let request = build_morning_letter_request(
            &target_date,
            &edition_timezone,
            recap_ctx.summaries,
            overnight_groups,
        );

        let ml_response = self
            .news_creator_client
            .generate_morning_letter(&request)
            .await?;
        let final_is_degraded = recap_ctx.is_degraded || ml_response.metadata.is_degraded;

        let (letter_id, created_at) = self
            .persist_morning_letter(
                &target_date,
                &edition_timezone,
                recap_ctx.source_job_id,
                recap_ctx.window_days,
                final_is_degraded,
                recap_ctx.degradation_reason,
                &ml_response,
                &groups,
            )
            .await?;

        tracing::info!(
            job_id = %job.job_id, letter_id = %letter_id,
            is_degraded = final_is_degraded,
            "morning letter generated and saved"
        );
        Ok((letter_id, created_at))
    }

    async fn load_recap_context(
        &self,
        job: &JobContext,
        now: chrono::DateTime<chrono::Utc>,
    ) -> RecapContext {
        // Morning Letter now grounds on the **3-day** recap window
        // (previously 7). The 3-day window is produced by the 3days
        // recap job and reflects fresher editorial signals.
        let freshness_budget = self.config.surface_freshness().three_day_recap_budget();
        let recap_result = self.recap_dao.get_latest_completed_job(3).await;
        match recap_result {
            Ok(Some(recap_job)) => {
                self.load_recap_context_for_job(job, &recap_job, now, freshness_budget)
                    .await
            }
            Ok(None) => {
                tracing::info!(job_id = %job.job_id, "no completed recap found, morning letter will be degraded");
                RecapContext::degraded("recap_unavailable")
            }
            Err(e) => {
                tracing::warn!(job_id = %job.job_id, error = %e, "failed to query recap jobs, degraded mode");
                RecapContext::degraded("recap_unavailable")
            }
        }
    }

    async fn load_recap_context_for_job(
        &self,
        job: &JobContext,
        recap_job: &crate::store::models::RecapJob,
        now: chrono::DateTime<chrono::Utc>,
        freshness_budget: chrono::Duration,
    ) -> RecapContext {
        let window_days = {
            let duration = recap_job.window_end - recap_job.window_start;
            #[allow(clippy::cast_possible_truncation, clippy::cast_sign_loss)]
            {
                duration.num_days().max(1) as u32
            }
        };
        let is_stale_input = now > recap_job.window_end + freshness_budget;
        match self.recap_dao.get_genres_by_job(recap_job.job_id).await {
            Ok(genres) => {
                let inputs = build_recap_inputs(&genres, window_days);
                tracing::info!(
                    job_id = %job.job_id, recap_job_id = %recap_job.job_id,
                    genre_count = genres.len(), is_stale_input, "loaded recap summaries for morning letter"
                );
                if inputs.is_empty() {
                    RecapContext {
                        summaries: None,
                        source_job_id: Some(recap_job.job_id),
                        is_degraded: true,
                        degradation_reason: Some("recap_unavailable"),
                        window_days: Some(window_days),
                    }
                } else if is_stale_input {
                    RecapContext {
                        summaries: Some(inputs),
                        source_job_id: Some(recap_job.job_id),
                        is_degraded: true,
                        degradation_reason: Some("stale_recap_input"),
                        window_days: Some(window_days),
                    }
                } else {
                    RecapContext {
                        summaries: Some(inputs),
                        source_job_id: Some(recap_job.job_id),
                        is_degraded: false,
                        degradation_reason: None,
                        window_days: Some(window_days),
                    }
                }
            }
            Err(e) => {
                tracing::warn!(job_id = %job.job_id, error = %e, "failed to load recap genres, degraded mode");
                RecapContext {
                    summaries: None,
                    source_job_id: Some(recap_job.job_id),
                    is_degraded: true,
                    degradation_reason: Some("recap_unavailable"),
                    window_days: Some(window_days),
                }
            }
        }
    }

    #[allow(clippy::too_many_arguments)]
    async fn persist_morning_letter(
        &self,
        target_date: &str,
        edition_timezone: &str,
        source_recap_job_id: Option<Uuid>,
        recap_window_days: Option<u32>,
        is_degraded: bool,
        recap_degradation_reason: Option<&str>,
        ml_response: &crate::clients::news_creator::models::MorningLetterGenerateResponse,
        groups: &[(Uuid, Uuid, bool)],
    ) -> Result<(Uuid, chrono::DateTime<chrono::Utc>)> {
        use chrono::SubsecRound;

        let letter_id = Uuid::new_v4();

        let previous = self
            .load_previous_letter_ref(edition_timezone, target_date)
            .await;

        let created_at = (self.save_clock)().trunc_subsecs(6);
        let letter = build_morning_letter_from_response(
            letter_id,
            target_date,
            edition_timezone,
            source_recap_job_id,
            recap_window_days,
            is_degraded,
            recap_degradation_reason,
            ml_response,
            groups,
            previous,
            created_at,
        );
        let persisted_letter_id = self.recap_dao.save_morning_letter(&letter).await?;

        // morning_letter_sources typically has a uniqueness constraint on
        // (letter_id, section_key, article_id). The same article_id can
        // appear in `groups` multiple times when it is listed as a
        // duplicate of several primaries, so de-dup before insert.
        let mut seen_article_ids = std::collections::HashSet::new();
        let mut sources = Vec::new();
        for (_, article_id, _) in groups.iter() {
            if !seen_article_ids.insert(*article_id) {
                continue;
            }
            #[allow(clippy::cast_possible_truncation, clippy::cast_possible_wrap)]
            sources.push(MorningLetterSource {
                letter_id: persisted_letter_id,
                section_key: "overnight".to_string(),
                article_id: *article_id,
                source_type: "overnight_group".to_string(),
                position: sources.len() as i32,
            });
        }
        if !sources.is_empty() {
            self.recap_dao.save_morning_letter_sources(&sources).await?;
        }
        Ok((persisted_letter_id, created_at))
    }
}

fn build_overnight_groups(
    articles: &[crate::pipeline::dedup::DeduplicatedArticle],
) -> (Vec<(Uuid, Uuid, bool)>, Vec<MorningLetterGroupInput>) {
    // Build groups and collect article metadata for Morning Letter generation
    let mut groups = Vec::new();
    let mut overnight_groups = Vec::new();

    for article in articles {
        let group_id = Uuid::new_v4();

        if let Ok(article_id) = Uuid::parse_str(&article.id) {
            groups.push((group_id, article_id, true));
            let repr = RepresentativeSentence {
                text: article.title.clone().unwrap_or_default(),
                published_at: article.published_at.map(|dt| dt.to_rfc3339()),
                source_url: article.source_url.clone(),
                article_id: Some(article.id.clone()),
                is_centroid: true,
            };
            overnight_groups.push(MorningLetterGroupInput {
                group_id,
                articles: vec![repr],
            });
            for dup_id_str in &article.duplicates {
                if let Ok(dup_id) = Uuid::parse_str(dup_id_str) {
                    groups.push((group_id, dup_id, false));
                }
            }
        } else {
            tracing::warn!(article_id = %article.id, "skipping non-uuid article id");
        }
    }

    (groups, cap_overnight_groups_for_prompt(overnight_groups))
}

fn build_morning_letter_request(
    target_date: &str,
    edition_timezone: &str,
    summaries: Option<Vec<MorningLetterRecapInput>>,
    overnight_groups: Vec<MorningLetterGroupInput>,
) -> MorningLetterGenerateRequest {
    // Cap recap context to fit the LLM prompt budget — once the
    // grounding flow ships every genre's full prose, the prompt
    // overflows the 8k context window and the LLM degenerates into
    // a malformed JSON repetition that the Pydantic validator rejects.
    let capped_recap_summaries = summaries
        .map(cap_recap_inputs_for_prompt)
        .filter(|s| !s.is_empty());

    MorningLetterGenerateRequest {
        target_date: target_date.to_string(),
        edition_timezone: edition_timezone.to_string(),
        recap_summaries: capped_recap_summaries,
        overnight_groups,
    }
}

fn build_recap_inputs(
    genres: &[GenreWithSummary],
    window_days: u32,
) -> Vec<MorningLetterRecapInput> {
    // news-creator requires each recap to have at least
    // one bullet (Pydantic `min_length=1`). Drop empties
    // so 422 validation errors never reach the LLM path.
    let mut by_weight: Vec<_> = genres.iter().collect();
    by_weight.sort_by_key(|g| std::cmp::Reverse(g.article_count));
    by_weight
        .into_iter()
        .filter_map(|g| {
            let (title, bullets) = extract_title_and_bullets_from_genre(g);
            if bullets.is_empty() {
                tracing::debug!(
                    genre = %g.genre_name,
                    "dropping recap summary with no bullets"
                );
                return None;
            }
            Some(MorningLetterRecapInput {
                genre: g.genre_name.clone(),
                title,
                bullets,
                window_days,
            })
        })
        .collect()
}

/// Sentinel revision value used on the in-memory `MorningLetter` before persistence;
/// the database assigns the authoritative `generation_revision` on `INSERT`.
const DB_ASSIGNED_GENERATION_REVISION: i32 = 0;

#[allow(clippy::too_many_arguments)]
fn build_morning_letter_from_response(
    letter_id: Uuid,
    target_date: &str,
    edition_timezone: &str,
    source_recap_job_id: Option<Uuid>,
    recap_window_days: Option<u32>,
    is_degraded: bool,
    recap_degradation_reason: Option<&str>,
    ml_response: &crate::clients::news_creator::models::MorningLetterGenerateResponse,
    groups: &[(Uuid, Uuid, bool)],
    previous: Option<serde_json::Value>,
    created_at: chrono::DateTime<chrono::Utc>,
) -> MorningLetter {
    let content = &ml_response.content;

    // Event-sourced editorial enrichment: through-line, previous-letter
    // link, and per-bullet why_reasons — produced deterministically from
    // the signals we already have (recap summaries + overnight groups).
    let unique_groups: std::collections::HashSet<Uuid> =
        groups.iter().map(|(gid, _, _)| *gid).collect();
    let overnight_count = unique_groups.len();

    // Deterministic editorial through-line: prefer concrete section
    // labels the LLM chose, fall back to dominant genres, then to a
    // count sentence. The degraded flag is surfaced visually by the
    // UI badge, so we no longer prefix the prose with "Partial".
    let labels = editorial_labels_for(&content.sections, 2);
    let genres = dominant_genres_for(&content.sections, 2);
    let through_line = build_through_line(&labels, &genres, overnight_count);

    let sections_json = content
        .sections
        .iter()
        .map(|s| {
            let whys: Vec<serde_json::Value> = s
                .bullets
                .iter()
                .map(|_| {
                    let code = if s.genre.as_deref().is_some_and(|g| !g.is_empty()) {
                        "in_weekly_recap"
                    } else if s.key == "top3" || s.key == "what_changed" {
                        "pulse_need_to_know"
                    } else {
                        "new_unread"
                    };
                    serde_json::json!({ "code": code })
                })
                .collect();
            serde_json::json!({
                "key": s.key,
                "title": s.title,
                "bullets": s.bullets,
                "genre": s.genre,
                "narrative": s.narrative,
                "why_reasons": whys,
            })
        })
        .collect::<Vec<_>>();

    let generated_at = created_at.to_rfc3339();

    let result_jsonb = serde_json::json!({
        "lead": content.lead,
        "sections": sections_json,
        "generated_at": generated_at,
        "source_recap_window_days": recap_window_days,
        "through_line": through_line,
        "previous_letter_ref": previous,
    });
    let degradation_reason = recap_degradation_reason.map(str::to_string).or_else(|| {
        if ml_response.metadata.is_degraded {
            ml_response.metadata.degradation_reason.clone()
        } else {
            None
        }
    });
    let generation_metadata_jsonb = serde_json::json!({
        "model": ml_response.metadata.model,
        "is_degraded": is_degraded,
        "degradation_reason": degradation_reason,
        "processing_time_ms": ml_response.metadata.processing_time_ms,
    });
    let target_date_parsed = chrono::NaiveDate::parse_from_str(target_date, "%Y-%m-%d")
        .unwrap_or_else(|_| created_at.date_naive());

    MorningLetter {
        id: letter_id,
        target_date: target_date_parsed,
        edition_timezone: edition_timezone.to_string(),
        source_recap_job_id,
        is_degraded,
        schema_version: content.schema_version,
        generation_revision: DB_ASSIGNED_GENERATION_REVISION,
        result_jsonb,
        model: Some(ml_response.metadata.model.clone()),
        generation_metadata_jsonb,
        created_at,
    }
}

impl MorningPipeline {
    /// Locate the previous Morning Letter in the same edition timezone and
    /// extract its through_line (or a placeholder) for the Since-yesterday band.
    async fn load_previous_letter_ref(
        &self,
        edition_timezone: &str,
        target_date: &str,
    ) -> Option<serde_json::Value> {
        let Ok(date) = chrono::NaiveDate::parse_from_str(target_date, "%Y-%m-%d") else {
            return None;
        };
        match self
            .recap_dao
            .get_previous_morning_letter(edition_timezone, date)
            .await
        {
            Ok(Some(prev)) => {
                let through_line = prev
                    .result_jsonb
                    .get("through_line")
                    .and_then(serde_json::Value::as_str)
                    .unwrap_or("Yesterday's edition")
                    .to_string();
                Some(serde_json::json!({
                    "id": prev.id.to_string(),
                    "target_date": prev.target_date.to_string(),
                    "through_line": through_line,
                }))
            }
            _ => None,
        }
    }
}

/// Build a deterministic one-sentence editorial through-line from the
/// deterministic signals we already have. Pure / idempotent so the line
/// is reproducible on reproject. The `is_degraded` flag is surfaced by
/// the UI badge separately — no need to prefix the prose with "Partial".
///
/// Precedence:
/// 1. Two or more labels → "X and Y led overnight — N new threads surfaced."
/// 2. One label → "X dominated overnight — N new threads surfaced."
/// 3. No labels but dominant genres → "Tech and data topics dominated
///    overnight — N new threads."
/// 4. No labels, no genres, overnight_count > 0 →
///    "Overnight brought N new threads across your feeds."
/// 5. Nothing at all → "A quiet day across your feeds …"
///
/// Without new threads, 1-3 say what leads this edition instead of the night.
fn build_through_line(
    section_labels: &[&str],
    dominant_genres: &[&str],
    overnight_count: usize,
) -> String {
    if section_labels.is_empty() && dominant_genres.is_empty() && overnight_count == 0 {
        return "A quiet day across your feeds — nothing new surfaced overnight.".to_string();
    }

    let (lead, dominate, thread_tail) = match overnight_count {
        0 => ("lead this edition", "leads this edition", String::new()),
        1 => (
            "led overnight",
            "dominated overnight",
            " — 1 new thread surfaced".to_string(),
        ),
        n => (
            "led overnight",
            "dominated overnight",
            format!(" — {n} new threads surfaced"),
        ),
    };

    if section_labels.len() >= 2 {
        let a = section_labels[0];
        let b = section_labels[1];
        return format!("{a} and {b} {lead}{thread_tail}.");
    }

    if let Some(only) = section_labels.first() {
        return format!("{only} {dominate}{thread_tail}.");
    }

    if !dominant_genres.is_empty() {
        let several = dominant_genres.len() >= 2;
        let topics = if several {
            format!("{} and {} topics", dominant_genres[0], dominant_genres[1])
        } else {
            format!("{} coverage", dominant_genres[0])
        };
        let verb = if several && overnight_count == 0 {
            lead
        } else {
            dominate
        };
        return format!("{topics} {verb}{thread_tail}.");
    }

    match overnight_count {
        0 => "A quiet day across your feeds — nothing new surfaced overnight.".to_string(),
        1 => "Overnight brought 1 new thread across your feeds.".to_string(),
        n => format!("Overnight brought {n} new threads across your feeds."),
    }
}

/// Pick up to `max` display labels from the Morning Letter sections,
/// skipping the fixed sections and generic titles that add no editorial value.
fn editorial_labels_for(
    sections: &[crate::clients::news_creator::models::MorningLetterResponseSection],
    max: usize,
) -> Vec<&str> {
    const FIXED_SECTIONS: [&str; 2] = ["top3", "what_changed"];
    const GENERIC: [&str; 7] = [
        "need to know",
        "today's headlines",
        "top stories",
        "top 3 stories",
        "what changed",
        "overview",
        "summary",
    ];
    let mut picked = Vec::with_capacity(max);
    for s in sections {
        let t = s.title.trim();
        if t.is_empty() || FIXED_SECTIONS.contains(&s.key.as_str()) {
            continue;
        }
        if GENERIC.iter().any(|g| g.eq_ignore_ascii_case(t)) {
            continue;
        }
        picked.push(t);
        if picked.len() >= max {
            break;
        }
    }
    picked
}

/// Collect unique dominant genres from sections, up to `max` in source order.
fn dominant_genres_for(
    sections: &[crate::clients::news_creator::models::MorningLetterResponseSection],
    max: usize,
) -> Vec<&str> {
    let mut seen = std::collections::HashSet::new();
    let mut out = Vec::with_capacity(max);
    for s in sections {
        if let Some(g) = s.genre.as_deref() {
            let g = g.trim();
            if g.is_empty() || !seen.insert(g) {
                continue;
            }
            out.push(g);
            if out.len() >= max {
                break;
            }
        }
    }
    out
}

/// Maximum number of recap genres included in the Morning Letter prompt.
/// Calibrated against gemma4-e4b-12k's 8k context window: 8 genres × 2
/// bullets × 200 chars ≈ 4 KiB of recap content, leaving headroom for the
/// overnight section, the static template, and `num_predict=1200` output
/// tokens.
const MAX_RECAP_GENRES_FOR_PROMPT: usize = 8;

/// Maximum bullets retained per genre when building the prompt.
const MAX_BULLETS_PER_GENRE_FOR_PROMPT: usize = 2;

/// Maximum unicode characters per bullet when building the prompt. Real
/// `recap_outputs.bullets_ja` entries are full prose paragraphs (~700 chars);
/// truncating to roughly two sentences is enough for the LLM to ground on
/// without forcing the prompt past the context limit.
const MAX_BULLET_CHARS_FOR_PROMPT: usize = 200;

/// Maximum overnight groups passed to the prompt. The dedup pipeline can
/// emit 250+ groups in a busy night; the LLM only needs a representative
/// slice to produce top3/by_genre sections.
const MAX_OVERNIGHT_GROUPS_FOR_PROMPT: usize = 40;

fn truncate_to_chars(s: &str, limit: usize) -> String {
    if s.chars().count() <= limit {
        s.to_string()
    } else {
        s.chars().take(limit).collect()
    }
}

/// Cap a recap-input vector so the rendered Morning Letter prompt fits
/// inside the LLM context window. Drops genres whose bullets all become
/// empty after trimming so a phantom header never ships without content.
fn cap_recap_inputs_for_prompt(
    inputs: Vec<MorningLetterRecapInput>,
) -> Vec<MorningLetterRecapInput> {
    inputs
        .into_iter()
        .take(MAX_RECAP_GENRES_FOR_PROMPT)
        .filter_map(|mut input| {
            let trimmed: Vec<String> = input
                .bullets
                .into_iter()
                .take(MAX_BULLETS_PER_GENRE_FOR_PROMPT)
                .map(|b| truncate_to_chars(b.trim(), MAX_BULLET_CHARS_FOR_PROMPT))
                .filter(|b| !b.is_empty())
                .collect();
            if trimmed.is_empty() {
                return None;
            }
            input.bullets = trimmed;
            Some(input)
        })
        .collect()
}

/// Cap overnight groups so a busy night's 250+ entries don't displace
/// recap context inside the prompt.
fn cap_overnight_groups_for_prompt(
    groups: Vec<MorningLetterGroupInput>,
) -> Vec<MorningLetterGroupInput> {
    groups
        .into_iter()
        .take(MAX_OVERNIGHT_GROUPS_FOR_PROMPT)
        .collect()
}

/// Resolve `(title, bullets)` for a recap genre, preferring the structured
/// `recap_outputs.title_ja` / `bullets_ja` columns and falling back to the
/// legacy `summary_ja` JSON path when those are absent or empty.
///
/// Production rows store editorial Japanese prose in `summary_ja` and the
/// machine-readable structure in the dedicated columns; the legacy JSON
/// parser cannot recover bullets from prose and silently drops every genre,
/// which forces Morning Letter into degraded mode.
fn extract_title_and_bullets_from_genre(g: &GenreWithSummary) -> (String, Vec<String>) {
    if let Some(value) = g.bullets_ja.as_ref() {
        if let Some(arr) = value.as_array() {
            let bullets: Vec<String> = arr
                .iter()
                .filter_map(|v| match v {
                    serde_json::Value::String(s) => {
                        let t = s.trim();
                        if t.is_empty() {
                            None
                        } else {
                            Some(t.to_string())
                        }
                    }
                    serde_json::Value::Object(obj) => obj
                        .get("text")
                        .and_then(serde_json::Value::as_str)
                        .map(str::trim)
                        .filter(|s| !s.is_empty())
                        .map(str::to_string),
                    _ => None,
                })
                .collect();
            if !bullets.is_empty() {
                let title = g.title_ja.clone().unwrap_or_default();
                return (title, bullets);
            }
        }
    }

    // Fallback: legacy summary_ja that contained nested JSON. Prose-only
    // values yield (raw, []) here, which the caller treats as "drop".
    // Title and bullets stay paired with the same source so a returned
    // title never advertises content that did not actually feed the bullets.
    extract_title_and_bullets(g.summary_ja.as_deref())
}

/// Extract title and bullets from the legacy `summary_ja` JSON string.
///
/// Accepts both `{"summary": {"title": "...", "bullets": [...]}, ...}` and
/// the flat `{"title": "...", "bullets": [...]}` shape. Returns
/// `(raw, vec![])` when the input is non-JSON prose so the caller can drop
/// it explicitly instead of inheriting a fake bullet list.
fn extract_title_and_bullets(summary_ja: Option<&str>) -> (String, Vec<String>) {
    let raw = match summary_ja {
        Some(s) if !s.trim().is_empty() => s,
        _ => return (String::new(), Vec::new()),
    };

    let value: serde_json::Value = match serde_json::from_str(raw) {
        Ok(v) => v,
        Err(_) => return (raw.to_string(), Vec::new()),
    };

    let Some(obj) = value.as_object() else {
        return (String::new(), Vec::new());
    };

    // Look for nested "summary" key first, then top-level
    let summary_obj = obj
        .get("summary")
        .and_then(serde_json::Value::as_object)
        .unwrap_or(obj);

    let title = summary_obj
        .get("title")
        .and_then(serde_json::Value::as_str)
        .unwrap_or("")
        .to_string();

    let bullets = summary_obj
        .get("bullets")
        .and_then(serde_json::Value::as_array)
        .map_or_else(Vec::new, |arr| {
            arr.iter()
                .filter_map(|v| match v {
                    serde_json::Value::String(s) => {
                        let trimmed = s.trim();
                        if trimmed.is_empty() {
                            None
                        } else {
                            Some(trimmed.to_string())
                        }
                    }
                    serde_json::Value::Object(obj) => obj
                        .get("text")
                        .and_then(serde_json::Value::as_str)
                        .map(str::trim)
                        .filter(|s| !s.is_empty())
                        .map(str::to_string),
                    _ => None,
                })
                .collect()
        });

    (title, bullets)
}

fn edition_target_date(now: chrono::DateTime<chrono::Utc>) -> String {
    #[expect(
        clippy::expect_used,
        reason = "9 * 3600 seconds (+09:00 JST) is within FixedOffset bounds"
    )]
    let jst = chrono::FixedOffset::east_opt(9 * 3600)
        .expect("9 * 3600 seconds (+09:00 JST) is within FixedOffset bounds");
    now.with_timezone(&jst).format("%Y-%m-%d").to_string()
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::config::ENV_MUTEX;
    use crate::store::dao::mock::MockRecapDao;

    /// RED→GREEN regression for the HIGH panic finding: `MorningPipeline::new`
    /// used to `.expect()` its way through mTLS/alt-backend construction, so
    /// a misconfigured env would panic the whole process under the release
    /// `panic = "abort"` profile. It must return `Err` instead.
    #[test]
    fn new_returns_err_instead_of_panicking_when_mtls_enforced_but_unconfigured() {
        let _lock = ENV_MUTEX.lock().expect("env mutex");
        let vars = [
            (
                "RECAP_DB_DSN",
                Some("postgres://recap:recap@localhost:5555/recap_db"),
            ),
            ("NEWS_CREATOR_BASE_URL", Some("https://news-creator:9443")),
            ("SUBWORKER_BASE_URL", Some("https://recap-subworker:9443")),
            ("ALT_BACKEND_BASE_URL", Some("https://alt-backend:9443")),
            ("RECAP_KNOWLEDGE_EMIT", Some("false")),
            ("RECAP_ADMIN_AUTH", Some("disabled")),
            ("MTLS_ALLOWED_PEERS", Some("alt-backend")),
            ("RECAP_EVAL_LISTENER", Some("disabled")),
            ("RECAP_CARDS_JOB", Some("disabled")),
            ("RECAP_THEMES_ENABLED", Some("false")),
            ("RECAP_FRESHNESS_THREE_DAY_RECAP_HOURS", Some("30")),
            ("RECAP_FRESHNESS_TOPIC_CARDS_HOURS", Some("30")),
            ("RECAP_FRESHNESS_MORNING_LETTER_HOURS", Some("3")),
            ("MTLS_ENFORCE", Some("true")),
            ("MTLS_CERT_FILE", None),
            ("MTLS_KEY_FILE", None),
            ("MTLS_CA_FILE", None),
        ];

        temp_env::with_vars(vars, || {
            let config = Arc::new(Config::from_env().expect("config should load"));
            let recap_dao: Arc<dyn RecapDao> = Arc::new(MockRecapDao::new());
            let news_creator_client =
                Arc::new(NewsCreatorClient::new_for_test("http://localhost:8001"));
            let subworker_client = Arc::new(
                SubworkerClient::new(
                    config.subworker_base_url(),
                    config.min_documents_per_genre(),
                    None,
                )
                .expect("subworker client builds without network I/O"),
            );

            let result =
                MorningPipeline::new(config, recap_dao, news_creator_client, subworker_client);

            assert!(
                result.is_err(),
                "MTLS_ENFORCE=true with missing MTLS_CERT_FILE must return Err, not panic"
            );
        });
    }

    #[test]
    fn extract_title_and_bullets_from_nested_summary() {
        let json = r#"{"summary": {"title": "Tech News", "bullets": ["Bullet 1", "Bullet 2"]}, "metadata": {}}"#;
        let (title, bullets) = extract_title_and_bullets(Some(json));
        assert_eq!(title, "Tech News");
        assert_eq!(bullets, vec!["Bullet 1", "Bullet 2"]);
    }

    #[test]
    fn extract_title_and_bullets_from_flat_json() {
        let json = r#"{"title": "Flat Title", "bullets": ["A", "B", "C"]}"#;
        let (title, bullets) = extract_title_and_bullets(Some(json));
        assert_eq!(title, "Flat Title");
        assert_eq!(bullets, vec!["A", "B", "C"]);
    }

    #[test]
    fn extract_title_and_bullets_with_object_bullets() {
        let json = r#"{"title": "ObjBullets", "bullets": [{"text": "X"}, {"text": "Y"}]}"#;
        let (title, bullets) = extract_title_and_bullets(Some(json));
        assert_eq!(title, "ObjBullets");
        assert_eq!(bullets, vec!["X", "Y"]);
    }

    #[test]
    fn extract_title_and_bullets_from_none() {
        let (title, bullets) = extract_title_and_bullets(None);
        assert!(title.is_empty());
        assert!(bullets.is_empty());
    }

    #[test]
    fn extract_title_and_bullets_from_empty_string() {
        let (title, bullets) = extract_title_and_bullets(Some(""));
        assert!(title.is_empty());
        assert!(bullets.is_empty());
    }

    #[test]
    fn extract_title_and_bullets_from_plain_text() {
        let (title, bullets) = extract_title_and_bullets(Some("plain text summary"));
        assert_eq!(title, "plain text summary");
        assert!(bullets.is_empty());
    }

    #[test]
    fn the_headline_names_topics_and_not_fixed_sections() {
        let section = |key: &str, title: &str| {
            serde_json::from_value::<
                crate::clients::news_creator::models::MorningLetterResponseSection,
            >(serde_json::json!({ "key": key, "title": title, "bullets": ["b"] }))
            .expect("section should deserialize")
        };
        let sections = [
            section("top3", "Top 3 Stories"),
            section("what_changed", "What Moved Overnight"),
            section("by_genre:law_crime", "Top 3 Stories"),
            section("by_genre:education", "Education Updates"),
            section("by_genre:film_tv", "Film & TV Updates"),
        ];

        assert_eq!(
            super::editorial_labels_for(&sections, 2),
            ["Education Updates", "Film & TV Updates"]
        );
    }

    #[test]
    fn through_line_quiet_day() {
        let line = super::build_through_line(&[], &[], 0);
        assert!(
            line.contains("quiet day"),
            "expected quiet-day phrasing: {line}"
        );
    }

    #[test]
    fn through_line_two_labels() {
        let line = super::build_through_line(&["AI tooling", "data pipelines"], &["AI", "Data"], 7);
        assert!(
            line.contains("AI tooling and data pipelines led overnight"),
            "got: {line}"
        );
        assert!(line.contains("7 new threads surfaced"), "got: {line}");
        assert!(
            !line.contains("Partial"),
            "partial prefix should be gone: {line}"
        );
    }

    #[test]
    fn through_line_one_label() {
        let line = super::build_through_line(&["AI regulation"], &[], 3);
        assert!(
            line.contains("AI regulation dominated overnight"),
            "got: {line}"
        );
        assert!(line.contains("3 new threads surfaced"), "got: {line}");
    }

    #[test]
    fn through_line_genres_only() {
        let line = super::build_through_line(&[], &["Tech", "Data"], 5);
        assert!(
            line.contains("Tech and Data topics dominated overnight"),
            "got: {line}"
        );
        assert!(line.contains("5 new threads surfaced"), "got: {line}");
    }

    #[test]
    fn through_line_overnight_count_only() {
        let line = super::build_through_line(&[], &[], 4);
        assert_eq!(
            line, "Overnight brought 4 new threads across your feeds.",
            "got: {line}"
        );
    }

    #[test]
    fn through_line_without_new_threads_claims_no_night() {
        for (labels, genres, expected) in [
            (
                &["AI tooling", "data pipelines"][..],
                &["AI"][..],
                "AI tooling and data pipelines lead this edition.",
            ),
            (&["AI tooling"], &[], "AI tooling leads this edition."),
            (
                &[],
                &["Tech", "Data"],
                "Tech and Data topics lead this edition.",
            ),
            (&[], &["Tech"], "Tech coverage leads this edition."),
        ] {
            assert_eq!(super::build_through_line(labels, genres, 0), expected);
        }
    }

    #[test]
    fn through_line_is_deterministic() {
        let a = super::build_through_line(&["AI", "Data"], &["Tech"], 3);
        let b = super::build_through_line(&["AI", "Data"], &["Tech"], 3);
        assert_eq!(
            a, b,
            "through-line must be deterministic for reproject safety"
        );
    }

    #[test]
    fn through_line_never_says_partial() {
        // Regression: "Partial briefing: 257 overnight threads." is the bug
        // we're fixing. No branch of the composer should emit the word
        // "Partial" — degraded state is signalled by the UI badge only.
        for line in [
            super::build_through_line(&[], &[], 257),
            super::build_through_line(&["A"], &[], 1),
            super::build_through_line(&[], &["X", "Y"], 10),
            super::build_through_line(&[], &[], 0),
        ] {
            assert!(!line.contains("Partial"), "got: {line}");
        }
    }

    #[test]
    fn extract_title_and_bullets_filters_empty_bullets() {
        let json = r#"{"title": "T", "bullets": ["Good", "", "  ", "Also Good"]}"#;
        let (title, bullets) = extract_title_and_bullets(Some(json));
        assert_eq!(title, "T");
        assert_eq!(bullets, vec!["Good", "Also Good"]);
    }

    // ---- extract_title_and_bullets_from_genre: structured columns first ----
    //
    // Production rows in `recap_outputs` carry `title_ja` (TEXT) and
    // `bullets_ja` (JSONB array of {text, sources, ...}) populated by the
    // recap reduce stage. `summary_ja` is editorial Japanese prose, *not*
    // JSON — so the legacy parser drops every genre when the genre row is
    // built from real DB data. Morning Letter then runs degraded with
    // `recap_summaries: None` and the LLM hallucinates from overnight
    // stubs alone (production observation 2026-05-04).

    fn genre(name: &str) -> GenreWithSummary {
        GenreWithSummary {
            genre_name: name.to_string(),
            article_count: 1,
            summary_ja: None,
            title_ja: None,
            bullets_ja: None,
        }
    }

    #[test]
    fn from_genre_prefers_structured_bullets_ja_over_prose_summary() {
        let g = GenreWithSummary {
            title_ja: Some("AIの次世代研究：LLMの限界".into()),
            bullets_ja: Some(serde_json::json!([
                { "text": "LLM は次トークン予測に特化している", "sources": [] },
                { "text": "世界モデルへの研究が注目されている", "sources": [] }
            ])),
            // Real prose, not JSON. Legacy parser treats this as an opaque
            // single-line title with zero bullets.
            summary_ja: Some("著名研究者ヤン・ルカン氏らが主導する次世代AI研究では…".into()),
            ..genre("ai_data")
        };
        let (title, bullets) = extract_title_and_bullets_from_genre(&g);
        assert_eq!(title, "AIの次世代研究：LLMの限界");
        assert_eq!(bullets.len(), 2);
        assert_eq!(bullets[0], "LLM は次トークン予測に特化している");
    }

    #[test]
    fn from_genre_handles_string_bullets_in_jsonb_array() {
        let g = GenreWithSummary {
            title_ja: Some("Plain".into()),
            bullets_ja: Some(serde_json::json!(["A", "", "  ", "B"])),
            ..genre("g")
        };
        let (title, bullets) = extract_title_and_bullets_from_genre(&g);
        assert_eq!(title, "Plain");
        assert_eq!(bullets, vec!["A", "B"]);
    }

    #[test]
    fn from_genre_falls_back_to_legacy_summary_ja_when_structured_missing() {
        let g = GenreWithSummary {
            title_ja: None,
            bullets_ja: None,
            summary_ja: Some(r#"{"summary":{"title":"Legacy","bullets":["x","y"]}}"#.into()),
            ..genre("legacy")
        };
        let (title, bullets) = extract_title_and_bullets_from_genre(&g);
        assert_eq!(title, "Legacy");
        assert_eq!(bullets, vec!["x", "y"]);
    }

    #[test]
    fn from_genre_falls_back_when_bullets_ja_is_empty_array() {
        let g = GenreWithSummary {
            title_ja: Some("Empty".into()),
            bullets_ja: Some(serde_json::json!([])),
            summary_ja: Some(r#"{"summary":{"title":"FromProse","bullets":["one"]}}"#.into()),
            ..genre("empty_struct")
        };
        let (title, bullets) = extract_title_and_bullets_from_genre(&g);
        // Empty structured bullets must not shadow a usable legacy summary.
        assert_eq!(title, "FromProse");
        assert_eq!(bullets, vec!["one"]);
    }

    // ---- prompt budget caps ----
    //
    // Once recap_summaries flows end-to-end, the unbounded payload
    // overflows the 8k context window of gemma4-e4b-12k (observed
    // 2026-05-04: 32530 chars / 8132 tokens at 99.3% usage, which
    // forced extractive fallback). Producer-side caps keep the prompt
    // under budget regardless of how rich the recap reduce stage gets.

    #[test]
    fn cap_recap_inputs_for_prompt_keeps_top_genres_and_truncates_bullets() {
        let mut inputs = Vec::new();
        for i in 0..20 {
            inputs.push(MorningLetterRecapInput {
                genre: format!("g{i:02}"),
                title: format!("title {i}"),
                bullets: vec![
                    "あ".repeat(500), // way over MAX_BULLET_CHARS_FOR_PROMPT
                    "い".repeat(500),
                    "う".repeat(500),
                    "え".repeat(500),
                ],
                window_days: 3,
            });
        }
        let capped = cap_recap_inputs_for_prompt(inputs);
        assert!(capped.len() <= MAX_RECAP_GENRES_FOR_PROMPT);
        assert!(!capped.is_empty());
        for input in &capped {
            assert!(input.bullets.len() <= MAX_BULLETS_PER_GENRE_FOR_PROMPT);
            for bullet in &input.bullets {
                assert!(
                    bullet.chars().count() <= MAX_BULLET_CHARS_FOR_PROMPT,
                    "bullet over {} chars: {} chars",
                    MAX_BULLET_CHARS_FOR_PROMPT,
                    bullet.chars().count()
                );
            }
        }
    }

    #[test]
    fn cap_recap_inputs_preserves_short_payloads_unchanged() {
        let inputs = vec![MorningLetterRecapInput {
            genre: "ai".into(),
            title: "t".into(),
            bullets: vec!["short bullet".into()],
            window_days: 3,
        }];
        let capped = cap_recap_inputs_for_prompt(inputs.clone());
        assert_eq!(capped.len(), 1);
        assert_eq!(capped[0].bullets, inputs[0].bullets);
    }

    #[test]
    fn cap_recap_inputs_drops_genre_entirely_when_no_bullets_survive() {
        // Defensive: empty bullets after truncation shouldn't ship as
        // a phantom genre header with nothing under it.
        let inputs = vec![MorningLetterRecapInput {
            genre: "empty".into(),
            title: "t".into(),
            bullets: vec!["   ".into(), String::new()],
            window_days: 3,
        }];
        let capped = cap_recap_inputs_for_prompt(inputs);
        assert!(capped.is_empty());
    }

    #[test]
    fn topics_with_the_most_articles_survive_the_genre_cap() {
        let genres: Vec<GenreWithSummary> = [
            ("ai_data", 2),
            ("cybersecurity", 1),
            ("education", 1),
            ("film_tv", 5),
            ("games_esports", 1),
            ("health_medicine", 1),
            ("internet_platforms", 1),
            ("law_crime", 1),
            ("software_dev", 9),
            ("space_astronomy", 3),
        ]
        .into_iter()
        .map(|(name, article_count)| GenreWithSummary {
            bullets_ja: Some(serde_json::json!(["新しい計画が発表された"])),
            article_count,
            ..genre(name)
        })
        .collect();

        let kept: Vec<String> = cap_recap_inputs_for_prompt(super::build_recap_inputs(&genres, 3))
            .into_iter()
            .map(|input| input.genre)
            .collect();

        assert_eq!(
            kept,
            [
                "software_dev",
                "film_tv",
                "space_astronomy",
                "ai_data",
                "cybersecurity",
                "education",
                "games_esports",
                "health_medicine",
            ]
        );
    }

    #[test]
    fn a_busy_night_keeps_the_newest_articles_in_order() {
        let articles: Vec<crate::pipeline::dedup::DeduplicatedArticle> = (0..60)
            .map(|i| crate::pipeline::dedup::DeduplicatedArticle {
                id: Uuid::new_v4().to_string(),
                title: Some(format!("headline {i}")),
                sentences: vec![],
                sentence_hashes: vec![],
                language: "ja".to_string(),
                published_at: None,
                source_url: None,
                tags: vec![],
                duplicates: vec![],
            })
            .collect();

        let (groups, overnight) = super::build_overnight_groups(&articles);

        assert_eq!(groups.len(), 60);
        let kept: Vec<&str> = overnight
            .iter()
            .map(|group| group.articles[0].text.as_str())
            .collect();
        let newest: Vec<String> = (0..40).map(|i| format!("headline {i}")).collect();
        assert_eq!(kept, newest);
    }

    #[test]
    fn cap_overnight_groups_for_prompt_limits_count() {
        let groups: Vec<MorningLetterGroupInput> = (0..200)
            .map(|i| MorningLetterGroupInput {
                group_id: Uuid::new_v4(),
                articles: vec![RepresentativeSentence {
                    text: format!("article {i}"),
                    published_at: None,
                    source_url: None,
                    article_id: None,
                    is_centroid: true,
                }],
            })
            .collect();
        let capped = cap_overnight_groups_for_prompt(groups);
        assert_eq!(capped.len(), MAX_OVERNIGHT_GROUPS_FOR_PROMPT);
    }

    #[test]
    fn cap_overnight_groups_preserves_short_inputs() {
        let groups: Vec<MorningLetterGroupInput> = (0..5)
            .map(|i| MorningLetterGroupInput {
                group_id: Uuid::new_v4(),
                articles: vec![RepresentativeSentence {
                    text: format!("a{i}"),
                    published_at: None,
                    source_url: None,
                    article_id: None,
                    is_centroid: true,
                }],
            })
            .collect();
        let capped = cap_overnight_groups_for_prompt(groups);
        assert_eq!(capped.len(), 5);
    }

    #[test]
    fn from_genre_returns_empty_when_only_prose_summary_ja_is_present() {
        // The exact production failure mode: prose `summary_ja`, no
        // structured columns. The pipeline must surface "no bullets" so
        // the genre is dropped explicitly rather than slipping through
        // with a non-empty bullet list cobbled from prose.
        let g = GenreWithSummary {
            title_ja: None,
            bullets_ja: None,
            summary_ja: Some("著名研究者ヤン・ルカン氏らが主導する次世代AI研究…".into()),
            ..genre("prose_only")
        };
        let (_title, bullets) = extract_title_and_bullets_from_genre(&g);
        assert!(bullets.is_empty(), "bullets should be empty for prose-only");
    }

    #[test]
    fn edition_target_date_uses_asia_tokyo_calendar_date() {
        let after_midnight_jst = chrono::DateTime::parse_from_rfc3339("2026-11-07T20:00:00Z")
            .expect("valid timestamp")
            .with_timezone(&chrono::Utc);
        assert_eq!(edition_target_date(after_midnight_jst), "2026-11-08");

        let before_midnight_jst = chrono::DateTime::parse_from_rfc3339("2026-11-07T14:59:59Z")
            .expect("valid timestamp")
            .with_timezone(&chrono::Utc);
        assert_eq!(edition_target_date(before_midnight_jst), "2026-11-07");
    }

    #[test]
    fn build_morning_letter_from_response_assigns_server_generated_at_equal_to_created_at() {
        use crate::clients::news_creator::models::{
            MorningLetterGenerateResponse, MorningLetterResponseContent,
            MorningLetterResponseMetadata, MorningLetterResponseSection,
        };

        let response = MorningLetterGenerateResponse {
            target_date: "2026-04-17".to_string(),
            edition_timezone: "Asia/Tokyo".to_string(),
            content: MorningLetterResponseContent {
                schema_version: 1,
                lead: "A busy night in AI and data.".to_string(),
                sections: vec![MorningLetterResponseSection {
                    key: "top3".to_string(),
                    title: "AI Tooling".to_string(),
                    bullets: vec!["New release shipped.".to_string()],
                    genre: Some("ai_data".to_string()),
                    narrative: Some("Momentum continued.".to_string()),
                }],
                source_recap_window_days: Some(3),
            },
            metadata: MorningLetterResponseMetadata {
                model: "gemma4-e4b-12k".to_string(),
                is_degraded: false,
                degradation_reason: None,
                processing_time_ms: Some(1200),
            },
        };

        let created_at = chrono::DateTime::parse_from_rfc3339("2026-04-17T21:00:00.123456Z")
            .expect("valid timestamp")
            .with_timezone(&chrono::Utc);
        let letter = build_morning_letter_from_response(
            Uuid::new_v4(),
            "2026-04-17",
            "Asia/Tokyo",
            None,
            Some(3),
            false,
            None,
            &response,
            &[],
            None,
            created_at,
        );

        assert_eq!(letter.created_at, created_at);
        assert_eq!(letter.generation_revision, DB_ASSIGNED_GENERATION_REVISION);

        let body_generated_at = letter
            .result_jsonb
            .get("generated_at")
            .and_then(serde_json::Value::as_str)
            .expect("result_jsonb.generated_at must be a string");

        assert_eq!(
            body_generated_at,
            letter.created_at.to_rfc3339(),
            "body generated_at must equal row created_at"
        );

        let parsed_generated_at = chrono::DateTime::parse_from_rfc3339(body_generated_at)
            .expect("generated_at must be valid RFC3339")
            .with_timezone(&chrono::Utc);
        assert_eq!(parsed_generated_at, letter.created_at);
    }

    struct EmptyFetchStage;

    #[async_trait::async_trait]
    impl FetchStage for EmptyFetchStage {
        async fn fetch(
            &self,
            job: &JobContext,
        ) -> crate::error::Result<crate::pipeline::fetch::FetchedCorpus> {
            Ok(crate::pipeline::fetch::FetchedCorpus {
                job_id: job.job_id,
                articles: Vec::new(),
            })
        }
    }

    struct EmptyPreprocessStage;

    #[async_trait::async_trait]
    impl PreprocessStage for EmptyPreprocessStage {
        async fn preprocess(
            &self,
            job: &JobContext,
            _corpus: crate::pipeline::fetch::FetchedCorpus,
        ) -> anyhow::Result<crate::pipeline::preprocess::PreprocessedCorpus> {
            Ok(crate::pipeline::preprocess::PreprocessedCorpus {
                job_id: job.job_id,
                articles: Vec::new(),
            })
        }
    }

    struct EmptyDedupStage;

    #[async_trait::async_trait]
    impl DedupStage for EmptyDedupStage {
        async fn deduplicate(
            &self,
            job: &JobContext,
            _corpus: crate::pipeline::preprocess::PreprocessedCorpus,
        ) -> anyhow::Result<crate::pipeline::dedup::DeduplicatedCorpus> {
            Ok(crate::pipeline::dedup::DeduplicatedCorpus {
                job_id: job.job_id,
                articles: Vec::new(),
                stats: crate::pipeline::dedup::DedupStats::default(),
            })
        }
    }

    fn test_config_for_morning() -> Arc<Config> {
        let _lock = ENV_MUTEX
            .lock()
            .unwrap_or_else(std::sync::PoisonError::into_inner);
        let vars = [
            (
                "RECAP_DB_DSN",
                Some("postgres://recap:recap@localhost:5555/recap_db"),
            ),
            ("NEWS_CREATOR_BASE_URL", Some("http://localhost:8001")),
            ("SUBWORKER_BASE_URL", Some("http://localhost:8002")),
            ("ALT_BACKEND_BASE_URL", Some("http://localhost:9000")),
            ("RECAP_KNOWLEDGE_EMIT", Some("false")),
            ("RECAP_ADMIN_AUTH", Some("disabled")),
            ("MTLS_ALLOWED_PEERS", Some("disabled")),
            ("RECAP_EVAL_LISTENER", Some("disabled")),
            ("RECAP_CARDS_JOB", Some("disabled")),
            ("RECAP_THEMES_ENABLED", Some("false")),
            ("RECAP_FRESHNESS_THREE_DAY_RECAP_HOURS", Some("30")),
            ("RECAP_FRESHNESS_TOPIC_CARDS_HOURS", Some("30")),
            ("RECAP_FRESHNESS_MORNING_LETTER_HOURS", Some("3")),
            ("MTLS_ENFORCE", None),
        ];
        temp_env::with_vars(vars, || {
            Arc::new(Config::from_env().expect("config should load"))
        })
    }

    fn build_test_morning_pipeline(
        dao: Arc<MockRecapDao>,
        news_creator_url: &str,
    ) -> MorningPipeline {
        let config = test_config_for_morning();
        let recap_dao: Arc<dyn RecapDao> = dao;
        MorningPipeline {
            config,
            fetch: Arc::new(EmptyFetchStage),
            preprocess: Arc::new(EmptyPreprocessStage),
            dedup: Arc::new(EmptyDedupStage),
            recap_dao,
            news_creator_client: Arc::new(NewsCreatorClient::new_for_test(news_creator_url)),
            save_clock: Arc::new(chrono::Utc::now),
        }
    }

    fn sample_recap_job(
        window_end: chrono::DateTime<chrono::Utc>,
    ) -> crate::store::models::RecapJob {
        crate::store::models::RecapJob {
            job_id: Uuid::new_v4(),
            started_at: window_end,
            window_start: window_end - chrono::Duration::days(3),
            window_end,
            total_articles: Some(10),
        }
    }

    fn sample_valid_genres() -> Vec<GenreWithSummary> {
        vec![GenreWithSummary {
            genre_name: "ai_data".to_string(),
            article_count: 1,
            summary_ja: None,
            title_ja: Some("AI動向".to_string()),
            bullets_ja: Some(serde_json::json!(["新しいモデルが公開された"])),
        }]
    }

    fn mock_news_creator_response_body(
        is_degraded: bool,
        degradation_reason: Option<&str>,
    ) -> serde_json::Value {
        serde_json::json!({
            "target_date": "2026-11-09",
            "edition_timezone": "Asia/Tokyo",
            "content": {
                "schema_version": 1,
                "lead": "Morning lead",
                "sections": [
                    {
                        "key": "top3",
                        "title": "AI Tooling",
                        "bullets": ["New release shipped."],
                        "genre": "ai_data",
                        "narrative": "Momentum continued."
                    }
                ],
                "source_recap_window_days": 3
            },
            "metadata": {
                "model": "gemma4-e4b-12k",
                "is_degraded": is_degraded,
                "degradation_reason": degradation_reason,
                "processing_time_ms": 500
            }
        })
    }

    #[tokio::test]
    async fn execute_update_marks_stale_recap_input_when_three_day_recap_exceeds_freshness_budget()
    {
        use wiremock::matchers::{method, path};
        use wiremock::{Mock, MockServer, ResponseTemplate};

        let server = MockServer::start().await;
        Mock::given(method("POST"))
            .and(path("/v1/morning-letter/generate"))
            .respond_with(
                ResponseTemplate::new(200)
                    .set_body_json(mock_news_creator_response_body(false, None)),
            )
            .mount(&server)
            .await;

        let now = chrono::DateTime::parse_from_rfc3339("2026-11-09T06:00:00Z")
            .unwrap()
            .with_timezone(&chrono::Utc);
        let stale_window_end = now - chrono::Duration::hours(30) - chrono::Duration::seconds(1);
        let dao = Arc::new(MockRecapDao::new());
        dao.set_latest_completed_job(Some(sample_recap_job(stale_window_end)));
        dao.set_genres_by_job(sample_valid_genres());

        let pipeline = build_test_morning_pipeline(Arc::clone(&dao), &server.uri());
        let job = JobContext::new_morning_update(Uuid::new_v4());
        pipeline
            .execute_update(&job, now)
            .await
            .expect("pipeline succeeds");

        let letters = dao.morning_letters();
        assert_eq!(letters.len(), 1);
        assert!(
            letters[0].is_degraded,
            "morning letter must be marked degraded when 3-day recap exceeds freshness budget"
        );
        assert_eq!(
            letters[0].generation_metadata_jsonb["degradation_reason"],
            serde_json::json!("stale_recap_input")
        );
    }

    #[tokio::test]
    async fn execute_update_marks_recap_unavailable_when_no_three_day_recap_exists() {
        use wiremock::matchers::{method, path};
        use wiremock::{Mock, MockServer, ResponseTemplate};

        let server = MockServer::start().await;
        Mock::given(method("POST"))
            .and(path("/v1/morning-letter/generate"))
            .respond_with(
                ResponseTemplate::new(200)
                    .set_body_json(mock_news_creator_response_body(false, None)),
            )
            .mount(&server)
            .await;

        let now = chrono::DateTime::parse_from_rfc3339("2026-11-09T06:00:00Z")
            .unwrap()
            .with_timezone(&chrono::Utc);
        let dao = Arc::new(MockRecapDao::new());
        dao.set_latest_completed_job(None);

        let pipeline = build_test_morning_pipeline(Arc::clone(&dao), &server.uri());
        let job = JobContext::new_morning_update(Uuid::new_v4());
        pipeline
            .execute_update(&job, now)
            .await
            .expect("pipeline succeeds");

        let letters = dao.morning_letters();
        assert_eq!(letters.len(), 1);
        assert!(letters[0].is_degraded);
        assert_eq!(
            letters[0].generation_metadata_jsonb["degradation_reason"],
            serde_json::json!("recap_unavailable")
        );
    }

    #[tokio::test]
    async fn execute_update_gives_input_reason_precedence_over_news_creator_and_preserves_news_creator_reason_when_fresh()
     {
        use wiremock::matchers::{method, path};
        use wiremock::{Mock, MockServer, ResponseTemplate};

        let server = MockServer::start().await;
        Mock::given(method("POST"))
            .and(path("/v1/morning-letter/generate"))
            .respond_with(ResponseTemplate::new(200).set_body_json(
                mock_news_creator_response_body(true, Some("placeholder_output")),
            ))
            .mount(&server)
            .await;

        let now = chrono::DateTime::parse_from_rfc3339("2026-11-09T06:00:00Z")
            .unwrap()
            .with_timezone(&chrono::Utc);
        let stale_window_end = now - chrono::Duration::hours(30) - chrono::Duration::seconds(1);
        let fresh_window_end = now - chrono::Duration::hours(30);

        // Case 1: stale recap input + news-creator placeholder_output -> stale_recap_input wins
        let stale_dao = Arc::new(MockRecapDao::new());
        stale_dao.set_latest_completed_job(Some(sample_recap_job(stale_window_end)));
        stale_dao.set_genres_by_job(sample_valid_genres());
        let stale_pipeline = build_test_morning_pipeline(Arc::clone(&stale_dao), &server.uri());
        stale_pipeline
            .execute_update(&JobContext::new_morning_update(Uuid::new_v4()), now)
            .await
            .expect("stale pipeline succeeds");
        let stale_letters = stale_dao.morning_letters();
        assert_eq!(stale_letters.len(), 1);
        assert!(stale_letters[0].is_degraded);
        assert_eq!(
            stale_letters[0].generation_metadata_jsonb["degradation_reason"],
            serde_json::json!("stale_recap_input")
        );

        // Case 2: fresh recap input + news-creator placeholder_output -> placeholder_output kept
        let fresh_dao = Arc::new(MockRecapDao::new());
        fresh_dao.set_latest_completed_job(Some(sample_recap_job(fresh_window_end)));
        fresh_dao.set_genres_by_job(sample_valid_genres());
        let fresh_pipeline = build_test_morning_pipeline(Arc::clone(&fresh_dao), &server.uri());
        fresh_pipeline
            .execute_update(&JobContext::new_morning_update(Uuid::new_v4()), now)
            .await
            .expect("fresh pipeline succeeds");
        let fresh_letters = fresh_dao.morning_letters();
        assert_eq!(fresh_letters.len(), 1);
        assert!(fresh_letters[0].is_degraded);
        assert_eq!(
            fresh_letters[0].generation_metadata_jsonb["degradation_reason"],
            serde_json::json!("placeholder_output")
        );
    }

    #[tokio::test]
    async fn execute_update_assigns_created_at_and_generated_at_at_save_time() {
        use wiremock::matchers::{method, path};
        use wiremock::{Mock, MockServer, ResponseTemplate};

        let server = MockServer::start().await;
        Mock::given(method("POST"))
            .and(path("/v1/morning-letter/generate"))
            .respond_with(
                ResponseTemplate::new(200)
                    .set_body_json(mock_news_creator_response_body(false, None)),
            )
            .mount(&server)
            .await;

        let run_start_now = chrono::DateTime::parse_from_rfc3339("2026-01-26T06:00:00Z")
            .unwrap()
            .with_timezone(&chrono::Utc);
        let save_now = chrono::DateTime::parse_from_rfc3339("2026-01-26T06:02:34.567890Z")
            .unwrap()
            .with_timezone(&chrono::Utc);
        assert_ne!(run_start_now, save_now);

        let dao = Arc::new(MockRecapDao::new());
        dao.set_latest_completed_job(None);

        let mut pipeline = build_test_morning_pipeline(Arc::clone(&dao), &server.uri());
        pipeline.save_clock = Arc::new(move || save_now);
        let (returned_id, returned_created_at) = pipeline
            .execute_update(
                &JobContext::new_morning_update(Uuid::new_v4()),
                run_start_now,
            )
            .await
            .expect("pipeline succeeds");

        let letters = dao.morning_letters();
        assert_eq!(letters.len(), 1);
        assert_eq!(returned_id, letters[0].id);
        assert_eq!(returned_created_at, save_now);
        assert_eq!(
            letters[0].created_at, save_now,
            "created_at must equal the injected save-time clock ({save_now}), not run start ({run_start_now})"
        );
        let generated_at = chrono::DateTime::parse_from_rfc3339(
            letters[0].result_jsonb["generated_at"]
                .as_str()
                .expect("generated_at string"),
        )
        .expect("rfc3339 generated_at")
        .with_timezone(&chrono::Utc);
        assert_eq!(
            generated_at, save_now,
            "generated_at must match the save-time clock ({save_now})"
        );
    }
}
