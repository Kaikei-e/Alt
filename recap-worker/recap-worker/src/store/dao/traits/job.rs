//! JobDao trait - Job management operations

use std::future::Future;

use crate::error::Result;
use chrono::{DateTime, Utc};
use uuid::Uuid;

use crate::store::dao::types::{JobStatus, JobStatusTransition, StatusTransitionActor};

/// JobDao - ジョブ管理のためのデータアクセス層
#[allow(dead_code, clippy::type_complexity)]
pub(crate) trait JobDao: Send + Sync {
    /// アドバイザリロックを取得し、新しいジョブを作成する（デフォルト7日間）
    fn create_job_with_lock(
        &self,
        job_id: Uuid,
        note: Option<&str>,
    ) -> impl Future<Output = Result<Option<Uuid>>> + Send;

    /// アドバイザリロックを取得し、新しいジョブを作成する（ウィンドウ日数指定あり）。
    /// `trigger_source` は `'system' | 'morning' | 'user'` の識別子。
    /// `find_resumable_job` の auto-resume 対象は `'system'` のみ。
    fn create_job_with_lock_and_window(
        &self,
        job_id: Uuid,
        note: Option<&str>,
        window_days: u32,
        trigger_source: &str,
    ) -> impl Future<Output = Result<Option<Uuid>>> + Send;

    /// 指定されたjob_idのジョブが存在するかチェックする
    fn job_exists(&self, job_id: Uuid) -> impl Future<Output = Result<bool>> + Send;

    /// 再開可能なジョブを探す。`max_age_hours` より古い `kicked_at` は除外。
    fn find_resumable_job(
        &self,
        max_age_hours: i64,
    ) -> impl Future<Output = Result<Option<(Uuid, JobStatus, Option<String>, u32)>>> + Send;

    /// 直近で `failed` になった Job を 1 件探す（年齢上限なし）。
    fn find_most_recent_failed_job(
        &self,
    ) -> impl Future<Output = Result<Option<(Uuid, JobStatus, Option<String>, u32)>>> + Send;

    /// `pending` / `running` のまま残っている全ジョブを `failed` に確定する。
    /// `keep_job_id` を Some にすると、その 1 件だけ sweep 対象から外す
    /// (resume 候補として保護)。戻り値は更新行数。
    fn mark_abandoned_jobs(
        &self,
        keep_job_id: Option<Uuid>,
    ) -> impl Future<Output = Result<u64>> + Send;

    /// Check if a cards job (`trigger_source = 'cards'` and `status = 'running'`) is currently running.
    fn find_running_cards_job(&self) -> impl Future<Output = Result<Option<Uuid>>> + Send;

    /// Check if a themes run (`status = 'running'`) is currently running.
    fn find_running_theme_run(&self) -> impl Future<Output = Result<Option<Uuid>>> + Send;

    /// ジョブのステータスと最終ステージを更新する
    fn update_job_status(
        &self,
        job_id: Uuid,
        status: JobStatus,
        last_stage: Option<&str>,
    ) -> impl Future<Output = Result<()>> + Send;

    /// ダッシュボード用に全ジョブを取得する
    fn get_recap_jobs(
        &self,
        window_seconds: i64,
        limit: i64,
    ) -> impl Future<
        Output = Result<Vec<(Uuid, String, Option<String>, DateTime<Utc>, DateTime<Utc>)>>,
    > + Send;

    /// 種類ごとに新しい `keep_runs` 回だけを残し、古い実行の行を全ての表から削除する
    fn prune_old_runs(&self, keep_runs: u32) -> impl Future<Output = Result<u64>> + Send;

    /// ステータス遷移をイミュータブルな履歴テーブルに記録する
    fn record_status_transition(
        &self,
        job_id: Uuid,
        status: JobStatus,
        stage: Option<&str>,
        reason: Option<&str>,
        actor: StatusTransitionActor,
    ) -> impl Future<Output = Result<i64>> + Send;

    /// ジョブのステータスを更新し、同時に履歴テーブルにも記録する（アトミック）
    fn update_job_status_with_history(
        &self,
        job_id: Uuid,
        status: JobStatus,
        last_stage: Option<&str>,
        reason: Option<&str>,
    ) -> impl Future<Output = Result<()>> + Send;

    /// 指定されたジョブのステータス履歴を取得する
    fn get_status_history(
        &self,
        job_id: Uuid,
    ) -> impl Future<Output = Result<Vec<JobStatusTransition>>> + Send;
}
