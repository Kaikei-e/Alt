use std::sync::Arc;

use anyhow::{Context, Result, anyhow};
use tokio::sync::Semaphore;
use tracing::warn;
use uuid::Uuid;

use crate::{
    clients::SubworkerClient,
    clients::subworker::evaluation::EvaluateRequest,
    config::Config,
    pipeline::{PipelineOrchestrator, morning::MorningPipeline, persist::PersistResult},
    store::dao::{JobStatus, RecapDao},
};

/// Result of evaluating whether a job succeeded or failed based on PersistResult.
enum JobOutcome {
    /// Job succeeded (at least some genres were stored, or no genres to process)
    Success,
    /// Job failed (no genres stored despite having genres to process)
    Failed(String),
}

/// Outcome of `Scheduler::retry_most_recent_failed_job` (`POST
/// /admin/jobs/retry`). Every variant is an explicit, distinguishable
/// answer — there is no variant that means "did nothing but call it success"
/// (CLAUDE.md rule 8).
#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub(crate) enum RetryOutcome {
    /// A fresh pipeline run was spawned, reusing the window of
    /// `retried_failed_job_id`. Runs fire-and-forget in the background, same
    /// as the manual `/v1/generate/recaps/*` triggers.
    Started {
        job_id: Uuid,
        retried_failed_job_id: Uuid,
    },
    /// No `failed` row exists in `recap_jobs` — nothing to retry.
    NoFailedJob,
    /// Another recap pipeline run is already in flight (`run_lock`
    /// contention); retrying now would run two pipelines concurrently.
    AlreadyRunning,
}

#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub(crate) enum MorningUpdateOutcome {
    Completed { letter_id: Uuid },
    SkippedInFlight,
}

/// `recap_jobs.trigger_source` values created by the multi-genre batch recap
/// pipeline (`JobContext::new` / `new_with_window` -> `"system"`,
/// `JobContext::new_manual` -> `"user"`).
pub(crate) const BATCH_RETRY_TRIGGER_SOURCES: &[&str] = &["system", "user"];

pub(crate) fn is_batch_retry_trigger_source(trigger_source: &str) -> bool {
    BATCH_RETRY_TRIGGER_SOURCES.contains(&trigger_source)
}

/// Looks up the most recent `failed` job and reports what a retry should
/// target: the failed job's id (for logging) and the window_days to reuse
/// for the fresh run. Kept separate from `Scheduler` so it is testable with
/// `MockRecapDao` without constructing the full pipeline (mirrors
/// `boot_time_resumable_target`'s free-function split below).
async fn find_retry_target(recap_dao: &dyn RecapDao) -> Result<Option<(Uuid, u32)>> {
    let target = recap_dao.find_most_recent_failed_job().await?;
    Ok(target.map(|(job_id, _status, _last_stage, window_days)| (job_id, window_days)))
}

fn build_retry_job(config: &Config, job_id: Uuid, window_days: u32) -> JobContext {
    super::daemon::apply_knowledge_owner(
        JobContext::new_manual(job_id, Vec::new(), window_days),
        config.knowledge_owner(),
    )
}

#[derive(Debug, Clone)]
pub(crate) struct JobContext {
    pub(crate) job_id: Uuid,
    pub(crate) genres: Vec<String>,
    pub(crate) current_stage: Option<String>,
    pub(crate) window_days: u32,
    /// discriminator for `recap_jobs.trigger_source`:
    ///   - `"system"`  (default; JST 02:00 batch daemon 由来)
    ///   - `"morning"` (`POST /v1/morning/letters/regenerate` 由来)
    ///   - `"user"`    (manual `/v1/generate/recaps/*`)
    pub(crate) trigger_source: &'static str,
    /// Owning user, when the recap is per-user (morning_update / manual
    /// `/v1/generate/recaps/*`). Stays `None` for system batches that don't
    /// produce a single-user knowledge_events row. Persist-stage
    /// `recap.topic_snapshotted.v1` emit requires both `user_id` and
    /// `tenant_id` to be set; the publish helper skips emit when either is `None`.
    pub(crate) user_id: Option<Uuid>,
    /// Tenant scope for the knowledge_events emit. Resolved alongside
    /// `user_id`; missing tenant means we cannot place the event in the
    /// right multi-tenant projection scope and must skip emit.
    pub(crate) tenant_id: Option<Uuid>,
}

impl JobContext {
    pub(crate) fn new(job_id: Uuid, genres: Vec<String>) -> Self {
        Self {
            job_id,
            genres,
            current_stage: None,
            window_days: 7, // Default to 7 days for backward compatibility
            trigger_source: "system",
            user_id: None,
            tenant_id: None,
        }
    }

    pub(crate) fn new_with_window(job_id: Uuid, genres: Vec<String>, window_days: u32) -> Self {
        Self {
            job_id,
            genres,
            current_stage: None,
            window_days,
            trigger_source: "system",
            user_id: None,
            tenant_id: None,
        }
    }

    /// 手動 `/v1/generate/recaps/*` 由来の Job 用 constructor。
    /// `trigger_source = "user"` がセットされるため、クラッシュ後の boot で
    /// `find_resumable_job`（`trigger_source='system'` フィルタ）に
    /// バッチ Recap として誤 resume されない。
    pub(crate) fn new_manual(job_id: Uuid, genres: Vec<String>, window_days: u32) -> Self {
        Self {
            job_id,
            genres,
            current_stage: None,
            window_days,
            trigger_source: "user",
            user_id: None,
            tenant_id: None,
        }
    }

    /// Morning-update 由来の Job 用 constructor。`trigger_source = "morning"`
    /// がセットされるため、プロセスクラッシュで残った行が boot 時に
    /// `find_resumable_job` から拾われず batch Recap として誤 resume されない。
    pub(crate) fn new_morning_update(job_id: Uuid) -> Self {
        Self {
            job_id,
            genres: Vec::new(),
            current_stage: None,
            // morning_update は overnight 1 日の窓で dedup + group する
            window_days: 1,
            trigger_source: "morning",
            user_id: None,
            tenant_id: None,
        }
    }

    pub(crate) fn with_stage(mut self, stage: String) -> Self {
        self.current_stage = Some(stage);
        self
    }

    /// Bind the owning user + tenant to the job. Used by per-user job
    /// constructors (morning_update, manual recap requests) so the
    /// persist-stage `recap.topic_snapshotted.v1` emit has the scope it
    /// needs. System batches keep both `None` and the publish helper
    /// gracefully skips emit.
    pub(crate) fn with_user_scope(mut self, user_id: Uuid, tenant_id: Uuid) -> Self {
        self.user_id = Some(user_id);
        self.tenant_id = Some(tenant_id);
        self
    }

    pub(crate) fn genres(&self) -> &[String] {
        &self.genres
    }

    pub(crate) fn window_days(&self) -> u32 {
        self.window_days
    }

    pub(crate) fn trigger_source(&self) -> &'static str {
        self.trigger_source
    }

    #[allow(dead_code)]
    pub(crate) fn user_id(&self) -> Option<Uuid> {
        self.user_id
    }

    #[allow(dead_code)]
    pub(crate) fn tenant_id(&self) -> Option<Uuid> {
        self.tenant_id
    }
}

#[derive(Clone)]
pub struct Scheduler {
    pipeline: Arc<PipelineOrchestrator>,
    morning_pipeline: Arc<MorningPipeline>,
    config: Arc<Config>,
    recap_dao: Arc<dyn RecapDao>,
    subworker_client: Arc<SubworkerClient>,
    /// Caps concurrent `run_job_locked` executions at 1 across the nightly
    /// batch daemon (`run_job`), the admin retry endpoint
    /// (`retry_most_recent_failed_job`), and the manual
    /// `/v1/generate/recaps/*` triggers (`try_acquire_run_permit` +
    /// `run_job_locked`) — without this, a manual re-trigger racing the
    /// nightly batch (or repeated manual triggers) could run the full
    /// LLM/clustering pipeline multiple times at once.
    run_lock: Arc<Semaphore>,
    morning_run_lock: Arc<Semaphore>,
}

impl Scheduler {
    pub(crate) fn new(
        pipeline: Arc<PipelineOrchestrator>,
        morning_pipeline: Arc<MorningPipeline>,
        config: Arc<Config>,
        recap_dao: Arc<dyn RecapDao>,
        subworker_client: Arc<SubworkerClient>,
    ) -> Self {
        Self {
            pipeline,
            morning_pipeline,
            config,
            recap_dao,
            subworker_client,
            run_lock: Arc::new(Semaphore::new(1)),
            morning_run_lock: Arc::new(Semaphore::new(1)),
        }
    }

    #[cfg(test)]
    #[must_use]
    pub(crate) fn with_morning_dao(
        mut self,
        morning_pipeline: Arc<MorningPipeline>,
        recap_dao: Arc<dyn RecapDao>,
    ) -> Self {
        self.morning_pipeline = morning_pipeline;
        self.recap_dao = recap_dao;
        self
    }

    /// Gracefully stop the classification job queue's background worker
    /// tasks. Called from `main.rs`'s SIGTERM/SIGINT path so in-flight
    /// classification chunks are drained (or aborted) deliberately instead
    /// of being killed by process exit.
    pub async fn shutdown(&self) {
        self.pipeline.classification_queue().shutdown().await;
    }

    pub(crate) fn try_acquire_run_permit(&self) -> Option<tokio::sync::OwnedSemaphorePermit> {
        Arc::clone(&self.run_lock).try_acquire_owned().ok()
    }

    pub(crate) fn try_acquire_morning_permit(&self) -> Option<tokio::sync::OwnedSemaphorePermit> {
        Arc::clone(&self.morning_run_lock).try_acquire_owned().ok()
    }

    /// Asks for the run the recap screen shows, so a manual or a resumed run counts too.
    pub(crate) async fn has_recap_since(
        &self,
        window_days: u32,
        since: chrono::DateTime<chrono::Utc>,
    ) -> Result<bool> {
        let shown = self
            .recap_dao
            .get_latest_completed_job(i32::try_from(window_days)?)
            .await?;
        Ok(shown.is_some_and(|recap| recap.window_end >= since))
    }

    pub(crate) async fn run_job(&self, context: JobContext) -> Result<()> {
        // Non-blocking: a concurrent trigger must fail loudly and
        // immediately rather than queue up behind an in-flight pipeline run
        // (or worse, run alongside it).
        let run_permit = self.try_acquire_run_permit().ok_or_else(|| {
            anyhow!(
                "job {} rejected: another recap pipeline run is already in progress",
                context.job_id
            )
        })?;

        self.run_job_locked(context, run_permit).await
    }

