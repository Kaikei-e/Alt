use std::sync::Arc;

use anyhow::{Context, Result, anyhow};
use axum::Router;
use sqlx::postgres::PgPoolOptions;
use tokio::task::JoinHandle;
use tokio_util::sync::CancellationToken;

use crate::{
    api,
    clients::{NewsCreatorClient, SubworkerClient, datahub::DataHubClient},
    config::Config,
    notification::{NotificationRelay, RelayConfig},
    observability::Telemetry,
    pipeline::PipelineOrchestrator,
    queue::{ClassificationJobQueue, QueueStore},
    scheduler::Scheduler,
    store::dao::{RecapDao, RecapDaoImpl},
};

#[derive(Clone)]
pub(crate) struct AppState {
    registry: Arc<ComponentRegistry>,
}

pub struct ComponentRegistry {
    config: Arc<Config>,
    telemetry: Telemetry,
    scheduler: Scheduler,
    news_creator_client: Arc<NewsCreatorClient>,
    subworker_client: Arc<SubworkerClient>,
    recap_dao: Arc<dyn RecapDao>,
    recap_pool: sqlx::PgPool,
    /// `None` only when `RECAP_NOTIFICATION_RELAY_ENABLED` explicitly turned
    /// it off. A construction failure fails startup instead of landing here,
    /// so "nobody wired the relay" can never masquerade as "it is off on
    /// purpose" (CLAUDE.md rule 8).
    notification_relay: Option<Arc<NotificationRelay>>,
    /// `None` when `PKI_ENROLLMENT=disabled` (sidecar still owns cert files).
    pki: Option<crate::pki::Handle>,
    cards_runner: Option<Arc<dyn crate::pipeline::cards::CardsJobRunner>>,
    // recap-worker runs as a single instance, so an in-process guard is sufficient to prevent overlapping runs.
    cards_run_in_flight: Arc<std::sync::Mutex<Option<uuid::Uuid>>>,
    themes_runner: Option<Arc<dyn crate::pipeline::themes::ThemesJobRunner>>,
    themes_run_in_flight: Arc<std::sync::Mutex<Option<uuid::Uuid>>>,
}

impl AppState {
    pub(crate) fn new(registry: ComponentRegistry) -> Self {
        Self {
            registry: Arc::new(registry),
        }
    }

    pub(crate) fn telemetry(&self) -> &Telemetry {
        &self.registry.telemetry
    }

    pub(crate) fn scheduler(&self) -> &Scheduler {
        &self.registry.scheduler
    }

    pub(crate) fn config(&self) -> &Config {
        &self.registry.config
    }

    pub(crate) fn news_creator_client(&self) -> Arc<NewsCreatorClient> {
        Arc::clone(&self.registry.news_creator_client)
    }

    pub(crate) fn subworker_client(&self) -> Arc<SubworkerClient> {
        Arc::clone(&self.registry.subworker_client)
    }

    pub(crate) fn dao(&self) -> Arc<dyn RecapDao> {
        Arc::clone(&self.registry.recap_dao)
    }

    pub(crate) fn pool(&self) -> &sqlx::PgPool {
        &self.registry.recap_pool
    }

    pub(crate) fn cards_runner(&self) -> Arc<dyn crate::pipeline::cards::CardsJobRunner> {
        self.registry.cards_runner()
    }

    pub(crate) fn cards_run_in_flight(&self) -> Arc<std::sync::Mutex<Option<uuid::Uuid>>> {
        self.registry.cards_run_in_flight()
    }

    pub(crate) fn themes_runner(&self) -> Arc<dyn crate::pipeline::themes::ThemesJobRunner> {
        self.registry.themes_runner()
    }

    pub(crate) fn themes_run_in_flight(&self) -> Arc<std::sync::Mutex<Option<uuid::Uuid>>> {
        self.registry.themes_run_in_flight()
    }
}

