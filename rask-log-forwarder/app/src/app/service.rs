use super::Config;
use super::pipeline::{ProcessingLoopParams, run_processing_loop};
use super::protocol::SenderConfig;
use super::shutdown::{ShutdownHandle, SignalHandler};
use crate::{
    collector::{CollectorConfig, LogCollector},
    domain::{RedactionPatterns, compile_patterns},
    parser::UniversalParser,
    reliability::{HealthReport, ReliabilityManager, ResumePoint},
    sender::{ClientConfig, LogSender},
};
use std::sync::Arc;
use std::time::{Duration, Instant};
use thiserror::Error;
use tokio::sync::{RwLock, mpsc};
use tokio_util::sync::CancellationToken;
use tracing::info;

/// How often the disk-fallback replay task attempts to resend batches that
/// were persisted to disk after transmission + retries failed.
const DISK_REPLAY_INTERVAL: Duration = Duration::from_secs(60);

/// How often the disk-fallback cleanup task purges batches past their
/// retention period. Batches that permanently fail to replay (e.g. the
/// aggregator rejects them with a persistent 4xx) would otherwise stay on
/// disk forever and eventually trip the `max_disk_usage` cap.
const DISK_CLEANUP_INTERVAL: Duration = Duration::from_secs(3600);

#[derive(Error, Debug)]
pub enum ServiceError {
    #[error("Configuration error: {0}")]
    ConfigError(#[from] crate::app::ConfigError),
    #[error("Collector error: {0}")]
    CollectorError(#[from] crate::collector::CollectorError),
    #[error("Buffer error: {0}")]
    BufferError(#[from] crate::buffer::BufferError),
    #[error("Sender error: {0}")]
    SenderError(#[from] crate::sender::ClientError),
    #[error("Redaction pattern compilation failed: {0}")]
    RedactionError(#[from] regex::Error),
    #[error("Service not initialized")]
    NotInitialized,
    #[error("Service already running")]
    AlreadyRunning,
    #[error("Shutdown timeout")]
    ShutdownTimeout,
    #[error("Service component not initialized: {component}")]
    ComponentNotInitialized { component: String },
}

pub struct ServiceManager {
    config: Config,
    target_service: String,
    start_time: Instant,

    // Components
    collector: Option<LogCollector>,
    parser: Arc<UniversalParser>,
    redaction_patterns: Arc<RedactionPatterns>,
    sender: Option<LogSender>,
    reliability_manager: Option<ReliabilityManager>,

    // Sender configuration (for protocol-aware sending)
    sender_config: SenderConfig,

    // Runtime state
    running: Arc<RwLock<bool>>,
    shutdown_tx: Option<mpsc::UnboundedSender<()>>,
}

impl ServiceManager {
    /// Creates a new [`ServiceManager`], post-processing and validating `config`,
    /// auto-detecting the target service, and compiling redaction patterns.
    ///
    /// # Errors
    ///
    /// Returns [`ServiceError::ConfigError`] if configuration processing,
    /// validation, or service auto-detection fails, or
    /// [`ServiceError::RedactionError`] if compiling redaction regexes fails.
    pub fn new(mut config: Config) -> Result<Self, ServiceError> {
        // Enforce configuration post-processing and validation before any component initialization
        config.post_process()?;
        config.validate()?;

        // Auto-detect target service if not provided
        config.auto_detect_service()?;
        let target_service = config.get_target_service()?;

        info!(
            "Initializing rask-log-forwarder for service: {}",
            target_service
        );

        // Initialize parser (stateless, can be shared)
        let parser = Arc::new(UniversalParser::new());
        let redaction_patterns = Arc::new(compile_patterns()?);

        // Create sender configuration for protocol-aware sending
        let sender_config = SenderConfig {
            #[cfg(feature = "otlp")]
            protocol: config.protocol,
            #[cfg(feature = "otlp")]
            otlp_endpoint: config.otlp_endpoint.clone(),
        };

        #[cfg(feature = "otlp")]
        info!(
            "Protocol: {:?}, Endpoint: {}, OTLP Endpoint: {}",
            sender_config.protocol, config.endpoint, sender_config.otlp_endpoint
        );

        // Loudly surface protocols whose batch flush path has no
        // ReliabilityManager retry/disk-fallback coverage (currently: OTLP -
        // see pipeline::flush_batch), instead of letting the gap fail
        // silently in production.
        #[cfg(feature = "otlp")]
        if let Some(warning) = super::config::reliability_gap_warning(sender_config.protocol) {
            tracing::warn!("{warning}");
        }

        Ok(Self {
            config,
            target_service,
            start_time: Instant::now(),
            collector: None,
            parser,
            redaction_patterns,
            sender: None,
            reliability_manager: None,
            sender_config,
            running: Arc::new(RwLock::new(false)),
            shutdown_tx: None,
        })
    }

    /// Initializes runtime components, spawns the processing loop and
    /// disk-fallback background tasks, and returns a [`ShutdownHandle`].
    ///
    /// # Errors
    ///
    /// Returns [`ServiceError::AlreadyRunning`] if already started, or an error
    /// if initializing components or signal handlers fails.
    pub async fn start(&mut self) -> Result<ShutdownHandle, ServiceError> {
        if *self.running.read().await {
            return Err(ServiceError::AlreadyRunning);
        }

        info!("Starting rask-log-forwarder components...");

        // Initialize components
        self.initialize_components().await?;

        // Setup shutdown channel
        let (shutdown_tx, shutdown_rx) = mpsc::unbounded_channel();
        self.shutdown_tx = Some(shutdown_tx.clone());

        // Mark as running
        *self.running.write().await = true;

        // Setup signal handlers
        let signal_handler = self.setup_signal_handlers()?;

        // Start main processing loop
        let running = self.running.clone();
        let collector = Arc::new(tokio::sync::Mutex::new(self.collector.take().ok_or_else(
            || ServiceError::ComponentNotInitialized {
                component: "collector".to_string(),
            },
        )?));
        let parser = self.parser.clone();
        let reliability_manager = Arc::new(self.reliability_manager.take().ok_or_else(|| {
            ServiceError::ComponentNotInitialized {
                component: "reliability_manager".to_string(),
            }
        })?);
        let sender =
            Arc::new(
                self.sender
                    .take()
                    .ok_or_else(|| ServiceError::ComponentNotInitialized {
                        component: "sender".to_string(),
                    })?,
            );

        // Shared shutdown signal for background tasks that live alongside
        // the main loop but aren't driven by its own `select!` (currently:
        // the disk-fallback replay task). `run_processing_loop` cancels this
        // token when it starts shutting down.
        let cancel_token = CancellationToken::new();

        // Periodically resend batches persisted to disk fallback - otherwise
        // disk fallback is a write-only sink that never gets read back out.
        let replay_task = reliability_manager
            .clone()
            .start_disk_replay_task(DISK_REPLAY_INTERVAL, cancel_token.clone());

        // Periodically purge disk-fallback batches past retention - without
        // this, batches that permanently fail to replay never leave disk and
        // eventually exhaust the configured disk-usage cap.
        let cleanup_task = reliability_manager
            .clone()
            .start_disk_cleanup_task(DISK_CLEANUP_INTERVAL, cancel_token.clone());

        let params = ProcessingLoopParams {
            collector,
            parser,
            redaction_patterns: self.redaction_patterns.clone(),
            reliability_manager,
            sender,
            running,
            shutdown_rx,
            target_service: self.target_service.clone(),
            sender_config: self.sender_config.clone(),
            batch_size: self.config.batch_size,
            flush_interval: self.config.flush_interval,
            channel_capacity: self.config.buffer_capacity,
            cancel_token,
            resume_point: ResumePoint::new(self.config.resume_point_path.clone()),
        };

        let processing_loop = tokio::spawn(async move {
            run_processing_loop(params).await;
        });

        info!(
            "rask-log-forwarder started successfully for service: {}",
            self.target_service
        );

        Ok(
            ShutdownHandle::new(shutdown_tx, signal_handler, processing_loop)
                .with_background_tasks(vec![replay_task, cleanup_task]),
        )
    }

    async fn initialize_components(&mut self) -> Result<(), ServiceError> {
        // Initialize collector
        let collector_config = CollectorConfig {
            auto_discover: true,
            target_service: Some(self.target_service.clone()),
            follow_rotations: true,
            buffer_size: 8192,
        };

        self.collector = Some(LogCollector::new(collector_config)?);

        // Initialize sender
        let client_config = ClientConfig {
            endpoint: self.config.endpoint.clone(),
            timeout: self.config.connection_timeout,
            connection_timeout: Duration::from_secs(10),
            max_connections: self.config.max_connections,
            keep_alive_timeout: Duration::from_secs(60),
            user_agent: format!("rask-log-forwarder/{}", env!("CARGO_PKG_VERSION")),
            enable_compression: self.config.enable_compression,
            retry_attempts: self.config.retry_config.max_attempts,
            ingest_token: self.config.ingest_token.clone(),
        };
        self.sender = Some(LogSender::new(client_config)?);

        // Initialize reliability manager
        let retry_config = crate::reliability::RetryConfig {
            max_attempts: self.config.retry_config.max_attempts,
            base_delay: self.config.retry_config.base_delay,
            max_delay: self.config.retry_config.max_delay,
            strategy: crate::reliability::RetryStrategy::ExponentialBackoff,
            jitter: self.config.retry_config.jitter,
        };

        let disk_config = crate::reliability::DiskConfig {
            storage_path: self.config.disk_fallback_config.storage_path.clone(),
            max_disk_usage: self.config.disk_fallback_config.max_disk_usage_mb * 1024 * 1024,
            retention_period: Duration::from_secs(
                self.config.disk_fallback_config.retention_hours * 3600,
            ),
            compression: self.config.disk_fallback_config.compression,
            enabled: self.config.disk_fallback_config.enabled,
        };

        let metrics_config = crate::reliability::MetricsConfig {
            enabled: self.config.metrics_config.enabled,
            export_port: self.config.metrics_config.port,
            export_path: self.config.metrics_config.path.clone(),
            collection_interval: Duration::from_secs(15),
        };

        let health_config = crate::reliability::HealthConfig::default();

        self.reliability_manager = Some(
            ReliabilityManager::new(
                retry_config,
                disk_config,
                metrics_config,
                health_config,
                (*self
                    .sender
                    .as_ref()
                    .ok_or_else(|| ServiceError::ComponentNotInitialized {
                        component: "sender".to_string(),
                    })?)
                .clone(),
            )
            .await
            .map_err(|e| {
                ServiceError::SenderError(crate::sender::ClientError::InvalidConfiguration(
                    e.to_string(),
                ))
            })?,
        );

        Ok(())
    }

    /// Creates a [`SignalHandler`] bound to this manager's shutdown channel.
    ///
    /// # Errors
    ///
    /// Returns [`ServiceError::NotInitialized`] if `start` has not initialized
    /// the shutdown channel.
    pub fn setup_signal_handlers(&self) -> Result<SignalHandler, ServiceError> {
        let shutdown_tx = self
            .shutdown_tx
            .as_ref()
            .ok_or(ServiceError::NotInitialized)?
            .clone();

        Ok(SignalHandler::new(shutdown_tx))
    }

    #[must_use]
    pub fn is_initialized(&self) -> bool {
        self.collector.is_some() && self.sender.is_some() && self.reliability_manager.is_some()
    }

    pub async fn is_running(&self) -> bool {
        *self.running.read().await
    }

    #[must_use]
    pub fn get_target_service(&self) -> &str {
        &self.target_service
    }

    pub async fn get_health_report(&self) -> HealthReport {
        if let Some(reliability_manager) = &self.reliability_manager {
            reliability_manager.get_health_report().await
        } else {
            HealthReport {
                overall_status: crate::reliability::HealthStatus::Unhealthy,
                components: std::collections::HashMap::new(),
                timestamp: chrono::Utc::now().to_rfc3339(),
                uptime: self.start_time.elapsed(),
            }
        }
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::app::Config;

    fn create_test_config() -> (Config, tempfile::NamedTempFile) {
        use std::io::Write;
        let mut file = tempfile::NamedTempFile::new().unwrap();
        writeln!(file, "valid-token-123").unwrap();
        let config = Config {
            target_service: Some("test-service".to_string()),
            ingest_token_file: Some(file.path().to_path_buf()),
            ..Default::default()
        };
        (config, file)
    }

    #[tokio::test]
    async fn test_component_initialization_error_handling() {
        let (config, _token_file) = create_test_config();
        let service = ServiceManager::new(config).unwrap();

        assert!(!service.is_initialized());

        let error = ServiceError::ComponentNotInitialized {
            component: "test_component".to_string(),
        };

        assert_eq!(
            error.to_string(),
            "Service component not initialized: test_component"
        );
    }

    #[tokio::test]
    async fn test_service_error_types() {
        let error = ServiceError::ComponentNotInitialized {
            component: "test_component".to_string(),
        };

        assert_eq!(
            error.to_string(),
            "Service component not initialized: test_component"
        );
    }

    #[tokio::test]
    async fn test_service_initialization_state() {
        let (config, _token_file) = create_test_config();
        let service = ServiceManager::new(config).unwrap();

        assert!(!service.is_initialized());
        assert!(!service.is_running().await);
        assert_eq!(service.get_target_service(), "test-service");

        let health_report = service.get_health_report().await;
        assert_eq!(
            health_report.overall_status,
            crate::reliability::HealthStatus::Unhealthy
        );
    }
}
