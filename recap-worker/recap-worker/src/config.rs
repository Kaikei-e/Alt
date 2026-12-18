use std::{env, net::SocketAddr, num::NonZeroUsize, time::Duration};

use thiserror::Error;

use crate::clients::subworker::CLASSIFY_CHUNK_SIZE;

#[cfg(test)]
pub(crate) static ENV_MUTEX: std::sync::LazyLock<std::sync::Mutex<()>> =
    std::sync::LazyLock::new(|| std::sync::Mutex::new(()));

/// boolの組み合わせ爆発を避けるための2値トグル。
///
/// Clippyの `struct_excessive_bools` 対策として、設定フラグは可能な限り
/// 2値enum（Enabled/Disabled）や状態enumで表現する。
#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub enum FeatureToggle {
    Enabled,
    Disabled,
}

impl FeatureToggle {
    #[must_use]
    pub const fn is_enabled(self) -> bool {
        matches!(self, FeatureToggle::Enabled)
    }
}

#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub enum RequireTagsPolicy {
    Require,
    Optional,
}

impl RequireTagsPolicy {
    #[must_use]
    pub const fn requires_tags(self) -> bool {
        matches!(self, RequireTagsPolicy::Require)
    }
}

#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub enum BootstrapEvalConfig {
    Disabled,
    Enabled { n_bootstrap: i32 },
}

#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub enum CrossValidationEvalConfig {
    Disabled,
    Enabled,
}

/// 分類評価の設定（不正な組合せを型で禁止）。
#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub enum ClassificationEvalConfig {
    Disabled,
    Enabled {
        bootstrap: BootstrapEvalConfig,
        cv: CrossValidationEvalConfig,
    },
}

/// Configuration for inbound peer-identity allow-list enforcement.
#[derive(Debug, Clone, PartialEq, Eq)]
pub enum PeerIdentityConfig {
    Disabled,
    Enabled { allowed_peers: Vec<String> },
}

impl PeerIdentityConfig {
    #[must_use]
    pub fn allowed_peers(&self) -> Option<&[String]> {
        match self {
            PeerIdentityConfig::Disabled => None,
            PeerIdentityConfig::Enabled { allowed_peers } => Some(allowed_peers.as_slice()),
        }
    }
}

/// Configuration for the evaluation HTTP listener.
#[derive(Debug, Clone, PartialEq, Eq)]
pub enum EvalListenerConfig {
    Disabled,
    Enabled {
        listen_addr: SocketAddr,
        admin_token: String,
    },
}

/// Configuration for the scheduled cards daily batch job.
#[derive(Debug, Clone, PartialEq, Eq)]
pub enum CardsJobConfig {
    Disabled,
    Enabled {
        utc_hour: u32,
        utc_minute: u32,
        user_id: uuid::Uuid,
    },
}

impl CardsJobConfig {
    #[must_use]
    pub const fn is_enabled(&self) -> bool {
        matches!(self, CardsJobConfig::Enabled { .. })
    }
}

/// Configuration for cards startup catch-up.
#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub enum CardsCatchupConfig {
    Enabled,
    Disabled,
}

impl CardsCatchupConfig {
    #[must_use]
    pub const fn is_enabled(self) -> bool {
        matches!(self, CardsCatchupConfig::Enabled)
    }
}

/// Configuration for the scheduled daily themes batch job.
#[derive(Debug, Clone, PartialEq, Eq)]
pub enum ThemesJobConfig {
    Disabled,
    Enabled {
        utc_hour: u32,
        utc_minute: u32,
        owner: KnowledgeOwnerIds,
    },
}

impl ThemesJobConfig {
    #[must_use]
    pub const fn is_enabled(&self) -> bool {
        matches!(self, ThemesJobConfig::Enabled { .. })
    }
}

/// Configuration for themes startup catch-up.
#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub enum ThemesCatchupConfig {
    Enabled,
    Disabled,
}

impl ThemesCatchupConfig {
    #[must_use]
    pub const fn is_enabled(self) -> bool {
        matches!(self, ThemesCatchupConfig::Enabled)
    }
}

#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub struct SurfaceFreshnessConfig {
    pub three_day_recap_hours: i64,
    pub topic_cards_hours: i64,
    pub morning_letter_hours: i64,
}

impl SurfaceFreshnessConfig {
    #[must_use]
    pub const fn three_day_recap_budget(self) -> chrono::Duration {
        chrono::Duration::hours(self.three_day_recap_hours)
    }

    #[must_use]
    pub const fn topic_cards_budget(self) -> chrono::Duration {
        chrono::Duration::hours(self.topic_cards_hours)
    }

    #[must_use]
    pub const fn morning_letter_budget(self) -> chrono::Duration {
        chrono::Duration::hours(self.morning_letter_hours)
    }
}

#[derive(Debug, Clone, PartialEq)]
pub struct Config {
    http_bind: SocketAddr,
    llm_max_concurrency: NonZeroUsize,
    llm_prompt_version: String,
    recap_summary_temperature: f64,
    recap_db_dsn: String,
    news_creator_base_url: String,
    subworker_base_url: String,
    alt_backend_base_url: String,
    alt_backend_connect_timeout: Duration,
    alt_backend_read_timeout: Duration,
    alt_backend_total_timeout: Duration,
    http_max_retries: usize,
    http_backoff_base_ms: u64,
    http_backoff_cap_ms: u64,
    otel_exporter_endpoint: Option<String>,
    otel_sampling_ratio: f64,
    recap_window_days: u32,
    recap_3days_window_days: u32,
    recap_genres: Vec<String>,
    genre_classifier_weights_path: Option<String>,
    genre_classifier_weights_path_ja: Option<String>,
    genre_classifier_weights_path_en: Option<String>,
    genre_classifier_threshold: f32,
    genre_refine: FeatureToggle,
    genre_refine_require_tags: RequireTagsPolicy,
    genre_refine_rollout_pct: u8,
    lang_detect_min_chars: usize,
    lang_detect_min_confidence: f64,
    tag_label_graph_window: String,
    tag_label_graph_ttl: Duration,
    tag_generator_base_url: String,
    tag_generator_connect_timeout: Duration,
    tag_generator_total_timeout: Duration,
    tag_generator_enabled: FeatureToggle,
    min_documents_per_genre: usize,
    coherence_similarity_threshold: f32,
    subgenre_max_docs_per_genre: usize,
    subgenre_target_docs_per_subgenre: usize,
    subgenre_max_k: usize,
    subworker_coarse_classify_timeout: Duration,
    recap_pre_refresh_graph: FeatureToggle,
    recap_pre_refresh_timeout: Duration,
    llm_summary_timeout: Duration,
    recap_db_max_connections: u32,
    recap_db_min_connections: u32,
    recap_db_acquire_timeout: Duration,
    recap_db_idle_timeout: Duration,
    recap_db_max_lifetime: Duration,
    classification_queue_concurrency: usize,
    classification_queue_chunk_size: usize,
    classification_queue_max_retries: i32,
    classification_queue_retry_delay_ms: u64,
    job_retention_days: i64,
    resumable_max_age_hours: i64,
    classification_eval: ClassificationEvalConfig,
    clustering_genre_timeout: Duration,
    clustering_job_timeout: Duration,
    clustering_min_success_genres: usize,
    clustering_stuck_threshold: Duration,
    batch_summary_chunk_size: usize,
    embedding_required: FeatureToggle,
    knowledge_emit: KnowledgeEmit,
    max_degraded_genre_ratio: f64,
    admin_auth: AdminAuth,
    peer_identity: PeerIdentityConfig,
    eval_listener: EvalListenerConfig,
    cards_job: CardsJobConfig,
    cards_user_id: Option<uuid::Uuid>,
    cards_window_days: u32,
    cards_retry_delay_minutes: u64,
    cards_max_attempts: u32,
    cards_catchup: CardsCatchupConfig,
    themes_job: ThemesJobConfig,
    themes_retry_delay_minutes: u64,
    themes_max_attempts: u32,
    themes_catchup: ThemesCatchupConfig,
    surface_freshness: SurfaceFreshnessConfig,
}

/// Resolved knowledge-loop owner ids sourced from
/// `RECAP_KNOWLEDGE_OWNER_USER_ID` / `RECAP_KNOWLEDGE_OWNER_TENANT_ID`.
///
/// Only consulted when `RECAP_KNOWLEDGE_EMIT=true`, in which case both ids
/// must parse as UUIDs — anything less aborts startup (see
/// [`KnowledgeEmit`]).
#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub struct KnowledgeOwnerIds {
    pub user_id: uuid::Uuid,
    pub tenant_id: uuid::Uuid,
}

/// Wiring state of the persist-stage `recap.topic_snapshotted.v1` emit.
///
/// The half-enabled states (client built but no owner to scope jobs, owner
/// set but emit flag off) are unrepresentable: `Enabled` carries everything
/// emission needs, and the only other value is an explicit `Disabled`. The
/// producer ran for months with the emit flag on but the owner unset, limping
/// scopeless and never emitting — this type is why that cannot recur.
#[derive(Debug, Clone, PartialEq, Eq)]
enum KnowledgeEmit {
    Enabled {
        owner: KnowledgeOwnerIds,
        sovereign_url: String,
        token: Option<String>,
    },
    Disabled,
}

/// Shared bearer-token guard for recap-worker's own admin/mutating routes
/// (`/admin/jobs/retry`, `/admin/genre-learning`) and for the Authorization
/// header this process presents when it calls recap-subworker's
/// `/admin/*` / `/v1/runs`. recap-subworker has no caller other than
/// recap-worker, so provisioning a second secret for that direction would
/// only double the rotation surface without adding isolation — both sides
/// read the same `RECAP_ADMIN_TOKEN_FILE`-mounted secret.
#[derive(Debug, Clone, PartialEq, Eq)]
enum AdminAuth {
    Enabled { token: String },
    Disabled,
}

impl AdminAuth {
    fn token(&self) -> Option<&str> {
        match self {
            AdminAuth::Enabled { token } => Some(token),
            AdminAuth::Disabled => None,
        }
    }
}

#[derive(Debug, Error)]
pub enum ConfigError {
    #[error("missing environment variable: {0}")]
    Missing(&'static str),
    #[error("invalid value for {name}: {source}")]
    Invalid {
        name: &'static str,
        #[source]
        source: Box<dyn std::error::Error + Send + Sync>,
    },
}

fn invalid_config(
    name: &'static str,
    source: impl Into<Box<dyn std::error::Error + Send + Sync>>,
) -> ConfigError {
    ConfigError::Invalid {
        name,
        source: source.into(),
    }
}

struct BasicConfig {
    recap_db_dsn: String,
    http_bind: SocketAddr,
    llm_prompt_version: String,
    recap_summary_temperature: f64,
    llm_max_concurrency: NonZeroUsize,
    llm_summary_timeout: Duration,
    batch_summary_chunk_size: usize,
}

struct ExternalServiceConfig {
    news_creator_base_url: String,
    subworker_base_url: String,
    alt_backend_base_url: String,
    alt_backend_connect_timeout: Duration,
    alt_backend_read_timeout: Duration,
    alt_backend_total_timeout: Duration,
    http_max_retries: usize,
    http_backoff_base_ms: u64,
    http_backoff_cap_ms: u64,
    otel_exporter_endpoint: Option<String>,
    otel_sampling_ratio: f64,
}

struct BatchConfig {
    recap_window_days: u32,
    recap_3days_window_days: u32,
    recap_genres: Vec<String>,
    genre_classifier_weights_path: Option<String>,
    genre_classifier_weights_path_ja: Option<String>,
    genre_classifier_weights_path_en: Option<String>,
    genre_classifier_threshold: f32,
    genre_refine: FeatureToggle,
    genre_refine_require_tags: RequireTagsPolicy,
    genre_refine_rollout_pct: u8,
    lang_detect_min_chars: usize,
    lang_detect_min_confidence: f64,
}

struct GraphConfig {
    tag_label_graph_window: String,
    tag_label_graph_ttl: Duration,
}

#[allow(clippy::struct_field_names)] // Field names match Config struct for clarity
struct TagConfig {
    tag_generator_base_url: String,
    tag_generator_connect_timeout: Duration,
    tag_generator_total_timeout: Duration,
    tag_generator_enabled: FeatureToggle,
}

struct SubworkerConfig {
    min_documents_per_genre: usize,
    coherence_similarity_threshold: f32,
    subgenre_max_docs_per_genre: usize,
    subgenre_target_docs_per_subgenre: usize,
    subgenre_max_k: usize,
    coarse_classify_timeout: Duration,
}

struct PreRefreshConfig {
    recap_pre_refresh_graph: FeatureToggle,
    recap_pre_refresh_timeout: Duration,
}

#[allow(clippy::struct_field_names)] // Field names match Config struct for clarity
struct DbPoolConfig {
    recap_db_max_connections: u32,
    recap_db_min_connections: u32,
    recap_db_acquire_timeout: Duration,
    recap_db_idle_timeout: Duration,
    recap_db_max_lifetime: Duration,
}

#[allow(clippy::struct_field_names)] // Field names match Config struct for clarity
struct QueueConfig {
    classification_queue_concurrency: usize,
    classification_queue_chunk_size: usize,
    classification_queue_max_retries: i32,
    classification_queue_retry_delay_ms: u64,
}

#[allow(clippy::struct_field_names)] // Field names match Config struct for clarity
struct ThemesConfig {
    themes_job: ThemesJobConfig,
    themes_retry_delay_minutes: u64,
    themes_max_attempts: u32,
    themes_catchup: ThemesCatchupConfig,
}

impl Config {
    /// 環境変数から Recap Worker の設定値を読み込み、検証する。
    ///
    /// 必須の環境変数が揃っていない場合や、数値／アドレスのパースに失敗した場合はエラーを返す。
    ///
    /// # Errors
    /// `RECAP_DB_DSN` が未設定、もしくは各種値のパースに失敗した場合は [`ConfigError`] を返す。
    pub fn from_env() -> Result<Self, ConfigError> {
        let basic = load_basic_config()?;
        let external_services = load_external_service_config()?;
        validate_mtls_url_schemes(&external_services)?;
        let batch = load_batch_config()?;
        let graph = load_graph_config()?;
        let tag = load_tag_config()?;
        let subworker = load_subworker_config()?;
        let pre_refresh = load_pre_refresh_config()?;
        let db_pool = load_db_pool_config()?;
        let queue = load_classification_queue_config()?;
        let job_retention_days = parse_i64("RECAP_JOB_RETENTION_DAYS", 14)?;
        // Default 4h: a legit batch Recap typically finishes in 1–2h, so 4h
        // is ~2x headroom for a single crash-recover cycle. Longer ages are
        // almost always chronic (resume-loop + subworker-orphan deadlock,
        // see ADR-000709 post-mortem: job f67ffd79 ran for 7h+ through 5
        // restarts and never completed). Operators with legitimately
        // long-running jobs can set `RECAP_RESUMABLE_MAX_AGE_HOURS` higher.
        let resumable_max_age_hours = parse_i64("RECAP_RESUMABLE_MAX_AGE_HOURS", 4)?;
        let classification_eval_enabled = parse_bool("RECAP_CLASSIFICATION_EVAL_ENABLED", true)?;
        let classification_eval_use_bootstrap =
            parse_bool("RECAP_CLASSIFICATION_EVAL_USE_BOOTSTRAP", true)?;
        let classification_eval_n_bootstrap =
            parse_i32("RECAP_CLASSIFICATION_EVAL_N_BOOTSTRAP", 200)?;
        let classification_eval_use_cv = parse_bool("RECAP_CLASSIFICATION_EVAL_USE_CV", false)?;
        let classification_eval = if classification_eval_enabled {
            ClassificationEvalConfig::Enabled {
                bootstrap: if classification_eval_use_bootstrap {
                    BootstrapEvalConfig::Enabled {
                        n_bootstrap: classification_eval_n_bootstrap,
                    }
                } else {
                    BootstrapEvalConfig::Disabled
                },
                cv: if classification_eval_use_cv {
                    CrossValidationEvalConfig::Enabled
                } else {
                    CrossValidationEvalConfig::Disabled
                },
            }
        } else {
            ClassificationEvalConfig::Disabled
        };
        let clustering_genre_timeout =
            parse_duration_secs("RECAP_CLUSTERING_GENRE_TIMEOUT_SECS", 1500)?; // 25分
        let clustering_job_timeout =
            parse_duration_secs("RECAP_CLUSTERING_JOB_TIMEOUT_SECS", 1800)?; // 30分
        let clustering_min_success_genres = parse_usize("RECAP_CLUSTERING_MIN_SUCCESS_GENRES", 1)?;
        let clustering_stuck_threshold =
            parse_duration_secs("RECAP_CLUSTERING_STUCK_THRESHOLD_SECS", 600)?; // 10分
        let embedding_required = if parse_bool("RECAP_WORKER_EMBEDDING_REQUIRED", false)? {
            FeatureToggle::Enabled
        } else {
            FeatureToggle::Disabled
        };
        let knowledge_emit = load_knowledge_emit()?;
        // Default 0.5: a job where more than half of its dispatched genres
        // degraded (LLM overload, "Missing from batch response", ...) is a
        // quality collapse that must surface as `failed`, not silently
        // succeed with a handful of stored genres (CLAUDE.md rule 8).
        let max_degraded_genre_ratio = parse_f64("RECAP_MAX_DEGRADED_GENRE_RATIO", 0.5)?;
        let admin_auth = load_admin_auth()?;
        let peer_identity = load_peer_identity_from_env()?;
        validate_peer_identity_mtls_enforcement(&peer_identity)?;
        let eval_listener = load_eval_listener(&admin_auth)?;
        let cards_user_id = load_cards_user_id()?;
        let cards_job = load_cards_job(cards_user_id)?;
        let cards_catchup = load_cards_catchup(cards_job.is_enabled())?;
        let cards_window_days = parse_cards_window_days()?;
        let cards_retry_delay_minutes = parse_cards_retry_delay_minutes()?;
        let cards_max_attempts = parse_cards_max_attempts()?;
        let themes = load_themes_config(&knowledge_emit)?;
        let surface_freshness = load_surface_freshness()?;

        Ok(Self::from_components(
            basic,
            external_services,
            batch,
            graph,
            tag,
            subworker,
            pre_refresh,
            db_pool,
            queue,
            job_retention_days,
            resumable_max_age_hours,
            classification_eval,
            clustering_genre_timeout,
            clustering_job_timeout,
            clustering_min_success_genres,
            clustering_stuck_threshold,
            embedding_required,
            knowledge_emit,
            max_degraded_genre_ratio,
            admin_auth,
            peer_identity,
            eval_listener,
            cards_job,
            cards_user_id,
            cards_window_days,
            cards_retry_delay_minutes,
            cards_max_attempts,
            cards_catchup,
            themes,
            surface_freshness,
        ))
    }