impl ComponentRegistry {
    /// 構成情報と依存をまとめて初期化し、アプリケーションの共有レジストリを構築する。
    ///
    /// # Errors
    /// Telemetry の初期化や HTTP クライアント構築が失敗した場合はエラーを返す。
    pub async fn build(config: Config) -> Result<Self> {
        let config = Arc::new(config);
        let telemetry = Telemetry::new()?;
        match config.peer_identity() {
            crate::config::PeerIdentityConfig::Disabled => {
                tracing::warn!(
                    "peer_identity_disabled: MTLS_ALLOWED_PEERS=disabled was set explicitly; non-health HTTP routes accept unauthenticated requests"
                );
            }
            crate::config::PeerIdentityConfig::Enabled { allowed_peers } => {
                tracing::info!(?allowed_peers, "peer_identity_enabled");
            }
        }

        // In-process cert lifecycle must run before any rustls client or
        // server loads the leaf: ReloadingCertResolver::new is fail-closed
        // on a missing pair. Disabled mode logs loudly and leaves files to
        // the pki-agent sidecar (no compose cutover yet).
        let pki = crate::pki::start("recap-worker")
            .await
            .context("pki enrollment (fail-closed when PKI_ENROLLMENT=enabled)")?;

        // When MTLS_ENFORCE=true, present the recap-worker leaf cert on every
        // outbound request. Fail-closed: missing cert/key/CA fails startup.
        let mtls_paths = crate::clients::mtls::MtlsPaths::from_env()
            .context("resolving mTLS env for outbound clients")?;

        let news_creator_client =
            Arc::new(build_news_creator_client(&config, mtls_paths.as_ref()).await?);

        let subworker_client = Arc::new(build_subworker_client(&config, mtls_paths.as_ref())?);
        let recap_pool = PgPoolOptions::new()
            .max_connections(config.recap_db_max_connections())
            .min_connections(config.recap_db_min_connections())
            .acquire_timeout(config.recap_db_acquire_timeout())
            .idle_timeout(Some(config.recap_db_idle_timeout()))
            .max_lifetime(Some(config.recap_db_max_lifetime()))
            .test_before_acquire(false)
            .connect_lazy(config.recap_db_dsn())
            .context("failed to configure recap_db connection pool")?;
        let recap_dao: Arc<dyn RecapDao> = Arc::new(RecapDaoImpl::new(recap_pool.clone()));

        // Initialize classification job queue (use same pool)
        let queue_store = QueueStore::new(recap_pool.clone());
        let classification_queue = Arc::new(ClassificationJobQueue::new(
            queue_store,
            (*subworker_client).clone(),
            config.classification_queue_concurrency(),
            config.classification_queue_chunk_size(),
            config.classification_queue_max_retries(),
            config.classification_queue_retry_delay_ms(),
        ));

        let metrics = telemetry.metrics_arc();
        let pipeline = Arc::new(
            PipelineOrchestrator::new(
                Arc::clone(&config),
                (*subworker_client).clone(),
                Arc::clone(&news_creator_client),
                Arc::clone(&recap_dao),
                Arc::clone(&classification_queue),
                metrics,
            )
            .await?,
        );
        let morning_pipeline = Arc::new(crate::pipeline::morning::MorningPipeline::new(
            Arc::clone(&config),
            Arc::clone(&recap_dao),
            Arc::clone(&news_creator_client),
            Arc::clone(&subworker_client),
        )?);
        let scheduler = Scheduler::new(
            Arc::clone(&pipeline),
            morning_pipeline,
            Arc::clone(&config),
            Arc::clone(&recap_dao),
            Arc::clone(&subworker_client),
        );

        let notification_relay = build_notification_relay(
            &config,
            mtls_paths.as_ref(),
            recap_pool.clone(),
            telemetry.metrics_arc(),
        )?;

        let cards_runner =
            build_cards_runner(&config, &recap_pool, telemetry.metrics_arc()).await?;
        let cards_run_in_flight = Arc::new(std::sync::Mutex::new(None));
        let themes_runner = build_themes_runner(
            &config,
            mtls_paths.as_ref(),
            &recap_pool,
            Arc::clone(&news_creator_client),
        )?;
        let themes_run_in_flight = Arc::new(std::sync::Mutex::new(None));

        Ok(Self {
            config,
            telemetry,
            scheduler,
            news_creator_client,
            subworker_client,
            recap_dao,
            recap_pool,
            notification_relay,
            pki,
            cards_runner,
            cards_run_in_flight,
            themes_runner,
            themes_run_in_flight,
        })
    }

    /// Start the notification outbox relay, if it is enabled.
    ///
    /// Returns the task handle so the caller can await it during shutdown
    /// rather than letting an in-flight forward be aborted mid-write.
    /// `None` means the relay is off by explicit configuration — which the
    /// startup log already said out loud.
    pub fn spawn_notification_relay(&self, cancel: CancellationToken) -> Option<JoinHandle<()>> {
        let relay = Arc::clone(self.notification_relay.as_ref()?);
        Some(tokio::spawn(async move { relay.run(cancel).await }))
    }

    #[must_use]
    pub fn scheduler(&self) -> &Scheduler {
        &self.scheduler
    }

    #[must_use]
    pub fn config(&self) -> Arc<Config> {
        Arc::clone(&self.config)
    }

    #[must_use]
    pub fn telemetry(&self) -> &Telemetry {
        &self.telemetry
    }

