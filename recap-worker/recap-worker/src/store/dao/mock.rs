// テスト用のモックRecapDao実装
// プロダクションコードから分離して、テスト専用のモックを提供

#[cfg(test)]
use crate::error::Result;
#[cfg(test)]
use async_trait::async_trait;
#[cfg(test)]
use std::sync::{Arc, Mutex};
#[cfg(test)]
use uuid::Uuid;

use super::article;
use super::compat::RecapDao;
use super::types::{JobStatus, JobStatusTransition, StatusTransitionActor};
use crate::store::models::{
    ClusterWithEvidence, DiagnosticEntry, ExtendedRecapJob, GenreEvaluationMetric,
    GenreEvaluationRun, GenreLearningRecord, GenreWithSummary, GraphEdgeRecord, JobStats,
    MorningLetter, MorningLetterSource, NewSubworkerRun, PersistedCluster, PersistedGenre,
    RawArticle, RecapJob, RecapSearchHit, SubworkerRunStatus,
};

#[cfg(test)]
/// A resumable job row returned by `find_resumable_job`:
/// (run_id, status, checkpoint, attempt).
type ResumableJob = (Uuid, JobStatus, Option<String>, u32);

#[cfg(test)]
/// `insert_failed_task` 呼び出しを記録するためのスナップショット。
#[allow(dead_code)]
#[derive(Debug, Clone)]
pub(crate) struct RecordedFailedTask {
    pub(crate) job_id: Uuid,
    pub(crate) stage: String,
    pub(crate) payload: Option<serde_json::Value>,
    pub(crate) error: Option<String>,
}

#[cfg(test)]
/// `update_job_status` / `update_job_status_with_history` 呼び出しを記録する
/// ためのスナップショット。
#[allow(dead_code)]
#[derive(Debug, Clone)]
pub(crate) struct RecordedStatusTransition {
    pub(crate) job_id: Uuid,
    pub(crate) status: JobStatus,
    pub(crate) last_stage: Option<String>,
    pub(crate) reason: Option<String>,
}

#[cfg(test)]
/// `get_article_metadata` 用のテスト fixture: `article_id -> (published_at, source_url)`。
type ArticleMetadataMap =
    std::collections::HashMap<String, (Option<chrono::DateTime<chrono::Utc>>, Option<String>)>;

#[cfg(test)]
/// `get_sentence_ids_by_run` 用のテスト fixture: `article_id -> Vec<recap_subworker_sentences.id>`。
type SentenceIdsByArticle = std::collections::HashMap<String, Vec<i64>>;

#[cfg(test)]
/// `get_sentence_ids_by_run` の run_id 軸インデックス: `run_id -> SentenceIdsByArticle`。
type SentenceIdsByRun = std::collections::HashMap<i64, SentenceIdsByArticle>;

#[cfg(test)]
type JobCompletedAtMap =
    std::collections::HashMap<Uuid, Result<Option<chrono::DateTime<chrono::Utc>>>>;

#[cfg(test)]
type RecordedWorkerConfig = (String, serde_json::Value, String, Option<serde_json::Value>);

#[cfg(test)]
type RecordedGenreEvaluation = (GenreEvaluationRun, Vec<GenreEvaluationMetric>);