    #[allow(clippy::too_many_arguments)] // Internal helper method that groups related configs
    fn from_components(
        basic: BasicConfig,
        external_services: ExternalServiceConfig,
        batch: BatchConfig,
        graph: GraphConfig,
        tag: TagConfig,
        subworker: SubworkerConfig,
        pre_refresh: PreRefreshConfig,
        db_pool: DbPoolConfig,
        queue: QueueConfig,
        job_retention_days: i64,
        resumable_max_age_hours: i64,
        classification_eval: ClassificationEvalConfig,
        clustering_genre_timeout: Duration,
        clustering_job_timeout: Duration,
        clustering_min_success_genres: usize,
        clustering_stuck_threshold: Duration,
        embedding_required: FeatureToggle,
        knowledge_emit: KnowledgeEmit,
        max_degraded_genre_ratio: f64,
        admin_auth: AdminAuth,
        peer_identity: PeerIdentityConfig,
        eval_listener: EvalListenerConfig,
        cards_job: CardsJobConfig,
        cards_user_id: Option<uuid::Uuid>,
        cards_window_days: u32,
        cards_retry_delay_minutes: u64,
        cards_max_attempts: u32,
        cards_catchup: CardsCatchupConfig,
        themes: ThemesConfig,
        surface_freshness: SurfaceFreshnessConfig,
    ) -> Self {
        Self {
            http_bind: basic.http_bind,
            llm_max_concurrency: basic.llm_max_concurrency,
            llm_prompt_version: basic.llm_prompt_version,
            recap_summary_temperature: basic.recap_summary_temperature,
            recap_db_dsn: basic.recap_db_dsn,
            news_creator_base_url: external_services.news_creator_base_url,
            subworker_base_url: external_services.subworker_base_url,
            alt_backend_base_url: external_services.alt_backend_base_url,
            alt_backend_connect_timeout: external_services.alt_backend_connect_timeout,
            alt_backend_read_timeout: external_services.alt_backend_read_timeout,
            alt_backend_total_timeout: external_services.alt_backend_total_timeout,
            http_max_retries: external_services.http_max_retries,
            http_backoff_base_ms: external_services.http_backoff_base_ms,
            http_backoff_cap_ms: external_services.http_backoff_cap_ms,
            otel_exporter_endpoint: external_services.otel_exporter_endpoint,
            otel_sampling_ratio: external_services.otel_sampling_ratio,
            recap_window_days: batch.recap_window_days,
            recap_3days_window_days: batch.recap_3days_window_days,
            recap_genres: batch.recap_genres,
            genre_classifier_weights_path: batch.genre_classifier_weights_path,
            genre_classifier_weights_path_ja: batch.genre_classifier_weights_path_ja,
            genre_classifier_weights_path_en: batch.genre_classifier_weights_path_en,
            genre_classifier_threshold: batch.genre_classifier_threshold,
            genre_refine: batch.genre_refine,
            lang_detect_min_chars: batch.lang_detect_min_chars,
            lang_detect_min_confidence: batch.lang_detect_min_confidence,
            genre_refine_require_tags: batch.genre_refine_require_tags,
            genre_refine_rollout_pct: batch.genre_refine_rollout_pct,
            tag_label_graph_window: graph.tag_label_graph_window,
            tag_label_graph_ttl: graph.tag_label_graph_ttl,
            tag_generator_base_url: tag.tag_generator_base_url,
            tag_generator_connect_timeout: tag.tag_generator_connect_timeout,
            tag_generator_total_timeout: tag.tag_generator_total_timeout,
            tag_generator_enabled: tag.tag_generator_enabled,
            min_documents_per_genre: subworker.min_documents_per_genre,
            coherence_similarity_threshold: subworker.coherence_similarity_threshold,
            subgenre_max_docs_per_genre: subworker.subgenre_max_docs_per_genre,
            subgenre_target_docs_per_subgenre: subworker.subgenre_target_docs_per_subgenre,
            subgenre_max_k: subworker.subgenre_max_k,
            subworker_coarse_classify_timeout: subworker.coarse_classify_timeout,
            recap_pre_refresh_graph: pre_refresh.recap_pre_refresh_graph,
            recap_pre_refresh_timeout: pre_refresh.recap_pre_refresh_timeout,
            llm_summary_timeout: basic.llm_summary_timeout,
            recap_db_max_connections: db_pool.recap_db_max_connections,
            recap_db_min_connections: db_pool.recap_db_min_connections,
            recap_db_acquire_timeout: db_pool.recap_db_acquire_timeout,
            recap_db_idle_timeout: db_pool.recap_db_idle_timeout,
            recap_db_max_lifetime: db_pool.recap_db_max_lifetime,
            classification_queue_concurrency: queue.classification_queue_concurrency,
            classification_queue_chunk_size: queue.classification_queue_chunk_size,
            classification_queue_max_retries: queue.classification_queue_max_retries,
            classification_queue_retry_delay_ms: queue.classification_queue_retry_delay_ms,
            job_retention_days,
            resumable_max_age_hours,
            classification_eval,
            clustering_genre_timeout,
            clustering_job_timeout,
            clustering_min_success_genres,
            clustering_stuck_threshold,
            batch_summary_chunk_size: basic.batch_summary_chunk_size,
            embedding_required,
            knowledge_emit,
            max_degraded_genre_ratio,
            admin_auth,
            peer_identity,
            eval_listener,
            cards_job,
            cards_user_id,
            cards_window_days,
            cards_retry_delay_minutes,
            cards_max_attempts,
            cards_catchup,
            themes_job: themes.themes_job,
            themes_retry_delay_minutes: themes.themes_retry_delay_minutes,
            themes_max_attempts: themes.themes_max_attempts,
            themes_catchup: themes.themes_catchup,
            surface_freshness,
        }
    }

    #[must_use]
    pub fn http_bind(&self) -> SocketAddr {
        self.http_bind
    }

    #[must_use]
    pub fn llm_max_concurrency(&self) -> NonZeroUsize {
        self.llm_max_concurrency
    }

    #[must_use]
    pub fn llm_prompt_version(&self) -> &str {
        &self.llm_prompt_version
    }

    #[must_use]
    pub fn recap_summary_temperature(&self) -> f64 {
        self.recap_summary_temperature
    }

    #[must_use]
    pub fn recap_db_dsn(&self) -> &str {
        &self.recap_db_dsn
    }

    #[must_use]
    pub fn news_creator_base_url(&self) -> &str {
        &self.news_creator_base_url
    }

    #[must_use]
    pub fn subworker_base_url(&self) -> &str {
        &self.subworker_base_url
    }

    #[must_use]
    pub fn alt_backend_base_url(&self) -> &str {
        &self.alt_backend_base_url
    }

    #[must_use]
    pub fn alt_backend_connect_timeout(&self) -> Duration {
        self.alt_backend_connect_timeout
    }

    #[must_use]
    pub fn alt_backend_read_timeout(&self) -> Duration {
        self.alt_backend_read_timeout
    }

    #[must_use]
    pub fn alt_backend_total_timeout(&self) -> Duration {
        self.alt_backend_total_timeout
    }

    #[must_use]
    pub fn http_max_retries(&self) -> usize {
        self.http_max_retries
    }

    #[must_use]
    pub fn http_backoff_base_ms(&self) -> u64 {
        self.http_backoff_base_ms
    }

    #[must_use]
    pub fn http_backoff_cap_ms(&self) -> u64 {
        self.http_backoff_cap_ms
    }

    #[must_use]
    pub fn otel_exporter_endpoint(&self) -> Option<&str> {
        self.otel_exporter_endpoint.as_deref()
    }

    #[must_use]
    pub fn otel_sampling_ratio(&self) -> f64 {
        self.otel_sampling_ratio
    }

    #[must_use]
    pub fn recap_window_days(&self) -> u32 {
        self.recap_window_days
    }

    #[must_use]
    pub fn recap_3days_window_days(&self) -> u32 {
        self.recap_3days_window_days
    }

    #[must_use]
    pub fn recap_genres(&self) -> &[String] {
        &self.recap_genres
    }

    #[must_use]
    pub fn genre_classifier_weights_path(&self) -> Option<&str> {
        self.genre_classifier_weights_path.as_deref()
    }

    #[must_use]
    pub fn genre_classifier_weights_path_ja(&self) -> Option<&str> {
        self.genre_classifier_weights_path_ja.as_deref()
    }

    #[must_use]
    pub fn genre_classifier_weights_path_en(&self) -> Option<&str> {
        self.genre_classifier_weights_path_en.as_deref()
    }

    #[must_use]
    pub fn genre_classifier_threshold(&self) -> f32 {
        self.genre_classifier_threshold
    }

    #[must_use]
    pub fn lang_detect_min_chars(&self) -> usize {
        self.lang_detect_min_chars
    }

    #[must_use]
    pub fn lang_detect_min_confidence(&self) -> f64 {
        self.lang_detect_min_confidence
    }

    #[must_use]
    pub fn genre_refine_enabled(&self) -> bool {
        self.genre_refine.is_enabled()
    }

    #[must_use]
    pub fn genre_refine_require_tags(&self) -> bool {
        self.genre_refine_require_tags.requires_tags()
    }

    #[must_use]
    pub fn genre_refine_rollout_pct(&self) -> u8 {
        self.genre_refine_rollout_pct
    }

    #[must_use]
    pub fn tag_label_graph_window(&self) -> &str {
        &self.tag_label_graph_window
    }

    #[must_use]
    pub fn tag_label_graph_ttl(&self) -> Duration {
        self.tag_label_graph_ttl
    }

    #[must_use]
    pub fn tag_generator_base_url(&self) -> &str {
        &self.tag_generator_base_url
    }

    #[must_use]
    pub fn tag_generator_connect_timeout(&self) -> Duration {
        self.tag_generator_connect_timeout
    }

    #[must_use]
    pub fn tag_generator_total_timeout(&self) -> Duration {
        self.tag_generator_total_timeout
    }

    /// Whether the tag-generator client is intentionally enabled.
    ///
    /// Defaults to `true` (pre-existing behaviour). `TAG_GENERATOR_ENABLED=false`
    /// is the only legitimate "intentionally disabled" path — distinguishing it
    /// from a construction failure is the point of this flag (CLAUDE.md rule 8).
    #[must_use]
    pub fn tag_generator_enabled(&self) -> bool {
        self.tag_generator_enabled.is_enabled()
    }

    #[must_use]
    pub fn min_documents_per_genre(&self) -> usize {
        self.min_documents_per_genre
    }

    #[must_use]
    pub fn coherence_similarity_threshold(&self) -> f32 {
        self.coherence_similarity_threshold
    }

    #[must_use]
    pub fn subgenre_max_docs_per_genre(&self) -> usize {
        self.subgenre_max_docs_per_genre
    }

    #[must_use]
    pub fn subgenre_target_docs_per_subgenre(&self) -> usize {
        self.subgenre_target_docs_per_subgenre
    }

    #[must_use]
    pub fn subgenre_max_k(&self) -> usize {
        self.subgenre_max_k
    }

    /// Per-call timeout for `SubworkerClient::classify_coarse`. Bounds how
    /// long a slow-but-alive subworker can stall a single genre-stage call
    /// before the bounded retry (and, if exhausted, the per-article
    /// fallback-to-"other" in `pipeline::genre`) takes over.
    #[must_use]
    pub fn subworker_coarse_classify_timeout(&self) -> Duration {
        self.subworker_coarse_classify_timeout
    }

    pub fn recap_pre_refresh_graph_enabled(&self) -> bool {
        self.recap_pre_refresh_graph.is_enabled()
    }

    pub fn recap_pre_refresh_timeout(&self) -> Duration {
        self.recap_pre_refresh_timeout
    }

    #[must_use]
    pub fn llm_summary_timeout(&self) -> Duration {
        self.llm_summary_timeout
    }

    #[must_use]
    pub fn recap_db_max_connections(&self) -> u32 {
        self.recap_db_max_connections
    }

    #[must_use]
    pub fn recap_db_min_connections(&self) -> u32 {
        self.recap_db_min_connections
    }

    #[must_use]
    pub fn recap_db_acquire_timeout(&self) -> Duration {
        self.recap_db_acquire_timeout
    }

    #[must_use]
    pub fn recap_db_idle_timeout(&self) -> Duration {
        self.recap_db_idle_timeout
    }

    #[must_use]
    pub fn recap_db_max_lifetime(&self) -> Duration {
        self.recap_db_max_lifetime
    }

    #[must_use]
    pub fn classification_queue_concurrency(&self) -> usize {
        self.classification_queue_concurrency
    }

    #[must_use]
    pub fn classification_queue_chunk_size(&self) -> usize {
        self.classification_queue_chunk_size
    }

    #[must_use]
    pub fn classification_queue_max_retries(&self) -> i32 {
        self.classification_queue_max_retries
    }

    #[must_use]
    pub fn classification_queue_retry_delay_ms(&self) -> u64 {
        self.classification_queue_retry_delay_ms
    }

    #[must_use]
    pub fn resumable_max_age_hours(&self) -> i64 {
        self.resumable_max_age_hours
    }

    pub fn job_retention_days(&self) -> i64 {
        self.job_retention_days
    }

    #[must_use]
    pub fn classification_eval_enabled(&self) -> bool {
        matches!(
            self.classification_eval,
            ClassificationEvalConfig::Enabled { .. }
        )
    }

    #[must_use]
    pub fn classification_eval_use_bootstrap(&self) -> bool {
        matches!(
            self.classification_eval,
            ClassificationEvalConfig::Enabled {
                bootstrap: BootstrapEvalConfig::Enabled { .. },
                ..
            }
        )
    }

    #[must_use]
    pub fn classification_eval_n_bootstrap(&self) -> i32 {
        match self.classification_eval {
            ClassificationEvalConfig::Enabled {
                bootstrap: BootstrapEvalConfig::Enabled { n_bootstrap },
                ..
            } => n_bootstrap,
            _ => 0,
        }
    }

    #[must_use]
    pub fn classification_eval_use_cv(&self) -> bool {
        matches!(
            self.classification_eval,
            ClassificationEvalConfig::Enabled {
                cv: CrossValidationEvalConfig::Enabled,
                ..
            }
        )
    }

    #[must_use]
    pub fn clustering_genre_timeout(&self) -> Duration {
        self.clustering_genre_timeout
    }

    #[must_use]
    pub fn clustering_job_timeout(&self) -> Duration {
        self.clustering_job_timeout
    }

    #[must_use]
    pub fn clustering_min_success_genres(&self) -> usize {
        self.clustering_min_success_genres
    }

    #[must_use]
    pub fn clustering_stuck_threshold(&self) -> Duration {
        self.clustering_stuck_threshold
    }

    #[must_use]
    pub fn batch_summary_chunk_size(&self) -> usize {
        self.batch_summary_chunk_size
    }

    /// Whether the rust-bert sentence-embedding service is a hard startup requirement.
    ///
    /// Returns `true` when `RECAP_WORKER_EMBEDDING_REQUIRED=true`. Under that
    /// policy, `EmbeddingService::new()` failing during `ComponentRegistry::build`
    /// must abort startup (fail-closed, mirrors the joblib validator pattern in
    /// ADR-000825) rather than silently degrading to keyword-only filtering.
    /// Default is `false` for dev/test stacks that have not populated the
    /// `/opt/rustbert-cache` directory.
    #[must_use]
    pub fn embedding_required(&self) -> bool {
        self.embedding_required.is_enabled()
    }

    /// Resolved knowledge-loop owner for the `recap.topic_snapshotted.v1`
    /// emit, or `None` when `RECAP_KNOWLEDGE_OWNER_USER_ID` /
    /// `RECAP_KNOWLEDGE_OWNER_TENANT_ID` are absent or not both valid UUIDs.
    /// `None` means the scheduler leaves every `JobContext` scopeless and the
    /// persist-stage emit guard keeps emission off.
    #[must_use]
    /// Owner ids that scope every JobContext for the topic-snapshot emit.
    /// `Some` exactly when `RECAP_KNOWLEDGE_EMIT=true` (config validation
    /// guarantees the pair); `None` means emission is explicitly disabled.
    pub fn knowledge_owner(&self) -> Option<KnowledgeOwnerIds> {
        match &self.knowledge_emit {
            KnowledgeEmit::Enabled { owner, .. } => Some(*owner),
            KnowledgeEmit::Disabled => None,
        }
    }

    /// Base URL of knowledge-sovereign for the topic-snapshot emit.
    /// `Some` exactly when `RECAP_KNOWLEDGE_EMIT=true`.
    pub fn knowledge_sovereign_url(&self) -> Option<&str> {
        match &self.knowledge_emit {
            KnowledgeEmit::Enabled { sovereign_url, .. } => Some(sovereign_url),
            KnowledgeEmit::Disabled => None,
        }
    }

    /// Sovereign Bearer token for the topic-snapshot emit, if caller authentication is enabled.
    /// `Some` when `RECAP_KNOWLEDGE_EMIT=true` and a valid token file was supplied.
    /// `None` when emission is disabled or `RECAP_KNOWLEDGE_SOVEREIGN_AUTH=disabled`.
    pub fn knowledge_sovereign_token(&self) -> Option<&str> {
        match &self.knowledge_emit {
            KnowledgeEmit::Enabled { token, .. } => token.as_deref(),
            KnowledgeEmit::Disabled => None,
        }
    }

    /// Maximum tolerated ratio of failed/degraded genres among a job's
    /// dispatched genres (`genres_failed / (genres_stored + genres_failed)`)
    /// before `Scheduler::evaluate_job_outcome` marks the job `failed`
    /// instead of `completed`, even when some genres were stored. Defaults
    /// to `0.5`: a job where more than half the dispatched genres degraded
    /// is a quality collapse that must be loud, not a silent partial
    /// success.
    #[must_use]
    pub fn max_degraded_genre_ratio(&self) -> f64 {
        self.max_degraded_genre_ratio
    }

    /// Bearer token guarding `/admin/jobs/retry`, `/admin/genre-learning`
    /// and every outbound call this process makes into recap-subworker's
    /// `/admin/*` / `/v1/runs`. `None` exactly when `RECAP_ADMIN_AUTH=disabled`
    /// was set explicitly (CLAUDE.md rule 9: disabled is never inferred).
    #[must_use]
    pub fn admin_auth_token(&self) -> Option<&str> {
        self.admin_auth.token()
    }

    #[must_use]
    pub fn peer_identity(&self) -> &PeerIdentityConfig {
        &self.peer_identity
    }

    /// Evaluation HTTP listener configuration.
    #[must_use]
    pub fn eval_listener(&self) -> &EvalListenerConfig {
        &self.eval_listener
    }

    /// Returns true if the evaluation HTTP listener is enabled.
    #[must_use]
    pub fn eval_listener_enabled(&self) -> bool {
        matches!(self.eval_listener, EvalListenerConfig::Enabled { .. })
    }

    /// Scheduled cards batch job configuration.
    #[must_use]
    pub fn cards_job(&self) -> &CardsJobConfig {
        &self.cards_job
    }

    /// Returns true if the scheduled cards batch job is enabled.
    #[must_use]
    pub fn cards_job_enabled(&self) -> bool {
        matches!(self.cards_job, CardsJobConfig::Enabled { .. })
    }

    /// User ID scoped for cards batch job and evaluation replay.
    #[must_use]
    pub fn cards_user_id(&self) -> Option<uuid::Uuid> {
        self.cards_user_id
    }

    /// Window in days for topic cards aggregation (1..=8, default 3).
    #[must_use]
    pub fn cards_window_days(&self) -> u32 {
        self.cards_window_days
    }

    /// Retry delay in minutes for failed topic cards runs (1..=180, default 15).
    #[must_use]
    pub fn cards_retry_delay_minutes(&self) -> u64 {
        self.cards_retry_delay_minutes
    }

    /// Maximum total attempts for a topic cards run (1..=5, default 3).
    #[must_use]
    pub fn cards_max_attempts(&self) -> u32 {
        self.cards_max_attempts
    }

    /// Cards startup catch-up policy.
    #[must_use]
    pub fn cards_catchup(&self) -> CardsCatchupConfig {
        self.cards_catchup
    }

    /// Returns true if cards startup catch-up is enabled.
    #[must_use]
    pub fn cards_catchup_enabled(&self) -> bool {
        self.cards_catchup.is_enabled()
    }

    /// Scheduled themes daily batch job configuration.
    #[must_use]
    pub fn themes_job(&self) -> &ThemesJobConfig {
        &self.themes_job
    }

    /// Returns true if the scheduled themes batch pipeline is enabled.
    #[must_use]
    pub fn themes_enabled(&self) -> bool {
        self.themes_job.is_enabled()
    }

    /// Retry delay in minutes for failed themes runs (1..=180, default 15).
    #[must_use]
    pub fn themes_retry_delay_minutes(&self) -> u64 {
        self.themes_retry_delay_minutes
    }

    /// Maximum total attempts for a themes run (1..=5, default 3).
    #[must_use]
    pub fn themes_max_attempts(&self) -> u32 {
        self.themes_max_attempts
    }

    /// Themes startup catch-up policy.
    #[must_use]
    pub fn themes_catchup(&self) -> ThemesCatchupConfig {
        self.themes_catchup
    }

    /// Returns true if themes startup catch-up is enabled.
    #[must_use]
    pub fn themes_catchup_enabled(&self) -> bool {
        self.themes_catchup.is_enabled()
    }