    /// Handles `POST /admin/jobs/retry`: finds the most recent `failed`
    /// recap job and re-triggers a fresh pipeline run for its window,
    /// fire-and-forget (same async-spawn pattern as the manual
    /// `/v1/generate/recaps/*` triggers in `api::generate`). The permit is
    /// acquired synchronously up front so an in-flight run is reported as
    /// `AlreadyRunning` immediately, instead of racing the spawned pipeline
    /// run or silently queuing behind it.
    ///
    /// Never fakes success (CLAUDE.md rule 8): the old implementation built
    /// an empty-`genres` `JobContext` unconditionally and reported success
    /// as soon as `run_job` returned `Ok`, regardless of whether there was
    /// anything to retry. This either genuinely reruns the pipeline for a
    /// real failed job, or reports explicitly why it did not
    /// (`NoFailedJob` / `AlreadyRunning`).
    pub(crate) async fn retry_most_recent_failed_job(&self) -> Result<RetryOutcome> {
        let Some(permit) = self.try_acquire_run_permit() else {
            return Ok(RetryOutcome::AlreadyRunning);
        };

        let Some((retried_failed_job_id, window_days)) =
            find_retry_target(self.recap_dao.as_ref()).await?
        else {
            return Ok(RetryOutcome::NoFailedJob);
        };

        let job_id = Uuid::new_v4();
        let job = build_retry_job(&self.config, job_id, window_days);
        let scheduler = self.clone();

        tokio::spawn(async move {
            // Permit is moved into `run_job_locked` and held for the lifetime
            // of the spawned pipeline run.
            if let Err(error) = scheduler.run_job_locked(job, permit).await {
                tracing::error!(
                    %job_id,
                    %retried_failed_job_id,
                    error = ?error,
                    "admin retry pipeline run failed"
                );
            } else {
                tracing::info!(
                    %job_id,
                    %retried_failed_job_id,
                    "admin retry pipeline run completed"
                );
            }
        });

        Ok(RetryOutcome::Started {
            job_id,
            retried_failed_job_id,
        })
    }

    /// Core pipeline-run body. Takes ownership of `_permit` for the duration
    /// of the run so this method cannot be invoked without holding `run_lock`:
    /// `run_job` acquires one itself before calling this, while
    /// `retry_most_recent_failed_job` and the manual `/v1/generate/recaps/*`
    /// handlers acquire theirs up front via `try_acquire_run_permit` so they
    /// can report `409 Conflict` synchronously before spawning.
    pub(crate) async fn run_job_locked(
        &self,
        context: JobContext,
        _permit: tokio::sync::OwnedSemaphorePermit,
    ) -> Result<()> {
        tracing::info!(
            job_id = %context.job_id,
            prompt_version = %self.config.llm_prompt_version(),
            genres = context.genres().len(),
            "running recap job"
        );

        match self.pipeline.execute(&context).await {
            Ok(persist_result) => {
                // Check if the job actually succeeded based on PersistResult contents
                match Self::evaluate_job_outcome(
                    &persist_result,
                    self.config.max_degraded_genre_ratio(),
                ) {
                    JobOutcome::Success => self.handle_job_success(&context).await,
                    JobOutcome::Failed(reason) => {
                        self.handle_outcome_failure(&context, &persist_result, reason)
                            .await
                    }
                }
            }
            Err(e) => self.handle_pipeline_failure(&context, e).await,
        }
    }

    async fn handle_job_success(&self, context: &JobContext) -> Result<()> {
        if let Err(err) = self
            .recap_dao
            .update_job_status_with_history(context.job_id, JobStatus::Completed, None, None)
            .await
        {
            self.pipeline.metrics().jobs_failed.inc();
            self.record_three_day_surface_failure(context.window_days());
            return Err(err.into());
        }

        self.pipeline.metrics().jobs_completed.inc();
        if context.window_days() == 3 {
            self.record_three_day_surface_success(context.job_id).await;
        }

        // Run classification evaluation after successful job completion
        if self.config.classification_eval_enabled() {
            self.run_and_log_classification_evaluation(context.job_id)
                .await;
        }

        Ok(())
    }

    async fn record_three_day_surface_success(&self, job_id: Uuid) {
        match self.recap_dao.get_job_completed_at(job_id).await {
            Ok(Some(completed_at)) => {
                crate::observability::surface_health::record_success(
                    self.pipeline.metrics(),
                    crate::observability::surface_health::SurfaceHealthTarget::ThreeDayRecap,
                    completed_at,
                );
            }
            Ok(None) => {
                tracing::error!(
                    job_id = %job_id,
                    "completed 3-day recap job has no recap_outputs.created_at; leaving surface_last_success_timestamp_seconds unchanged"
                );
            }
            Err(err) => {
                tracing::error!(
                    job_id = %job_id,
                    error = %err,
                    "failed to load completed 3-day recap output timestamp; leaving surface_last_success_timestamp_seconds unchanged"
                );
            }
        }
    }

    async fn run_and_log_classification_evaluation(&self, job_id: Uuid) {
        if let Err(e) = self.run_classification_evaluation(job_id).await {
            if crate::clients::subworker::is_subworker_auth_error(&e) {
                tracing::error!(
                    job_id = %job_id,
                    error = %format!("{e:#}"),
                    "failed to run classification evaluation due to subworker authentication error"
                );
            } else {
                warn!(
                    job_id = %job_id,
                    error = %format!("{e:#}"),
                    "failed to run classification evaluation (job still marked as completed)"
                );
            }
        }
    }

    async fn handle_outcome_failure(
        &self,
        context: &JobContext,
        persist_result: &PersistResult,
        reason: String,
    ) -> Result<()> {
        // Pipeline completed but no genres were stored - this is a failure
        tracing::error!(
            job_id = %context.job_id,
            genres_stored = persist_result.genres_stored,
            genres_failed = persist_result.genres_failed,
            genres_skipped = persist_result.genres_skipped,
            genres_no_evidence = persist_result.genres_no_evidence,
            total_genres = persist_result.total_genres,
            "job completed but no genres were stored - marking as failed"
        );

        self.record_job_failure_in_store_and_metrics(context, "persist", &reason)
            .await;

        Err(anyhow!(reason))
    }

    async fn handle_pipeline_failure(
        &self,
        context: &JobContext,
        err: anyhow::Error,
    ) -> Result<()> {
        tracing::error!(job_id = %context.job_id, error = %err, "job execution failed");
        // Attempt to record failure status with error reason, but preserve original error
        let error_reason = format!("{:#}", err);
        let stage = context
            .current_stage
            .as_deref()
            .unwrap_or("pipeline_execution");
        self.record_job_failure_in_store_and_metrics(context, stage, &error_reason)
            .await;

        Err(err)
    }

    async fn record_job_failure_in_store_and_metrics(
        &self,
        context: &JobContext,
        stage: &str,
        reason: &str,
    ) {
        if let Err(dao_err) = self
            .recap_dao
            .update_job_status_with_history(context.job_id, JobStatus::Failed, None, Some(reason))
            .await
        {
            tracing::error!(job_id = %context.job_id, error = %dao_err, "failed to update job status to failed");
        }

        if let Err(log_err) = self
            .recap_dao
            .insert_failed_task(context.job_id, stage, None, Some(reason))
            .await
        {
            tracing::error!(job_id = %context.job_id, error = %log_err, "failed to insert failed task log");
        }

        self.pipeline.metrics().jobs_failed.inc();
        self.record_three_day_surface_failure(context.window_days());
    }

    fn record_three_day_surface_failure(&self, window_days: u32) {
        if window_days == 3 {
            crate::observability::surface_health::record_failure(
                self.pipeline.metrics(),
                crate::observability::surface_health::SurfaceHealthTarget::ThreeDayRecap,
            );
        }
    }

    /// Evaluates whether a job should be considered successful or failed based on PersistResult.
    ///
    /// Decision logic:
    /// - genres_stored > 0 but the degraded-genre ratio among dispatched
    ///   genres (`genres_failed / (genres_stored + genres_failed)`) exceeds
    ///   `max_degraded_genre_ratio`: Failed (quality collapse, not partial
    ///   success — CLAUDE.md rule 8: an overloaded news-creator degrading
    ///   most genres must be loud)
    /// - genres_stored > 0 otherwise: Success (partial success is still success)
    /// - genres_stored == 0 && (genres_failed > 0 || genres_skipped > 0): Failed
    /// - genres_stored == 0 && genres_no_evidence > 0 only: Success (no articles is a valid state)
    /// - genres_stored == 0 && total_genres == 0: Success (empty job is valid)
    fn evaluate_job_outcome(
        persist_result: &PersistResult,
        max_degraded_genre_ratio: f64,
    ) -> JobOutcome {
        // If any genres were stored, the job succeeded — unless the genres
        // that were actually dispatched for summarization collapsed into
        // mostly failures. `genres_skipped`/`genres_no_evidence` are benign
        // pre-dispatch states (insufficient documents / no articles), not
        // degraded dispatch outcomes, so they are excluded from both sides
        // of the ratio.
        if persist_result.genres_stored > 0 {
            let dispatched = persist_result.genres_stored + persist_result.genres_failed;
            if dispatched > 0 {
                let degraded_ratio = persist_result.genres_failed as f64 / dispatched as f64;
                if degraded_ratio > max_degraded_genre_ratio {
                    let reason = format!(
                        "Degraded genre ratio exceeded: {} of {} dispatched genres failed \
                         (ratio {:.2} > max {:.2})",
                        persist_result.genres_failed,
                        dispatched,
                        degraded_ratio,
                        max_degraded_genre_ratio
                    );
                    return JobOutcome::Failed(reason);
                }
            }
            return JobOutcome::Success;
        }

        // If no genres to process, that's a valid completion
        if persist_result.total_genres == 0 {
            return JobOutcome::Success;
        }

        // If genres_stored == 0 but we have failures or skips, that's a failure
        if persist_result.genres_failed > 0 || persist_result.genres_skipped > 0 {
            let reason = format!(
                "No genres were stored: failed={}, skipped={}, no_evidence={}",
                persist_result.genres_failed,
                persist_result.genres_skipped,
                persist_result.genres_no_evidence
            );
            return JobOutcome::Failed(reason);
        }

        // If genres_stored == 0 but only genres_no_evidence > 0, that's valid
        // (all genres had no articles assigned, which is a legitimate state)
        if persist_result.genres_no_evidence > 0 {
            return JobOutcome::Success;
        }

        // Fallback: total_genres > 0 but all counters are 0
        // → classification completely failed (e.g. subworker down)
        JobOutcome::Failed(format!(
            "No genres produced results: total_genres={}, all counters zero (classification may have failed entirely)",
            persist_result.total_genres
        ))
    }

    pub(crate) async fn run_morning_update(
        &self,
        context: JobContext,
    ) -> Result<MorningUpdateOutcome> {
        let Some(permit) = self.try_acquire_morning_permit() else {
            return Ok(MorningUpdateOutcome::SkippedInFlight);
        };
        self.run_morning_update_locked(context, permit)
            .await
            .map(|letter_id| MorningUpdateOutcome::Completed { letter_id })
    }

    pub(crate) async fn run_morning_update_locked(
        &self,
        context: JobContext,
        _permit: tokio::sync::OwnedSemaphorePermit,
    ) -> Result<Uuid> {
        tracing::info!(job_id = %context.job_id, "running morning update job");
        // `execute_update`'s fetch stage creates the `recap_jobs` row with the
        // schema default `status='pending'`. Unlike the batch pipeline, the
        // morning pipeline never advances that row — so close it out here, or it
        // leaks one orphaned `pending` row every 30-min tick.
        let now = chrono::Utc::now();
        let outcome = self.morning_pipeline.execute_update(&context, now).await;
        let finalized =
            finalize_morning_job(self.recap_dao.as_ref(), context.job_id, outcome).await;
        match finalized {
            Ok((letter_id, completed_at)) => {
                crate::observability::surface_health::record_success(
                    self.pipeline.metrics(),
                    crate::observability::surface_health::SurfaceHealthTarget::MorningLetter,
                    completed_at,
                );
                Ok(letter_id)
            }
            Err(err) => {
                crate::observability::surface_health::record_failure(
                    self.pipeline.metrics(),
                    crate::observability::surface_health::SurfaceHealthTarget::MorningLetter,
                );
                Err(err)
            }
        }
    }