#[cfg(test)]
/// テスト用のモックRecapDao（DB接続なしで動作）
#[allow(dead_code)]
#[derive(Clone, Default)]
pub(crate) struct MockRecapDao {
    failed_tasks: Arc<Mutex<Vec<RecordedFailedTask>>>,
    /// `update_job_status` / `update_job_status_with_history` 呼び出しの記録。
    status_transitions: Arc<Mutex<Vec<RecordedStatusTransition>>>,
    /// `upsert_recap_output` 呼び出しを記録するためのスナップショット。
    outputs: Arc<Mutex<Vec<crate::store::models::RecapOutput>>>,
    /// `get_article_metadata` の応答。
    article_metadata: Arc<Mutex<ArticleMetadataMap>>,
    /// `get_sentence_ids_by_run` の応答。
    sentence_ids: Arc<Mutex<SentenceIdsByRun>>,
    /// `insert_clusters` 呼び出しの記録。
    inserted_clusters: Arc<Mutex<Vec<PersistedCluster>>>,
    /// `insert_subworker_run` 呼び出しの記録。
    inserted_runs: Arc<Mutex<Vec<NewSubworkerRun>>>,
    /// `find_resumable_job` の次回応答（1回だけ消費）。未設定なら `Ok(None)`。
    find_resumable_job_result: Arc<Mutex<Option<Result<Option<ResumableJob>>>>>,
    /// `find_most_recent_failed_job` の次回応答（1回だけ消費）。未設定なら `Ok(None)`。
    find_most_recent_failed_job_result: Arc<Mutex<Option<Result<Option<ResumableJob>>>>>,
    /// `mark_abandoned_jobs` 呼び出し引数 (`keep_job_id`) の記録。
    mark_abandoned_jobs_calls: Arc<Mutex<Vec<Option<Uuid>>>>,
    /// `find_running_cards_job` の応答。
    running_cards_job: Arc<Mutex<Option<Uuid>>>,
    /// `find_running_theme_run` の応答。
    running_theme_run: Arc<Mutex<Option<Uuid>>>,
    /// `search_recaps_by_term` の応答。
    search_recaps_hits: Arc<Mutex<Vec<RecapSearchHit>>>,
    latest_completed_job: Arc<Mutex<Option<RecapJob>>>,
    genres_by_job: Arc<Mutex<Vec<GenreWithSummary>>>,
    morning_letters: Arc<Mutex<Vec<MorningLetter>>>,
    concurrent_morning_letter_on_save: Arc<Mutex<Option<MorningLetter>>>,
    latest_worker_config: Arc<Mutex<std::collections::HashMap<String, serde_json::Value>>>,
    update_job_status_with_history_error: Arc<Mutex<Option<String>>>,
    stage_states: Arc<Mutex<std::collections::HashMap<(Uuid, String), serde_json::Value>>>,
    job_completed_at: Arc<Mutex<JobCompletedAtMap>>,
    recorded_worker_configs: Arc<Mutex<Vec<RecordedWorkerConfig>>>,
    insert_worker_config_error: Arc<Mutex<Option<String>>>,
    recorded_genre_evaluations: Arc<Mutex<Vec<RecordedGenreEvaluation>>>,
    save_genre_evaluation_error: Arc<Mutex<Option<String>>>,
}

#[cfg(test)]
impl MockRecapDao {
    pub(crate) fn new() -> Self {
        Self::default()
    }

    /// 記録された `insert_failed_task` 呼び出しのスナップショットを取得する。
    pub(crate) fn failed_tasks(&self) -> Vec<RecordedFailedTask> {
        self.failed_tasks
            .lock()
            .expect("failed_tasks mutex poisoned")
            .clone()
    }

    /// 記録された status 遷移呼び出しのスナップショットを取得する。
    pub(crate) fn status_transitions(&self) -> Vec<RecordedStatusTransition> {
        self.status_transitions
            .lock()
            .expect("status_transitions mutex poisoned")
            .clone()
    }

    /// 記録された `upsert_recap_output` 呼び出しのスナップショットを取得する。
    pub(crate) fn outputs(&self) -> Vec<crate::store::models::RecapOutput> {
        self.outputs.lock().expect("outputs mutex poisoned").clone()
    }

    /// 記録された `insert_clusters` 呼び出しのスナップショットを取得する。
    pub(crate) fn inserted_clusters(&self) -> Vec<PersistedCluster> {
        self.inserted_clusters
            .lock()
            .expect("inserted_clusters mutex poisoned")
            .clone()
    }

    /// 記録された `insert_subworker_run` 呼び出しのスナップショットを取得する。
    pub(crate) fn inserted_runs(&self) -> Vec<NewSubworkerRun> {
        self.inserted_runs
            .lock()
            .expect("inserted_runs mutex poisoned")
            .clone()
    }

    /// テスト用に `get_article_metadata` の応答をセットする。
    pub(crate) fn set_article_metadata(&self, metadata: ArticleMetadataMap) {
        *self
            .article_metadata
            .lock()
            .expect("article_metadata mutex poisoned") = metadata;
    }