    #[must_use]
    pub const fn surface_freshness(&self) -> SurfaceFreshnessConfig {
        self.surface_freshness
    }
}

fn load_basic_config() -> Result<BasicConfig, ConfigError> {
    let recap_db_dsn = load_database_dsn()?;
    let http_bind = parse_socket_addr("RECAP_WORKER_HTTP_BIND", "0.0.0.0:9005")?;
    let llm_prompt_version =
        env::var("LLM_PROMPT_VERSION").unwrap_or_else(|_| "recap-ja-v2".to_string());
    let recap_summary_temperature = parse_f64("RECAP_SUMMARY_TEMPERATURE", 0.0)?;
    let llm_max_concurrency = parse_non_zero_usize("LLM_MAX_CONCURRENCY", 1)?;
    let llm_summary_timeout = parse_duration_secs("LLM_SUMMARY_TIMEOUT_SECS", 600)?;
    let batch_summary_chunk_size = parse_non_zero_usize("RECAP_BATCH_SUMMARY_CHUNK_SIZE", 3)?.get();

    Ok(BasicConfig {
        recap_db_dsn,
        http_bind,
        llm_prompt_version,
        recap_summary_temperature,
        llm_max_concurrency,
        llm_summary_timeout,
        batch_summary_chunk_size,
    })
}

fn validate_mtls_url_schemes(external: &ExternalServiceConfig) -> Result<(), ConfigError> {
    if !crate::tls::enforced() {
        return Ok(());
    }
    for (name, url) in [
        ("SUBWORKER_BASE_URL", external.subworker_base_url.as_str()),
        (
            "NEWS_CREATOR_BASE_URL",
            external.news_creator_base_url.as_str(),
        ),
    ] {
        if !url.starts_with("https://") {
            return Err(invalid_config(
                name,
                format!("MTLS_ENFORCE=true requires https:// scheme, got: {url}"),
            ));
        }
    }
    Ok(())
}

fn validate_peer_identity_mtls_enforcement(
    peer_identity: &PeerIdentityConfig,
) -> Result<(), ConfigError> {
    let enforced = crate::tls::enforced();
    match (peer_identity, enforced) {
        (PeerIdentityConfig::Enabled { .. }, false) => Err(invalid_config(
            "MTLS_ALLOWED_PEERS",
            "enabled peer allow-list requires MTLS_ENFORCE=true (or set MTLS_ALLOWED_PEERS=disabled)",
        )),
        (PeerIdentityConfig::Disabled, true) => Err(invalid_config(
            "MTLS_ALLOWED_PEERS",
            "MTLS_ENFORCE=true requires a non-empty peer allow-list (cannot be 'disabled')",
        )),
        _ => Ok(()),
    }
}

fn load_external_service_config() -> Result<ExternalServiceConfig, ConfigError> {
    let news_creator_base_url = env_var("NEWS_CREATOR_BASE_URL")?;
    let subworker_base_url = env_var("SUBWORKER_BASE_URL")?;
    let alt_backend_base_url = env_var("ALT_BACKEND_BASE_URL")?;

    let (alt_backend_connect_timeout, alt_backend_read_timeout, alt_backend_total_timeout) =
        load_http_timeout_config()?;
    let (http_max_retries, http_backoff_base_ms, http_backoff_cap_ms) = load_retry_config()?;
    let (otel_exporter_endpoint, otel_sampling_ratio) = load_observability_config()?;

    Ok(ExternalServiceConfig {
        news_creator_base_url,
        subworker_base_url,
        alt_backend_base_url,
        alt_backend_connect_timeout,
        alt_backend_read_timeout,
        alt_backend_total_timeout,
        http_max_retries,
        http_backoff_base_ms,
        http_backoff_cap_ms,
        otel_exporter_endpoint,
        otel_sampling_ratio,
    })
}

fn load_database_dsn() -> Result<String, ConfigError> {
    match env_var("RECAP_DB_DSN") {
        Ok(dsn) => Ok(dsn),
        Err(ConfigError::Missing(_)) => {
            // Try to build from components
            // Check all components exist before building DSN
            // This ensures we return RECAP_DB_DSN error if all components are missing
            if env_var("RECAP_DB_HOST").is_err()
                && env_var("RECAP_DB_PORT").is_err()
                && env_var("RECAP_DB_USER").is_err()
                && env_var("RECAP_DB_NAME").is_err()
                && env_var("RECAP_DB_PASSWORD").is_err()
            {
                return Err(ConfigError::Missing("RECAP_DB_DSN"));
            }
            let host = env_var("RECAP_DB_HOST")?;
            let port = env_var("RECAP_DB_PORT")?;
            let user = env_var("RECAP_DB_USER")?;
            let dbname = env_var("RECAP_DB_NAME")?;
            let password = env_var("RECAP_DB_PASSWORD")?;
            Ok(format!(
                "postgres://{}:{}@{}:{}/{}",
                user, password, host, port, dbname
            ))
        }
        Err(e) => Err(e),
    }
}

fn load_http_timeout_config() -> Result<(Duration, Duration, Duration), ConfigError> {
    let connect_timeout = parse_duration_ms("ALT_BACKEND_CONNECT_TIMEOUT_MS", 3000)?;
    let read_timeout = parse_duration_ms("ALT_BACKEND_READ_TIMEOUT_MS", 20000)?;
    let total_timeout = parse_duration_ms("ALT_BACKEND_TOTAL_TIMEOUT_MS", 30000)?;
    Ok((connect_timeout, read_timeout, total_timeout))
}

fn load_retry_config() -> Result<(usize, u64, u64), ConfigError> {
    let max_retries = parse_usize("HTTP_MAX_RETRIES", 3)?;
    let backoff_base_ms = parse_u64("HTTP_BACKOFF_BASE_MS", 250)?;
    let backoff_cap_ms = parse_u64("HTTP_BACKOFF_CAP_MS", 10000)?;
    Ok((max_retries, backoff_base_ms, backoff_cap_ms))
}

fn load_observability_config() -> Result<(Option<String>, f64), ConfigError> {
    let exporter_endpoint = env_var_optional("OTEL_EXPORTER_ENDPOINT");
    let sampling_ratio = parse_f64("OTEL_SAMPLING_RATIO", 1.0)?;
    Ok((exporter_endpoint, sampling_ratio))
}

fn load_batch_config() -> Result<BatchConfig, ConfigError> {
    let window_days = parse_u32("RECAP_WINDOW_DAYS", 7)?;
    let three_day_window = parse_u32("RECAP_3DAYS_WINDOW_DAYS", 3)?;
    let genres = parse_csv(
        "RECAP_GENRES",
        "ai_data,climate_environment,consumer_products,consumer_tech,culture_arts,cybersecurity,diplomacy_security,economics_macro,education,energy_transition,film_tv,food_cuisine,games_esports,health_medicine,home_living,industry_logistics,internet_platforms,labor_workplace,law_crime,life_science,markets_finance,mobility_automotive,music_audio,politics_government,society_demographics,software_dev,space_astronomy,sports,startups_innovation,travel_places",
    );
    // レガシー: RECAP_GENRE_MODEL_WEIGHTSはJAのデフォルトとして扱う
    let classifier_weights_path = env_var_optional("RECAP_GENRE_MODEL_WEIGHTS");
    // 新規: 言語別の重みファイルパス
    let classifier_weights_path_ja =
        env_var_optional("RECAP_GENRE_MODEL_WEIGHTS_JA").or(classifier_weights_path.clone());
    let classifier_weights_path_en = env_var_optional("RECAP_GENRE_MODEL_WEIGHTS_EN");
    let classifier_threshold = parse_f64("RECAP_GENRE_MODEL_THRESHOLD", 0.5)? as f32;
    let refine_enabled = parse_bool("RECAP_GENRE_REFINE_ENABLED", false)?;
    let refine_require_tags = parse_bool("RECAP_GENRE_REFINE_REQUIRE_TAGS", true)?;
    let refine_rollout_pct = parse_percentage("RECAP_GENRE_REFINE_ROLLOUT_PERCENT", 100)?;
    let lang_detect_min_chars = parse_usize("RECAP_LANG_DETECT_MIN_CHARS", 50)?;
    let lang_detect_min_confidence = parse_f64("RECAP_LANG_DETECT_MIN_CONFIDENCE", 0.65)?;
    Ok(BatchConfig {
        recap_window_days: window_days,
        recap_3days_window_days: three_day_window,
        recap_genres: genres,
        genre_classifier_weights_path: classifier_weights_path,
        genre_classifier_weights_path_ja: classifier_weights_path_ja,
        genre_classifier_weights_path_en: classifier_weights_path_en,
        genre_classifier_threshold: classifier_threshold,
        genre_refine: if refine_enabled {
            FeatureToggle::Enabled
        } else {
            FeatureToggle::Disabled
        },
        genre_refine_require_tags: if refine_require_tags {
            RequireTagsPolicy::Require
        } else {
            RequireTagsPolicy::Optional
        },
        genre_refine_rollout_pct: refine_rollout_pct,
        lang_detect_min_chars,
        lang_detect_min_confidence,
    })
}

fn load_graph_config() -> Result<GraphConfig, ConfigError> {
    let window = env::var("TAG_LABEL_GRAPH_WINDOW").unwrap_or_else(|_| "7d".to_string());
    let ttl = Duration::from_secs(parse_u64("TAG_LABEL_GRAPH_TTL_SECONDS", 900)?);
    Ok(GraphConfig {
        tag_label_graph_window: window,
        tag_label_graph_ttl: ttl,
    })
}

fn load_tag_config() -> Result<TagConfig, ConfigError> {
    let base_url = env::var("TAG_GENERATOR_BASE_URL")
        .unwrap_or_else(|_| "http://tag-generator:9400".to_string());
    let connect_timeout = parse_duration_ms("TAG_GENERATOR_CONNECT_TIMEOUT_MS", 3000)?;
    let total_timeout = parse_duration_ms("TAG_GENERATOR_TOTAL_TIMEOUT_MS", 30000)?;
    // Default true preserves pre-existing behaviour (tag-generator always
    // attempted). Explicit `TAG_GENERATOR_ENABLED=false` is the only
    // legitimate "intentionally disabled" path — a construction failure
    // while enabled must propagate as a startup error, not degrade to
    // `None` (CLAUDE.md rule 8 / PM-2026-045).
    let tag_generator_enabled = if parse_bool("TAG_GENERATOR_ENABLED", true)? {
        FeatureToggle::Enabled
    } else {
        FeatureToggle::Disabled
    };
    Ok(TagConfig {
        tag_generator_base_url: base_url,
        tag_generator_connect_timeout: connect_timeout,
        tag_generator_total_timeout: total_timeout,
        tag_generator_enabled,
    })
}

fn load_subworker_config() -> Result<SubworkerConfig, ConfigError> {
    let min_documents = parse_usize("RECAP_MIN_DOCUMENTS_PER_GENRE", 3)?;
    let similarity_threshold = parse_f64("RECAP_COHERENCE_SIMILARITY_THRESHOLD", 0.5)? as f32;
    let subgenre_max_docs = parse_usize("RECAP_SUBGENRE_MAX_DOCS_PER_GENRE", 200)?;
    let subgenre_target_docs = parse_usize("RECAP_SUBGENRE_TARGET_DOCS_PER_SUBGENRE", 50)?;
    let subgenre_max_k = parse_usize("RECAP_SUBGENRE_MAX_K", 10)?;
    let coarse_classify_timeout =
        parse_duration_secs("RECAP_SUBWORKER_COARSE_CLASSIFY_TIMEOUT_SECS", 30)?;
    Ok(SubworkerConfig {
        min_documents_per_genre: min_documents,
        coherence_similarity_threshold: similarity_threshold,
        subgenre_max_docs_per_genre: subgenre_max_docs,
        subgenre_target_docs_per_subgenre: subgenre_target_docs,
        subgenre_max_k,
        coarse_classify_timeout,
    })
}

fn load_pre_refresh_config() -> Result<PreRefreshConfig, ConfigError> {
    let enabled = parse_bool("RECAP_PRE_REFRESH_GRAPH_ENABLED", true)?;
    let timeout = parse_duration_secs("RECAP_PRE_REFRESH_TIMEOUT_SECS", 300)?;
    Ok(PreRefreshConfig {
        recap_pre_refresh_graph: if enabled {
            FeatureToggle::Enabled
        } else {
            FeatureToggle::Disabled
        },
        recap_pre_refresh_timeout: timeout,
    })
}

fn load_db_pool_config() -> Result<DbPoolConfig, ConfigError> {
    let max_connections = parse_u32("RECAP_DB_MAX_CONNECTIONS", 50)?;
    let min_connections = parse_u32("RECAP_DB_MIN_CONNECTIONS", 5)?;
    let acquire_timeout = parse_duration_secs("RECAP_DB_ACQUIRE_TIMEOUT_SECS", 60)?;
    let idle_timeout = parse_duration_secs("RECAP_DB_IDLE_TIMEOUT_SECS", 600)?;
    let max_lifetime = parse_duration_secs("RECAP_DB_MAX_LIFETIME_SECS", 1800)?;
    Ok(DbPoolConfig {
        recap_db_max_connections: max_connections,
        recap_db_min_connections: min_connections,
        recap_db_acquire_timeout: acquire_timeout,
        recap_db_idle_timeout: idle_timeout,
        recap_db_max_lifetime: max_lifetime,
    })
}

fn load_classification_queue_config() -> Result<QueueConfig, ConfigError> {
    let concurrency = parse_usize("CLASSIFICATION_QUEUE_CONCURRENCY", 8)?;
    let chunk_size = parse_usize("CLASSIFICATION_QUEUE_CHUNK_SIZE", CLASSIFY_CHUNK_SIZE)?;
    let max_retries = parse_u64("CLASSIFICATION_QUEUE_MAX_RETRIES", 3)? as i32;
    let retry_delay_ms = parse_u64("CLASSIFICATION_QUEUE_RETRY_DELAY_MS", 5000)?;
    Ok(QueueConfig {
        classification_queue_concurrency: concurrency,
        classification_queue_chunk_size: chunk_size,
        classification_queue_max_retries: max_retries,
        classification_queue_retry_delay_ms: retry_delay_ms,
    })
}

/// Resolve the `recap.topic_snapshotted.v1` emit wiring from env.
///
/// `RECAP_KNOWLEDGE_EMIT` must be explicitly `true` or `false` — an unset
/// variable is a startup error, never inferred as disabled. When `true`, the
/// owner id pair and the sovereign URL are required; a producer that would
/// run without them is refused at startup instead of limping scopeless and
/// never emitting.
fn load_knowledge_emit() -> Result<KnowledgeEmit, ConfigError> {
    let raw = env_var("RECAP_KNOWLEDGE_EMIT")?;
    let enabled = match raw.to_lowercase().as_str() {
        "true" | "1" | "yes" | "on" => true,
        "false" | "0" | "no" | "off" => false,
        _ => {
            return Err(invalid_config(
                "RECAP_KNOWLEDGE_EMIT",
                format!("invalid boolean value: {raw}"),
            ));
        }
    };
    if !enabled {
        return Ok(KnowledgeEmit::Disabled);
    }
    let owner = load_knowledge_owner().ok_or_else(|| {
        invalid_config(
            "RECAP_KNOWLEDGE_EMIT",
            "emit is enabled but RECAP_KNOWLEDGE_OWNER_USER_ID / \
             RECAP_KNOWLEDGE_OWNER_TENANT_ID are not both valid UUIDs; set \
             both or set RECAP_KNOWLEDGE_EMIT=false explicitly",
        )
    })?;
    let sovereign_url = env_var_optional("RECAP_KNOWLEDGE_SOVEREIGN_URL")
        .map(|url| url.trim().to_string())
        .filter(|url| !url.is_empty())
        .ok_or_else(|| {
            invalid_config(
                "RECAP_KNOWLEDGE_EMIT",
                "emit is enabled but RECAP_KNOWLEDGE_SOVEREIGN_URL is unset \
                 or empty; set it or set RECAP_KNOWLEDGE_EMIT=false explicitly",
            )
        })?;

    let auth_mode =
        env_var_optional("RECAP_KNOWLEDGE_SOVEREIGN_AUTH").map(|s| s.trim().to_lowercase());
    let token = if auth_mode.as_deref() == Some("disabled") {
        tracing::warn!(
            "knowledge_sovereign_auth_disabled: RECAP_KNOWLEDGE_SOVEREIGN_AUTH=disabled was set explicitly; events will be emitted unauthenticated"
        );
        None
    } else {
        let token_file = env_var_optional("RECAP_KNOWLEDGE_SOVEREIGN_TOKEN_FILE")
            .map(|s| s.trim().to_string())
            .filter(|s| !s.is_empty())
            .ok_or_else(|| {
                invalid_config(
                    "RECAP_KNOWLEDGE_SOVEREIGN_TOKEN_FILE",
                    "emit is enabled but RECAP_KNOWLEDGE_SOVEREIGN_TOKEN_FILE is unset \
                     or empty; set it or set RECAP_KNOWLEDGE_SOVEREIGN_AUTH=disabled explicitly",
                )
            })?;
        let content = std::fs::read_to_string(&token_file).map_err(|err| {
            invalid_config(
                "RECAP_KNOWLEDGE_SOVEREIGN_TOKEN_FILE",
                format!("failed to read token file '{token_file}': {err}"),
            )
        })?;
        let trimmed = content.trim().to_string();
        if trimmed.is_empty() {
            return Err(invalid_config(
                "RECAP_KNOWLEDGE_SOVEREIGN_TOKEN_FILE",
                format!("token file '{token_file}' resolved to an empty token"),
            ));
        }
        if trimmed.len() < 24 {
            return Err(invalid_config(
                "RECAP_KNOWLEDGE_SOVEREIGN_TOKEN_FILE",
                format!(
                    "token from '{token_file}' must be at least 24 characters (got {})",
                    trimmed.len()
                ),
            ));
        }
        tracing::info!("knowledge_sovereign_auth_enabled");
        Some(trimmed)
    };

    Ok(KnowledgeEmit::Enabled {
        owner,
        sovereign_url,
        token,
    })
}

/// Resolve the shared admin-token guard from env.
///
/// `RECAP_ADMIN_AUTH=disabled` is the only way to leave `/admin/jobs/retry`,
/// `/admin/genre-learning` and the recap-subworker admin/runs client
/// unauthenticated; an unset var is treated as "enabled", so a deployment
/// that forgets to mount `RECAP_ADMIN_TOKEN_FILE` fails startup instead of
/// silently serving those routes unauthenticated (CLAUDE.md rule 9).
fn read_admin_token() -> Result<String, ConfigError> {
    let token_file = env_var_optional("RECAP_ADMIN_TOKEN_FILE")
        .map(|s| s.trim().to_string())
        .filter(|s| !s.is_empty())
        .ok_or_else(|| {
            invalid_config(
                "RECAP_ADMIN_TOKEN_FILE",
                "RECAP_ADMIN_TOKEN_FILE is unset or empty; set it or set \
                 RECAP_ADMIN_AUTH=disabled explicitly",
            )
        })?;
    let content = std::fs::read_to_string(&token_file).map_err(|err| {
        invalid_config(
            "RECAP_ADMIN_TOKEN_FILE",
            format!("failed to read token file '{token_file}': {err}"),
        )
    })?;
    let trimmed = content.trim().to_string();
    if trimmed.is_empty() {
        return Err(invalid_config(
            "RECAP_ADMIN_TOKEN_FILE",
            format!("token file '{token_file}' resolved to an empty token"),
        ));
    }
    if trimmed.len() < 24 {
        return Err(invalid_config(
            "RECAP_ADMIN_TOKEN_FILE",
            format!(
                "token from '{token_file}' must be at least 24 characters (got {})",
                trimmed.len()
            ),
        ));
    }
    Ok(trimmed)
}

fn load_admin_auth() -> Result<AdminAuth, ConfigError> {
    let auth_mode = env_var_optional("RECAP_ADMIN_AUTH").map(|s| s.trim().to_lowercase());
    if auth_mode.as_deref() == Some("disabled") {
        tracing::warn!(
            "recap_admin_auth_disabled: RECAP_ADMIN_AUTH=disabled was set explicitly; /admin/jobs/retry, /admin/genre-learning and the recap-subworker admin/runs client accept unauthenticated requests"
        );
        return Ok(AdminAuth::Disabled);
    }

    let trimmed = read_admin_token()?;
    tracing::info!("recap_admin_auth_enabled");
    Ok(AdminAuth::Enabled { token: trimmed })
}

pub(crate) fn load_peer_identity_from_env() -> Result<PeerIdentityConfig, ConfigError> {
    let raw =
        env::var("MTLS_ALLOWED_PEERS").map_err(|_| ConfigError::Missing("MTLS_ALLOWED_PEERS"))?;
    let trimmed = raw.trim();
    if trimmed.eq_ignore_ascii_case("disabled") {
        return Ok(PeerIdentityConfig::Disabled);
    }

    let allowed_peers: Vec<String> = trimmed
        .split(',')
        .map(|entry| entry.trim().to_string())
        .filter(|entry| !entry.is_empty())
        .collect();
    if allowed_peers.is_empty() {
        return Err(invalid_config(
            "MTLS_ALLOWED_PEERS",
            "must list at least one peer CN or be 'disabled'",
        ));
    }
    if allowed_peers
        .iter()
        .any(|peer| peer.eq_ignore_ascii_case("disabled"))
    {
        return Err(invalid_config(
            "MTLS_ALLOWED_PEERS",
            "'disabled' cannot be combined with peer names",
        ));
    }
    if allowed_peers
        .iter()
        .any(|peer| peer.eq_ignore_ascii_case("localhost"))
    {
        return Err(invalid_config(
            "MTLS_ALLOWED_PEERS",
            "'localhost' is not permitted in MTLS_ALLOWED_PEERS",
        ));
    }
    if allowed_peers.iter().any(|peer| peer.contains('*')) {
        return Err(invalid_config(
            "MTLS_ALLOWED_PEERS",
            "wildcards are not supported; list exact peer names",
        ));
    }

    Ok(PeerIdentityConfig::Enabled { allowed_peers })
}

/// Resolve the eval HTTP listener config from env.
///
/// `RECAP_EVAL_LISTENER` is required and must be strictly "enabled" or "disabled".
/// When enabled, admin auth is mandatory.
fn load_eval_listener(admin_auth: &AdminAuth) -> Result<EvalListenerConfig, ConfigError> {
    let mode_str = env_var("RECAP_EVAL_LISTENER")?;
    let mode = mode_str.trim().to_lowercase();
    match mode.as_str() {
        "disabled" => Ok(EvalListenerConfig::Disabled),
        "enabled" => {
            let listen_addr = parse_socket_addr("RECAP_EVAL_LISTEN_ADDR", "0.0.0.0:9006")?;

            let admin_token = match admin_auth.token() {
                Some(t) => t.to_string(),
                None => read_admin_token()?,
            };

            Ok(EvalListenerConfig::Enabled {
                listen_addr,
                admin_token,
            })
        }
        _ => Err(invalid_config(
            "RECAP_EVAL_LISTENER",
            format!("must be 'enabled' or 'disabled', got '{mode_str}'"),
        )),
    }
}

/// Resolve optional cards user ID from env (`RECAP_CARDS_USER_ID`).
///
/// Readable independently of `RECAP_CARDS_JOB`: when set, enables the manual
/// topic cards trigger and evaluation replay. If empty/unset => None. If non-empty
/// but not a valid UUID => fail startup.
fn load_cards_user_id() -> Result<Option<uuid::Uuid>, ConfigError> {
    match env_var_optional("RECAP_CARDS_USER_ID") {
        Some(raw) if !raw.trim().is_empty() => {
            let parsed = uuid::Uuid::parse_str(raw.trim()).map_err(|e| {
                invalid_config(
                    "RECAP_CARDS_USER_ID",
                    format!("must be a valid UUID, got '{raw}': {e}"),
                )
            })?;
            Ok(Some(parsed))
        }
        _ => Ok(None),
    }
}

/// Resolve the scheduled topic cards daily job config from env.
///
/// REQUIRED explicit configuration: `RECAP_CARDS_JOB=enabled|disabled` (Critical Rule 9).
/// Any other value or unset => startup error.
/// When enabled, `RECAP_CARDS_USER_ID` is REQUIRED (non-empty valid UUID).
fn load_cards_job(cards_user_id: Option<uuid::Uuid>) -> Result<CardsJobConfig, ConfigError> {
    let mode_str = env_var("RECAP_CARDS_JOB")?;
    let mode = mode_str.trim().to_ascii_lowercase();
    match mode.as_str() {
        "disabled" => Ok(CardsJobConfig::Disabled),
        "enabled" => {
            let user_id = cards_user_id.ok_or(ConfigError::Missing("RECAP_CARDS_USER_ID"))?;
            let time_str =
                env_var_optional("RECAP_CARDS_JOB_UTC_TIME").unwrap_or_else(|| "17:30".to_string());
            let (utc_hour, utc_minute) = parse_utc_time("RECAP_CARDS_JOB_UTC_TIME", &time_str)?;
            Ok(CardsJobConfig::Enabled {
                utc_hour,
                utc_minute,
                user_id,
            })
        }
        _ => Err(invalid_config(
            "RECAP_CARDS_JOB",
            format!("must be 'enabled' or 'disabled', got '{mode_str}'"),
        )),
    }
}

fn parse_utc_time(name: &'static str, raw: &str) -> Result<(u32, u32), ConfigError> {
    let parts: Vec<&str> = raw.trim().split(':').collect();
    if parts.len() != 2 {
        return Err(invalid_config(
            name,
            format!("invalid UTC time format '{raw}', expected HH:MM"),
        ));
    }
    let hour: u32 = parts[0]
        .parse()
        .map_err(|e| invalid_config(name, format!("invalid hour in '{raw}': {e}")))?;
    let minute: u32 = parts[1]
        .parse()
        .map_err(|e| invalid_config(name, format!("invalid minute in '{raw}': {e}")))?;
    if hour > 23 || minute > 59 {
        return Err(invalid_config(
            name,
            format!("time '{raw}' out of range, hour must be 0-23 and minute 0-59"),
        ));
    }
    Ok((hour, minute))
}

fn parse_cards_window_days() -> Result<u32, ConfigError> {
    let raw = env_var_optional("RECAP_CARDS_WINDOW_DAYS").unwrap_or_else(|| "3".to_string());
    let val: u32 = raw
        .parse()
        .map_err(|e| invalid_config("RECAP_CARDS_WINDOW_DAYS", e))?;
    if !(1..=8).contains(&val) {
        return Err(invalid_config(
            "RECAP_CARDS_WINDOW_DAYS",
            format!("value must be between 1 and 8, got {val}"),
        ));
    }
    Ok(val)
}

fn parse_ranged_u64(
    name: &'static str,
    default: &str,
    min: u64,
    max: u64,
) -> Result<u64, ConfigError> {
    let raw = env_var_optional(name).unwrap_or_else(|| default.to_string());
    let val: u64 = raw.parse().map_err(|e| invalid_config(name, e))?;
    if !(min..=max).contains(&val) {
        return Err(invalid_config(
            name,
            format!("value must be between {min} and {max}, got {val}"),
        ));
    }
    Ok(val)
}

fn parse_ranged_u32(
    name: &'static str,
    default: &str,
    min: u32,
    max: u32,
) -> Result<u32, ConfigError> {
    let raw = env_var_optional(name).unwrap_or_else(|| default.to_string());
    let val: u32 = raw.parse().map_err(|e| invalid_config(name, e))?;
    if !(min..=max).contains(&val) {
        return Err(invalid_config(
            name,
            format!("value must be between {min} and {max}, got {val}"),
        ));
    }
    Ok(val)
}

fn parse_cards_retry_delay_minutes() -> Result<u64, ConfigError> {
    parse_ranged_u64("RECAP_CARDS_RETRY_DELAY_MINUTES", "15", 1, 180)
}

fn parse_cards_max_attempts() -> Result<u32, ConfigError> {
    parse_ranged_u32("RECAP_CARDS_MAX_ATTEMPTS", "3", 1, 5)
}

fn parse_required_strict_bool(name: &'static str) -> Result<bool, ConfigError> {
    let raw = env_var(name)?;
    match raw.trim().to_ascii_lowercase().as_str() {
        "true" => Ok(true),
        "false" => Ok(false),
        _ => Err(invalid_config(
            name,
            format!("must be 'true' or 'false', got '{raw}'"),
        )),
    }
}

fn load_themes_config(knowledge_emit: &KnowledgeEmit) -> Result<ThemesConfig, ConfigError> {
    let enabled = parse_required_strict_bool("RECAP_THEMES_ENABLED")?;
    let retry_delay_minutes = parse_ranged_u64("RECAP_THEMES_RETRY_DELAY_MINUTES", "15", 1, 180)?;
    let max_attempts = parse_ranged_u32("RECAP_THEMES_MAX_ATTEMPTS", "3", 1, 5)?;
    let catchup = match env_var_optional("RECAP_THEMES_CATCHUP") {
        Some(raw) => match raw.trim().to_ascii_lowercase().as_str() {
            "enabled" => ThemesCatchupConfig::Enabled,
            "disabled" => ThemesCatchupConfig::Disabled,
            other => {
                return Err(invalid_config(
                    "RECAP_THEMES_CATCHUP",
                    format!("must be 'enabled' or 'disabled', got '{other}'"),
                ));
            }
        },
        None => ThemesCatchupConfig::Enabled,
    };

    let themes_job = if enabled {
        let owner = match knowledge_emit {
            KnowledgeEmit::Enabled { owner, .. } => *owner,
            KnowledgeEmit::Disabled => {
                return Err(invalid_config(
                    "RECAP_THEMES_ENABLED",
                    "RECAP_THEMES_ENABLED=true requires Config::knowledge_owner() \
                     (set RECAP_KNOWLEDGE_EMIT=true with valid RECAP_KNOWLEDGE_OWNER_USER_ID, \
                     RECAP_KNOWLEDGE_OWNER_TENANT_ID, and RECAP_KNOWLEDGE_SOVEREIGN_URL)",
                ));
            }
        };
        let time_str =
            env_var_optional("RECAP_THEMES_UTC_TIME").unwrap_or_else(|| "19:00".to_string());
        let (utc_hour, utc_minute) = parse_utc_time("RECAP_THEMES_UTC_TIME", &time_str)?;
        ThemesJobConfig::Enabled {
            utc_hour,
            utc_minute,
            owner,
        }
    } else {
        if let Some(time_str) = env_var_optional("RECAP_THEMES_UTC_TIME") {
            let _ = parse_utc_time("RECAP_THEMES_UTC_TIME", &time_str)?;
        }
        ThemesJobConfig::Disabled
    };

    Ok(ThemesConfig {
        themes_job,
        themes_retry_delay_minutes: retry_delay_minutes,
        themes_max_attempts: max_attempts,
        themes_catchup: catchup,
    })
}

fn load_cards_catchup(cards_job_enabled: bool) -> Result<CardsCatchupConfig, ConfigError> {
    if cards_job_enabled {
        let raw = env_var("RECAP_CARDS_CATCHUP")?;
        parse_cards_catchup_str("RECAP_CARDS_CATCHUP", &raw)
    } else {
        match env_var_optional("RECAP_CARDS_CATCHUP") {
            Some(raw) => parse_cards_catchup_str("RECAP_CARDS_CATCHUP", &raw),
            None => Ok(CardsCatchupConfig::Disabled),
        }
    }
}

fn parse_cards_catchup_str(
    name: &'static str,
    raw: &str,
) -> Result<CardsCatchupConfig, ConfigError> {
    match raw.trim().to_ascii_lowercase().as_str() {
        "enabled" => Ok(CardsCatchupConfig::Enabled),
        "disabled" => Ok(CardsCatchupConfig::Disabled),
        other => Err(invalid_config(
            name,
            format!("must be 'enabled' or 'disabled', got '{other}'"),
        )),
    }
}

fn parse_required_positive_hours(name: &'static str) -> Result<i64, ConfigError> {
    let raw = env_var(name)?;
    let hours = raw
        .trim()
        .parse::<i64>()
        .map_err(|error| ConfigError::Invalid {
            name,
            source: Box::new(error),
        })?;
    if hours <= 0 {
        return Err(invalid_config(name, "must be a positive integer"));
    }
    Ok(hours)
}

fn load_surface_freshness() -> Result<SurfaceFreshnessConfig, ConfigError> {
    Ok(SurfaceFreshnessConfig {
        three_day_recap_hours: parse_required_positive_hours(
            "RECAP_FRESHNESS_THREE_DAY_RECAP_HOURS",
        )?,
        topic_cards_hours: parse_required_positive_hours("RECAP_FRESHNESS_TOPIC_CARDS_HOURS")?,
        morning_letter_hours: parse_required_positive_hours(
            "RECAP_FRESHNESS_MORNING_LETTER_HOURS",
        )?,
    })
}

/// Resolve the knowledge-loop owner from the two owner env vars.
///
/// Returns `Some` only when BOTH `RECAP_KNOWLEDGE_OWNER_USER_ID` and
/// `RECAP_KNOWLEDGE_OWNER_TENANT_ID` are set to valid UUIDs. Only called on
/// the emit-enabled path, where `None` is promoted to a startup error by
/// [`load_knowledge_emit`]; the warns keep the exact defect (partial pair,
/// bad UUID) visible next to that error.
fn load_knowledge_owner() -> Option<KnowledgeOwnerIds> {
    let user_raw = env_var_optional("RECAP_KNOWLEDGE_OWNER_USER_ID");
    let tenant_raw = env_var_optional("RECAP_KNOWLEDGE_OWNER_TENANT_ID");

    match (user_raw, tenant_raw) {
        (None, None) => None,
        (Some(user), Some(tenant)) => {
            if let (Ok(user_id), Ok(tenant_id)) = (
                uuid::Uuid::parse_str(user.trim()),
                uuid::Uuid::parse_str(tenant.trim()),
            ) {
                Some(KnowledgeOwnerIds { user_id, tenant_id })
            } else {
                tracing::warn!(
                    "RECAP_KNOWLEDGE_OWNER_USER_ID / RECAP_KNOWLEDGE_OWNER_TENANT_ID set but not both valid UUIDs; recap.topic_snapshotted.v1 owner unresolved"
                );
                None
            }
        }
        (user_set, _) => {
            let (present, missing) = if user_set.is_some() {
                (
                    "RECAP_KNOWLEDGE_OWNER_USER_ID",
                    "RECAP_KNOWLEDGE_OWNER_TENANT_ID",
                )
            } else {
                (
                    "RECAP_KNOWLEDGE_OWNER_TENANT_ID",
                    "RECAP_KNOWLEDGE_OWNER_USER_ID",
                )
            };
            tracing::warn!(
                present,
                missing,
                "only one knowledge-owner env var is set; both are required — recap.topic_snapshotted.v1 owner unresolved"
            );
            None
        }
    }
}

fn env_var(name: &'static str) -> Result<String, ConfigError> {
    // Check for _FILE suffix
    let file_var = format!("{}_FILE", name);
    if let Ok(path) = env::var(&file_var) {
        let content = std::fs::read_to_string(&path).map_err(|err| {
            invalid_config(
                name,
                format!("failed to read file '{path}' specified by {file_var}: {err}"),
            )
        })?;
        return Ok(content.trim().to_string());
    }
    env::var(name).map_err(|_| ConfigError::Missing(name))
}

fn env_var_optional(name: &'static str) -> Option<String> {
    // Check for _FILE suffix
    let file_var = format!("{}_FILE", name);
    if let Ok(path) = env::var(&file_var) {
        if let Ok(content) = std::fs::read_to_string(path) {
            return Some(content.trim().to_string());
        }
    }
    env::var(name).ok()
}

fn parse_socket_addr(name: &'static str, default: &str) -> Result<SocketAddr, ConfigError> {
    let raw = env::var(name).unwrap_or_else(|_| default.to_string());

    raw.parse().map_err(|error| ConfigError::Invalid {
        name,
        source: Box::new(error),
    })
}

fn parse_non_zero_usize(name: &'static str, default: usize) -> Result<NonZeroUsize, ConfigError> {
    let raw = env::var(name).unwrap_or_else(|_| default.to_string());
    let parsed = raw.parse::<usize>().map_err(|error| ConfigError::Invalid {
        name,
        source: Box::new(error),
    })?;
    NonZeroUsize::new(parsed).ok_or_else(|| ConfigError::Invalid {
        name,
        source: "must be greater than zero".into(),
    })
}

fn parse_duration_secs(name: &'static str, default_secs: u64) -> Result<Duration, ConfigError> {
    let value = parse_u64(name, default_secs)?;
    Ok(Duration::from_secs(value))
}

fn parse_duration_ms(name: &'static str, default_ms: u64) -> Result<Duration, ConfigError> {
    let raw = env::var(name).unwrap_or_else(|_| default_ms.to_string());
    let ms = raw.parse::<u64>().map_err(|error| ConfigError::Invalid {
        name,
        source: Box::new(error),
    })?;
    Ok(Duration::from_millis(ms))
}

fn parse_usize(name: &'static str, default: usize) -> Result<usize, ConfigError> {
    let raw = env::var(name).unwrap_or_else(|_| default.to_string());
    raw.parse::<usize>().map_err(|error| ConfigError::Invalid {
        name,
        source: Box::new(error),
    })
}

fn parse_u32(name: &'static str, default: u32) -> Result<u32, ConfigError> {
    let raw = env::var(name).unwrap_or_else(|_| default.to_string());
    raw.parse::<u32>().map_err(|error| ConfigError::Invalid {
        name,
        source: Box::new(error),
    })
}

fn parse_u64(name: &'static str, default: u64) -> Result<u64, ConfigError> {
    let raw = env::var(name).unwrap_or_else(|_| default.to_string());
    raw.parse::<u64>().map_err(|error| ConfigError::Invalid {
        name,
        source: Box::new(error),
    })
}

fn parse_i32(name: &'static str, default: i32) -> Result<i32, ConfigError> {
    let raw = env::var(name).unwrap_or_else(|_| default.to_string());
    raw.parse::<i32>().map_err(|error| ConfigError::Invalid {
        name,
        source: Box::new(error),
    })
}

fn parse_i64(name: &'static str, default: i64) -> Result<i64, ConfigError> {
    let raw = env::var(name).unwrap_or_else(|_| default.to_string());
    raw.parse::<i64>().map_err(|error| ConfigError::Invalid {
        name,
        source: Box::new(error),
    })
}

fn parse_percentage(name: &'static str, default: u8) -> Result<u8, ConfigError> {
    let raw = env::var(name).unwrap_or_else(|_| default.to_string());
    let parsed = raw.parse::<u8>().map_err(|error| ConfigError::Invalid {
        name,
        source: Box::new(error),
    })?;
    if parsed > 100 {
        return Err(ConfigError::Invalid {
            name,
            source: "value must be between 0 and 100".into(),
        });
    }
    Ok(parsed)
}

fn parse_f64(name: &'static str, default: f64) -> Result<f64, ConfigError> {
    let raw = env::var(name).unwrap_or_else(|_| default.to_string());
    raw.parse::<f64>().map_err(|error| ConfigError::Invalid {
        name,
        source: Box::new(error),
    })
}

fn parse_bool(name: &'static str, default: bool) -> Result<bool, ConfigError> {
    let raw = env::var(name).unwrap_or_else(|_| default.to_string());
    match raw.to_lowercase().as_str() {
        "true" | "1" | "yes" | "on" => Ok(true),
        "false" | "0" | "no" | "off" => Ok(false),
        _ => Err(invalid_config(
            name,
            format!("invalid boolean value: {raw}"),
        )),
    }
}

fn parse_csv(name: &'static str, default: &str) -> std::vec::Vec<std::string::String> {
    let raw = env::var(name).unwrap_or_else(|_| default.to_string());
    raw.split(',')
        .map(|s| s.trim().to_string())
        .filter(|s| !s.is_empty())
        .collect()
}

#[cfg(test)]
mod tests {
    use super::*;