    /// Boot-time hygiene (CLAUDE.md rule 8): resolve the one resumable job
    /// (if any) and seal every other orphaned pending/running row as
    /// `failed`. See [`boot_time_resumable_target`] for the testable core.
    pub(crate) async fn resolve_boot_time_resumable_target(
        &self,
    ) -> Option<(Uuid, JobStatus, Option<String>, u32)> {
        let max_age = self.config.resumable_max_age_hours();
        boot_time_resumable_target(self.recap_dao.as_ref(), max_age).await
    }

    /// 保持期間より古いジョブを削除する。
    ///
    /// CASCADEにより、関連するrecap_job_articles、recap_stage_state等も自動削除される。
    /// Jobs with a card snapshot (`recap_card_snapshots`) are kept because cards / eval rows
    /// are INSERT-only golden data whose FKs have no CASCADE.
    pub(crate) async fn cleanup_old_jobs(&self) -> Result<u64> {
        let retention_days = self.config.job_retention_days();
        let deleted_count = self.recap_dao.delete_old_jobs(retention_days).await?;
        if deleted_count > 0 {
            tracing::info!(retention_days, deleted_count, "cleaned up old recap jobs");
        }
        Ok(deleted_count)
    }

    /// 分類評価を実行し、結果をrecap_system_metricsに保存する
    async fn run_classification_evaluation(&self, job_id: Uuid) -> Result<()> {
        tracing::info!(job_id = %job_id, "running classification evaluation");

        let request = EvaluateRequest {
            golden_data_path: None, // Use default path
            weights_path: None,
            use_bootstrap: self.config.classification_eval_use_bootstrap(),
            n_bootstrap: self.config.classification_eval_n_bootstrap(),
            use_cross_validation: self.config.classification_eval_use_cv(),
            n_folds: 5,        // Default value
            save_to_db: false, // We'll save to system_metrics ourselves
        };

        let eval_response = self
            .subworker_client
            .evaluate_genres(&request)
            .await
            .context("failed to call evaluation API")?;

        // Convert evaluation response to system metrics format
        let genre_count = eval_response.per_genre_metrics.len();
        let mut metrics = serde_json::json!({
            "accuracy": eval_response.accuracy,
            "macro_f1": eval_response.macro_f1,
            "micro_f1": eval_response.micro_f1,
            "hamming_loss": 0.0, // Not provided by evaluation API, set to 0.0
        });

        // Add per-genre metrics
        let mut per_genre: serde_json::Map<String, serde_json::Value> = serde_json::Map::new();
        for (genre, metric) in eval_response.per_genre_metrics {
            per_genre.insert(
                genre.clone(),
                serde_json::json!({
                    "precision": metric.precision,
                    "recall": metric.recall,
                    "f1-score": metric.f1,
                    "support": metric.support,
                    "threshold": metric.threshold.unwrap_or(0.5),
                }),
            );
        }
        metrics["per_genre"] = serde_json::Value::Object(per_genre);

        // Save to system_metrics
        self.recap_dao
            .save_system_metrics(job_id, "classification", &metrics)
            .await
            .context("failed to save classification metrics")?;

        tracing::info!(
            job_id = %job_id,
            accuracy = eval_response.accuracy,
            macro_f1 = eval_response.macro_f1,
            genre_count,
            "classification evaluation completed and saved"
        );

        Ok(())
    }
}

async fn record_morning_job_status(
    recap_dao: &dyn RecapDao,
    job_id: Uuid,
    status: JobStatus,
    last_stage: Option<&str>,
    reason: Option<&str>,
    failure_log_message: &'static str,
) {
    if let Err(dao_err) = recap_dao
        .update_job_status_with_history(job_id, status, last_stage, reason)
        .await
    {
        tracing::error!(%job_id, error = %dao_err, "{failure_log_message}");
    }
}

/// Seal the `recap_jobs` row a morning-update tick created, mirroring how
/// [`Scheduler::run_job`] seals batch jobs: success → [`JobStatus::MorningCompleted`],
/// failure → [`JobStatus::Failed`] (with the error chain as the reason). A DAO
/// write failure here is logged but never masks the pipeline's own result.
async fn finalize_morning_job<T>(
    recap_dao: &dyn RecapDao,
    job_id: Uuid,
    outcome: Result<T>,
) -> Result<T> {
    match outcome {
        Ok(value) => {
            record_morning_job_status(
                recap_dao,
                job_id,
                JobStatus::MorningCompleted,
                Some("persist"),
                None,
                "failed to mark morning update job completed",
            )
            .await;
            Ok(value)
        }
        Err(e) => {
            let reason = format!("{:#}", e);
            tracing::error!(%job_id, error = %reason, "morning update job execution failed");
            record_morning_job_status(
                recap_dao,
                job_id,
                JobStatus::Failed,
                None,
                Some(&reason),
                "failed to mark morning update job failed",
            )
            .await;
            Err(e)
        }
    }
}

async fn sweep_abandoned_jobs(recap_dao: &dyn RecapDao, keep_job_id: Option<Uuid>) {
    match recap_dao.mark_abandoned_jobs(keep_job_id).await {
        Ok(updated) if updated > 0 => tracing::info!(
            ?keep_job_id,
            marked_failed = updated,
            "sealed orphaned recap jobs as failed"
        ),
        Ok(_) => {}
        Err(err) => tracing::error!(error = %err, "boot-time hygiene: mark_abandoned_jobs failed"),
    }
}

/// Testable core of [`Scheduler::resolve_boot_time_resumable_target`].
///
/// A DB error from `find_resumable_job` must never fold into "no resumable
/// job" (CLAUDE.md rule 8) — doing so would let the unconditional
/// `mark_abandoned_jobs(None)` sweep below seal an undetected resumable job
/// as `failed` too, exactly the boot-time hygiene invariant the caller
/// (`BatchDaemon::run`) documents. On error we log loudly and skip the
/// sweep entirely this cycle, leaving hygiene to retry on the next boot.
async fn boot_time_resumable_target(
    recap_dao: &dyn RecapDao,
    max_age_hours: i64,
) -> Option<(Uuid, JobStatus, Option<String>, u32)> {
    let resumable_target = match recap_dao.find_resumable_job(max_age_hours).await {
        Ok(target) => target,
        Err(err) => {
            tracing::error!(
                error = %err,
                "boot-time hygiene: find_resumable_job failed — skipping mark_abandoned_jobs sweep this cycle to avoid sealing an undetected resumable job as failed"
            );
            return None;
        }
    };

    let keep_job_id = resumable_target.as_ref().map(|(id, _, _, _)| *id);
    sweep_abandoned_jobs(recap_dao, keep_job_id).await;

    resumable_target
}

#[cfg(test)]
mod tests {
    use super::*;

    /// RED→GREEN regression (rule 8): when there is no `failed` job to
    /// retry, `find_retry_target` must report `None` — never fabricate a
    /// target. This is the core of the fix for the fake `/admin/jobs/retry`
    /// endpoint, which previously always kicked off a disconnected fresh
    /// run and reported success regardless of whether anything had failed.
    #[tokio::test]
    async fn find_retry_target_returns_none_when_no_failed_job() {
        use crate::store::dao::mock::MockRecapDao;

        let dao = MockRecapDao::new();
        dao.set_find_most_recent_failed_job_result(Ok(None));

        let target = find_retry_target(&dao).await.expect("dao call succeeds");

        assert!(target.is_none(), "no failed job means nothing to retry");
    }

    /// When a failed job exists, its window_days must be reused for the
    /// retry — not silently dropped like the old empty-genres JobContext.
    #[tokio::test]
    async fn find_retry_target_reuses_window_days_of_failed_job() {
        use crate::store::dao::mock::MockRecapDao;

        let dao = MockRecapDao::new();
        let failed_job_id = Uuid::new_v4();
        dao.set_find_most_recent_failed_job_result(Ok(Some((
            failed_job_id,
            JobStatus::Failed,
            Some("dispatch".to_string()),
            3,
        ))));

        let target = find_retry_target(&dao).await.expect("dao call succeeds");

        assert_eq!(target, Some((failed_job_id, 3)));
    }

    #[test]
    fn build_retry_job_binds_knowledge_owner_when_emit_enabled() {
        use crate::config::ENV_MUTEX;

        let _lock = ENV_MUTEX
            .lock()
            .unwrap_or_else(std::sync::PoisonError::into_inner);
        let user_id = Uuid::new_v4();
        let tenant_id = Uuid::new_v4();
        let user_id_str = user_id.to_string();
        let tenant_id_str = tenant_id.to_string();

        let config = temp_env::with_vars(
            [
                (
                    "RECAP_DB_DSN",
                    Some("postgres://recap:recap@localhost:15432/recap"),
                ),
                ("NEWS_CREATOR_BASE_URL", Some("http://localhost:18001/")),
                ("SUBWORKER_BASE_URL", Some("http://localhost:18002/")),
                ("ALT_BACKEND_BASE_URL", Some("http://localhost:19000/")),
                ("RECAP_KNOWLEDGE_EMIT", Some("true")),
                (
                    "RECAP_KNOWLEDGE_SOVEREIGN_URL",
                    Some("http://localhost:19500"),
                ),
                ("RECAP_KNOWLEDGE_OWNER_USER_ID", Some(user_id_str.as_str())),
                (
                    "RECAP_KNOWLEDGE_OWNER_TENANT_ID",
                    Some(tenant_id_str.as_str()),
                ),
                ("RECAP_ADMIN_AUTH", Some("disabled")),
                ("MTLS_ALLOWED_PEERS", Some("disabled")),
                ("RECAP_EVAL_LISTENER", Some("disabled")),
                ("RECAP_CARDS_JOB", Some("disabled")),
                ("RECAP_THEMES_ENABLED", Some("false")),
                ("RECAP_GENRES", Some("ai,space")),
                ("RECAP_PRE_REFRESH_GRAPH_ENABLED", Some("false")),
                ("RECAP_FRESHNESS_THREE_DAY_RECAP_HOURS", Some("30")),
                ("RECAP_FRESHNESS_TOPIC_CARDS_HOURS", Some("30")),
                ("RECAP_FRESHNESS_MORNING_LETTER_HOURS", Some("3")),
            ],
            || Config::from_env().expect("config loads"),
        );

        let job_id = Uuid::new_v4();
        let job = build_retry_job(&config, job_id, 3);

        assert_eq!(job.job_id, job_id);
        assert!(job.genres().is_empty());
        assert_eq!(job.window_days(), 3);
        assert_eq!(job.trigger_source(), "user");
        assert_eq!(job.user_id(), Some(user_id));
        assert_eq!(job.tenant_id(), Some(tenant_id));
    }