    /// テスト用に `get_sentence_ids_by_run` の応答をセットする。
    pub(crate) fn set_sentence_ids(&self, run_id: i64, ids: SentenceIdsByArticle) {
        self.sentence_ids
            .lock()
            .expect("sentence_ids mutex poisoned")
            .insert(run_id, ids);
    }

    /// テスト用に次回の `find_resumable_job` 呼び出しの応答をセットする
    /// （`Err` を注入して DB 障害を再現するのに使う）。
    pub(crate) fn set_find_resumable_job_result(&self, result: Result<Option<ResumableJob>>) {
        *self
            .find_resumable_job_result
            .lock()
            .expect("find_resumable_job_result mutex poisoned") = Some(result);
    }

    /// テスト用に次回の `find_most_recent_failed_job` 呼び出しの応答をセットする
    /// （`Err` を注入して DB 障害を再現するのに使う）。
    pub(crate) fn set_find_most_recent_failed_job_result(
        &self,
        result: Result<Option<ResumableJob>>,
    ) {
        *self
            .find_most_recent_failed_job_result
            .lock()
            .expect("find_most_recent_failed_job_result mutex poisoned") = Some(result);
    }

    /// テスト用に `find_running_cards_job` の応答をセットする。
    pub(crate) fn set_running_cards_job(&self, job_id: Option<Uuid>) {
        *self
            .running_cards_job
            .lock()
            .expect("running_cards_job mutex poisoned") = job_id;
    }

    /// Set the mock `find_running_theme_run` response for tests.
    pub(crate) fn set_running_theme_run(&self, run_id: Option<Uuid>) {
        *self
            .running_theme_run
            .lock()
            .expect("running_theme_run mutex poisoned") = run_id;
    }

    /// テスト用に `search_recaps_by_term` の応答をセットする。
    pub(crate) fn set_search_recaps_hits(&self, hits: Vec<RecapSearchHit>) {
        *self
            .search_recaps_hits
            .lock()
            .expect("search_recaps_hits mutex poisoned") = hits;
    }

    /// 記録された `mark_abandoned_jobs` 呼び出し（`keep_job_id` 引数）のスナップショットを取得する。
    pub(crate) fn mark_abandoned_jobs_calls(&self) -> Vec<Option<Uuid>> {
        self.mark_abandoned_jobs_calls
            .lock()
            .expect("mark_abandoned_jobs_calls mutex poisoned")
            .clone()
    }

    pub(crate) fn set_latest_completed_job(&self, job: Option<RecapJob>) {
        *self
            .latest_completed_job
            .lock()
            .expect("latest_completed_job mutex poisoned") = job;
    }

    pub(crate) fn set_genres_by_job(&self, genres: Vec<GenreWithSummary>) {
        *self
            .genres_by_job
            .lock()
            .expect("genres_by_job mutex poisoned") = genres;
    }

    pub(crate) fn morning_letters(&self) -> Vec<MorningLetter> {
        self.morning_letters
            .lock()
            .expect("morning_letters mutex poisoned")
            .clone()
    }

    pub(crate) fn set_concurrent_morning_letter_on_save(&self, letter: MorningLetter) {
        *self
            .concurrent_morning_letter_on_save
            .lock()
            .expect("concurrent_morning_letter_on_save mutex poisoned") = Some(letter);
    }

    pub(crate) fn set_latest_worker_config(&self, config_type: &str, payload: serde_json::Value) {
        self.latest_worker_config
            .lock()
            .expect("latest_worker_config mutex poisoned")
            .insert(config_type.to_string(), payload);
    }

    pub(crate) fn set_update_job_status_with_history_error(&self, err: &str) {
        *self
            .update_job_status_with_history_error
            .lock()
            .expect("update_job_status_with_history_error mutex poisoned") = Some(err.to_string());
    }

    pub(crate) fn set_job_completed_at(
        &self,
        job_id: Uuid,
        result: Result<Option<chrono::DateTime<chrono::Utc>>>,
    ) {
        self.job_completed_at
            .lock()
            .expect("job_completed_at mutex poisoned")
            .insert(job_id, result);
    }