    /// テスト内で設定すべき環境変数をクリアして必須のみセットするヘルパー。
    /// `temp_env::with_vars` は各テスト終了時に自動的に元に戻す。
    fn base_env_vars() -> Vec<(&'static str, Option<&'static str>)> {
        vec![
            // 先にリセット対象をNoneで列挙
            ("RECAP_DB_DSN", None),
            ("RECAP_WORKER_HTTP_BIND", None),
            ("LLM_PROMPT_VERSION", None),
            ("LLM_MAX_CONCURRENCY", None),
            ("NEWS_CREATOR_BASE_URL", None),
            ("SUBWORKER_BASE_URL", None),
            ("ALT_BACKEND_BASE_URL", None),
            ("ALT_BACKEND_CONNECT_TIMEOUT_MS", None),
            ("ALT_BACKEND_READ_TIMEOUT_MS", None),
            ("ALT_BACKEND_TOTAL_TIMEOUT_MS", None),
            ("HTTP_MAX_RETRIES", None),
            ("HTTP_BACKOFF_BASE_MS", None),
            ("HTTP_BACKOFF_CAP_MS", None),
            ("TAG_LABEL_GRAPH_WINDOW", None),
            ("TAG_LABEL_GRAPH_TTL_SECONDS", None),
            ("OTEL_EXPORTER_ENDPOINT", None),
            ("OTEL_SAMPLING_RATIO", None),
            ("RECAP_WINDOW_DAYS", None),
            ("RECAP_3DAYS_WINDOW_DAYS", None),
            ("RECAP_GENRES", None),
            ("LLM_SUMMARY_TIMEOUT_SECS", None),
            ("MTLS_ENFORCE", None),
            ("RECAP_WORKER_EMBEDDING_REQUIRED", None),
            ("TAG_GENERATOR_ENABLED", None),
            // Explicit false, not a reset: RECAP_KNOWLEDGE_EMIT is required,
            // so every fixture must state its intent. Tests that exercise the
            // enabled or absent cases override or filter this entry.
            ("RECAP_KNOWLEDGE_EMIT", Some("false")),
            ("RECAP_KNOWLEDGE_SOVEREIGN_URL", None),
            ("RECAP_KNOWLEDGE_OWNER_USER_ID", None),
            ("RECAP_KNOWLEDGE_OWNER_TENANT_ID", None),
            ("RECAP_KNOWLEDGE_SOVEREIGN_TOKEN_FILE", None),
            ("RECAP_KNOWLEDGE_SOVEREIGN_AUTH", None),
            ("RECAP_MAX_DEGRADED_GENRE_RATIO", None),
            // Explicit disabled, not a reset: an unset RECAP_ADMIN_AUTH
            // requires RECAP_ADMIN_TOKEN_FILE (CLAUDE.md rule 9), so every
            // fixture must state its intent. Tests exercising the enabled
            // case override this entry.
            ("RECAP_ADMIN_AUTH", Some("disabled")),
            ("RECAP_ADMIN_TOKEN_FILE", None),
            ("MTLS_ALLOWED_PEERS", Some("disabled")),
            // Explicit disabled, not a reset: RECAP_EVAL_LISTENER is required
            // to be strictly "enabled" or "disabled", so every fixture must state its intent.
            ("RECAP_EVAL_LISTENER", Some("disabled")),
            ("RECAP_EVAL_LISTEN_ADDR", None),
            ("RECAP_CARDS_JOB", Some("disabled")),
            ("RECAP_CARDS_JOB_UTC_TIME", None),
            ("RECAP_CARDS_USER_ID", None),
            ("RECAP_CARDS_WINDOW_DAYS", None),
            ("RECAP_CARDS_RETRY_DELAY_MINUTES", None),
            ("RECAP_CARDS_MAX_ATTEMPTS", None),
            ("RECAP_CARDS_CATCHUP", None),
            ("RECAP_THEMES_ENABLED", Some("false")),
            ("RECAP_THEMES_UTC_TIME", None),
            ("RECAP_THEMES_RETRY_DELAY_MINUTES", None),
            ("RECAP_THEMES_MAX_ATTEMPTS", None),
            ("RECAP_THEMES_CATCHUP", None),
            ("RECAP_FRESHNESS_THREE_DAY_RECAP_HOURS", Some("30")),
            ("RECAP_FRESHNESS_TOPIC_CARDS_HOURS", Some("30")),
            ("RECAP_FRESHNESS_MORNING_LETTER_HOURS", Some("3")),
        ]
    }