    pub async fn stop_pki(&self) {
        if let Some(handle) = self.pki.as_ref() {
            handle.stop().await;
        }
    }

    #[must_use]
    pub fn pki_handle(&self) -> Option<crate::pki::Handle> {
        self.pki.clone()
    }

    #[must_use]
    pub fn pool(&self) -> &sqlx::PgPool {
        &self.recap_pool
    }

    #[must_use]
    pub fn cards_runner(&self) -> Arc<dyn crate::pipeline::cards::CardsJobRunner> {
        #[expect(
            clippy::expect_used,
            reason = "cards_runner is only called when cards feature is enabled and wired in ComponentRegistry"
        )]
        let runner = self.cards_runner.as_ref().expect(
            "cards_runner is only called when cards feature is enabled and wired in ComponentRegistry",
        );
        Arc::clone(runner)
    }

    #[must_use]
    pub fn cards_run_in_flight(&self) -> Arc<std::sync::Mutex<Option<uuid::Uuid>>> {
        Arc::clone(&self.cards_run_in_flight)
    }

    #[cfg(test)]
    #[must_use]
    pub(crate) fn with_cards_runner(
        mut self,
        runner: Arc<dyn crate::pipeline::cards::CardsJobRunner>,
    ) -> Self {
        self.cards_runner = Some(runner);
        self
    }

    #[must_use]
    pub fn themes_runner(&self) -> Arc<dyn crate::pipeline::themes::ThemesJobRunner> {
        #[expect(
            clippy::expect_used,
            reason = "themes_runner is only called when themes feature is enabled and wired in ComponentRegistry"
        )]
        let runner = self.themes_runner.as_ref().expect(
            "themes_runner is only called when themes feature is enabled and wired in ComponentRegistry",
        );
        Arc::clone(runner)
    }

    #[must_use]
    pub fn themes_run_in_flight(&self) -> Arc<std::sync::Mutex<Option<uuid::Uuid>>> {
        Arc::clone(&self.themes_run_in_flight)
    }

    #[cfg(test)]
    #[must_use]
    pub(crate) fn with_themes_runner(
        mut self,
        runner: Arc<dyn crate::pipeline::themes::ThemesJobRunner>,
    ) -> Self {
        self.themes_runner = Some(runner);
        self
    }

    #[cfg(test)]
    #[must_use]
    pub(crate) fn with_recap_dao(mut self, dao: Arc<dyn RecapDao>) -> Self {
        let morning_pipeline = crate::pipeline::morning::MorningPipeline::new(
            Arc::clone(&self.config),
            Arc::clone(&dao),
            Arc::clone(&self.news_creator_client),
            Arc::clone(&self.subworker_client),
        )
        .expect("morning pipeline must build when rewiring recap_dao in tests");
        self.scheduler = self
            .scheduler
            .with_morning_dao(Arc::new(morning_pipeline), Arc::clone(&dao));
        self.recap_dao = dao;
        self
    }
}

async fn build_cards_runner(
    config: &Config,
    pool: &sqlx::PgPool,
    metrics: Arc<crate::observability::metrics::Metrics>,
) -> Result<Option<Arc<dyn crate::pipeline::cards::CardsJobRunner>>> {
    match config.cards_user_id() {
        Some(user_id) => {
            let default_params = crate::pipeline::cards::CardsParams::default();
            let runner =
                crate::eval::build_production_cards_pipeline(pool, config, &default_params)
                    .await
                    .context("failed to build cards pipeline")?
                    .with_user_id(user_id)
                    .into_runner(metrics);
            Ok(Some(Arc::new(runner)))
        }
        None => Ok(None),
    }
}

async fn build_news_creator_client(
    config: &Config,
    mtls_paths: Option<&crate::clients::mtls::MtlsPaths>,
) -> Result<NewsCreatorClient> {
    let Some(paths) = mtls_paths else {
        return Ok(NewsCreatorClient::new(
            config.news_creator_base_url(),
            config.llm_summary_timeout(),
        )
        .await?);
    };
    let client = crate::clients::mtls::build_mtls_client(
        paths,
        std::time::Duration::from_secs(5),
        config.llm_summary_timeout(),
    )?;
    Ok(NewsCreatorClient::new_with_client(
        config.news_creator_base_url(),
        config.llm_summary_timeout(),
        client,
    )
    .await?)
}