    /// A transient DB error must propagate, not fold into "no failed job"
    /// (which would silently report `NoFailedJob` — itself an honest
    /// answer, but for the wrong reason, masking a DB outage as "nothing to
    /// retry").
    #[tokio::test]
    async fn find_retry_target_propagates_dao_error() {
        use crate::error::RecapError;
        use crate::store::dao::mock::MockRecapDao;

        let dao = MockRecapDao::new();
        dao.set_find_most_recent_failed_job_result(Err(RecapError::Db(
            "connection reset by peer".to_string(),
        )));

        let result = find_retry_target(&dao).await;

        assert!(
            result.is_err(),
            "DB error must propagate, not degrade to None"
        );
    }

    struct FakeJobRow {
        job_id: Uuid,
        status: JobStatus,
        last_stage: Option<String>,
        window_days: u32,
        trigger_source: &'static str,
    }

    fn mock_dao_with_job_rows(rows: &[FakeJobRow]) -> crate::store::dao::mock::MockRecapDao {
        use crate::store::dao::job::RecapDao as JobSqlDao;
        use crate::store::dao::mock::MockRecapDao;

        let dao = MockRecapDao::new();
        let selected = rows
            .iter()
            .find(|row| JobSqlDao::is_retryable_failed_job(&row.status, row.trigger_source))
            .map(|row| {
                (
                    row.job_id,
                    row.status.clone(),
                    row.last_stage.clone(),
                    row.window_days,
                )
            });
        dao.set_find_most_recent_failed_job_result(Ok(selected));
        dao
    }

    /// Admin retry (`POST /admin/jobs/retry`) always runs the full multi-genre
    /// batch `PipelineOrchestrator`, so it must only target failed batch recap
    /// jobs (`trigger_source` in `["system", "user"]`). When a newer morning
    /// update (`"morning"`, window 1) or topic-cards run (`"cards"` /
    /// `"cards_replay"`, window 3) has failed more recently than a failed batch
    /// job, the retry must skip the morning/cards rows and reuse the older
    /// batch job's window.
    #[tokio::test]
    async fn find_retry_target_skips_morning_and_targets_older_batch_job() {
        use crate::store::dao::job::RecapDao as JobSqlDao;

        let morning_job_id = Uuid::new_v4();
        let cards_job_id = Uuid::new_v4();
        let batch_job_id = Uuid::new_v4();
        // Ordered newest-first (`ORDER BY kicked_at DESC`).
        let rows = [
            FakeJobRow {
                job_id: morning_job_id,
                status: JobStatus::Failed,
                last_stage: Some("fetch".to_string()),
                window_days: 1,
                trigger_source: "morning",
            },
            FakeJobRow {
                job_id: cards_job_id,
                status: JobStatus::Failed,
                last_stage: Some("cards".to_string()),
                window_days: 3,
                trigger_source: "cards",
            },
            FakeJobRow {
                job_id: batch_job_id,
                status: JobStatus::Failed,
                last_stage: Some("dispatch".to_string()),
                window_days: 7,
                trigger_source: "system",
            },
        ];

        let dao = mock_dao_with_job_rows(&rows);
        let target = find_retry_target(&dao).await.expect("dao call succeeds");

        assert_eq!(
            target,
            Some((batch_job_id, 7)),
            "retry must target the older failed batch job (window 7), never window 1/3 from morning/cards"
        );

        let user_batch_job_id = Uuid::new_v4();
        let user_rows = [
            FakeJobRow {
                job_id: Uuid::new_v4(),
                status: JobStatus::Failed,
                last_stage: None,
                window_days: 3,
                trigger_source: "cards_replay",
            },
            FakeJobRow {
                job_id: user_batch_job_id,
                status: JobStatus::Failed,
                last_stage: Some("persist".to_string()),
                window_days: 7,
                trigger_source: "user",
            },
        ];
        let user_dao = mock_dao_with_job_rows(&user_rows);
        assert_eq!(
            find_retry_target(&user_dao)
                .await
                .expect("dao call succeeds"),
            Some((user_batch_job_id, 7))
        );

        let normalized_sql = JobSqlDao::FIND_MOST_RECENT_FAILED_JOB_SQL
            .split_whitespace()
            .collect::<Vec<_>>()
            .join(" ");
        assert!(
            normalized_sql.contains("trigger_source IN ('system', 'user')"),
            "SQL query must filter trigger_source to batch sources ('system', 'user'), got: {normalized_sql}"
        );
    }

    /// When the only failed rows are morning updates or topic-cards jobs,
    /// `find_retry_target` must return `None` (`RetryOutcome::NoFailedJob`),
    /// never a 1- or 3-day window from those pipelines.
    #[tokio::test]
    async fn find_retry_target_returns_none_when_only_morning_or_cards_failed() {
        let rows = [
            FakeJobRow {
                job_id: Uuid::new_v4(),
                status: JobStatus::Failed,
                last_stage: Some("fetch".to_string()),
                window_days: 1,
                trigger_source: "morning",
            },
            FakeJobRow {
                job_id: Uuid::new_v4(),
                status: JobStatus::Failed,
                last_stage: Some("cards".to_string()),
                window_days: 3,
                trigger_source: "cards",
            },
            FakeJobRow {
                job_id: Uuid::new_v4(),
                status: JobStatus::Failed,
                last_stage: None,
                window_days: 3,
                trigger_source: "cards_replay",
            },
        ];

        let dao = mock_dao_with_job_rows(&rows);
        let target = find_retry_target(&dao).await.expect("dao call succeeds");

        assert_eq!(
            target, None,
            "morning/cards failures alone must yield None (NoFailedJob)"
        );
    }

    /// Regression: `JobContext::new` and `new_with_window` must tag rows with
    /// `trigger_source = "system"` so the JST 02:00 batch daemon remains the
    /// only producer of auto-resumable rows.
    #[test]
    fn job_context_default_trigger_source_is_system() {
        let plain = JobContext::new(Uuid::new_v4(), vec!["ai".into()]);
        assert_eq!(plain.trigger_source(), "system");

        let windowed = JobContext::new_with_window(Uuid::new_v4(), vec!["ai".into()], 3);
        assert_eq!(windowed.trigger_source(), "system");
        assert_eq!(windowed.window_days(), 3);
    }

    /// Core of ADR-000709: morning_update Jobs MUST set
    /// `trigger_source = "morning"` so `find_resumable_job` (which filters
    /// `trigger_source = 'system'`) never picks them up as a batch Recap
    /// candidate after a crash.
    #[test]
    fn job_context_new_morning_update_marks_trigger_source_morning() {
        let ctx = JobContext::new_morning_update(Uuid::new_v4());
        assert_eq!(ctx.trigger_source(), "morning");
        assert_eq!(
            ctx.window_days(),
            1,
            "morning_update operates on a single overnight window"
        );
        assert!(
            ctx.genres().is_empty(),
            "morning_update needs no genre fan-out; genres must be empty"
        );
        assert!(
            ctx.current_stage.is_none(),
            "fresh context has no resume stage"
        );
    }

    /// `with_stage` preserves the existing `trigger_source` tag. Without this
    /// invariant a resumed morning_update row could be silently relabelled
    /// as 'system' when reconstructing a JobContext from DB state.
    #[test]
    fn job_context_with_stage_preserves_trigger_source() {
        let ctx = JobContext::new_morning_update(Uuid::new_v4()).with_stage("dedup".into());
        assert_eq!(ctx.trigger_source(), "morning");
        assert_eq!(ctx.current_stage.as_deref(), Some("dedup"));
    }

    /// `JobStatus::MorningCompleted` must round-trip through the textual form
    /// stored in `recap_jobs.status` (and accepted by the history CHECK
    /// constraint added alongside this status).
    #[test]
    fn job_status_morning_completed_round_trips_via_db_string() {
        assert_eq!(JobStatus::MorningCompleted.as_ref(), "morning_completed");
        assert_eq!(
            JobStatus::from_db_str("morning_completed"),
            JobStatus::MorningCompleted
        );
        assert!(JobStatus::MorningCompleted.is_terminal());
        // Unknown / future values still degrade to Failed, as before.
        assert_eq!(JobStatus::from_db_str("???"), JobStatus::Failed);
    }

    /// A morning-update tick that finishes cleanly must seal its `recap_jobs`
    /// row as `morning_completed` — otherwise the row stays at the schema
    /// default `pending` forever and a fresh one leaks every 30 minutes.
    #[tokio::test]
    async fn finalize_morning_job_seals_completed_on_success() {
        use crate::store::dao::mock::MockRecapDao;

        let dao = MockRecapDao::new();
        let job_id = Uuid::new_v4();
        let letter_id = Uuid::new_v4();

        let returned = finalize_morning_job(&dao, job_id, Ok(letter_id))
            .await
            .unwrap();
        assert_eq!(returned, letter_id);

        let transitions = dao.status_transitions();
        assert_eq!(transitions.len(), 1, "exactly one terminal transition");
        assert_eq!(transitions[0].job_id, job_id);
        assert_eq!(transitions[0].status, JobStatus::MorningCompleted);
        assert_eq!(transitions[0].last_stage.as_deref(), Some("persist"));
        assert!(transitions[0].reason.is_none());
    }

    /// A failed morning-update tick seals the row as `failed` with the error
    /// chain as the reason, and the original error still propagates so the
    /// daemon logs it.
    #[tokio::test]
    async fn finalize_morning_job_seals_failed_and_propagates_error() {
        use crate::store::dao::mock::MockRecapDao;

        let dao = MockRecapDao::new();
        let job_id = Uuid::new_v4();
        let err = anyhow!("news-creator unreachable");

        let result = finalize_morning_job::<Uuid>(&dao, job_id, Err(err)).await;
        assert!(result.is_err(), "pipeline error must propagate");
        assert!(
            format!("{:#}", result.unwrap_err()).contains("news-creator unreachable"),
            "original error chain preserved"
        );

        let transitions = dao.status_transitions();
        assert_eq!(transitions.len(), 1);
        assert_eq!(transitions[0].status, JobStatus::Failed);
        assert_eq!(
            transitions[0].reason.as_deref(),
            Some("news-creator unreachable")
        );
    }

    /// RED→GREEN regression (rule 8): a transient DB error from
    /// `find_resumable_job` must NOT be folded into "no resumable job".
    /// Before the fix, `daemon.rs` used `.ok().flatten()`, which collapsed
    /// `Err` and `Ok(None)` into the same `None` and then called
    /// `mark_abandoned_jobs(None)` unconditionally — sealing every
    /// pending/running row (including one that may have been genuinely
    /// resumable) as `failed` on a one-off DB hiccup. The fix must skip the
    /// sweep entirely when `find_resumable_job` errors.
    #[tokio::test]
    async fn boot_time_resumable_target_skips_sweep_on_find_resumable_job_error() {
        use crate::error::RecapError;
        use crate::store::dao::mock::MockRecapDao;

        let dao = MockRecapDao::new();
        dao.set_find_resumable_job_result(Err(RecapError::Db(
            "connection reset by peer".to_string(),
        )));

        let target = boot_time_resumable_target(&dao, 12).await;

        assert!(
            target.is_none(),
            "no resumable target should be returned on DB error"
        );
        assert!(
            dao.mark_abandoned_jobs_calls().is_empty(),
            "mark_abandoned_jobs must not be called this cycle when find_resumable_job errored, \
             or a transient DB hiccup would seal every in-flight job as failed"
        );
    }