    pub(crate) fn worker_configs(&self) -> Vec<RecordedWorkerConfig> {
        self.recorded_worker_configs
            .lock()
            .expect("recorded_worker_configs mutex poisoned")
            .clone()
    }

    pub(crate) fn set_insert_worker_config_error(&self, err: &str) {
        *self
            .insert_worker_config_error
            .lock()
            .expect("insert_worker_config_error mutex poisoned") = Some(err.to_string());
    }

    pub(crate) fn genre_evaluations(&self) -> Vec<RecordedGenreEvaluation> {
        self.recorded_genre_evaluations
            .lock()
            .expect("recorded_genre_evaluations mutex poisoned")
            .clone()
    }

    pub(crate) fn set_save_genre_evaluation_error(&self, err: &str) {
        *self
            .save_genre_evaluation_error
            .lock()
            .expect("save_genre_evaluation_error mutex poisoned") = Some(err.to_string());
    }
}

#[cfg(test)]
#[async_trait]
impl RecapDao for MockRecapDao {
    // Job management
    #[allow(dead_code)]
    async fn create_job_with_lock(
        &self,
        _job_id: Uuid,
        _note: Option<&str>,
    ) -> Result<Option<Uuid>> {
        Ok(None)
    }

    #[allow(dead_code)]
    async fn create_job_with_lock_and_window(
        &self,
        job_id: Uuid,
        _note: Option<&str>,
        _window_days: u32,
        _trigger_source: &str,
    ) -> Result<Option<Uuid>> {
        Ok(Some(job_id))
    }

    #[allow(dead_code)]
    async fn job_exists(&self, _job_id: Uuid) -> Result<bool> {
        Ok(false)
    }

    async fn find_resumable_job(&self, _max_age_hours: i64) -> Result<Option<ResumableJob>> {
        self.find_resumable_job_result
            .lock()
            .expect("find_resumable_job_result mutex poisoned")
            .take()
            .unwrap_or(Ok(None))
    }

    async fn find_most_recent_failed_job(&self) -> Result<Option<ResumableJob>> {
        self.find_most_recent_failed_job_result
            .lock()
            .expect("find_most_recent_failed_job_result mutex poisoned")
            .take()
            .unwrap_or(Ok(None))
    }

    async fn mark_abandoned_jobs(&self, keep_job_id: Option<Uuid>) -> Result<u64> {
        self.mark_abandoned_jobs_calls
            .lock()
            .expect("mark_abandoned_jobs_calls mutex poisoned")
            .push(keep_job_id);
        Ok(0)
    }

    async fn find_running_cards_job(&self) -> Result<Option<Uuid>> {
        Ok(*self
            .running_cards_job
            .lock()
            .expect("running_cards_job mutex poisoned"))
    }

    async fn find_running_theme_run(&self) -> Result<Option<Uuid>> {
        Ok(*self
            .running_theme_run
            .lock()
            .expect("running_theme_run mutex poisoned"))
    }

    async fn update_job_status(
        &self,
        job_id: Uuid,
        status: JobStatus,
        last_stage: Option<&str>,
    ) -> Result<()> {
        self.status_transitions
            .lock()
            .expect("status_transitions mutex poisoned")
            .push(RecordedStatusTransition {
                job_id,
                status,
                last_stage: last_stage.map(str::to_owned),
                reason: None,
            });
        Ok(())
    }

    async fn get_recap_jobs(
        &self,
        _window_seconds: i64,
        _limit: i64,
    ) -> Result<
        Vec<(
            Uuid,
            String,
            Option<String>,
            chrono::DateTime<chrono::Utc>,
            chrono::DateTime<chrono::Utc>,
        )>,
    > {
        Ok(vec![])
    }

    async fn delete_old_jobs(&self, _retention_days: i64) -> Result<u64> {
        Ok(0)
    }

    async fn record_status_transition(
        &self,
        _job_id: Uuid,
        _status: JobStatus,
        _stage: Option<&str>,
        _reason: Option<&str>,
        _actor: StatusTransitionActor,
    ) -> Result<i64> {
        Ok(1)
    }