    fn required_base() -> Vec<(&'static str, Option<&'static str>)> {
        let mut vars = base_env_vars();
        vars.extend([
            (
                "RECAP_DB_DSN",
                Some("postgres://recap:recap@localhost:5555/recap_db"),
            ),
            ("NEWS_CREATOR_BASE_URL", Some("http://localhost:8001/")),
            ("SUBWORKER_BASE_URL", Some("http://localhost:8002/")),
            ("ALT_BACKEND_BASE_URL", Some("http://localhost:9000/")),
        ]);
        vars
    }

    #[test]
    fn from_env_resolves_knowledge_owner_when_both_uuids_present() {
        let _lock = ENV_MUTEX.lock().expect("env mutex");
        let mut vars = required_base();
        vars.extend([
            ("RECAP_KNOWLEDGE_EMIT", Some("true")),
            (
                "RECAP_KNOWLEDGE_SOVEREIGN_URL",
                Some("http://localhost:9500"),
            ),
            (
                "RECAP_KNOWLEDGE_OWNER_USER_ID",
                Some("44444444-4444-4444-4444-444444444444"),
            ),
            (
                "RECAP_KNOWLEDGE_OWNER_TENANT_ID",
                Some("11111111-1111-1111-1111-111111111111"),
            ),
            ("RECAP_KNOWLEDGE_SOVEREIGN_AUTH", Some("disabled")),
        ]);
        temp_env::with_vars(vars, || {
            let config = Config::from_env().expect("config should load");
            let owner = config.knowledge_owner().expect("owner should resolve");
            assert_eq!(
                owner.user_id,
                uuid::Uuid::parse_str("44444444-4444-4444-4444-444444444444").unwrap()
            );
            assert_eq!(
                owner.tenant_id,
                uuid::Uuid::parse_str("11111111-1111-1111-1111-111111111111").unwrap()
            );
        });
    }

    #[test]
    fn from_env_owner_none_when_both_absent() {
        let _lock = ENV_MUTEX.lock().expect("env mutex");
        temp_env::with_vars(required_base(), || {
            let config = Config::from_env().expect("config should load");
            assert!(
                config.knowledge_owner().is_none(),
                "absent owner env must leave emission off"
            );
        });
    }

    #[test]
    fn from_env_owner_none_when_only_user_id_set() {
        let _lock = ENV_MUTEX.lock().expect("env mutex");
        let mut vars = required_base();
        vars.push((
            "RECAP_KNOWLEDGE_OWNER_USER_ID",
            Some("44444444-4444-4444-4444-444444444444"),
        ));
        temp_env::with_vars(vars, || {
            let config = Config::from_env().expect("config should load");
            assert!(
                config.knowledge_owner().is_none(),
                "a partial owner (tenant missing) must degrade to no owner, not panic"
            );
        });
    }

    #[test]
    fn from_env_owner_none_when_uuid_invalid() {
        let _lock = ENV_MUTEX.lock().expect("env mutex");
        let mut vars = required_base();
        vars.extend([
            ("RECAP_KNOWLEDGE_OWNER_USER_ID", Some("not-a-uuid")),
            (
                "RECAP_KNOWLEDGE_OWNER_TENANT_ID",
                Some("11111111-1111-1111-1111-111111111111"),
            ),
        ]);
        temp_env::with_vars(vars, || {
            let config = Config::from_env().expect("invalid owner uuid must not fail startup");
            assert!(
                config.knowledge_owner().is_none(),
                "an unparsable owner uuid must degrade to no owner (loud warn, not fatal)"
            );
        });
    }

    #[test]
    fn from_env_fails_when_emit_flag_absent() {
        let _lock = ENV_MUTEX.lock().expect("env mutex");
        let vars: Vec<_> = required_base()
            .into_iter()
            .filter(|(name, _)| *name != "RECAP_KNOWLEDGE_EMIT")
            .collect();
        temp_env::with_vars(vars, || {
            assert!(
                Config::from_env().is_err(),
                "RECAP_KNOWLEDGE_EMIT must be an explicit true/false; an unset \
                 variable must not be inferred as disabled"
            );
        });
    }

    #[test]
    fn from_env_fails_when_emit_enabled_without_owner() {
        let _lock = ENV_MUTEX.lock().expect("env mutex");
        let mut vars = required_base();
        vars.extend([
            ("RECAP_KNOWLEDGE_EMIT", Some("true")),
            (
                "RECAP_KNOWLEDGE_SOVEREIGN_URL",
                Some("http://localhost:9500"),
            ),
        ]);
        temp_env::with_vars(vars, || {
            assert!(
                Config::from_env().is_err(),
                "emit enabled with no owner ids must abort startup, not limp \
                 with emission silently off"
            );
        });
    }

    #[test]
    fn from_env_fails_when_emit_enabled_with_partial_owner() {
        let _lock = ENV_MUTEX.lock().expect("env mutex");
        let mut vars = required_base();
        vars.extend([
            ("RECAP_KNOWLEDGE_EMIT", Some("true")),
            (
                "RECAP_KNOWLEDGE_SOVEREIGN_URL",
                Some("http://localhost:9500"),
            ),
            (
                "RECAP_KNOWLEDGE_OWNER_USER_ID",
                Some("44444444-4444-4444-4444-444444444444"),
            ),
        ]);
        temp_env::with_vars(vars, || {
            assert!(
                Config::from_env().is_err(),
                "emit enabled with only one owner id must abort startup"
            );
        });
    }

    #[test]
    fn from_env_fails_when_emit_enabled_with_invalid_owner_uuid() {
        let _lock = ENV_MUTEX.lock().expect("env mutex");
        let mut vars = required_base();
        vars.extend([
            ("RECAP_KNOWLEDGE_EMIT", Some("true")),
            (
                "RECAP_KNOWLEDGE_SOVEREIGN_URL",
                Some("http://localhost:9500"),
            ),
            ("RECAP_KNOWLEDGE_OWNER_USER_ID", Some("not-a-uuid")),
            (
                "RECAP_KNOWLEDGE_OWNER_TENANT_ID",
                Some("11111111-1111-1111-1111-111111111111"),
            ),
        ]);
        temp_env::with_vars(vars, || {
            assert!(
                Config::from_env().is_err(),
                "emit enabled with an unparsable owner uuid must abort startup"
            );
        });
    }

    #[test]
    fn from_env_fails_when_emit_enabled_without_sovereign_url() {
        let _lock = ENV_MUTEX.lock().expect("env mutex");
        let mut vars = required_base();
        vars.extend([
            ("RECAP_KNOWLEDGE_EMIT", Some("true")),
            (
                "RECAP_KNOWLEDGE_OWNER_USER_ID",
                Some("44444444-4444-4444-4444-444444444444"),
            ),
            (
                "RECAP_KNOWLEDGE_OWNER_TENANT_ID",
                Some("11111111-1111-1111-1111-111111111111"),
            ),
        ]);
        temp_env::with_vars(vars, || {
            assert!(
                Config::from_env().is_err(),
                "emit enabled without a sovereign URL must abort startup"
            );
        });
    }

    #[test]
    fn from_env_owner_gated_off_when_emit_disabled() {
        let _lock = ENV_MUTEX.lock().expect("env mutex");
        let mut vars = required_base();
        vars.extend([
            (
                "RECAP_KNOWLEDGE_OWNER_USER_ID",
                Some("44444444-4444-4444-4444-444444444444"),
            ),
            (
                "RECAP_KNOWLEDGE_OWNER_TENANT_ID",
                Some("11111111-1111-1111-1111-111111111111"),
            ),
        ]);
        temp_env::with_vars(vars, || {
            let config = Config::from_env().expect("config should load");
            assert!(
                config.knowledge_owner().is_none(),
                "with emit explicitly disabled the owner must not scope jobs — \
                 half-enabled states are what let the producer die silently"
            );
        });
    }

    #[test]
    fn from_env_uses_defaults_when_optional_missing() {
        let _lock = ENV_MUTEX.lock().expect("env mutex");
        let mut vars = base_env_vars();
        vars.extend([
            (
                "RECAP_DB_DSN",
                Some("postgres://recap:recap@localhost:5555/recap_db"),
            ),
            ("NEWS_CREATOR_BASE_URL", Some("http://localhost:8001/")),
            ("SUBWORKER_BASE_URL", Some("http://localhost:8002/")),
            ("ALT_BACKEND_BASE_URL", Some("http://localhost:9000/")),
        ]);
        temp_env::with_vars(vars, || {
            let config = Config::from_env().expect("config should load");

            assert_eq!(
                config.recap_db_dsn(),
                "postgres://recap:recap@localhost:5555/recap_db"
            );
            assert_eq!(config.llm_prompt_version(), "recap-ja-v2");
            assert!((config.recap_summary_temperature() - 0.0).abs() < f64::EPSILON);
            assert_eq!(config.llm_max_concurrency().get(), 1);
            assert_eq!(
                config.http_bind(),
                "0.0.0.0:9005".parse::<SocketAddr>().unwrap()
            );
            assert_eq!(config.news_creator_base_url(), "http://localhost:8001/");
            assert_eq!(config.subworker_base_url(), "http://localhost:8002/");
            assert_eq!(config.alt_backend_base_url(), "http://localhost:9000/");
            assert_eq!(config.alt_backend_connect_timeout(), Duration::from_secs(3));
            assert_eq!(config.alt_backend_read_timeout(), Duration::from_secs(20));
            assert_eq!(config.alt_backend_total_timeout(), Duration::from_secs(30));
            assert_eq!(config.http_max_retries(), 3);
            assert_eq!(config.http_backoff_base_ms(), 250);
            assert_eq!(config.http_backoff_cap_ms(), 10000);
            assert!(config.otel_exporter_endpoint().is_none());
            assert!((config.otel_sampling_ratio() - 1.0).abs() < f64::EPSILON);
            assert_eq!(config.recap_window_days(), 7);
            assert_eq!(config.tag_label_graph_window(), "7d");
            assert_eq!(config.tag_label_graph_ttl(), Duration::from_mins(15));
            assert_eq!(
                config.recap_genres(),
                &[
                    "ai_data",
                    "climate_environment",
                    "consumer_products",
                    "consumer_tech",
                    "culture_arts",
                    "cybersecurity",
                    "diplomacy_security",
                    "economics_macro",
                    "education",
                    "energy_transition",
                    "film_tv",
                    "food_cuisine",
                    "games_esports",
                    "health_medicine",
                    "home_living",
                    "industry_logistics",
                    "internet_platforms",
                    "labor_workplace",
                    "law_crime",
                    "life_science",
                    "markets_finance",
                    "mobility_automotive",
                    "music_audio",
                    "politics_government",
                    "society_demographics",
                    "software_dev",
                    "space_astronomy",
                    "sports",
                    "startups_innovation",
                    "travel_places",
                ]
            );
        });
    }

    #[test]
    fn from_env_overrides_values() {
        let _lock = ENV_MUTEX.lock().expect("env mutex");
        let mut vars = base_env_vars();
        vars.extend([
            (
                "RECAP_DB_DSN",
                Some("postgres://recap:recap@localhost:5999/recap_db"),
            ),
            ("RECAP_WORKER_HTTP_BIND", Some("127.0.0.1:8088")),
            ("LLM_PROMPT_VERSION", Some("recap-ja-v3")),
            ("LLM_MAX_CONCURRENCY", Some("2")),
            ("NEWS_CREATOR_BASE_URL", Some("https://news.example.com/")),
            ("SUBWORKER_BASE_URL", Some("https://subworker.example.com/")),
            ("ALT_BACKEND_BASE_URL", Some("https://backend.example.com/")),
            ("ALT_BACKEND_CONNECT_TIMEOUT_MS", Some("5000")),
            ("HTTP_MAX_RETRIES", Some("5")),
            ("OTEL_EXPORTER_ENDPOINT", Some("http://otel:4317")),
            ("RECAP_SUMMARY_TEMPERATURE", Some("0.15")),
            ("RECAP_WINDOW_DAYS", Some("14")),
            ("RECAP_GENRES", Some("ai,tech")),
            ("TAG_LABEL_GRAPH_WINDOW", Some("30d")),
            ("TAG_LABEL_GRAPH_TTL_SECONDS", Some("600")),
        ]);
        temp_env::with_vars(vars, || {
            let config = Config::from_env().expect("config should load");

            assert_eq!(
                config.recap_db_dsn(),
                "postgres://recap:recap@localhost:5999/recap_db"
            );
            assert_eq!(config.llm_prompt_version(), "recap-ja-v3");
            assert!((config.recap_summary_temperature() - 0.15).abs() < f64::EPSILON);
            assert_eq!(config.llm_max_concurrency().get(), 2);
            assert_eq!(
                config.http_bind(),
                "127.0.0.1:8088".parse::<SocketAddr>().unwrap()
            );
            assert_eq!(config.news_creator_base_url(), "https://news.example.com/");
            assert_eq!(
                config.subworker_base_url(),
                "https://subworker.example.com/"
            );
            assert_eq!(
                config.alt_backend_base_url(),
                "https://backend.example.com/"
            );
            assert_eq!(config.alt_backend_connect_timeout(), Duration::from_secs(5));
            assert_eq!(config.http_max_retries(), 5);
            assert_eq!(config.otel_exporter_endpoint(), Some("http://otel:4317"));
            assert_eq!(config.recap_window_days(), 14);
            assert_eq!(config.recap_genres(), &["ai", "tech"]);
            assert_eq!(config.tag_label_graph_window(), "30d");
            assert_eq!(config.tag_label_graph_ttl(), Duration::from_mins(10));
        });
    }

    #[test]
    fn from_env_errors_when_required_missing() {
        let _lock = ENV_MUTEX.lock().expect("env mutex");
        let mut vars = base_env_vars();
        vars.extend([
            ("NEWS_CREATOR_BASE_URL", Some("http://localhost:8001/")),
            ("SUBWORKER_BASE_URL", Some("http://localhost:8002/")),
            ("ALT_BACKEND_BASE_URL", Some("http://localhost:9000/")),
        ]);
        temp_env::with_vars(vars, || {
            let error = Config::from_env().expect_err("missing DSN should fail");
            assert!(matches!(error, ConfigError::Missing("RECAP_DB_DSN")));
        });
    }

    #[test]
    fn from_env_errors_when_news_creator_missing() {
        let _lock = ENV_MUTEX.lock().expect("env mutex");
        let mut vars = base_env_vars();
        vars.extend([
            (
                "RECAP_DB_DSN",
                Some("postgres://recap:recap@localhost:5555/recap_db"),
            ),
            ("SUBWORKER_BASE_URL", Some("http://localhost:8002/")),
            ("ALT_BACKEND_BASE_URL", Some("http://localhost:9000/")),
        ]);
        temp_env::with_vars(vars, || {
            let error = Config::from_env().expect_err("missing news creator should fail");
            assert!(matches!(
                error,
                ConfigError::Missing("NEWS_CREATOR_BASE_URL")
            ));
        });
    }

    #[test]
    fn from_env_errors_when_subworker_missing() {
        let _lock = ENV_MUTEX.lock().expect("env mutex");
        let mut vars = base_env_vars();
        vars.extend([
            (
                "RECAP_DB_DSN",
                Some("postgres://recap:recap@localhost:5555/recap_db"),
            ),
            ("NEWS_CREATOR_BASE_URL", Some("http://localhost:8001/")),
            ("ALT_BACKEND_BASE_URL", Some("http://localhost:9000/")),
        ]);
        temp_env::with_vars(vars, || {
            let error = Config::from_env().expect_err("missing subworker should fail");
            assert!(matches!(error, ConfigError::Missing("SUBWORKER_BASE_URL")));
        });
    }