    /// When there genuinely is no resumable job (`Ok(None)`), the sweep must
    /// still run — this is the legitimate "everything in-flight is orphaned"
    /// path.
    #[tokio::test]
    async fn boot_time_resumable_target_sweeps_all_when_none_resumable() {
        use crate::store::dao::mock::MockRecapDao;

        let dao = MockRecapDao::new();
        dao.set_find_resumable_job_result(Ok(None));

        let target = boot_time_resumable_target(&dao, 12).await;

        assert!(target.is_none());
        assert_eq!(dao.mark_abandoned_jobs_calls(), vec![None]);
    }

    /// When a resumable job is found, the sweep must run keeping exactly
    /// that job's id, and the resumable target must be returned to the
    /// caller so `BatchDaemon::run` can resume it.
    #[tokio::test]
    async fn boot_time_resumable_target_keeps_resumable_job_out_of_sweep() {
        use crate::store::dao::mock::MockRecapDao;

        let dao = MockRecapDao::new();
        let job_id = Uuid::new_v4();
        dao.set_find_resumable_job_result(Ok(Some((
            job_id,
            JobStatus::Running,
            Some("select".to_string()),
            3,
        ))));

        let target = boot_time_resumable_target(&dao, 12).await;

        assert_eq!(
            target,
            Some((job_id, JobStatus::Running, Some("select".to_string()), 3))
        );
        assert_eq!(dao.mark_abandoned_jobs_calls(), vec![Some(job_id)]);
    }

    /// Matches `Config::max_degraded_genre_ratio`'s default (0.5).
    const DEFAULT_MAX_DEGRADED_GENRE_RATIO: f64 = 0.5;

    /// Test: Job should be marked as Failed when genres_stored=0 but genres_failed>0
    #[test]
    fn test_job_marked_failed_when_no_genres_stored_with_failures() {
        let persist_result = PersistResult {
            job_id: Uuid::new_v4(),
            genres_stored: 0,
            genres_failed: 55,
            genres_skipped: 0,
            genres_no_evidence: 5,
            total_genres: 60,
        };

        let outcome =
            Scheduler::evaluate_job_outcome(&persist_result, DEFAULT_MAX_DEGRADED_GENRE_RATIO);

        match outcome {
            JobOutcome::Failed(reason) => {
                assert!(reason.contains("No genres were stored"));
                assert!(reason.contains("failed=55"));
            }
            JobOutcome::Success => {
                panic!("Expected job to be marked as Failed, but got Success");
            }
        }
    }

    /// Test: Job should be marked as Failed when genres_stored=0 but genres_skipped>0
    #[test]
    fn test_job_marked_failed_when_no_genres_stored_with_skipped() {
        let persist_result = PersistResult {
            job_id: Uuid::new_v4(),
            genres_stored: 0,
            genres_failed: 0,
            genres_skipped: 10,
            genres_no_evidence: 5,
            total_genres: 15,
        };

        let outcome =
            Scheduler::evaluate_job_outcome(&persist_result, DEFAULT_MAX_DEGRADED_GENRE_RATIO);

        match outcome {
            JobOutcome::Failed(reason) => {
                assert!(reason.contains("No genres were stored"));
                assert!(reason.contains("skipped=10"));
            }
            JobOutcome::Success => {
                panic!("Expected job to be marked as Failed, but got Success");
            }
        }
    }

    /// Test: Job should be marked as Completed when some genres are stored
    /// (partial success) and the degraded-genre ratio stays within
    /// tolerance. `genres_failed` (2) is deliberately kept under half of
    /// `dispatched` (genres_stored + genres_failed = 7) so this stays
    /// distinct from the degraded-genre-ratio-exceeded case covered by
    /// `test_job_marked_failed_when_degraded_genre_ratio_exceeds_threshold`.
    #[test]
    fn test_job_marked_completed_when_some_genres_stored() {
        let persist_result = PersistResult {
            job_id: Uuid::new_v4(),
            genres_stored: 5,
            genres_failed: 2,
            genres_skipped: 2,
            genres_no_evidence: 11,
            total_genres: 20,
        };

        let outcome =
            Scheduler::evaluate_job_outcome(&persist_result, DEFAULT_MAX_DEGRADED_GENRE_RATIO);

        match outcome {
            JobOutcome::Success => {
                // Expected
            }
            JobOutcome::Failed(reason) => {
                panic!(
                    "Expected job to be marked as Success, but got Failed: {}",
                    reason
                );
            }
        }
    }

    /// Test: Job should be marked as Completed when all genres have no evidence
    /// (this is a valid state - no articles in the time window)
    #[test]
    fn test_job_marked_completed_when_only_no_evidence() {
        let persist_result = PersistResult {
            job_id: Uuid::new_v4(),
            genres_stored: 0,
            genres_failed: 0,
            genres_skipped: 0,
            genres_no_evidence: 10,
            total_genres: 10,
        };

        let outcome =
            Scheduler::evaluate_job_outcome(&persist_result, DEFAULT_MAX_DEGRADED_GENRE_RATIO);

        match outcome {
            JobOutcome::Success => {
                // Expected - no evidence is a valid completion state
            }
            JobOutcome::Failed(reason) => {
                panic!(
                    "Expected job to be marked as Success, but got Failed: {}",
                    reason
                );
            }
        }
    }

    /// Test: Job should be marked as Completed when total_genres=0 (empty job)
    #[test]
    fn test_job_marked_completed_when_empty_job() {
        let persist_result = PersistResult {
            job_id: Uuid::new_v4(),
            genres_stored: 0,
            genres_failed: 0,
            genres_skipped: 0,
            genres_no_evidence: 0,
            total_genres: 0,
        };

        let outcome =
            Scheduler::evaluate_job_outcome(&persist_result, DEFAULT_MAX_DEGRADED_GENRE_RATIO);

        match outcome {
            JobOutcome::Success => {
                // Expected - empty job is valid
            }
            JobOutcome::Failed(reason) => {
                panic!(
                    "Expected job to be marked as Success, but got Failed: {}",
                    reason
                );
            }
        }
    }

    /// Test: Mixed scenario - genres_stored=0 with both failures and no_evidence
    #[test]
    fn test_job_marked_failed_with_mixed_failures_and_no_evidence() {
        let persist_result = PersistResult {
            job_id: Uuid::new_v4(),
            genres_stored: 0,
            genres_failed: 30,
            genres_skipped: 5,
            genres_no_evidence: 25,
            total_genres: 60,
        };

        let outcome =
            Scheduler::evaluate_job_outcome(&persist_result, DEFAULT_MAX_DEGRADED_GENRE_RATIO);

        match outcome {
            JobOutcome::Failed(reason) => {
                assert!(reason.contains("No genres were stored"));
                assert!(reason.contains("failed=30"));
                assert!(reason.contains("skipped=5"));
            }
            JobOutcome::Success => {
                panic!("Expected job to be marked as Failed, but got Success");
            }
        }
    }

    /// Test: Job should be marked as Failed when total_genres > 0
    /// but all counters are zero (classification completely failed, e.g. subworker down)
    #[test]
    fn test_job_marked_failed_when_all_counters_zero_but_genres_exist() {
        let persist_result = PersistResult {
            job_id: Uuid::new_v4(),
            genres_stored: 0,
            genres_failed: 0,
            genres_skipped: 0,
            genres_no_evidence: 0,
            total_genres: 30,
        };

        let outcome =
            Scheduler::evaluate_job_outcome(&persist_result, DEFAULT_MAX_DEGRADED_GENRE_RATIO);

        match outcome {
            JobOutcome::Failed(reason) => {
                assert!(
                    reason.contains("classification"),
                    "Expected reason to mention classification, got: {reason}"
                );
            }
            JobOutcome::Success => {
                panic!("Expected Failed when all counters are zero but total_genres > 0");
            }
        }
    }

    /// RED→GREEN regression: a job that stores *some* genres but degrades
    /// the majority of its dispatched genres is a quality collapse, not a
    /// partial success. Before this fix, `genres_stored > 0` short-circuited
    /// straight to `Success` regardless of how many genres failed — a
    /// stalled/overloaded news-creator degrading 27 of 31 genres to "Missing
    /// from batch response" while 4 happened to succeed was reported as a
    /// clean `completed` job.
    #[test]
    fn test_job_marked_failed_when_degraded_genre_ratio_exceeds_threshold() {
        let persist_result = PersistResult {
            job_id: Uuid::new_v4(),
            genres_stored: 4,
            genres_failed: 27,
            genres_skipped: 0,
            genres_no_evidence: 0,
            total_genres: 31,
        };

        let outcome =
            Scheduler::evaluate_job_outcome(&persist_result, DEFAULT_MAX_DEGRADED_GENRE_RATIO);

        match outcome {
            JobOutcome::Failed(reason) => {
                assert!(
                    reason.contains("egraded") || reason.contains("ratio"),
                    "reason should explain the degraded-genre-ratio gate, got: {reason}"
                );
            }
            JobOutcome::Success => {
                panic!(
                    "expected Failed: 27 of 31 dispatched genres failed (ratio 0.87 > 0.5), \
                     despite 4 genres stored"
                );
            }
        }
    }

    /// Companion: a job comfortably under the degraded-genre-ratio threshold
    /// stays `completed`, even though some genres did fail — partial success
    /// within tolerance must not become a false failure.
    #[test]
    fn test_job_marked_completed_when_degraded_genre_ratio_within_threshold() {
        let persist_result = PersistResult {
            job_id: Uuid::new_v4(),
            genres_stored: 20,
            genres_failed: 5,
            genres_skipped: 0,
            genres_no_evidence: 0,
            total_genres: 25,
        };

        let outcome =
            Scheduler::evaluate_job_outcome(&persist_result, DEFAULT_MAX_DEGRADED_GENRE_RATIO);

        match outcome {
            JobOutcome::Success => {}
            JobOutcome::Failed(reason) => {
                panic!(
                    "expected Success: 5 of 25 dispatched genres failed (ratio 0.2 <= 0.5), got Failed: {reason}"
                );
            }
        }
    }

    struct UnreachableFetch;
    #[async_trait::async_trait]
    impl crate::pipeline::fetch::FetchStage for UnreachableFetch {
        async fn fetch(
            &self,
            _job: &JobContext,
        ) -> crate::error::Result<crate::pipeline::fetch::FetchedCorpus> {
            unreachable!()
        }
    }

    struct UnreachablePreprocess;
    #[async_trait::async_trait]
    impl crate::pipeline::preprocess::PreprocessStage for UnreachablePreprocess {
        async fn preprocess(
            &self,
            _job: &JobContext,
            _corpus: crate::pipeline::fetch::FetchedCorpus,
        ) -> Result<crate::pipeline::preprocess::PreprocessedCorpus> {
            unreachable!()
        }
    }

    struct UnreachableDedup;
    #[async_trait::async_trait]
    impl crate::pipeline::dedup::DedupStage for UnreachableDedup {
        async fn deduplicate(
            &self,
            _job: &JobContext,
            _corpus: crate::pipeline::preprocess::PreprocessedCorpus,
        ) -> Result<crate::pipeline::dedup::DeduplicatedCorpus> {
            unreachable!()
        }
    }