    async fn update_job_status_with_history(
        &self,
        job_id: Uuid,
        status: JobStatus,
        last_stage: Option<&str>,
        reason: Option<&str>,
    ) -> Result<()> {
        if matches!(status, JobStatus::Completed) {
            if let Some(err) = self
                .update_job_status_with_history_error
                .lock()
                .expect("update_job_status_with_history_error mutex poisoned")
                .take()
            {
                return Err(crate::error::RecapError::Db(err));
            }
        }
        self.status_transitions
            .lock()
            .expect("status_transitions mutex poisoned")
            .push(RecordedStatusTransition {
                job_id,
                status,
                last_stage: last_stage.map(str::to_owned),
                reason: reason.map(str::to_owned),
            });
        Ok(())
    }

    async fn get_status_history(&self, _job_id: Uuid) -> Result<Vec<JobStatusTransition>> {
        Ok(vec![])
    }

    // Stage management
    async fn insert_stage_log(
        &self,
        _job_id: Uuid,
        _stage: &str,
        _status: &str,
        _message: Option<&str>,
    ) -> Result<()> {
        Ok(())
    }

    async fn save_stage_state(
        &self,
        job_id: Uuid,
        stage: &str,
        state_data: &serde_json::Value,
    ) -> Result<()> {
        self.stage_states
            .lock()
            .expect("stage_states mutex poisoned")
            .insert((job_id, stage.to_string()), state_data.clone());
        Ok(())
    }

    async fn load_stage_state(
        &self,
        job_id: Uuid,
        stage: &str,
    ) -> Result<Option<serde_json::Value>> {
        Ok(self
            .stage_states
            .lock()
            .expect("stage_states mutex poisoned")
            .get(&(job_id, stage.to_string()))
            .cloned())
    }

    async fn insert_failed_task(
        &self,
        job_id: Uuid,
        stage: &str,
        payload: Option<&serde_json::Value>,
        error: Option<&str>,
    ) -> Result<()> {
        self.failed_tasks
            .lock()
            .expect("failed_tasks mutex poisoned")
            .push(RecordedFailedTask {
                job_id,
                stage: stage.to_string(),
                payload: payload.cloned(),
                error: error.map(ToString::to_string),
            });
        Ok(())
    }

    // Article management
    async fn backup_raw_articles(&self, _job_id: Uuid, _articles: &[RawArticle]) -> Result<()> {
        Ok(())
    }

    async fn get_article_metadata(
        &self,
        _job_id: Uuid,
        article_ids: &[String],
    ) -> Result<
        std::collections::HashMap<String, (Option<chrono::DateTime<chrono::Utc>>, Option<String>)>,
    > {
        let store = self
            .article_metadata
            .lock()
            .expect("article_metadata mutex poisoned");
        let filtered: std::collections::HashMap<_, _> = if article_ids.is_empty() {
            store.clone()
        } else {
            article_ids
                .iter()
                .filter_map(|id| store.get(id).map(|v| (id.clone(), v.clone())))
                .collect()
        };
        Ok(filtered)
    }

    async fn get_articles_by_ids(
        &self,
        _job_id: Uuid,
        _article_ids: &[String],
    ) -> Result<Vec<article::FetchedArticleData>> {
        Ok(vec![])
    }

    // Genre learning
    async fn load_tag_label_graph(&self, _window_label: &str) -> Result<Vec<GraphEdgeRecord>> {
        Ok(vec![])
    }

    async fn upsert_genre_learning_record(&self, _record: &GenreLearningRecord) -> Result<()> {
        Ok(())
    }

    async fn upsert_genre_learning_records_bulk(
        &self,
        _records: &[GenreLearningRecord],
    ) -> Result<()> {
        Ok(())
    }

    // Config
    async fn get_latest_worker_config(
        &self,
        config_type: &str,
    ) -> Result<Option<serde_json::Value>> {
        Ok(self
            .latest_worker_config
            .lock()
            .expect("latest_worker_config mutex poisoned")
            .get(config_type)
            .cloned())
    }