fn build_subworker_client(
    config: &Config,
    mtls_paths: Option<&crate::clients::mtls::MtlsPaths>,
) -> Result<SubworkerClient> {
    let admin_token = config.admin_auth_token().map(str::to_string);
    if admin_token.is_some() {
        tracing::info!("subworker_auth_enabled");
    } else {
        tracing::warn!("subworker_auth_disabled");
    }
    let client = if let Some(paths) = mtls_paths {
        let http = crate::clients::mtls::build_mtls_client_builder(
            paths,
            std::time::Duration::from_secs(5),
            std::time::Duration::from_hours(1),
        )?;
        SubworkerClient::new_with_client(
            config.subworker_base_url(),
            config.min_documents_per_genre(),
            http,
            admin_token,
        )?
    } else {
        SubworkerClient::new(
            config.subworker_base_url(),
            config.min_documents_per_genre(),
            admin_token,
        )?
    };
    Ok(client.with_coarse_classify_timeout(config.subworker_coarse_classify_timeout()))
}

/// Env flag deciding whether the outbox relay runs. Read strictly: an
/// unparseable value fails startup rather than silently resolving to a
/// default, because "the relay is off" and "the operator fat-fingered the
/// flag" must not look the same from the outside.
const RELAY_ENABLED_ENV: &str = "RECAP_NOTIFICATION_RELAY_ENABLED";

fn relay_enabled() -> Result<bool> {
    let Ok(raw) = std::env::var(RELAY_ENABLED_ENV) else {
        return Ok(true);
    };
    match raw.trim().to_ascii_lowercase().as_str() {
        "true" | "1" | "yes" | "on" => Ok(true),
        "false" | "0" | "no" | "off" => Ok(false),
        other => Err(anyhow!(
            "{RELAY_ENABLED_ENV} must be a boolean, got {other:?}"
        )),
    }
}

fn build_datahub_client(
    config: &Config,
    mtls_paths: Option<&crate::clients::mtls::MtlsPaths>,
    purpose: &str,
) -> Result<DataHubClient> {
    let base_url = if mtls_paths.is_some() {
        std::env::var("ALT_BACKEND_MTLS_URL")
            .unwrap_or_else(|_| config.alt_backend_base_url().to_string())
    } else {
        config.alt_backend_base_url().to_string()
    };

    if let Some(paths) = mtls_paths {
        let http = crate::clients::mtls::build_mtls_client(
            paths,
            config.alt_backend_connect_timeout(),
            config.alt_backend_total_timeout(),
        )
        .with_context(|| format!("failed to build alt-data-hub mTLS client for {purpose}"))?;
        DataHubClient::new_with_client(base_url, http)
    } else {
        DataHubClient::new(
            base_url,
            config.alt_backend_connect_timeout(),
            config.alt_backend_total_timeout(),
        )
    }
    .with_context(|| format!("failed to build alt-data-hub client for {purpose}"))
}

fn build_subworker_cards_client(
    config: &Config,
    mtls_paths: Option<&crate::clients::mtls::MtlsPaths>,
) -> Result<crate::clients::subworker::cards::SubworkerCardsClient> {
    let admin_token = config.admin_auth_token().map(str::to_string);
    if let Some(paths) = mtls_paths {
        let mtls_builder = crate::clients::mtls::build_mtls_client_builder(
            paths,
            std::time::Duration::from_secs(5),
            std::time::Duration::from_mins(2),
        )
        .context("failed to build subworker mTLS client")?;
        crate::clients::subworker::cards::SubworkerCardsClient::new_with_client(
            config.subworker_base_url(),
            mtls_builder,
            admin_token,
        )
    } else {
        crate::clients::subworker::cards::SubworkerCardsClient::new(
            config.subworker_base_url(),
            admin_token,
        )
    }
    .context("failed to build subworker cards client")
}

fn build_themes_runner(
    config: &Config,
    mtls_paths: Option<&crate::clients::mtls::MtlsPaths>,
    pool: &sqlx::PgPool,
    news_creator_client: Arc<NewsCreatorClient>,
) -> Result<Option<Arc<dyn crate::pipeline::themes::ThemesJobRunner>>> {
    let crate::config::ThemesJobConfig::Enabled {
        utc_hour,
        utc_minute,
        owner,
    } = config.themes_job()
    else {
        tracing::info!("themes_disabled");
        return Ok(None);
    };

    tracing::info!(
        user_id = %owner.user_id,
        tenant_id = %owner.tenant_id,
        utc_hour,
        utc_minute,
        "themes_enabled"
    );

    let sovereign_url = config
        .knowledge_sovereign_url()
        .ok_or_else(|| anyhow!("themes_enabled requires RECAP_KNOWLEDGE_SOVEREIGN_URL"))?;
    let knowledge_client = Arc::new(
        crate::clients::knowledge_sovereign::KnowledgeSovereignClient::new(
            sovereign_url,
            config.knowledge_sovereign_token().map(str::to_string),
        )
        .context("failed to build knowledge-sovereign client for themes pipeline")?,
    );
    let datahub_client = Arc::new(build_datahub_client(
        config,
        mtls_paths,
        "the themes pipeline",
    )?);
    let subworker_client = Arc::new(build_subworker_cards_client(config, mtls_paths)?);
    let params = crate::pipeline::themes::ThemesParams::default();
    let pipeline = crate::pipeline::themes::ThemesPipeline::from_clients(
        crate::pipeline::themes::pipeline::ThemesPipelineClients {
            knowledge_client,
            datahub_client,
            subworker_client,
            news_creator_client,
            pool: pool.clone(),
        },
        &params,
    );
    Ok(Some(Arc::new(crate::pipeline::themes::ThemesRunner::new(
        pipeline, *owner,
    ))))
}

