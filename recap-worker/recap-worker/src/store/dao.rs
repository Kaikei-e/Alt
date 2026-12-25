// モジュールの公開と型の再エクスポート
pub mod article;
pub mod cards;
pub mod config;
pub mod evaluation;
pub mod genre_learning;
pub mod job;
pub mod metrics;
pub mod morning;
pub mod notification_outbox;
pub mod output;
mod retention;
pub mod stage;
pub mod subworker;
pub mod surface;
pub mod themes;
pub mod types;

// New modular architecture
mod compat;
pub mod impls;
pub mod traits;

#[cfg(test)]
pub mod mock;
#[cfg(test)]
mod tests;

pub mod job_status;

// 型の再エクスポート - 新アーキテクチャを優先
#[allow(unused_imports)]
pub use cards::{
    CardsJobSummary, RecapCard, RecapCardCandidate, RecapCardJobStats, RecapCardRating,
    RecapCardSnapshot, RecapEvalWindow, RecapEvalWindowSummary, RecapStoryJudgment,
};
pub(crate) use impls::UnifiedDao;
#[allow(unused_imports)]
pub use themes::{
    LatestThemeVersion, NewThemeGenerationAttempt, NewThemeVersion, ThemeAttemptOutcome, ThemeBody,
    ThemeClaim, ThemeRunFinish, ThemeRunStatus, ThemeSource, ThemeTimelineEntry,
    ThemeVersionDetail, ThemeVersionSummary, ThemesDaoOps, UnpublishedThemeVersion,
};
pub use types::{GenreStatus, JobStatus, PipelineStage, TriggerSource};

// Backward compatibility re-exports
// RecapDao now comes from the compat module (blanket impl over focused traits)
pub(crate) use compat::RecapDao;

// RecapDaoImpl is now an alias to UnifiedDao for backward compatibility
pub(crate) type RecapDaoImpl = UnifiedDao;

// Re-export focused traits for new code
// Note: These traits are for new code patterns. Existing code can continue using RecapDao.
#[allow(unused_imports)]
pub(crate) use traits::{
    ArticleDao, ConfigDao, EvaluationDao, GenreLearningDao, JobDao,
    JobStatusDao as JobStatusDaoTrait, MetricsDao, MorningDao, OutputDao, StageDao, SubworkerDao,
};