    async fn insert_worker_config(
        &self,
        config_type: &str,
        config_payload: &serde_json::Value,
        source: &str,
        metadata: Option<&serde_json::Value>,
    ) -> Result<()> {
        if let Some(err) = self
            .insert_worker_config_error
            .lock()
            .expect("insert_worker_config_error mutex poisoned")
            .take()
        {
            return Err(crate::error::RecapError::Db(err));
        }
        self.recorded_worker_configs
            .lock()
            .expect("recorded_worker_configs mutex poisoned")
            .push((
                config_type.to_string(),
                config_payload.clone(),
                source.to_string(),
                metadata.cloned(),
            ));
        Ok(())
    }

    // Metrics
    async fn save_preprocess_metrics(
        &self,
        _metrics: &crate::store::models::PreprocessMetrics,
    ) -> Result<()> {
        Ok(())
    }

    async fn save_system_metrics(
        &self,
        _job_id: Uuid,
        _metric_type: &str,
        _metrics: &serde_json::Value,
    ) -> Result<()> {
        Ok(())
    }

    async fn get_system_metrics(
        &self,
        _metric_type: Option<&str>,
        _window_seconds: i64,
        _limit: i64,
    ) -> Result<
        Vec<(
            Option<Uuid>,
            chrono::DateTime<chrono::Utc>,
            serde_json::Value,
        )>,
    > {
        Ok(vec![])
    }

    async fn get_recent_activity(
        &self,
        _window_seconds: i64,
        _limit: i64,
    ) -> Result<Vec<(Option<Uuid>, String, chrono::DateTime<chrono::Utc>)>> {
        Ok(vec![])
    }

    async fn get_log_errors(
        &self,
        _window_seconds: i64,
        _limit: i64,
    ) -> Result<
        Vec<(
            chrono::DateTime<chrono::Utc>,
            String,
            Option<String>,
            Option<String>,
            Option<String>,
        )>,
    > {
        Ok(vec![])
    }

    async fn get_admin_jobs(
        &self,
        _window_seconds: i64,
        _limit: i64,
    ) -> Result<
        Vec<(
            Uuid,
            String,
            String,
            chrono::DateTime<chrono::Utc>,
            Option<chrono::DateTime<chrono::Utc>>,
            Option<serde_json::Value>,
            Option<serde_json::Value>,
            Option<String>,
        )>,
    > {
        Ok(vec![])
    }

    // Output
    #[allow(dead_code)]
    async fn save_final_section(
        &self,
        _section: &crate::store::models::RecapFinalSection,
    ) -> Result<i64> {
        Ok(0)
    }

    #[allow(dead_code)]
    async fn upsert_recap_output(&self, output: &crate::store::models::RecapOutput) -> Result<()> {
        self.outputs
            .lock()
            .expect("outputs mutex poisoned")
            .push(output.clone());
        Ok(())
    }

    #[allow(dead_code)]
    async fn persist_genre_output(
        &self,
        output: &crate::store::models::RecapOutput,
        genre: &PersistedGenre,
    ) -> Result<()> {
        // In-memory recorder with no real transactions to span, so the two
        // writes are simply sequenced.
        RecapDao::upsert_recap_output(self, output).await?;
        RecapDao::upsert_genre(self, genre).await
    }

    #[allow(dead_code)]
    async fn get_sentence_ids_by_run(
        &self,
        run_id: i64,
    ) -> Result<std::collections::HashMap<String, Vec<i64>>> {
        let store = self
            .sentence_ids
            .lock()
            .expect("sentence_ids mutex poisoned");
        Ok(store.get(&run_id).cloned().unwrap_or_default())
    }

    async fn get_recap_output_body_json(
        &self,
        _job_id: Uuid,
        _genre: &str,
    ) -> Result<Option<serde_json::Value>> {
        Ok(None)
    }

    async fn get_latest_completed_job(&self, _window_days: i32) -> Result<Option<RecapJob>> {
        Ok(self
            .latest_completed_job
            .lock()
            .expect("latest_completed_job mutex poisoned")
            .clone())
    }

    async fn get_job_completed_at(
        &self,
        job_id: Uuid,
    ) -> Result<Option<chrono::DateTime<chrono::Utc>>> {
        self.job_completed_at
            .lock()
            .expect("job_completed_at mutex poisoned")
            .remove(&job_id)
            .unwrap_or(Ok(None))
    }