    struct NoopGenre;
    #[async_trait::async_trait]
    impl crate::pipeline::genre::GenreStage for NoopGenre {
        async fn assign(
            &self,
            _job: &JobContext,
            _corpus: crate::pipeline::dedup::DeduplicatedCorpus,
        ) -> Result<crate::pipeline::genre::GenreBundle> {
            unreachable!()
        }

        async fn update_config(
            &self,
            _overrides: &crate::pipeline::graph_override::GraphOverrideSettings,
        ) {
        }
    }

    struct UnreachableSelect;
    #[async_trait::async_trait]
    impl crate::pipeline::select::SelectStage for UnreachableSelect {
        async fn select(
            &self,
            _job: &JobContext,
            _bundle: crate::pipeline::genre::GenreBundle,
        ) -> Result<crate::pipeline::select::SelectedSummary> {
            unreachable!()
        }
    }

    struct UnreachableDispatch;
    #[async_trait::async_trait]
    impl crate::pipeline::dispatch::DispatchStage for UnreachableDispatch {
        async fn dispatch(
            &self,
            _job: &JobContext,
            _evidence: crate::pipeline::evidence::EvidenceBundle,
        ) -> crate::error::Result<crate::pipeline::dispatch::DispatchResult> {
            unreachable!()
        }
    }

    struct StubSuccessPersist;
    #[async_trait::async_trait]
    impl crate::pipeline::persist::PersistStage for StubSuccessPersist {
        async fn persist(
            &self,
            job: &JobContext,
            _result: crate::pipeline::dispatch::DispatchResult,
        ) -> crate::error::Result<PersistResult> {
            Ok(PersistResult {
                job_id: job.job_id,
                genres_stored: 1,
                genres_failed: 0,
                genres_skipped: 0,
                genres_no_evidence: 0,
                total_genres: 1,
            })
        }
    }

    fn build_three_day_test_scheduler(
        dao: Arc<crate::store::dao::mock::MockRecapDao>,
        metrics: Arc<crate::observability::metrics::Metrics>,
    ) -> Scheduler {
        use crate::{
            clients::NewsCreatorClient,
            config::ENV_MUTEX,
            queue::{ClassificationJobQueue, QueueStore},
        };
        use sqlx::postgres::PgPoolOptions;

        let config = {
            let _lock = ENV_MUTEX
                .lock()
                .unwrap_or_else(std::sync::PoisonError::into_inner);
            temp_env::with_vars(
                [
                    (
                        "RECAP_DB_DSN",
                        Some("postgres://recap:recap@localhost:5555/recap_db"),
                    ),
                    ("NEWS_CREATOR_BASE_URL", Some("http://localhost:8001/")),
                    ("SUBWORKER_BASE_URL", Some("http://localhost:8002/")),
                    ("ALT_BACKEND_BASE_URL", Some("http://localhost:9000/")),
                    ("RECAP_KNOWLEDGE_EMIT", Some("false")),
                    ("RECAP_ADMIN_AUTH", Some("disabled")),
                    ("MTLS_ALLOWED_PEERS", Some("disabled")),
                    ("RECAP_EVAL_LISTENER", Some("disabled")),
                    ("RECAP_CARDS_JOB", Some("disabled")),
                    ("RECAP_THEMES_ENABLED", Some("false")),
                    ("RECAP_PRE_REFRESH_GRAPH_ENABLED", Some("false")),
                    ("CLASSIFICATION_EVAL_ENABLED", Some("false")),
                    ("RECAP_FRESHNESS_THREE_DAY_RECAP_HOURS", Some("30")),
                    ("RECAP_FRESHNESS_TOPIC_CARDS_HOURS", Some("30")),
                    ("RECAP_FRESHNESS_MORNING_LETTER_HOURS", Some("3")),
                    ("MTLS_ENFORCE", None),
                ],
                || Arc::new(Config::from_env().expect("config loads")),
            )
        };

        let recap_dao: Arc<dyn RecapDao> = dao;
        let subworker = Arc::new(
            SubworkerClient::new(
                config.subworker_base_url(),
                config.min_documents_per_genre(),
                None,
            )
            .expect("subworker client"),
        );
        let news_creator = Arc::new(NewsCreatorClient::new_for_test(
            config.news_creator_base_url(),
        ));
        let pool = PgPoolOptions::new()
            .connect_lazy("postgres://recap:recap@localhost:5555/recap_db")
            .expect("lazy pool");
        let classification_queue = Arc::new(ClassificationJobQueue::new(
            QueueStore::new(pool),
            (*subworker).clone(),
            0,
            10,
            3,
            1000,
        ));

        let pipeline = Arc::new(
            PipelineOrchestrator::builder(Arc::clone(&config))
                .with_fetch_stage(Arc::new(UnreachableFetch))
                .with_preprocess_stage(Arc::new(UnreachablePreprocess))
                .with_dedup_stage(Arc::new(UnreachableDedup))
                .with_genre_stage(Arc::new(NoopGenre))
                .with_select_stage(Arc::new(UnreachableSelect))
                .with_dispatch_stage(Arc::new(UnreachableDispatch))
                .with_persist_stage(Arc::new(StubSuccessPersist))
                .with_metrics(metrics)
                .build(
                    Arc::clone(&recap_dao),
                    Arc::clone(&subworker),
                    classification_queue,
                    None,
                )
                .expect("pipeline builds"),
        );
        let morning_pipeline = {
            let _lock = ENV_MUTEX
                .lock()
                .unwrap_or_else(std::sync::PoisonError::into_inner);
            temp_env::with_vars([("MTLS_ENFORCE", None::<&str>)], || {
                Arc::new(
                    MorningPipeline::new(
                        Arc::clone(&config),
                        Arc::clone(&recap_dao),
                        news_creator,
                        Arc::clone(&subworker),
                    )
                    .expect("morning pipeline builds"),
                )
            })
        };
        Scheduler::new(pipeline, morning_pipeline, config, recap_dao, subworker)
    }

    async fn save_stub_dispatch_state(dao: &crate::store::dao::mock::MockRecapDao, job_id: Uuid) {
        let dispatch_state = crate::pipeline::dispatch::DispatchResult {
            job_id,
            genre_results: std::collections::HashMap::new(),
            success_count: 1,
            failure_count: 0,
            all_genres: vec!["ai".to_string()],
        }
        .to_lightweight();
        dao.save_stage_state(
            job_id,
            "dispatch",
            &serde_json::to_value(&dispatch_state).expect("serialize dispatch state"),
        )
        .await
        .expect("save dispatch state");
    }

    #[tokio::test]
    async fn run_job_three_day_does_not_substitute_wall_clock_and_records_completion_write_failure()
    {
        use crate::{
            observability::{
                metrics::Metrics,
                surface_health::{SurfaceHealthTarget, record_success},
            },
            store::{dao::mock::MockRecapDao, models::RecapJob},
        };
        use chrono::{DateTime, Duration, Utc};
        use prometheus::Registry;

        let dao = Arc::new(MockRecapDao::new());
        let unrelated_window_end = DateTime::parse_from_rfc3339("2026-01-20T00:00:00Z")
            .unwrap()
            .with_timezone(&Utc);
        dao.set_latest_completed_job(Some(RecapJob {
            job_id: Uuid::new_v4(),
            started_at: unrelated_window_end - Duration::days(3),
            window_start: unrelated_window_end - Duration::days(3),
            window_end: unrelated_window_end,
            total_articles: Some(10),
        }));

        let metrics = Arc::new(Metrics::new(Registry::new().into()).expect("metrics"));
        let seeded_ts = DateTime::parse_from_rfc3339("2026-01-25T12:00:00Z")
            .unwrap()
            .with_timezone(&Utc);
        record_success(&metrics, SurfaceHealthTarget::ThreeDayRecap, seeded_ts);

        let scheduler = build_three_day_test_scheduler(Arc::clone(&dao), Arc::clone(&metrics));

        let job_id_1 = Uuid::new_v4();
        save_stub_dispatch_state(&dao, job_id_1).await;
        let ctx_1 = JobContext::new_with_window(job_id_1, vec!["ai".to_string()], 3)
            .with_stage("dispatch".to_string());
        scheduler
            .run_job(ctx_1)
            .await
            .expect("3-day job should succeed");

        let gauge_after_missing_output_ts = metrics
            .surface_last_success_timestamp_seconds
            .with_label_values(&[SurfaceHealthTarget::ThreeDayRecap.as_str()])
            .get();
        assert_eq!(
            gauge_after_missing_output_ts,
            seeded_ts.timestamp() as f64,
            "when this job has no recap_outputs.created_at, last_success must stay unchanged and never use latest_completed_job.window_end or Utc::now()"
        );

        let job_id_ok = Uuid::new_v4();
        let completed_at = DateTime::parse_from_rfc3339("2026-01-26T04:15:00Z")
            .unwrap()
            .with_timezone(&Utc);
        dao.set_job_completed_at(job_id_ok, Ok(Some(completed_at)));
        save_stub_dispatch_state(&dao, job_id_ok).await;
        let ctx_ok = JobContext::new_with_window(job_id_ok, vec!["ai".to_string()], 3)
            .with_stage("dispatch".to_string());
        scheduler
            .run_job(ctx_ok)
            .await
            .expect("3-day job with output timestamp should succeed");
        assert_eq!(
            metrics
                .surface_last_success_timestamp_seconds
                .with_label_values(&[SurfaceHealthTarget::ThreeDayRecap.as_str()])
                .get(),
            completed_at.timestamp() as f64,
            "3-day job must record MAX(recap_outputs.created_at) of this job"
        );

        let job_id_2 = Uuid::new_v4();
        save_stub_dispatch_state(&dao, job_id_2).await;
        dao.set_update_job_status_with_history_error("simulated status write failure");
        let ctx_2 = JobContext::new_with_window(job_id_2, vec!["ai".to_string()], 3)
            .with_stage("dispatch".to_string());
        let err = scheduler
            .run_job(ctx_2)
            .await
            .expect_err("status write failure must propagate");
        assert!(format!("{err:#}").contains("simulated status write failure"));
        assert_eq!(
            metrics.jobs_failed.get(),
            1.0,
            "jobs_failed must increment when update_job_status_with_history(Completed) fails"
        );
        assert_eq!(
            metrics
                .surface_consecutive_failures
                .with_label_values(&[SurfaceHealthTarget::ThreeDayRecap.as_str()])
                .get(),
            1.0,
            "surface_consecutive_failures must increment when update_job_status_with_history(Completed) fails"
        );
    }