    #[test]
    fn from_env_errors_when_alt_backend_missing() {
        let _lock = ENV_MUTEX.lock().expect("env mutex");
        let mut vars = base_env_vars();
        vars.extend([
            (
                "RECAP_DB_DSN",
                Some("postgres://recap:recap@localhost:5555/recap_db"),
            ),
            ("NEWS_CREATOR_BASE_URL", Some("http://localhost:8001/")),
            ("SUBWORKER_BASE_URL", Some("http://localhost:8002/")),
        ]);
        temp_env::with_vars(vars, || {
            let error = Config::from_env().expect_err("missing alt backend should fail");
            assert!(matches!(
                error,
                ConfigError::Missing("ALT_BACKEND_BASE_URL")
            ));
        });
    }

    #[test]
    fn from_env_rejects_http_subworker_url_under_mtls_enforce() {
        let _lock = ENV_MUTEX.lock().expect("env mutex");
        let mut vars = base_env_vars();
        vars.extend([
            (
                "RECAP_DB_DSN",
                Some("postgres://recap:recap@localhost:5555/recap_db"),
            ),
            ("NEWS_CREATOR_BASE_URL", Some("https://news-creator:9443")),
            ("SUBWORKER_BASE_URL", Some("http://recap-subworker:8002")),
            ("ALT_BACKEND_BASE_URL", Some("https://alt-backend:9443")),
            ("MTLS_ENFORCE", Some("true")),
            ("MTLS_ALLOWED_PEERS", Some("alt-backend")),
        ]);
        temp_env::with_vars(vars, || {
            let error = Config::from_env()
                .expect_err("http subworker url under MTLS_ENFORCE=true should fail-closed");
            assert!(
                matches!(&error, ConfigError::Invalid { name, .. } if *name == "SUBWORKER_BASE_URL"),
                "expected ConfigError::Invalid for SUBWORKER_BASE_URL, got: {error:?}"
            );
        });
    }

    #[test]
    fn from_env_rejects_http_news_creator_url_under_mtls_enforce() {
        let _lock = ENV_MUTEX.lock().expect("env mutex");
        let mut vars = base_env_vars();
        vars.extend([
            (
                "RECAP_DB_DSN",
                Some("postgres://recap:recap@localhost:5555/recap_db"),
            ),
            ("NEWS_CREATOR_BASE_URL", Some("http://news-creator:11434")),
            ("SUBWORKER_BASE_URL", Some("https://recap-subworker:9443")),
            ("ALT_BACKEND_BASE_URL", Some("https://alt-backend:9443")),
            ("MTLS_ENFORCE", Some("true")),
            ("MTLS_ALLOWED_PEERS", Some("alt-backend")),
        ]);
        temp_env::with_vars(vars, || {
            let error = Config::from_env()
                .expect_err("http news-creator url under MTLS_ENFORCE=true should fail-closed");
            assert!(
                matches!(&error, ConfigError::Invalid { name, .. } if *name == "NEWS_CREATOR_BASE_URL"),
                "expected ConfigError::Invalid for NEWS_CREATOR_BASE_URL, got: {error:?}"
            );
        });
    }

    #[test]
    fn from_env_accepts_http_urls_when_mtls_enforce_disabled() {
        let _lock = ENV_MUTEX.lock().expect("env mutex");
        let mut vars = base_env_vars();
        vars.extend([
            (
                "RECAP_DB_DSN",
                Some("postgres://recap:recap@localhost:5555/recap_db"),
            ),
            ("NEWS_CREATOR_BASE_URL", Some("http://news-creator:11434")),
            ("SUBWORKER_BASE_URL", Some("http://recap-subworker:8002")),
            ("ALT_BACKEND_BASE_URL", Some("http://alt-backend:9000")),
        ]);
        temp_env::with_vars(vars, || {
            let config = Config::from_env()
                .expect("http urls should be accepted when MTLS_ENFORCE is unset");
            assert_eq!(config.subworker_base_url(), "http://recap-subworker:8002");
            assert_eq!(config.news_creator_base_url(), "http://news-creator:11434");
        });
    }

    #[test]
    fn from_env_accepts_https_urls_under_mtls_enforce() {
        let _lock = ENV_MUTEX.lock().expect("env mutex");
        let mut vars = base_env_vars();
        vars.extend([
            (
                "RECAP_DB_DSN",
                Some("postgres://recap:recap@localhost:5555/recap_db"),
            ),
            ("NEWS_CREATOR_BASE_URL", Some("https://news-creator:9443")),
            ("SUBWORKER_BASE_URL", Some("https://recap-subworker:9443")),
            ("ALT_BACKEND_BASE_URL", Some("https://alt-backend:9443")),
            ("MTLS_ENFORCE", Some("true")),
            ("MTLS_ALLOWED_PEERS", Some("alt-backend")),
        ]);
        temp_env::with_vars(vars, || {
            let config = Config::from_env()
                .expect("https urls under MTLS_ENFORCE=true should load successfully");
            assert_eq!(config.subworker_base_url(), "https://recap-subworker:9443");
            assert_eq!(config.news_creator_base_url(), "https://news-creator:9443");
        });
    }

    #[test]
    fn from_env_defaults_embedding_required_to_false() {
        let _lock = ENV_MUTEX.lock().expect("env mutex");
        let mut vars = base_env_vars();
        vars.extend([
            (
                "RECAP_DB_DSN",
                Some("postgres://recap:recap@localhost:5555/recap_db"),
            ),
            ("NEWS_CREATOR_BASE_URL", Some("http://localhost:8001/")),
            ("SUBWORKER_BASE_URL", Some("http://localhost:8002/")),
            ("ALT_BACKEND_BASE_URL", Some("http://localhost:9000/")),
        ]);
        temp_env::with_vars(vars, || {
            let config = Config::from_env().expect("config should load");
            assert!(
                !config.embedding_required(),
                "RECAP_WORKER_EMBEDDING_REQUIRED unset should default to optional (false)"
            );
        });
    }

    #[test]
    fn from_env_parses_embedding_required_true() {
        let _lock = ENV_MUTEX.lock().expect("env mutex");
        let mut vars = base_env_vars();
        vars.extend([
            (
                "RECAP_DB_DSN",
                Some("postgres://recap:recap@localhost:5555/recap_db"),
            ),
            ("NEWS_CREATOR_BASE_URL", Some("http://localhost:8001/")),
            ("SUBWORKER_BASE_URL", Some("http://localhost:8002/")),
            ("ALT_BACKEND_BASE_URL", Some("http://localhost:9000/")),
            ("RECAP_WORKER_EMBEDDING_REQUIRED", Some("true")),
        ]);
        temp_env::with_vars(vars, || {
            let config = Config::from_env().expect("config should load");
            assert!(
                config.embedding_required(),
                "RECAP_WORKER_EMBEDDING_REQUIRED=true should fail-closed on init failure"
            );
        });
    }

    #[test]
    fn from_env_defaults_tag_generator_enabled_to_true() {
        let _lock = ENV_MUTEX.lock().expect("env mutex");
        let mut vars = base_env_vars();
        vars.extend([
            (
                "RECAP_DB_DSN",
                Some("postgres://recap:recap@localhost:5555/recap_db"),
            ),
            ("NEWS_CREATOR_BASE_URL", Some("http://localhost:8001/")),
            ("SUBWORKER_BASE_URL", Some("http://localhost:8002/")),
            ("ALT_BACKEND_BASE_URL", Some("http://localhost:9000/")),
        ]);
        temp_env::with_vars(vars, || {
            let config = Config::from_env().expect("config should load");
            assert!(
                config.tag_generator_enabled(),
                "TAG_GENERATOR_ENABLED unset should default to enabled (true), preserving \
                 pre-existing behaviour"
            );
        });
    }

    #[test]
    fn from_env_parses_tag_generator_enabled_false() {
        let _lock = ENV_MUTEX.lock().expect("env mutex");
        let mut vars = base_env_vars();
        vars.extend([
            (
                "RECAP_DB_DSN",
                Some("postgres://recap:recap@localhost:5555/recap_db"),
            ),
            ("NEWS_CREATOR_BASE_URL", Some("http://localhost:8001/")),
            ("SUBWORKER_BASE_URL", Some("http://localhost:8002/")),
            ("ALT_BACKEND_BASE_URL", Some("http://localhost:9000/")),
            ("TAG_GENERATOR_ENABLED", Some("false")),
        ]);
        temp_env::with_vars(vars, || {
            let config = Config::from_env().expect("config should load");
            assert!(
                !config.tag_generator_enabled(),
                "TAG_GENERATOR_ENABLED=false must be an explicit, distinguishable disable"
            );
        });
    }

    #[test]
    fn from_env_defaults_max_degraded_genre_ratio_to_half() {
        let _lock = ENV_MUTEX.lock().expect("env mutex");
        temp_env::with_vars(required_base(), || {
            let config = Config::from_env().expect("config should load");
            assert!(
                (config.max_degraded_genre_ratio() - 0.5).abs() < f64::EPSILON,
                "RECAP_MAX_DEGRADED_GENRE_RATIO unset should default to 0.5"
            );
        });
    }

    #[test]
    fn from_env_parses_max_degraded_genre_ratio_override() {
        let _lock = ENV_MUTEX.lock().expect("env mutex");
        let mut vars = required_base();
        vars.push(("RECAP_MAX_DEGRADED_GENRE_RATIO", Some("0.3")));
        temp_env::with_vars(vars, || {
            let config = Config::from_env().expect("config should load");
            assert!((config.max_degraded_genre_ratio() - 0.3).abs() < f64::EPSILON);
        });
    }

    #[test]
    fn from_env_fails_when_emit_enabled_without_token_file_or_disabled_auth() {
        let _lock = ENV_MUTEX.lock().expect("env mutex");
        let mut vars = required_base();
        vars.extend([
            ("RECAP_KNOWLEDGE_EMIT", Some("true")),
            (
                "RECAP_KNOWLEDGE_SOVEREIGN_URL",
                Some("http://localhost:9500"),
            ),
            (
                "RECAP_KNOWLEDGE_OWNER_USER_ID",
                Some("44444444-4444-4444-4444-444444444444"),
            ),
            (
                "RECAP_KNOWLEDGE_OWNER_TENANT_ID",
                Some("11111111-1111-1111-1111-111111111111"),
            ),
        ]);
        temp_env::with_vars(vars, || {
            let res = Config::from_env();
            assert!(
                res.is_err(),
                "emit enabled without token file and without disabled auth must fail"
            );
        });
    }

    #[test]
    fn from_env_fails_when_emit_enabled_with_missing_token_file() {
        let _lock = ENV_MUTEX.lock().expect("env mutex");
        let mut vars = required_base();
        vars.extend([
            ("RECAP_KNOWLEDGE_EMIT", Some("true")),
            (
                "RECAP_KNOWLEDGE_SOVEREIGN_URL",
                Some("http://localhost:9500"),
            ),
            (
                "RECAP_KNOWLEDGE_OWNER_USER_ID",
                Some("44444444-4444-4444-4444-444444444444"),
            ),
            (
                "RECAP_KNOWLEDGE_OWNER_TENANT_ID",
                Some("11111111-1111-1111-1111-111111111111"),
            ),
            (
                "RECAP_KNOWLEDGE_SOVEREIGN_TOKEN_FILE",
                Some("/tmp/nonexistent-sovereign-token-file-xyz"),
            ),
        ]);
        temp_env::with_vars(vars, || {
            let res = Config::from_env();
            assert!(res.is_err(), "missing token file must fail");
        });
    }

    #[test]
    fn from_env_fails_when_emit_enabled_with_empty_token_file() {
        let _lock = ENV_MUTEX.lock().expect("env mutex");
        let temp_dir = tempfile::tempdir().expect("tempdir");
        let token_path = temp_dir.path().join("empty_token");
        std::fs::write(&token_path, "   \n\t  ").expect("write token");
        let token_path_str = token_path.to_str().unwrap().to_string();

        let mut vars = required_base();
        vars.extend([
            ("RECAP_KNOWLEDGE_EMIT", Some("true")),
            (
                "RECAP_KNOWLEDGE_SOVEREIGN_URL",
                Some("http://localhost:9500"),
            ),
            (
                "RECAP_KNOWLEDGE_OWNER_USER_ID",
                Some("44444444-4444-4444-4444-444444444444"),
            ),
            (
                "RECAP_KNOWLEDGE_OWNER_TENANT_ID",
                Some("11111111-1111-1111-1111-111111111111"),
            ),
            (
                "RECAP_KNOWLEDGE_SOVEREIGN_TOKEN_FILE",
                Some(token_path_str.as_str()),
            ),
        ]);
        temp_env::with_vars(vars, || {
            let res = Config::from_env();
            assert!(res.is_err(), "empty token file must fail");
        });
    }

    #[test]
    fn from_env_resolves_token_when_valid_token_file_present() {
        let _lock = ENV_MUTEX.lock().expect("env mutex");
        let temp_dir = tempfile::tempdir().expect("tempdir");
        let token_path = temp_dir.path().join("sovereign_token");
        std::fs::write(&token_path, "test-recap-sovereign-token\n").expect("write token");
        let token_path_str = token_path.to_str().unwrap().to_string();

        let mut vars = required_base();
        vars.extend([
            ("RECAP_KNOWLEDGE_EMIT", Some("true")),
            (
                "RECAP_KNOWLEDGE_SOVEREIGN_URL",
                Some("http://localhost:9500"),
            ),
            (
                "RECAP_KNOWLEDGE_OWNER_USER_ID",
                Some("44444444-4444-4444-4444-444444444444"),
            ),
            (
                "RECAP_KNOWLEDGE_OWNER_TENANT_ID",
                Some("11111111-1111-1111-1111-111111111111"),
            ),
            (
                "RECAP_KNOWLEDGE_SOVEREIGN_TOKEN_FILE",
                Some(token_path_str.as_str()),
            ),
        ]);
        temp_env::with_vars(vars, || {
            let config = Config::from_env().expect("config should load");
            assert_eq!(
                config.knowledge_sovereign_token(),
                Some("test-recap-sovereign-token")
            );
        });
    }

    #[test]
    fn from_env_disabled_auth_leaves_token_none() {
        let _lock = ENV_MUTEX.lock().expect("env mutex");
        let mut vars = required_base();
        vars.extend([
            ("RECAP_KNOWLEDGE_EMIT", Some("true")),
            (
                "RECAP_KNOWLEDGE_SOVEREIGN_URL",
                Some("http://localhost:9500"),
            ),
            (
                "RECAP_KNOWLEDGE_OWNER_USER_ID",
                Some("44444444-4444-4444-4444-444444444444"),
            ),
            (
                "RECAP_KNOWLEDGE_OWNER_TENANT_ID",
                Some("11111111-1111-1111-1111-111111111111"),
            ),
            ("RECAP_KNOWLEDGE_SOVEREIGN_AUTH", Some("disabled")),
        ]);
        temp_env::with_vars(vars, || {
            let config = Config::from_env().expect("config should load");
            assert_eq!(config.knowledge_sovereign_token(), None);
        });
    }

    #[test]
    fn from_env_rejects_short_sovereign_token() {
        let _lock = ENV_MUTEX.lock().expect("env mutex");
        let temp_dir = tempfile::tempdir().expect("tempdir");
        let token_path = temp_dir.path().join("short_token.txt");
        std::fs::write(&token_path, "short-token").expect("write token");
        let token_path_str = token_path.to_str().unwrap().to_string();

        let mut vars = required_base();
        vars.extend([
            ("RECAP_KNOWLEDGE_EMIT", Some("true")),
            (
                "RECAP_KNOWLEDGE_SOVEREIGN_URL",
                Some("http://localhost:9500"),
            ),
            (
                "RECAP_KNOWLEDGE_OWNER_USER_ID",
                Some("44444444-4444-4444-4444-444444444444"),
            ),
            (
                "RECAP_KNOWLEDGE_OWNER_TENANT_ID",
                Some("11111111-1111-1111-1111-111111111111"),
            ),
            (
                "RECAP_KNOWLEDGE_SOVEREIGN_TOKEN_FILE",
                Some(token_path_str.as_str()),
            ),
        ]);
        temp_env::with_vars(vars, || {
            let result = Config::from_env();
            assert!(result.is_err(), "short token must be rejected");
            let err_msg = format!("{:#}", result.unwrap_err());
            assert!(
                err_msg.contains("at least 24 characters"),
                "error must mention minimum length: {err_msg}"
            );
        });
    }

    #[test]
    fn from_env_fails_when_admin_auth_unset_and_token_file_missing() {
        let _lock = ENV_MUTEX.lock().expect("env mutex");
        let mut vars = required_base();
        // base_env_vars() defaults RECAP_ADMIN_AUTH=disabled for every other
        // fixture; unset it here to pin the real "forgot to configure"
        // startup failure (CLAUDE.md rule 9 — never silently disable).
        vars.extend([("RECAP_ADMIN_AUTH", None)]);
        temp_env::with_vars(vars, || {
            let result = Config::from_env();
            assert!(
                result.is_err(),
                "an unset RECAP_ADMIN_AUTH must require RECAP_ADMIN_TOKEN_FILE, never silently disable"
            );
        });
    }

    #[test]
    fn from_env_disabled_admin_auth_leaves_token_none() {
        let _lock = ENV_MUTEX.lock().expect("env mutex");
        temp_env::with_vars(required_base(), || {
            let config = Config::from_env().expect("config should load");
            assert_eq!(config.admin_auth_token(), None);
        });
    }

    #[test]
    fn from_env_resolves_admin_token_when_valid_token_file_present() {
        let _lock = ENV_MUTEX.lock().expect("env mutex");
        let temp_dir = tempfile::tempdir().expect("tempdir");
        let token_path = temp_dir.path().join("admin_token");
        std::fs::write(&token_path, "test-recap-admin-token-1234567890\n").expect("write token");
        let token_path_str = token_path.to_str().unwrap().to_string();

        let mut vars = required_base();
        vars.extend([
            ("RECAP_ADMIN_AUTH", None),
            ("RECAP_ADMIN_TOKEN_FILE", Some(token_path_str.as_str())),
        ]);
        temp_env::with_vars(vars, || {
            let config = Config::from_env().expect("config should load");
            assert_eq!(
                config.admin_auth_token(),
                Some("test-recap-admin-token-1234567890")
            );
        });
    }

    #[test]
    fn from_env_rejects_short_admin_token() {
        let _lock = ENV_MUTEX.lock().expect("env mutex");
        let temp_dir = tempfile::tempdir().expect("tempdir");
        let token_path = temp_dir.path().join("short_admin_token.txt");
        std::fs::write(&token_path, "too-short").expect("write token");
        let token_path_str = token_path.to_str().unwrap().to_string();

        let mut vars = required_base();
        vars.extend([
            ("RECAP_ADMIN_AUTH", None),
            ("RECAP_ADMIN_TOKEN_FILE", Some(token_path_str.as_str())),
        ]);
        temp_env::with_vars(vars, || {
            let result = Config::from_env();
            assert!(result.is_err(), "short admin token must be rejected");
            let err_msg = format!("{:#}", result.unwrap_err());
            assert!(
                err_msg.contains("at least 24 characters"),
                "error must mention minimum length: {err_msg}"
            );
        });
    }

    #[test]
    fn from_env_rejects_missing_admin_token_file() {
        let _lock = ENV_MUTEX.lock().expect("env mutex");
        let mut vars = required_base();
        vars.extend([
            ("RECAP_ADMIN_AUTH", None),
            (
                "RECAP_ADMIN_TOKEN_FILE",
                Some("/tmp/does-not-exist-recap-admin-token"),
            ),
        ]);
        temp_env::with_vars(vars, || {
            let result = Config::from_env();
            assert!(result.is_err(), "unreadable token file must fail startup");
        });
    }

    #[test]
    fn from_env_fails_when_eval_listener_absent() {
        let _lock = ENV_MUTEX.lock().expect("env mutex");
        let mut vars: Vec<_> = required_base()
            .into_iter()
            .filter(|(name, _)| *name != "RECAP_EVAL_LISTENER")
            .collect();
        vars.push(("RECAP_EVAL_LISTENER", None));
        temp_env::with_vars(vars, || {
            let res = Config::from_env();
            assert!(
                res.is_err(),
                "RECAP_EVAL_LISTENER is required and must fail when absent"
            );
            assert!(matches!(
                res.unwrap_err(),
                ConfigError::Missing("RECAP_EVAL_LISTENER")
            ));
        });
    }