    async fn get_genres_by_job(&self, _job_id: Uuid) -> Result<Vec<GenreWithSummary>> {
        Ok(self
            .genres_by_job
            .lock()
            .expect("genres_by_job mutex poisoned")
            .clone())
    }

    async fn get_clusters_by_job(
        &self,
        _job_id: Uuid,
    ) -> Result<std::collections::HashMap<String, Vec<ClusterWithEvidence>>> {
        Ok(std::collections::HashMap::new())
    }

    async fn search_recaps_by_term(&self, _term: &str, limit: i32) -> Result<Vec<RecapSearchHit>> {
        let mut hits = self
            .search_recaps_hits
            .lock()
            .expect("search_recaps_hits mutex poisoned")
            .clone();
        hits.truncate(usize::try_from(limit).unwrap_or(0));
        Ok(hits)
    }

    // Subworker
    #[allow(dead_code)]
    async fn insert_subworker_run(&self, run: &NewSubworkerRun) -> Result<i64> {
        self.inserted_runs
            .lock()
            .expect("inserted_runs mutex poisoned")
            .push(run.clone());
        Ok(0)
    }

    #[allow(dead_code)]
    async fn mark_subworker_run_success(
        &self,
        _run_id: i64,
        _cluster_count: i32,
        _response_payload: &serde_json::Value,
    ) -> Result<()> {
        Ok(())
    }

    #[allow(dead_code)]
    async fn mark_subworker_run_failure(
        &self,
        _run_id: i64,
        _status: SubworkerRunStatus,
        _error_message: &str,
    ) -> Result<()> {
        Ok(())
    }

    #[allow(dead_code)]
    async fn insert_clusters(&self, _run_id: i64, clusters: &[PersistedCluster]) -> Result<()> {
        self.inserted_clusters
            .lock()
            .expect("inserted_clusters mutex poisoned")
            .extend_from_slice(clusters);
        Ok(())
    }

    #[allow(dead_code)]
    async fn upsert_diagnostics(
        &self,
        _run_id: i64,
        _diagnostics: &[DiagnosticEntry],
    ) -> Result<()> {
        Ok(())
    }

    #[allow(dead_code)]
    async fn upsert_genre(&self, _genre: &PersistedGenre) -> Result<()> {
        Ok(())
    }

    // Evaluation
    async fn save_genre_evaluation(
        &self,
        run: &GenreEvaluationRun,
        metrics: &[GenreEvaluationMetric],
    ) -> Result<()> {
        if let Some(err) = self
            .save_genre_evaluation_error
            .lock()
            .expect("save_genre_evaluation_error mutex poisoned")
            .take()
        {
            return Err(crate::error::RecapError::Db(err));
        }
        self.recorded_genre_evaluations
            .lock()
            .expect("recorded_genre_evaluations mutex poisoned")
            .push((run.clone(), metrics.to_vec()));
        Ok(())
    }

    #[allow(clippy::too_many_lines)]
    async fn get_genre_evaluation(
        &self,
        _run_id: Uuid,
    ) -> Result<Option<(GenreEvaluationRun, Vec<GenreEvaluationMetric>)>> {
        Ok(None)
    }

    async fn get_latest_genre_evaluation(
        &self,
    ) -> Result<Option<(GenreEvaluationRun, Vec<GenreEvaluationMetric>)>> {
        Ok(None)
    }

    // Morning
    async fn save_morning_article_groups(&self, _groups: &[(Uuid, Uuid, bool)]) -> Result<()> {
        Ok(())
    }

    async fn get_morning_article_groups(
        &self,
        _since: chrono::DateTime<chrono::Utc>,
    ) -> Result<Vec<(Uuid, Uuid, bool, chrono::DateTime<chrono::Utc>)>> {
        Ok(vec![])
    }

    async fn save_morning_letter(&self, letter: &MorningLetter) -> Result<Uuid> {
        let mut letters = self
            .morning_letters
            .lock()
            .expect("morning_letters mutex poisoned");
        let next_rev = letters
            .iter()
            .filter(|l| {
                l.target_date == letter.target_date && l.edition_timezone == letter.edition_timezone
            })
            .map(|l| l.generation_revision)
            .max()
            .unwrap_or(0)
            + 1;
        let mut stored = letter.clone();
        stored.generation_revision = next_rev;
        letters.push(stored.clone());

        if let Some(mut concurrent) = self
            .concurrent_morning_letter_on_save
            .lock()
            .expect("concurrent_morning_letter_on_save mutex poisoned")
            .take()
        {
            concurrent.target_date = stored.target_date;
            concurrent.edition_timezone = stored.edition_timezone;
            concurrent.generation_revision = next_rev + 1;
            letters.push(concurrent);
        }

        Ok(letter.id)
    }