/// Build the relay, or state plainly that it is disabled.
///
/// The data-hub URL resolution mirrors `pipeline::orchestrator`: under
/// `MTLS_ENFORCE` the east-west URL (`ALT_BACKEND_MTLS_URL`, pointed at
/// alt-data-hub since ADR-000954 Wave 2-A) wins, otherwise the plaintext base
/// URL. Building the client is fail-closed — an enabled relay that cannot
/// construct its client is a startup failure, never a quiet `None`.
fn build_notification_relay(
    config: &Config,
    mtls_paths: Option<&crate::clients::mtls::MtlsPaths>,
    pool: sqlx::PgPool,
    metrics: Arc<crate::observability::metrics::Metrics>,
) -> Result<Option<Arc<NotificationRelay>>> {
    if !relay_enabled()? {
        tracing::info!(
            "notification_outbox_relay_disabled: {RELAY_ENABLED_ENV} is off; completed \
             recaps will enqueue outbox rows that nothing forwards"
        );
        return Ok(None);
    }

    let client = build_datahub_client(config, mtls_paths, "the notification relay")?;

    // Identifies the lease holder in `locked_by`; the pid distinguishes two
    // relays that shared a hostname across a restart.
    let locked_by = format!(
        "{}:{}",
        std::env::var("HOSTNAME").unwrap_or_else(|_| "recap-worker".to_string()),
        std::process::id()
    );

    Ok(Some(Arc::new(NotificationRelay::new(
        pool,
        Arc::new(client),
        metrics,
        locked_by,
        RelayConfig::default(),
    ))))
}

pub fn build_router(registry: ComponentRegistry) -> Router {
    let state = AppState::new(registry);
    api::router(state)
}

pub fn build_routers(registry: ComponentRegistry) -> (Router, Router) {
    let state = AppState::new(registry);
    (api::router(state.clone()), api::health_router(state))
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::config::ENV_MUTEX;

    #[tokio::test]
    #[ignore = "loads ML model, slow"]
    // See the identical justification in `api::generate::tests` — a
    // single-threaded test, not a shared multi-task resource.
    #[allow(clippy::await_holding_lock)]
    async fn component_registry_builds() {
        // Lock stays held across `ComponentRegistry::build` too — it
        // re-reads `MTLS_ENFORCE` directly from the process env via
        // `MtlsPaths::from_env()`, so releasing the lock right after
        // `Config::from_env` would leave a window for a concurrent test's
        // env mutation to leak in.
        let _lock = ENV_MUTEX.lock().expect("env mutex");
        let registry = temp_env::async_with_vars(
            [
                (
                    "RECAP_DB_DSN",
                    Some("postgres://user:pass@localhost:5555/recap_db"),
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
                ("RECAP_FRESHNESS_THREE_DAY_RECAP_HOURS", Some("30")),
                ("RECAP_FRESHNESS_TOPIC_CARDS_HOURS", Some("30")),
                ("RECAP_FRESHNESS_MORNING_LETTER_HOURS", Some("3")),
                ("RECAP_PRE_REFRESH_GRAPH_ENABLED", Some("false")),
                (
                    "HUGGING_FACE_TOKEN_PATH",
                    Some("/tmp/test-token-which-does-not-exist"),
                ),
            ],
            async {
                let config = Config::from_env().expect("config loads");
                ComponentRegistry::build(config)
                    .await
                    .expect("registry builds")
            },
        )
        .await;
        let state = AppState::new(registry);

        state.telemetry().record_ready_probe();
        let _ = state.news_creator_client();
        let _ = state.subworker_client();

        let job = crate::scheduler::JobContext::new(uuid::Uuid::new_v4(), vec![]);
        let result = state.scheduler().run_job(job).await;
        assert!(result.is_err(), "default pipeline should be unimplemented");
    }
}