    #[test]
    fn from_env_fails_when_eval_listener_invalid() {
        let _lock = ENV_MUTEX.lock().expect("env mutex");
        let mut vars: Vec<_> = required_base()
            .into_iter()
            .filter(|(name, _)| *name != "RECAP_EVAL_LISTENER")
            .collect();
        vars.push(("RECAP_EVAL_LISTENER", Some("invalid_mode")));
        temp_env::with_vars(vars, || {
            let res = Config::from_env();
            assert!(
                res.is_err(),
                "RECAP_EVAL_LISTENER must fail when not 'enabled' or 'disabled'"
            );
        });
    }

    #[test]
    fn from_env_succeeds_when_eval_listener_disabled() {
        let _lock = ENV_MUTEX.lock().expect("env mutex");
        let mut vars: Vec<_> = required_base()
            .into_iter()
            .filter(|(name, _)| *name != "RECAP_EVAL_LISTENER")
            .collect();
        vars.push(("RECAP_EVAL_LISTENER", Some("disabled")));
        temp_env::with_vars(vars, || {
            let config =
                Config::from_env().expect("config should load with eval_listener disabled");
            assert!(!config.eval_listener_enabled());
            assert_eq!(config.eval_listener(), &EvalListenerConfig::Disabled);
        });
    }

    #[test]
    fn from_env_fails_when_eval_listener_enabled_without_admin_token() {
        let _lock = ENV_MUTEX.lock().expect("env mutex");

        let mut vars: Vec<_> = required_base()
            .into_iter()
            .filter(|(name, _)| *name != "RECAP_EVAL_LISTENER")
            .collect();
        vars.extend([
            ("RECAP_EVAL_LISTENER", Some("enabled")),
            ("RECAP_ADMIN_AUTH", Some("disabled")),
            ("RECAP_ADMIN_TOKEN_FILE", None),
        ]);
        temp_env::with_vars(vars, || {
            let res = Config::from_env();
            assert!(
                res.is_err(),
                "eval listener enabled without admin token must fail"
            );
        });
    }

    #[test]
    fn from_env_succeeds_when_eval_listener_enabled_with_valid_files() {
        let _lock = ENV_MUTEX.lock().expect("env mutex");
        let temp_dir = tempfile::tempdir().expect("tempdir");
        let token_path = temp_dir.path().join("admin_token.txt");
        std::fs::write(&token_path, "test-recap-admin-token-1234567890").expect("write token");
        let token_path_str = token_path.to_str().unwrap().to_string();

        let mut vars: Vec<_> = required_base()
            .into_iter()
            .filter(|(name, _)| *name != "RECAP_EVAL_LISTENER")
            .collect();
        vars.extend([
            ("RECAP_EVAL_LISTENER", Some("enabled")),
            ("RECAP_EVAL_LISTEN_ADDR", Some("127.0.0.1:9008")),
            ("RECAP_ADMIN_AUTH", None),
            ("RECAP_ADMIN_TOKEN_FILE", Some(token_path_str.as_str())),
        ]);
        temp_env::with_vars(vars, || {
            let config = Config::from_env().expect("config should load");
            assert!(config.eval_listener_enabled());
            match config.eval_listener() {
                EvalListenerConfig::Enabled {
                    listen_addr,
                    admin_token,
                } => {
                    assert_eq!(
                        *listen_addr,
                        "127.0.0.1:9008".parse::<SocketAddr>().unwrap()
                    );
                    assert_eq!(admin_token, "test-recap-admin-token-1234567890");
                }
                EvalListenerConfig::Disabled => panic!("expected EvalListenerConfig::Enabled"),
            }
        });
    }

    #[test]
    fn from_env_fails_when_cards_job_absent() {
        let _lock = ENV_MUTEX.lock().expect("env mutex");
        let mut vars: Vec<_> = required_base()
            .into_iter()
            .filter(|(name, _)| *name != "RECAP_CARDS_JOB")
            .collect();
        vars.push(("RECAP_CARDS_JOB", None));
        temp_env::with_vars(vars, || {
            let res = Config::from_env();
            assert!(
                res.is_err(),
                "RECAP_CARDS_JOB is required and must fail when absent"
            );
            assert!(matches!(
                res.unwrap_err(),
                ConfigError::Missing("RECAP_CARDS_JOB")
            ));
        });
    }

    #[test]
    fn from_env_fails_when_cards_job_invalid() {
        let _lock = ENV_MUTEX.lock().expect("env mutex");
        let mut vars: Vec<_> = required_base()
            .into_iter()
            .filter(|(name, _)| *name != "RECAP_CARDS_JOB")
            .collect();
        vars.push(("RECAP_CARDS_JOB", Some("invalid_mode")));
        temp_env::with_vars(vars, || {
            let res = Config::from_env();
            assert!(
                res.is_err(),
                "RECAP_CARDS_JOB must fail when not 'enabled' or 'disabled'"
            );
        });
    }

    #[test]
    fn from_env_succeeds_when_cards_job_disabled() {
        let _lock = ENV_MUTEX.lock().expect("env mutex");
        let mut vars: Vec<_> = required_base()
            .into_iter()
            .filter(|(name, _)| *name != "RECAP_CARDS_JOB")
            .collect();
        vars.push(("RECAP_CARDS_JOB", Some("disabled")));
        temp_env::with_vars(vars, || {
            let config = Config::from_env().expect("config should load with cards_job disabled");
            assert!(!config.cards_job_enabled());
            assert_eq!(config.cards_job(), &CardsJobConfig::Disabled);
        });
    }

    #[test]
    fn from_env_succeeds_when_cards_job_enabled_default_time() {
        let _lock = ENV_MUTEX.lock().expect("env mutex");
        let user_id_str = "11111111-1111-1111-1111-111111111111";
        let expected_user_id = uuid::Uuid::parse_str(user_id_str).unwrap();
        let mut vars: Vec<_> = required_base()
            .into_iter()
            .filter(|(name, _)| {
                *name != "RECAP_CARDS_JOB"
                    && *name != "RECAP_CARDS_JOB_UTC_TIME"
                    && *name != "RECAP_CARDS_USER_ID"
                    && *name != "RECAP_CARDS_CATCHUP"
            })
            .collect();
        vars.extend([
            ("RECAP_CARDS_JOB", Some("enabled")),
            ("RECAP_CARDS_JOB_UTC_TIME", None),
            ("RECAP_CARDS_USER_ID", Some(user_id_str)),
            ("RECAP_CARDS_CATCHUP", Some("enabled")),
        ]);
        temp_env::with_vars(vars, || {
            let config = Config::from_env().expect("config should load with cards_job enabled");
            assert!(config.cards_job_enabled());
            assert_eq!(
                config.cards_job(),
                &CardsJobConfig::Enabled {
                    utc_hour: 17,
                    utc_minute: 30,
                    user_id: expected_user_id,
                }
            );
            assert_eq!(config.cards_user_id(), Some(expected_user_id));
        });
    }

    #[test]
    fn from_env_succeeds_when_cards_job_enabled_custom_time() {
        let _lock = ENV_MUTEX.lock().expect("env mutex");
        let user_id_str = "11111111-1111-1111-1111-111111111111";
        let expected_user_id = uuid::Uuid::parse_str(user_id_str).unwrap();
        let mut vars: Vec<_> = required_base()
            .into_iter()
            .filter(|(name, _)| {
                *name != "RECAP_CARDS_JOB"
                    && *name != "RECAP_CARDS_JOB_UTC_TIME"
                    && *name != "RECAP_CARDS_USER_ID"
                    && *name != "RECAP_CARDS_CATCHUP"
            })
            .collect();
        vars.extend([
            ("RECAP_CARDS_JOB", Some("enabled")),
            ("RECAP_CARDS_JOB_UTC_TIME", Some("04:15")),
            ("RECAP_CARDS_USER_ID", Some(user_id_str)),
            ("RECAP_CARDS_CATCHUP", Some("enabled")),
        ]);
        temp_env::with_vars(vars, || {
            let config = Config::from_env().expect("config should load with cards_job enabled");
            assert!(config.cards_job_enabled());
            assert_eq!(
                config.cards_job(),
                &CardsJobConfig::Enabled {
                    utc_hour: 4,
                    utc_minute: 15,
                    user_id: expected_user_id,
                }
            );
            assert_eq!(config.cards_user_id(), Some(expected_user_id));
        });
    }

    #[test]
    fn from_env_fails_when_cards_job_enabled_invalid_time() {
        let _lock = ENV_MUTEX.lock().expect("env mutex");
        let mut vars: Vec<_> = required_base()
            .into_iter()
            .filter(|(name, _)| {
                *name != "RECAP_CARDS_JOB"
                    && *name != "RECAP_CARDS_JOB_UTC_TIME"
                    && *name != "RECAP_CARDS_USER_ID"
            })
            .collect();
        vars.extend([
            ("RECAP_CARDS_JOB", Some("enabled")),
            ("RECAP_CARDS_JOB_UTC_TIME", Some("25:00")),
            (
                "RECAP_CARDS_USER_ID",
                Some("11111111-1111-1111-1111-111111111111"),
            ),
        ]);
        temp_env::with_vars(vars, || {
            let res = Config::from_env();
            assert!(res.is_err(), "invalid UTC time must fail config loading");
        });
    }

    #[test]
    fn from_env_fails_when_cards_job_enabled_without_user_id() {
        let _lock = ENV_MUTEX.lock().expect("env mutex");
        let mut vars: Vec<_> = required_base()
            .into_iter()
            .filter(|(name, _)| *name != "RECAP_CARDS_JOB" && *name != "RECAP_CARDS_USER_ID")
            .collect();
        vars.extend([
            ("RECAP_CARDS_JOB", Some("enabled")),
            ("RECAP_CARDS_USER_ID", None),
        ]);
        temp_env::with_vars(vars, || {
            let res = Config::from_env();
            assert!(
                matches!(res, Err(ConfigError::Missing("RECAP_CARDS_USER_ID"))),
                "RECAP_CARDS_JOB=enabled requires RECAP_CARDS_USER_ID"
            );
        });
    }

    #[test]
    fn from_env_fails_when_cards_job_enabled_empty_user_id() {
        let _lock = ENV_MUTEX.lock().expect("env mutex");
        let mut vars: Vec<_> = required_base()
            .into_iter()
            .filter(|(name, _)| *name != "RECAP_CARDS_JOB" && *name != "RECAP_CARDS_USER_ID")
            .collect();
        vars.extend([
            ("RECAP_CARDS_JOB", Some("enabled")),
            ("RECAP_CARDS_USER_ID", Some("   ")),
        ]);
        temp_env::with_vars(vars, || {
            let res = Config::from_env();
            assert!(
                matches!(res, Err(ConfigError::Missing("RECAP_CARDS_USER_ID"))),
                "RECAP_CARDS_JOB=enabled with empty user_id must fail as missing"
            );
        });
    }

    #[test]
    fn from_env_fails_when_cards_job_enabled_invalid_user_id() {
        let _lock = ENV_MUTEX.lock().expect("env mutex");
        let mut vars: Vec<_> = required_base()
            .into_iter()
            .filter(|(name, _)| *name != "RECAP_CARDS_JOB" && *name != "RECAP_CARDS_USER_ID")
            .collect();
        vars.extend([
            ("RECAP_CARDS_JOB", Some("enabled")),
            ("RECAP_CARDS_USER_ID", Some("not-a-valid-uuid")),
        ]);
        temp_env::with_vars(vars, || {
            let res = Config::from_env();
            assert!(
                matches!(
                    res,
                    Err(ConfigError::Invalid {
                        name: "RECAP_CARDS_USER_ID",
                        ..
                    })
                ),
                "invalid RECAP_CARDS_USER_ID must fail"
            );
        });
    }

    #[test]
    fn from_env_succeeds_when_cards_job_disabled_with_valid_user_id() {
        let _lock = ENV_MUTEX.lock().expect("env mutex");
        let user_id_str = "22222222-2222-2222-2222-222222222222";
        let expected_user_id = uuid::Uuid::parse_str(user_id_str).unwrap();
        let mut vars: Vec<_> = required_base()
            .into_iter()
            .filter(|(name, _)| *name != "RECAP_CARDS_JOB" && *name != "RECAP_CARDS_USER_ID")
            .collect();
        vars.extend([
            ("RECAP_CARDS_JOB", Some("disabled")),
            ("RECAP_CARDS_USER_ID", Some(user_id_str)),
        ]);
        temp_env::with_vars(vars, || {
            let config = Config::from_env().expect("config loads");
            assert_eq!(config.cards_job(), &CardsJobConfig::Disabled);
            assert_eq!(config.cards_user_id(), Some(expected_user_id));
        });
    }

    #[test]
    fn from_env_fails_when_cards_job_disabled_with_invalid_user_id() {
        let _lock = ENV_MUTEX.lock().expect("env mutex");
        let mut vars: Vec<_> = required_base()
            .into_iter()
            .filter(|(name, _)| *name != "RECAP_CARDS_JOB" && *name != "RECAP_CARDS_USER_ID")
            .collect();
        vars.extend([
            ("RECAP_CARDS_JOB", Some("disabled")),
            ("RECAP_CARDS_USER_ID", Some("not-a-valid-uuid")),
        ]);
        temp_env::with_vars(vars, || {
            let res = Config::from_env();
            assert!(
                matches!(
                    res,
                    Err(ConfigError::Invalid {
                        name: "RECAP_CARDS_USER_ID",
                        ..
                    })
                ),
                "invalid RECAP_CARDS_USER_ID must fail even when cards_job is disabled"
            );
        });
    }

    #[test]
    fn from_env_fails_loudly_when_file_path_unreadable() {
        let _lock = ENV_MUTEX.lock().expect("env mutex");
        let mut vars: Vec<_> = required_base();
        vars.push((
            "NEWS_CREATOR_BASE_URL_FILE",
            Some("/tmp/definitely-non-existent-secret-file-xyz"),
        ));
        temp_env::with_vars(vars, || {
            let res = Config::from_env();
            assert!(res.is_err(), "unreadable _FILE must fail config loading");
            let err = res.unwrap_err();
            assert!(
                matches!(
                    err,
                    ConfigError::Invalid {
                        name: "NEWS_CREATOR_BASE_URL",
                        ..
                    }
                ),
                "expected ConfigError::Invalid for NEWS_CREATOR_BASE_URL, got {err:?}"
            );
        });
    }

    #[test]
    fn from_env_cards_defaults() {
        let _lock = ENV_MUTEX.lock().expect("env mutex");
        let vars = required_base();
        temp_env::with_vars(vars, || {
            let config = Config::from_env().expect("config loads");
            assert_eq!(config.cards_window_days(), 3);
            assert_eq!(config.cards_retry_delay_minutes(), 15);
            assert_eq!(config.cards_max_attempts(), 3);
            assert_eq!(config.cards_catchup(), CardsCatchupConfig::Disabled);
            assert!(!config.cards_catchup_enabled());
        });
    }

    #[test]
    fn from_env_cards_window_days_ranges() {
        let _lock = ENV_MUTEX.lock().expect("env mutex");
        for invalid in ["0", "9", "abc"] {
            let mut vars: Vec<_> = required_base()
                .into_iter()
                .filter(|(name, _)| *name != "RECAP_CARDS_WINDOW_DAYS")
                .collect();
            vars.push(("RECAP_CARDS_WINDOW_DAYS", Some(invalid)));
            temp_env::with_vars(vars, || {
                let res = Config::from_env();
                assert!(
                    matches!(
                        res,
                        Err(ConfigError::Invalid {
                            name: "RECAP_CARDS_WINDOW_DAYS",
                            ..
                        })
                    ),
                    "RECAP_CARDS_WINDOW_DAYS={invalid} must fail range validation"
                );
            });
        }

        for valid in [1, 3, 8] {
            let val_str = valid.to_string();
            let mut vars: Vec<_> = required_base()
                .into_iter()
                .filter(|(name, _)| *name != "RECAP_CARDS_WINDOW_DAYS")
                .collect();
            vars.push(("RECAP_CARDS_WINDOW_DAYS", Some(&val_str)));
            temp_env::with_vars(vars, || {
                let config = Config::from_env().expect("valid window_days should succeed");
                assert_eq!(config.cards_window_days(), valid);
            });
        }
    }

    #[test]
    fn from_env_cards_retry_delay_ranges() {
        let _lock = ENV_MUTEX.lock().expect("env mutex");
        for invalid in ["0", "181", "abc"] {
            let mut vars: Vec<_> = required_base()
                .into_iter()
                .filter(|(name, _)| *name != "RECAP_CARDS_RETRY_DELAY_MINUTES")
                .collect();
            vars.push(("RECAP_CARDS_RETRY_DELAY_MINUTES", Some(invalid)));
            temp_env::with_vars(vars, || {
                let res = Config::from_env();
                assert!(
                    matches!(
                        res,
                        Err(ConfigError::Invalid {
                            name: "RECAP_CARDS_RETRY_DELAY_MINUTES",
                            ..
                        })
                    ),
                    "RECAP_CARDS_RETRY_DELAY_MINUTES={invalid} must fail range validation"
                );
            });
        }

        for valid in [1, 15, 180] {
            let val_str = valid.to_string();
            let mut vars: Vec<_> = required_base()
                .into_iter()
                .filter(|(name, _)| *name != "RECAP_CARDS_RETRY_DELAY_MINUTES")
                .collect();
            vars.push(("RECAP_CARDS_RETRY_DELAY_MINUTES", Some(&val_str)));
            temp_env::with_vars(vars, || {
                let config = Config::from_env().expect("valid retry_delay should succeed");
                assert_eq!(config.cards_retry_delay_minutes(), valid);
            });
        }
    }

    #[test]
    fn from_env_cards_max_attempts_ranges() {
        let _lock = ENV_MUTEX.lock().expect("env mutex");
        for invalid in ["0", "6", "abc"] {
            let mut vars: Vec<_> = required_base()
                .into_iter()
                .filter(|(name, _)| *name != "RECAP_CARDS_MAX_ATTEMPTS")
                .collect();
            vars.push(("RECAP_CARDS_MAX_ATTEMPTS", Some(invalid)));
            temp_env::with_vars(vars, || {
                let res = Config::from_env();
                assert!(
                    matches!(
                        res,
                        Err(ConfigError::Invalid {
                            name: "RECAP_CARDS_MAX_ATTEMPTS",
                            ..
                        })
                    ),
                    "RECAP_CARDS_MAX_ATTEMPTS={invalid} must fail range validation"
                );
            });
        }

        for valid in [1, 3, 5] {
            let val_str = valid.to_string();
            let mut vars: Vec<_> = required_base()
                .into_iter()
                .filter(|(name, _)| *name != "RECAP_CARDS_MAX_ATTEMPTS")
                .collect();
            vars.push(("RECAP_CARDS_MAX_ATTEMPTS", Some(&val_str)));
            temp_env::with_vars(vars, || {
                let config = Config::from_env().expect("valid max_attempts should succeed");
                assert_eq!(config.cards_max_attempts(), valid);
            });
        }
    }

    #[test]
    fn from_env_fails_when_cards_job_enabled_without_catchup() {
        let _lock = ENV_MUTEX.lock().expect("env mutex");
        let user_id_str = "11111111-1111-1111-1111-111111111111";
        let mut vars: Vec<_> = required_base()
            .into_iter()
            .filter(|(name, _)| {
                *name != "RECAP_CARDS_JOB"
                    && *name != "RECAP_CARDS_USER_ID"
                    && *name != "RECAP_CARDS_CATCHUP"
            })
            .collect();
        vars.extend([
            ("RECAP_CARDS_JOB", Some("enabled")),
            ("RECAP_CARDS_USER_ID", Some(user_id_str)),
            ("RECAP_CARDS_CATCHUP", None),
        ]);
        temp_env::with_vars(vars, || {
            let res = Config::from_env();
            assert!(
                matches!(res, Err(ConfigError::Missing("RECAP_CARDS_CATCHUP"))),
                "RECAP_CARDS_CATCHUP is required when RECAP_CARDS_JOB=enabled"
            );
        });
    }