    async fn save_morning_letter_sources(&self, _sources: &[MorningLetterSource]) -> Result<()> {
        Ok(())
    }

    async fn get_morning_letter_by_id(&self, id: Uuid) -> Result<Option<MorningLetter>> {
        let letters = self
            .morning_letters
            .lock()
            .expect("morning_letters mutex poisoned");
        Ok(letters.iter().find(|l| l.id == id).cloned())
    }

    async fn get_morning_letter_by_date(
        &self,
        date: chrono::NaiveDate,
    ) -> Result<Option<MorningLetter>> {
        let letters = self
            .morning_letters
            .lock()
            .expect("morning_letters mutex poisoned");
        Ok(letters
            .iter()
            .filter(|l| l.target_date == date)
            .max_by_key(|l| l.generation_revision)
            .cloned())
    }

    async fn get_latest_morning_letter(&self) -> Result<Option<MorningLetter>> {
        let letters = self
            .morning_letters
            .lock()
            .expect("morning_letters mutex poisoned");
        Ok(letters
            .iter()
            .max_by_key(|l| (l.target_date, l.generation_revision))
            .cloned())
    }

    async fn get_morning_letter_sources(
        &self,
        _letter_id: Uuid,
    ) -> Result<Vec<MorningLetterSource>> {
        Ok(vec![])
    }

    async fn get_previous_morning_letter(
        &self,
        _edition_timezone: &str,
        _before: chrono::NaiveDate,
    ) -> Result<Option<MorningLetter>> {
        Ok(None)
    }

    // Job Status Dashboard
    async fn get_extended_jobs(
        &self,
        _window_seconds: i64,
        _limit: i64,
    ) -> Result<Vec<ExtendedRecapJob>> {
        Ok(vec![])
    }

    async fn get_user_jobs(
        &self,
        _user_id: Uuid,
        _window_seconds: i64,
        _limit: i64,
    ) -> Result<Vec<ExtendedRecapJob>> {
        Ok(vec![])
    }

    async fn get_running_job(&self) -> Result<Option<ExtendedRecapJob>> {
        Ok(None)
    }

    async fn get_job_stats(&self) -> Result<JobStats> {
        Ok(JobStats {
            success_rate_24h: 0.0,
            avg_duration_secs: None,
            total_jobs_24h: 0,
            running_jobs: 0,
            failed_jobs_24h: 0,
        })
    }

    async fn get_user_article_count_for_job(&self, _job_id: Uuid, _user_id: Uuid) -> Result<i32> {
        Ok(0)
    }

    async fn get_total_article_count_for_job(&self, _job_id: Uuid) -> Result<i32> {
        Ok(0)
    }

    async fn get_genre_progress(
        &self,
        _job_id: Uuid,
    ) -> Result<Vec<(String, String, Option<i32>)>> {
        Ok(vec![])
    }

    async fn get_completed_stages(&self, _job_id: Uuid) -> Result<Vec<String>> {
        Ok(vec![])
    }

    async fn create_user_triggered_job(
        &self,
        _job_id: Uuid,
        _user_id: Uuid,
        _note: Option<&str>,
    ) -> Result<()> {
        Ok(())
    }

    async fn get_user_jobs_count(&self, _user_id: Uuid, _window_seconds: i64) -> Result<i32> {
        Ok(0)
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[tokio::test]
    async fn test_mock_recap_dao_running_cards_job() {
        let dao = MockRecapDao::new();
        assert_eq!(dao.find_running_cards_job().await.unwrap(), None);
        let job_id = Uuid::new_v4();
        dao.set_running_cards_job(Some(job_id));
        assert_eq!(dao.find_running_cards_job().await.unwrap(), Some(job_id));
    }
}