    #[tokio::test]
    async fn run_morning_update_returns_skipped_in_flight_without_failure_or_surface_health_mutation()
     {
        use crate::{
            observability::{
                metrics::Metrics,
                surface_health::{SurfaceHealthTarget, record_success},
            },
            store::dao::mock::MockRecapDao,
        };
        use chrono::{DateTime, Utc};
        use prometheus::Registry;
        use std::sync::Mutex;

        #[derive(Clone, Default)]
        struct BufWriter(Arc<Mutex<Vec<u8>>>);
        impl std::io::Write for BufWriter {
            fn write(&mut self, buf: &[u8]) -> std::io::Result<usize> {
                self.0.lock().unwrap().extend_from_slice(buf);
                Ok(buf.len())
            }
            fn flush(&mut self) -> std::io::Result<()> {
                Ok(())
            }
        }

        let dao = Arc::new(MockRecapDao::new());
        let metrics = Arc::new(Metrics::new(Registry::new().into()).expect("metrics"));
        let seeded_ts = DateTime::parse_from_rfc3339("2026-01-26T01:00:00Z")
            .unwrap()
            .with_timezone(&Utc);
        record_success(&metrics, SurfaceHealthTarget::MorningLetter, seeded_ts);

        let scheduler = build_three_day_test_scheduler(Arc::clone(&dao), Arc::clone(&metrics));
        let _held = scheduler
            .try_acquire_morning_permit()
            .expect("initial morning permit should be available");

        let job_id = Uuid::new_v4();
        let outcome = scheduler
            .run_morning_update(JobContext::new_morning_update(job_id))
            .await
            .expect("in-flight morning tick must return SkippedInFlight, not Err");
        assert_eq!(outcome, MorningUpdateOutcome::SkippedInFlight);
        assert_eq!(metrics.jobs_failed.get(), 0.0);
        assert_eq!(
            metrics
                .surface_consecutive_failures
                .with_label_values(&[SurfaceHealthTarget::MorningLetter.as_str()])
                .get(),
            0.0
        );
        assert_eq!(
            metrics
                .surface_last_success_timestamp_seconds
                .with_label_values(&[SurfaceHealthTarget::MorningLetter.as_str()])
                .get(),
            seeded_ts.timestamp() as f64
        );
        assert!(dao.status_transitions().is_empty());

        let buf = BufWriter::default();
        let writer = buf.clone();
        let subscriber = tracing_subscriber::fmt()
            .with_max_level(tracing::Level::INFO)
            .without_time()
            .with_writer(move || writer.clone())
            .finish();
        tracing::subscriber::with_default(subscriber, || {
            crate::scheduler::daemon::log_morning_update_outcome(job_id, Ok(outcome));
        });

        let captured = String::from_utf8(buf.0.lock().unwrap().clone()).expect("utf8");
        assert_eq!(captured.lines().count(), 1, "got: {captured}");
        assert!(captured.contains("INFO"));
        assert!(!captured.contains("ERROR"));
        assert!(captured.contains("morning_update_skipped_in_flight"));
    }

    struct FailingFetchStage;
    #[async_trait::async_trait]
    impl crate::pipeline::fetch::FetchStage for FailingFetchStage {
        async fn fetch(
            &self,
            _job: &JobContext,
        ) -> crate::error::Result<crate::pipeline::fetch::FetchedCorpus> {
            Err(crate::error::RecapError::Fetch(
                "simulated fetch failure".to_string(),
            ))
        }
    }

    struct AllFailedPersistStage;
    #[async_trait::async_trait]
    impl crate::pipeline::persist::PersistStage for AllFailedPersistStage {
        async fn persist(
            &self,
            job: &JobContext,
            _result: crate::pipeline::dispatch::DispatchResult,
        ) -> crate::error::Result<PersistResult> {
            Ok(PersistResult {
                job_id: job.job_id,
                genres_stored: 0,
                genres_failed: 3,
                genres_skipped: 0,
                genres_no_evidence: 0,
                total_genres: 3,
            })
        }
    }

    fn build_custom_test_scheduler(
        dao: Arc<crate::store::dao::mock::MockRecapDao>,
        metrics: Arc<crate::observability::metrics::Metrics>,
        fetch_stage: Arc<dyn crate::pipeline::fetch::FetchStage>,
        persist_stage: Arc<dyn crate::pipeline::persist::PersistStage>,
        classification_eval_enabled: bool,
        subworker_url: Option<String>,
    ) -> Scheduler {
        use crate::{
            clients::NewsCreatorClient,
            config::ENV_MUTEX,
            queue::{ClassificationJobQueue, QueueStore},
        };
        use sqlx::postgres::PgPoolOptions;

        let subworker_base = subworker_url.unwrap_or_else(|| "http://localhost:8002/".to_string());
        let eval_flag = if classification_eval_enabled {
            "true"
        } else {
            "false"
        };

        let config = {
            let _lock = ENV_MUTEX
                .lock()
                .unwrap_or_else(std::sync::PoisonError::into_inner);
            temp_env::with_vars(
                [
                    (
                        "RECAP_DB_DSN",
                        Some("postgres://recap:recap@localhost:5555/recap_db"),
                    ),
                    ("NEWS_CREATOR_BASE_URL", Some("http://localhost:8001/")),
                    ("SUBWORKER_BASE_URL", Some(subworker_base.as_str())),
                    ("ALT_BACKEND_BASE_URL", Some("http://localhost:9000/")),
                    ("RECAP_KNOWLEDGE_EMIT", Some("false")),
                    ("RECAP_ADMIN_AUTH", Some("disabled")),
                    ("MTLS_ALLOWED_PEERS", Some("disabled")),
                    ("RECAP_EVAL_LISTENER", Some("disabled")),
                    ("RECAP_CARDS_JOB", Some("disabled")),
                    ("RECAP_THEMES_ENABLED", Some("false")),
                    ("RECAP_PRE_REFRESH_GRAPH_ENABLED", Some("false")),
                    ("CLASSIFICATION_EVAL_ENABLED", Some(eval_flag)),
                    ("RECAP_FRESHNESS_THREE_DAY_RECAP_HOURS", Some("30")),
                    ("RECAP_FRESHNESS_TOPIC_CARDS_HOURS", Some("30")),
                    ("RECAP_FRESHNESS_MORNING_LETTER_HOURS", Some("3")),
                    ("MTLS_ENFORCE", None),
                ],
                || Arc::new(Config::from_env().expect("config loads")),
            )
        };

        let recap_dao: Arc<dyn RecapDao> = dao;
        let subworker = Arc::new(
            SubworkerClient::new(
                config.subworker_base_url(),
                config.min_documents_per_genre(),
                None,
            )
            .expect("subworker client"),
        );
        let news_creator = Arc::new(NewsCreatorClient::new_for_test(
            config.news_creator_base_url(),
        ));
        let pool = PgPoolOptions::new()
            .connect_lazy("postgres://recap:recap@localhost:5555/recap_db")
            .expect("lazy pool");
        let classification_queue = Arc::new(ClassificationJobQueue::new(
            QueueStore::new(pool),
            (*subworker).clone(),
            0,
            10,
            3,
            1000,
        ));

        let pipeline = Arc::new(
            PipelineOrchestrator::builder(Arc::clone(&config))
                .with_fetch_stage(fetch_stage)
                .with_preprocess_stage(Arc::new(UnreachablePreprocess))
                .with_dedup_stage(Arc::new(UnreachableDedup))
                .with_genre_stage(Arc::new(NoopGenre))
                .with_select_stage(Arc::new(UnreachableSelect))
                .with_dispatch_stage(Arc::new(UnreachableDispatch))
                .with_persist_stage(persist_stage)
                .with_metrics(metrics)
                .build(
                    Arc::clone(&recap_dao),
                    Arc::clone(&subworker),
                    classification_queue,
                    None,
                )
                .expect("pipeline builds"),
        );
        let morning_pipeline = {
            let _lock = ENV_MUTEX
                .lock()
                .unwrap_or_else(std::sync::PoisonError::into_inner);
            temp_env::with_vars([("MTLS_ENFORCE", None::<&str>)], || {
                Arc::new(
                    MorningPipeline::new(
                        Arc::clone(&config),
                        Arc::clone(&recap_dao),
                        news_creator,
                        Arc::clone(&subworker),
                    )
                    .expect("morning pipeline builds"),
                )
            })
        };
        Scheduler::new(pipeline, morning_pipeline, config, recap_dao, subworker)
    }

    #[tokio::test]
    async fn run_job_locked_success_records_running_then_completed_for_seven_day_job() {
        use crate::{
            observability::{
                metrics::Metrics,
                surface_health::{SurfaceHealthTarget, record_success},
            },
            store::dao::mock::MockRecapDao,
        };
        use chrono::{DateTime, Utc};
        use prometheus::Registry;

        let dao = Arc::new(MockRecapDao::new());
        let metrics = Arc::new(Metrics::new(Registry::new().into()).expect("metrics"));
        let seeded_ts = DateTime::parse_from_rfc3339("2026-01-25T12:00:00Z")
            .unwrap()
            .with_timezone(&Utc);
        record_success(&metrics, SurfaceHealthTarget::ThreeDayRecap, seeded_ts);

        let scheduler = build_three_day_test_scheduler(Arc::clone(&dao), Arc::clone(&metrics));
        let job_id = Uuid::new_v4();
        save_stub_dispatch_state(&dao, job_id).await;

        let permit = scheduler
            .try_acquire_run_permit()
            .expect("run permit available");
        let ctx = JobContext::new_with_window(job_id, vec!["ai".to_string()], 7)
            .with_stage("dispatch".to_string());
        scheduler
            .run_job_locked(ctx, permit)
            .await
            .expect("7-day job should succeed");

        let transitions = dao.status_transitions();
        assert_eq!(transitions.len(), 2);
        assert_eq!(transitions[0].job_id, job_id);
        assert_eq!(transitions[0].status, JobStatus::Running);
        assert_eq!(transitions[0].last_stage.as_deref(), Some("persist"));
        assert_eq!(transitions[1].job_id, job_id);
        assert_eq!(transitions[1].status, JobStatus::Completed);
        assert!(transitions[1].last_stage.is_none());
        assert!(transitions[1].reason.is_none());

        assert!((metrics.jobs_completed.get() - 1.0).abs() < f64::EPSILON);
        assert!((metrics.jobs_failed.get() - 0.0).abs() < f64::EPSILON);
        assert!(
            (metrics
                .surface_last_success_timestamp_seconds
                .with_label_values(&[SurfaceHealthTarget::ThreeDayRecap.as_str()])
                .get()
                - seeded_ts.timestamp() as f64)
                .abs()
                < f64::EPSILON,
            "7-day job must not mutate ThreeDayRecap surface health"
        );
    }

    #[tokio::test]
    async fn run_job_locked_three_day_completion_at_error_keeps_surface_health_unchanged() {
        use crate::{
            error::RecapError,
            observability::{
                metrics::Metrics,
                surface_health::{SurfaceHealthTarget, record_success},
            },
            store::dao::mock::MockRecapDao,
        };
        use chrono::{DateTime, Utc};
        use prometheus::Registry;

        let dao = Arc::new(MockRecapDao::new());
        let metrics = Arc::new(Metrics::new(Registry::new().into()).expect("metrics"));
        let seeded_ts = DateTime::parse_from_rfc3339("2026-01-25T12:00:00Z")
            .unwrap()
            .with_timezone(&Utc);
        record_success(&metrics, SurfaceHealthTarget::ThreeDayRecap, seeded_ts);

        let scheduler = build_three_day_test_scheduler(Arc::clone(&dao), Arc::clone(&metrics));
        let job_id = Uuid::new_v4();
        dao.set_job_completed_at(job_id, Err(RecapError::Db("query error".to_string())));
        save_stub_dispatch_state(&dao, job_id).await;

        let permit = scheduler
            .try_acquire_run_permit()
            .expect("run permit available");
        let ctx = JobContext::new_with_window(job_id, vec!["ai".to_string()], 3)
            .with_stage("dispatch".to_string());
        scheduler
            .run_job_locked(ctx, permit)
            .await
            .expect("get_job_completed_at error must not fail completed job");

        assert!((metrics.jobs_completed.get() - 1.0).abs() < f64::EPSILON);
        assert!(
            (metrics
                .surface_last_success_timestamp_seconds
                .with_label_values(&[SurfaceHealthTarget::ThreeDayRecap.as_str()])
                .get()
                - seeded_ts.timestamp() as f64)
                .abs()
                < f64::EPSILON
        );
    }