    #[test]
    fn from_env_fails_when_cards_catchup_invalid() {
        let _lock = ENV_MUTEX.lock().expect("env mutex");
        let mut vars: Vec<_> = required_base()
            .into_iter()
            .filter(|(name, _)| *name != "RECAP_CARDS_CATCHUP")
            .collect();
        vars.push(("RECAP_CARDS_CATCHUP", Some("invalid_catchup")));
        temp_env::with_vars(vars, || {
            let res = Config::from_env();
            assert!(
                matches!(
                    res,
                    Err(ConfigError::Invalid {
                        name: "RECAP_CARDS_CATCHUP",
                        ..
                    })
                ),
                "RECAP_CARDS_CATCHUP must be 'enabled' or 'disabled'"
            );
        });
    }

    #[test]
    fn from_env_succeeds_when_cards_catchup_explicit() {
        let _lock = ENV_MUTEX.lock().expect("env mutex");
        let user_id_str = "11111111-1111-1111-1111-111111111111";
        for (raw, expected_mode, expected_bool) in [
            ("enabled", CardsCatchupConfig::Enabled, true),
            ("disabled", CardsCatchupConfig::Disabled, false),
        ] {
            let mut vars: Vec<_> = required_base()
                .into_iter()
                .filter(|(name, _)| {
                    *name != "RECAP_CARDS_JOB"
                        && *name != "RECAP_CARDS_USER_ID"
                        && *name != "RECAP_CARDS_CATCHUP"
                })
                .collect();
            vars.extend([
                ("RECAP_CARDS_JOB", Some("enabled")),
                ("RECAP_CARDS_USER_ID", Some(user_id_str)),
                ("RECAP_CARDS_CATCHUP", Some(raw)),
            ]);
            temp_env::with_vars(vars, || {
                let config = Config::from_env().expect("explicit catchup should succeed");
                assert_eq!(config.cards_catchup(), expected_mode);
                assert_eq!(config.cards_catchup_enabled(), expected_bool);
            });
        }
    }

    #[test]
    fn from_env_succeeds_when_cards_job_disabled_without_catchup() {
        let _lock = ENV_MUTEX.lock().expect("env mutex");
        let mut vars: Vec<_> = required_base()
            .into_iter()
            .filter(|(name, _)| *name != "RECAP_CARDS_JOB" && *name != "RECAP_CARDS_CATCHUP")
            .collect();
        vars.extend([
            ("RECAP_CARDS_JOB", Some("disabled")),
            ("RECAP_CARDS_CATCHUP", None),
        ]);
        temp_env::with_vars(vars, || {
            let config = Config::from_env().expect("catchup optional when cards_job disabled");
            assert_eq!(config.cards_catchup(), CardsCatchupConfig::Disabled);
            assert!(!config.cards_catchup_enabled());
        });
    }

    #[test]
    fn from_env_rejects_zero_batch_summary_chunk_size() {
        let res = {
            let _lock = ENV_MUTEX.lock().expect("env mutex");
            let mut vars = required_base();
            vars.push(("RECAP_BATCH_SUMMARY_CHUNK_SIZE", Some("0")));
            temp_env::with_vars(vars, Config::from_env)
        };
        assert!(
            matches!(
                res,
                Err(ConfigError::Invalid {
                    name: "RECAP_BATCH_SUMMARY_CHUNK_SIZE",
                    ..
                })
            ),
            "RECAP_BATCH_SUMMARY_CHUNK_SIZE=0 must be rejected as ConfigError::Invalid, got: {res:?}"
        );
    }

    #[test]
    fn from_env_fails_when_surface_freshness_vars_missing() {
        let _lock = ENV_MUTEX
            .lock()
            .unwrap_or_else(std::sync::PoisonError::into_inner);
        for missing_var in [
            "RECAP_FRESHNESS_THREE_DAY_RECAP_HOURS",
            "RECAP_FRESHNESS_TOPIC_CARDS_HOURS",
            "RECAP_FRESHNESS_MORNING_LETTER_HOURS",
        ] {
            let mut vars: Vec<_> = required_base()
                .into_iter()
                .filter(|(name, _)| *name != missing_var)
                .collect();
            vars.push((missing_var, None));
            temp_env::with_vars(vars, || {
                let res = Config::from_env();
                assert!(
                    matches!(res, Err(ConfigError::Missing(name)) if name == missing_var),
                    "{missing_var} must be required, got: {res:?}"
                );
            });
        }
    }

    #[test]
    fn from_env_fails_when_surface_freshness_vars_non_positive() {
        let _lock = ENV_MUTEX
            .lock()
            .unwrap_or_else(std::sync::PoisonError::into_inner);
        for var in [
            "RECAP_FRESHNESS_THREE_DAY_RECAP_HOURS",
            "RECAP_FRESHNESS_TOPIC_CARDS_HOURS",
            "RECAP_FRESHNESS_MORNING_LETTER_HOURS",
        ] {
            for bad in ["0", "-5", "abc"] {
                let mut vars: Vec<_> = required_base()
                    .into_iter()
                    .filter(|(name, _)| *name != var)
                    .collect();
                vars.push((var, Some(bad)));
                temp_env::with_vars(vars, || {
                    let res = Config::from_env();
                    assert!(
                        matches!(res, Err(ConfigError::Invalid { name, .. }) if name == var),
                        "{var}={bad} must be rejected as ConfigError::Invalid, got: {res:?}"
                    );
                });
            }
        }
    }

    #[test]
    fn from_env_loads_surface_freshness_hours() {
        let _lock = ENV_MUTEX
            .lock()
            .unwrap_or_else(std::sync::PoisonError::into_inner);
        let mut vars = required_base();
        vars.extend([
            ("RECAP_FRESHNESS_THREE_DAY_RECAP_HOURS", Some("30")),
            ("RECAP_FRESHNESS_TOPIC_CARDS_HOURS", Some("30")),
            ("RECAP_FRESHNESS_MORNING_LETTER_HOURS", Some("3")),
        ]);
        temp_env::with_vars(vars, || {
            let config = Config::from_env().expect("config loads");
            assert_eq!(
                config.surface_freshness(),
                SurfaceFreshnessConfig {
                    three_day_recap_hours: 30,
                    topic_cards_hours: 30,
                    morning_letter_hours: 3,
                }
            );
        });
    }

    #[test]
    fn from_env_rejects_unset_mtls_allowed_peers() {
        let _lock = ENV_MUTEX
            .lock()
            .unwrap_or_else(std::sync::PoisonError::into_inner);
        let mut vars = required_base();
        vars.push(("MTLS_ALLOWED_PEERS", None));
        temp_env::with_vars(vars, || {
            let res = Config::from_env();
            assert!(
                matches!(res, Err(ConfigError::Missing("MTLS_ALLOWED_PEERS"))),
                "unset MTLS_ALLOWED_PEERS must fail startup, got: {res:?}"
            );
        });
    }

    #[test]
    fn from_env_rejects_empty_or_mixed_disabled_mtls_allowed_peers() {
        let _lock = ENV_MUTEX
            .lock()
            .unwrap_or_else(std::sync::PoisonError::into_inner);
        for bad in [
            "",
            "   ",
            " , , ",
            "disabled,alt-backend",
            "alt-backend,disabled",
        ] {
            let mut vars = required_base();
            vars.push(("MTLS_ALLOWED_PEERS", Some(bad)));
            temp_env::with_vars(vars, || {
                let res = Config::from_env();
                assert!(
                    matches!(
                        res,
                        Err(ConfigError::Invalid {
                            name: "MTLS_ALLOWED_PEERS",
                            ..
                        })
                    ),
                    "MTLS_ALLOWED_PEERS={bad:?} must fail startup, got: {res:?}"
                );
            });
        }
    }

    #[test]
    fn from_env_accepts_explicit_disabled_and_csv_mtls_allowed_peers() {
        let _lock = ENV_MUTEX
            .lock()
            .unwrap_or_else(std::sync::PoisonError::into_inner);

        for enforce in [None, Some("false")] {
            let mut disabled_vars = required_base();
            disabled_vars.extend([
                ("MTLS_ENFORCE", enforce),
                ("MTLS_ALLOWED_PEERS", Some("disabled")),
            ]);
            temp_env::with_vars(disabled_vars, || {
                let cfg =
                    Config::from_env().expect("explicit MTLS_ALLOWED_PEERS=disabled must load");
                assert_eq!(cfg.peer_identity(), &PeerIdentityConfig::Disabled);
            });
        }

        let mut disabled_mtls_vars = required_base();
        disabled_mtls_vars.extend([
            ("MTLS_ENFORCE", Some("true")),
            ("NEWS_CREATOR_BASE_URL", Some("https://localhost:8001/")),
            ("SUBWORKER_BASE_URL", Some("https://localhost:8002/")),
            ("MTLS_ALLOWED_PEERS", Some("Disabled")),
        ]);
        temp_env::with_vars(disabled_mtls_vars, || {
            let err = Config::from_env().expect_err(
                "case-insensitive MTLS_ALLOWED_PEERS=Disabled with MTLS_ENFORCE=true must fail",
            );
            assert!(matches!(
                err,
                ConfigError::Invalid {
                    name: "MTLS_ALLOWED_PEERS",
                    ..
                }
            ));
        });

        let mut enabled_vars = required_base();
        enabled_vars.extend([
            ("MTLS_ENFORCE", Some("true")),
            ("NEWS_CREATOR_BASE_URL", Some("https://localhost:8001/")),
            ("SUBWORKER_BASE_URL", Some("https://localhost:8002/")),
            (
                "MTLS_ALLOWED_PEERS",
                Some(" alt-backend , alt-frontend-sv "),
            ),
        ]);
        temp_env::with_vars(enabled_vars, || {
            let cfg = Config::from_env().expect("non-empty MTLS_ALLOWED_PEERS CSV must load");
            assert_eq!(
                cfg.peer_identity(),
                &PeerIdentityConfig::Enabled {
                    allowed_peers: vec!["alt-backend".to_string(), "alt-frontend-sv".to_string()],
                }
            );
        });
    }

    #[test]
    fn from_env_rejects_missing_empty_or_disabled_mtls_allowed_peers_when_mtls_enforced() {
        let _lock = ENV_MUTEX
            .lock()
            .unwrap_or_else(std::sync::PoisonError::into_inner);

        let mut missing_vars = required_base();
        missing_vars.extend([
            ("MTLS_ENFORCE", Some("true")),
            ("NEWS_CREATOR_BASE_URL", Some("https://localhost:8001/")),
            ("SUBWORKER_BASE_URL", Some("https://localhost:8002/")),
            ("MTLS_ALLOWED_PEERS", None),
        ]);
        temp_env::with_vars(missing_vars, || {
            let res = Config::from_env();
            assert!(
                matches!(res, Err(ConfigError::Missing("MTLS_ALLOWED_PEERS"))),
                "unset MTLS_ALLOWED_PEERS with MTLS_ENFORCE=true must fail, got: {res:?}"
            );
        });

        for bad in ["", "   ", "disabled", "Disabled"] {
            let mut vars = required_base();
            vars.extend([
                ("MTLS_ENFORCE", Some("true")),
                ("NEWS_CREATOR_BASE_URL", Some("https://localhost:8001/")),
                ("SUBWORKER_BASE_URL", Some("https://localhost:8002/")),
                ("MTLS_ALLOWED_PEERS", Some(bad)),
            ]);
            temp_env::with_vars(vars, || {
                let res = Config::from_env();
                assert!(
                    matches!(
                        res,
                        Err(ConfigError::Invalid {
                            name: "MTLS_ALLOWED_PEERS",
                            ..
                        })
                    ),
                    "MTLS_ALLOWED_PEERS={bad:?} with MTLS_ENFORCE=true must fail, got: {res:?}"
                );
            });
        }
    }

    #[test]
    fn from_env_rejects_enabled_peer_list_when_mtls_not_enforced() {
        let _lock = ENV_MUTEX
            .lock()
            .unwrap_or_else(std::sync::PoisonError::into_inner);

        for enforce in [None, Some("false"), Some("0")] {
            let mut vars = required_base();
            vars.extend([
                ("MTLS_ENFORCE", enforce),
                ("MTLS_ALLOWED_PEERS", Some("alt-backend,alt-frontend-sv")),
            ]);
            temp_env::with_vars(vars, || {
                let err = Config::from_env()
                    .expect_err("enabled MTLS_ALLOWED_PEERS without MTLS_ENFORCE=true must fail");
                let msg = err.to_string();
                assert!(
                    msg.contains("MTLS_ALLOWED_PEERS") && msg.contains("MTLS_ENFORCE"),
                    "error must name both MTLS_ALLOWED_PEERS and MTLS_ENFORCE, got: {msg}"
                );
            });
        }
    }

    #[test]
    fn from_env_rejects_localhost_in_mtls_allowed_peers() {
        let _lock = ENV_MUTEX
            .lock()
            .unwrap_or_else(std::sync::PoisonError::into_inner);

        for bad in [
            "localhost",
            "alt-backend,localhost",
            "LOCALHOST , search-indexer",
        ] {
            let mut vars = required_base();
            vars.extend([
                ("MTLS_ENFORCE", Some("true")),
                ("NEWS_CREATOR_BASE_URL", Some("https://localhost:8001/")),
                ("SUBWORKER_BASE_URL", Some("https://localhost:8002/")),
                ("MTLS_ALLOWED_PEERS", Some(bad)),
            ]);
            temp_env::with_vars(vars, || {
                let res = Config::from_env();
                assert!(
                    matches!(
                        res,
                        Err(ConfigError::Invalid {
                            name: "MTLS_ALLOWED_PEERS",
                            ..
                        })
                    ),
                    "MTLS_ALLOWED_PEERS={bad:?} must be rejected at parse time, got: {res:?}"
                );
            });
        }
    }

    #[test]
    fn from_env_rejects_wildcard_entries_in_mtls_allowed_peers() {
        let _lock = ENV_MUTEX
            .lock()
            .unwrap_or_else(std::sync::PoisonError::into_inner);

        for bad in ["*", "alt-backend,*.internal", "alt-*"] {
            let mut vars = required_base();
            vars.extend([
                ("MTLS_ENFORCE", Some("true")),
                ("NEWS_CREATOR_BASE_URL", Some("https://localhost:8001/")),
                ("SUBWORKER_BASE_URL", Some("https://localhost:8002/")),
                ("MTLS_ALLOWED_PEERS", Some(bad)),
            ]);
            temp_env::with_vars(vars, || {
                let res = Config::from_env();
                assert!(
                    matches!(
                        res,
                        Err(ConfigError::Invalid {
                            name: "MTLS_ALLOWED_PEERS",
                            ..
                        })
                    ),
                    "MTLS_ALLOWED_PEERS={bad:?} must be rejected at parse time, got: {res:?}"
                );
            });
        }
    }

    #[test]
    fn load_peer_identity_does_not_log_during_config_parse() {
        use std::sync::{Arc, Mutex};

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

        let _lock = ENV_MUTEX
            .lock()
            .unwrap_or_else(std::sync::PoisonError::into_inner);
        let buf = BufWriter::default();
        let writer = buf.clone();
        let subscriber = tracing_subscriber::fmt()
            .with_max_level(tracing::Level::TRACE)
            .without_time()
            .with_writer(move || writer.clone())
            .finish();

        tracing::subscriber::with_default(subscriber, || {
            temp_env::with_var("MTLS_ALLOWED_PEERS", Some("disabled"), || {
                let _ = load_peer_identity_from_env().expect("disabled parses");
            });
            temp_env::with_var("MTLS_ALLOWED_PEERS", Some("alt-backend"), || {
                let _ = load_peer_identity_from_env().expect("csv parses");
            });
        });

        let captured = String::from_utf8(buf.0.lock().unwrap().clone()).expect("utf8");
        assert!(
            !captured.contains("peer_identity_disabled")
                && !captured.contains("peer_identity_enabled"),
            "load_peer_identity_from_env must not log (app.rs logs once after telemetry init), got: {captured}"
        );
    }

    #[test]
    fn from_env_fails_when_themes_enabled_flag_absent() {
        let _lock = ENV_MUTEX.lock().expect("env mutex");
        let vars: Vec<_> = required_base()
            .into_iter()
            .filter(|(name, _)| *name != "RECAP_THEMES_ENABLED")
            .chain(std::iter::once(("RECAP_THEMES_ENABLED", None)))
            .collect();
        temp_env::with_vars(vars, || {
            let err = Config::from_env().expect_err("RECAP_THEMES_ENABLED must be required");
            assert!(matches!(err, ConfigError::Missing("RECAP_THEMES_ENABLED")));
        });
    }

    #[test]
    fn from_env_fails_when_themes_enabled_flag_invalid() {
        let _lock = ENV_MUTEX.lock().expect("env mutex");
        let vars: Vec<_> = required_base()
            .into_iter()
            .filter(|(name, _)| *name != "RECAP_THEMES_ENABLED")
            .chain(std::iter::once(("RECAP_THEMES_ENABLED", Some("maybe"))))
            .collect();
        temp_env::with_vars(vars, || {
            let err = Config::from_env().expect_err("invalid RECAP_THEMES_ENABLED must fail");
            assert!(matches!(
                err,
                ConfigError::Invalid {
                    name: "RECAP_THEMES_ENABLED",
                    ..
                }
            ));
        });
    }

    #[test]
    fn from_env_fails_when_themes_enabled_without_knowledge_owner() {
        let _lock = ENV_MUTEX.lock().expect("env mutex");
        let vars: Vec<_> = required_base()
            .into_iter()
            .filter(|(name, _)| *name != "RECAP_THEMES_ENABLED")
            .chain(std::iter::once(("RECAP_THEMES_ENABLED", Some("true"))))
            .collect();
        temp_env::with_vars(vars, || {
            let err = Config::from_env().expect_err("themes enabled without owner must fail");
            assert!(matches!(
                err,
                ConfigError::Invalid {
                    name: "RECAP_THEMES_ENABLED",
                    ..
                }
            ));
        });
    }

    #[test]
    fn from_env_succeeds_when_themes_enabled_with_owner_and_defaults() {
        let _lock = ENV_MUTEX.lock().expect("env mutex");
        let user_id = uuid::Uuid::new_v4().to_string();
        let tenant_id = uuid::Uuid::new_v4().to_string();
        let vars: Vec<_> = required_base()
            .into_iter()
            .filter(|(name, _)| {
                !matches!(
                    *name,
                    "RECAP_THEMES_ENABLED"
                        | "RECAP_KNOWLEDGE_EMIT"
                        | "RECAP_KNOWLEDGE_SOVEREIGN_URL"
                        | "RECAP_KNOWLEDGE_SOVEREIGN_AUTH"
                        | "RECAP_KNOWLEDGE_OWNER_USER_ID"
                        | "RECAP_KNOWLEDGE_OWNER_TENANT_ID"
                )
            })
            .chain([
                ("RECAP_KNOWLEDGE_EMIT", Some("true")),
                (
                    "RECAP_KNOWLEDGE_SOVEREIGN_URL",
                    Some("http://localhost:9500"),
                ),
                ("RECAP_KNOWLEDGE_SOVEREIGN_AUTH", Some("disabled")),
                ("RECAP_KNOWLEDGE_OWNER_USER_ID", Some(user_id.as_str())),
                ("RECAP_KNOWLEDGE_OWNER_TENANT_ID", Some(tenant_id.as_str())),
                ("RECAP_THEMES_ENABLED", Some("true")),
            ])
            .collect();
        temp_env::with_vars(vars, || {
            let config = Config::from_env().expect("themes config should load with defaults");
            assert!(config.themes_enabled());
            assert_eq!(config.themes_retry_delay_minutes(), 15);
            assert_eq!(config.themes_max_attempts(), 3);
            assert!(config.themes_catchup_enabled());
            match config.themes_job() {
                ThemesJobConfig::Enabled {
                    utc_hour,
                    utc_minute,
                    owner,
                } => {
                    assert_eq!((*utc_hour, *utc_minute), (19, 0));
                    assert_eq!(owner.user_id.to_string(), user_id);
                    assert_eq!(owner.tenant_id.to_string(), tenant_id);
                }
                ThemesJobConfig::Disabled => panic!("expected enabled themes job"),
            }
        });
    }
}