    #[tokio::test]
    async fn run_job_locked_records_failed_status_and_persist_task_when_job_outcome_fails() {
        use crate::{
            observability::{metrics::Metrics, surface_health::SurfaceHealthTarget},
            store::dao::mock::MockRecapDao,
        };
        use prometheus::Registry;

        let dao = Arc::new(MockRecapDao::new());
        let metrics = Arc::new(Metrics::new(Registry::new().into()).expect("metrics"));
        let scheduler = build_custom_test_scheduler(
            Arc::clone(&dao),
            Arc::clone(&metrics),
            Arc::new(UnreachableFetch),
            Arc::new(AllFailedPersistStage),
            false,
            None,
        );

        let job_3d = Uuid::new_v4();
        save_stub_dispatch_state(&dao, job_3d).await;
        let err_3d = scheduler
            .run_job(
                JobContext::new_with_window(job_3d, vec!["ai".to_string()], 3)
                    .with_stage("dispatch".to_string()),
            )
            .await
            .expect_err("all-failed persist must fail job");
        assert!(err_3d.to_string().contains("No genres were stored"));

        let transitions = dao.status_transitions();
        assert_eq!(transitions.len(), 2);
        assert_eq!(transitions[0].status, JobStatus::Running);
        assert_eq!(transitions[1].status, JobStatus::Failed);
        assert!(
            transitions[1]
                .reason
                .as_deref()
                .unwrap_or_default()
                .contains("No genres were stored")
        );

        let failed_tasks = dao.failed_tasks();
        assert_eq!(failed_tasks.len(), 1);
        assert_eq!(failed_tasks[0].job_id, job_3d);
        assert_eq!(failed_tasks[0].stage, "persist");
        assert!((metrics.jobs_failed.get() - 1.0).abs() < f64::EPSILON);
        assert!(
            (metrics
                .surface_consecutive_failures
                .with_label_values(&[SurfaceHealthTarget::ThreeDayRecap.as_str()])
                .get()
                - 1.0)
                .abs()
                < f64::EPSILON
        );

        let job_7d = Uuid::new_v4();
        save_stub_dispatch_state(&dao, job_7d).await;
        let err_7d = scheduler
            .run_job(
                JobContext::new_with_window(job_7d, vec!["ai".to_string()], 7)
                    .with_stage("dispatch".to_string()),
            )
            .await
            .expect_err("all-failed persist must fail 7-day job");
        assert!(err_7d.to_string().contains("No genres were stored"));
        assert!((metrics.jobs_failed.get() - 2.0).abs() < f64::EPSILON);
        assert!(
            (metrics
                .surface_consecutive_failures
                .with_label_values(&[SurfaceHealthTarget::ThreeDayRecap.as_str()])
                .get()
                - 1.0)
                .abs()
                < f64::EPSILON,
            "7-day failure must not increment ThreeDayRecap surface failures"
        );
    }

    #[tokio::test]
    async fn run_job_locked_records_pipeline_failure_with_and_without_current_stage() {
        use crate::{
            observability::{metrics::Metrics, surface_health::SurfaceHealthTarget},
            store::dao::mock::MockRecapDao,
        };
        use prometheus::Registry;

        let dao = Arc::new(MockRecapDao::new());
        let metrics = Arc::new(Metrics::new(Registry::new().into()).expect("metrics"));
        let scheduler = build_custom_test_scheduler(
            Arc::clone(&dao),
            Arc::clone(&metrics),
            Arc::new(FailingFetchStage),
            Arc::new(StubSuccessPersist),
            false,
            None,
        );

        let job_resumed = Uuid::new_v4();
        let err_resumed = scheduler
            .run_job(
                JobContext::new_with_window(job_resumed, vec!["ai".to_string()], 3)
                    .with_stage("dispatch".to_string()),
            )
            .await
            .expect_err("missing saved stage state must fail");
        assert!(
            format!("{err_resumed:#}").contains("State not found for stage: dispatch"),
            "{err_resumed:#}"
        );

        let job_fresh = Uuid::new_v4();
        let err_fresh = scheduler
            .run_job(JobContext::new_with_window(
                job_fresh,
                vec!["ai".to_string()],
                7,
            ))
            .await
            .expect_err("fetch failure must fail fresh job");
        assert!(format!("{err_fresh:#}").contains("simulated fetch failure"));

        let transitions = dao.status_transitions();
        assert_eq!(transitions.len(), 2);
        assert_eq!(transitions[0].job_id, job_resumed);
        assert_eq!(transitions[0].status, JobStatus::Failed);
        assert_eq!(transitions[1].job_id, job_fresh);
        assert_eq!(transitions[1].status, JobStatus::Failed);

        let failed_tasks = dao.failed_tasks();
        assert_eq!(failed_tasks.len(), 2);
        assert_eq!(failed_tasks[0].stage, "dispatch");
        assert_eq!(failed_tasks[1].stage, "pipeline_execution");
        assert!((metrics.jobs_failed.get() - 2.0).abs() < f64::EPSILON);
        assert!(
            (metrics
                .surface_consecutive_failures
                .with_label_values(&[SurfaceHealthTarget::ThreeDayRecap.as_str()])
                .get()
                - 1.0)
                .abs()
                < f64::EPSILON
        );
    }

    #[tokio::test]
    async fn run_job_rejects_when_run_permit_is_already_held() {
        use crate::{observability::metrics::Metrics, store::dao::mock::MockRecapDao};
        use prometheus::Registry;

        let dao = Arc::new(MockRecapDao::new());
        let metrics = Arc::new(Metrics::new(Registry::new().into()).expect("metrics"));
        let scheduler = build_three_day_test_scheduler(Arc::clone(&dao), Arc::clone(&metrics));

        let _held = scheduler
            .try_acquire_run_permit()
            .expect("initial run permit should succeed");
        let job_id = Uuid::new_v4();
        let err = scheduler
            .run_job(JobContext::new_with_window(job_id, vec!["ai".into()], 3))
            .await
            .expect_err("concurrent run_job must reject when permit is held");

        assert!(
            err.to_string()
                .contains("another recap pipeline run is already in progress")
        );
        assert!(dao.status_transitions().is_empty());
        assert!((metrics.jobs_failed.get() - 0.0).abs() < f64::EPSILON);
    }

    fn stub_eval_success_body() -> serde_json::Value {
        serde_json::json!({
            "accuracy": 0.9,
            "macro_precision": 0.9,
            "macro_recall": 0.9,
            "macro_f1": 0.9,
            "micro_precision": 0.9,
            "micro_recall": 0.9,
            "micro_f1": 0.9,
            "per_genre_metrics": {
                "ai": {
                    "tp": 9,
                    "fp": 1,
                    "fn": 1,
                    "support": 10,
                    "precision": 0.9,
                    "recall": 0.9,
                    "f1": 0.9
                }
            },
            "total_samples": 10
        })
    }

    async fn run_eval_job_case(
        scheduler: &Scheduler,
        dao: &crate::store::dao::mock::MockRecapDao,
        server: &wiremock::MockServer,
        response: wiremock::ResponseTemplate,
        expected_total_calls: usize,
        label: &str,
    ) -> Uuid {
        use wiremock::Mock;
        use wiremock::matchers::{method, path};

        Mock::given(method("POST"))
            .and(path("/v1/evaluation/genres"))
            .respond_with(response)
            .up_to_n_times(1)
            .expect(1)
            .mount(server)
            .await;

        let job_id = Uuid::new_v4();
        save_stub_dispatch_state(dao, job_id).await;
        scheduler
            .run_job(
                JobContext::new_with_window(job_id, vec!["ai".into()], 7)
                    .with_stage("dispatch".to_string()),
            )
            .await
            .expect(label);

        let requests = server
            .received_requests()
            .await
            .expect("wiremock records requests");
        assert_eq!(
            requests.len(),
            expected_total_calls,
            "classification evaluation must be invoked for {label}"
        );
        job_id
    }

    #[tokio::test]
    async fn run_job_locked_runs_classification_eval_and_tolerates_eval_errors() {
        use crate::{observability::metrics::Metrics, store::dao::mock::MockRecapDao};
        use prometheus::Registry;
        use wiremock::{MockServer, ResponseTemplate};

        let server = MockServer::start().await;
        let dao = Arc::new(MockRecapDao::new());
        let metrics = Arc::new(Metrics::new(Registry::new().into()).expect("metrics"));
        let scheduler = build_custom_test_scheduler(
            Arc::clone(&dao),
            Arc::clone(&metrics),
            Arc::new(UnreachableFetch),
            Arc::new(StubSuccessPersist),
            true,
            Some(server.uri()),
        );

        let job_ok = run_eval_job_case(
            &scheduler,
            &dao,
            &server,
            ResponseTemplate::new(200).set_body_json(stub_eval_success_body()),
            1,
            "job with 200 eval should succeed",
        )
        .await;
        let job_401 = run_eval_job_case(
            &scheduler,
            &dao,
            &server,
            ResponseTemplate::new(401).set_body_string("unauthorized"),
            2,
            "401 eval failure must leave completed job Ok",
        )
        .await;
        let job_500 = run_eval_job_case(
            &scheduler,
            &dao,
            &server,
            ResponseTemplate::new(500).set_body_string("eval down"),
            3,
            "500 eval failure must leave completed job Ok",
        )
        .await;

        // (a) Eval was invoked once per completed job (3 times total) on /v1/evaluation/genres.
        let requests = server
            .received_requests()
            .await
            .expect("wiremock records requests");
        assert_eq!(
            requests.len(),
            3,
            "classification evaluation must be invoked once per completed job"
        );
        assert!(
            requests
                .iter()
                .all(|req| req.method.as_str() == "POST"
                    && req.url.path() == "/v1/evaluation/genres"),
            "all eval requests must POST to /v1/evaluation/genres"
        );
        server.verify().await;

        // (b) In the error cases (401, 500), the eval error did not fail the job.
        assert!((metrics.jobs_completed.get() - 3.0).abs() < f64::EPSILON);
        assert!((metrics.jobs_failed.get() - 0.0).abs() < f64::EPSILON);
        let completed_jobs: Vec<Uuid> = dao
            .status_transitions()
            .into_iter()
            .filter(|t| t.status == JobStatus::Completed)
            .map(|t| t.job_id)
            .collect();
        assert_eq!(completed_jobs, vec![job_ok, job_401, job_500]);
    }
}
