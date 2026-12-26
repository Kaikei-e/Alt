use super::protocol::SenderConfig;
use super::shutdown::SEND_DEADLINE;
use crate::{
    buffer::{Batch, BatchType},
    collector::{LogCollector, LogEntry},
    domain::{EnrichedLogEntry, RedactionPatterns},
    parser::UniversalParser,
    reliability::{ReliabilityManager, ResumePoint, StopSignal},
    sender::LogSender,
};
use chrono::{DateTime, Utc};
use std::sync::Arc;
use std::time::Duration;
use tokio::sync::{RwLock, mpsc};
use tokio_util::sync::CancellationToken;
use tracing::{error, info, warn};

/// Handle to a lazily-built, reused OTLP transmitter. Building one parses the
/// endpoint URL and constructs a serializer, so this is built once per
/// pipeline run (see `run_processing_loop`) rather than on every batch flush.
#[cfg(feature = "otlp")]
type OtlpTransmitterHandle = Option<Arc<crate::sender::OtlpBatchTransmitter>>;
#[cfg(not(feature = "otlp"))]
struct OtlpTransmitterHandle;

/// Bundled parameters for the main processing loop.
pub struct ProcessingLoopParams {
    pub collector: Arc<tokio::sync::Mutex<LogCollector>>,
    pub parser: Arc<UniversalParser>,
    pub redaction_patterns: Arc<RedactionPatterns>,
    pub reliability_manager: Arc<ReliabilityManager>,
    pub sender: Arc<LogSender>,
    pub running: Arc<RwLock<bool>>,
    pub shutdown_rx: mpsc::UnboundedReceiver<()>,
    pub target_service: String,
    pub sender_config: SenderConfig,
    pub batch_size: usize,
    pub flush_interval: Duration,
    /// Upper bound on the number of raw log entries buffered between the
    /// Docker collector and the batching/send loop. Keeps memory bounded when
    /// the aggregator is slow or unreachable, instead of growing forever.
    pub channel_capacity: usize,
    /// Shared shutdown signal: cancelled once the loop starts shutting down,
    /// so sibling background tasks spawned by the composition root (e.g. the
    /// disk-fallback replay task) stop at the same time as the collector.
    pub cancel_token: CancellationToken,
    pub resume_point: ResumePoint,
}

const MAX_FALLBACK_MESSAGE_BYTES: usize = 64 * 1024;

#[cfg(feature = "otlp")]
fn build_otlp_transmitter(
    sender: &LogSender,
    sender_config: &SenderConfig,
) -> OtlpTransmitterHandle {
    use super::config::Protocol;
    if matches!(sender_config.protocol, Protocol::Otlp) {
        match crate::sender::OtlpBatchTransmitter::new(
            sender.transmitter_client().clone(),
            &sender_config.otlp_endpoint,
        ) {
            Ok(t) => Some(Arc::new(t)),
            Err(e) => {
                error!("Failed to create OTLP transmitter: {e}");
                None
            }
        }
    } else {
        None
    }
}

#[cfg(not(feature = "otlp"))]
fn build_otlp_transmitter(
    _sender: &LogSender,
    _sender_config: &SenderConfig,
) -> OtlpTransmitterHandle {
    OtlpTransmitterHandle
}

fn log_collector_exit(
    target_service: &str,
    result: Result<Result<(), crate::collector::CollectorError>, tokio::task::JoinError>,
) {
    match result {
        Ok(Ok(())) => {
            error!(
                "Log collector for service '{}' stopped unexpectedly; stopping processing loop",
                target_service
            );
        }
        Ok(Err(e)) => {
            error!(
                "Log collection failed for service '{}': {}; stopping processing loop",
                target_service, e
            );
        }
        Err(join_err) => {
            error!(
                "Log collector task panicked for service '{}': {}; stopping processing loop",
                target_service, join_err
            );
        }
    }
}

/// Run the main processing pipeline: collect → parse → batch → send.
pub async fn run_processing_loop(params: ProcessingLoopParams) {
    let ProcessingLoopParams {
        collector,
        parser,
        redaction_patterns,
        reliability_manager,
        sender,
        running,
        mut shutdown_rx,
        target_service,
        sender_config,
        batch_size,
        flush_interval,
        channel_capacity,
        cancel_token,
        resume_point,
    } = params;

    info!(
        "Starting main processing loop for service '{}' (batch_size={}, flush_interval={:?}, channel_capacity={})",
        target_service, batch_size, flush_interval, channel_capacity
    );

    let started = Utc::now();
    let resume_from = resume_point.take(started).await.unwrap_or_else(|e| {
        warn!("Cannot read where the last run stopped, reading from now on: {e}");
        None
    });
    if let Some(time) = resume_from {
        info!("Reading the lines written after {time}, where the last run stopped");
        collector.lock().await.resume_after(time);
    }

    // Bounded log collection channel. Backpressure policy: once full, the
    // collector awaits (blocks) on send rather than growing memory without
    // bound or silently dropping entries; it still stays responsive to
    // cancellation while backpressured (see collector::start_docker_api_streaming).
    let (log_tx, mut log_rx) = tokio::sync::mpsc::channel(channel_capacity.max(1));

    // Start log collection in background with cancellation support
    let collector_clone = collector.clone();
    let collector_cancel_token = cancel_token.clone();
    let collector_handle = tokio::spawn(async move {
        let mut collector_guard = collector_clone.lock().await;
        collector_guard
            .start_collection(log_tx, collector_cancel_token)
            .await
    });

    let otlp_transmitter = build_otlp_transmitter(&sender, &sender_config);
    let forwarder = Forwarder {
        parser,
        redaction_patterns,
        reliability_manager,
        sender_config,
        otlp_transmitter,
        batch_size,
        flush_interval,
    };

    let stop = StopSignal {
        requested: cancel_token,
        expired: CancellationToken::new(),
    };
    let stopping = stop.clone();
    tokio::spawn(async move {
        shutdown_rx.recv().await;
        info!("Received shutdown signal, stopping processing loop");
        stopping.requested.cancel();
        tokio::time::sleep(SEND_DEADLINE).await;
        stopping.expired.cancel();
    });

    let mut pending = Pending::after(resume_from.unwrap_or(started));
    let collector_gone = forwarder.run(&mut log_rx, &mut pending, &stop).await;
    if collector_gone {
        log_collector_exit(&target_service, collector_handle.await);
    }

    let delivered_through = pending.delivered_through;
    match resume_point.save(delivered_through).await {
        Ok(()) => info!("The next start reads the lines written after {delivered_through}"),
        Err(e) => warn!("Cannot save {delivered_through} for the next start: {e}"),
    }

    *running.write().await = false;
    info!("Main processing loop stopped");
}

/// Lines waiting for the next send, and how far the container's log was read and delivered.
struct Pending {
    entries: Vec<EnrichedLogEntry>,
    read_through: DateTime<Utc>,
    delivered_through: DateTime<Utc>,
}

impl Pending {
    fn after(time: DateTime<Utc>) -> Self {
        Self {
            entries: Vec::new(),
            read_through: time,
            delivered_through: time,
        }
    }
}

/// Batches collected lines and hands each batch to the reliability manager.
struct Forwarder {
    parser: Arc<UniversalParser>,
    redaction_patterns: Arc<RedactionPatterns>,
    reliability_manager: Arc<ReliabilityManager>,
    sender_config: SenderConfig,
    otlp_transmitter: OtlpTransmitterHandle,
    batch_size: usize,
    flush_interval: Duration,
}

impl Forwarder {
    /// Runs until shutdown, or until the collector is gone; returns `true` for the latter.
    async fn run(
        &self,
        log_rx: &mut mpsc::Receiver<LogEntry>,
        pending: &mut Pending,
        stop: &StopSignal,
    ) -> bool {
        // Created outside the loop, so that a steady stream of lines cannot starve the flush.
        let mut flush_ticker = tokio::time::interval(self.flush_interval);
        flush_ticker.set_missed_tick_behavior(tokio::time::MissedTickBehavior::Delay);

        let mut delivered = true;
        loop {
            tokio::select! {
                biased;

                () = stop.requested.cancelled() => break,

                _ = flush_ticker.tick() => {
                    // A send outlasts the interval, so this tick can fire before the queue was read.
                    self.fill(pending, log_rx);
                    // With nothing to send, the answer to the last batch still stands.
                    if !pending.entries.is_empty() {
                        delivered = self.flush(pending, stop).await;
                    }
                }

                maybe_entry = log_rx.recv() => {
                    let Some(log_entry) = maybe_entry else { break };
                    self.add(pending, &log_entry);
                    if pending.entries.len() >= self.batch_size {
                        delivered = self.flush(pending, stop).await;
                    }
                }
            }
        }

        let collector_gone = !stop.requested.is_cancelled();
        stop.requested.cancel();
        log_rx.close();
        // Sending on after a failure would move `delivered_through` past the lines that failed.
        while delivered && !stop.expired.is_cancelled() {
            self.fill(pending, log_rx);
            if pending.entries.is_empty() {
                break;
            }
            delivered = self.flush(pending, stop).await;
        }
        let left = pending.entries.len() + log_rx.len();
        if left > 0 {
            warn!("Stopped with {left} collected lines not sent");
        }
        collector_gone
    }

    fn add(&self, pending: &mut Pending, log_entry: &LogEntry) {
        let entry = enrich_log_entry(&self.parser, log_entry, &self.redaction_patterns);
        pending.entries.push(entry);
        if let Some(time) = log_entry.timestamp {
            pending.read_through = time;
        }
    }

    fn fill(&self, pending: &mut Pending, log_rx: &mut mpsc::Receiver<LogEntry>) {
        while pending.entries.len() < self.batch_size
            && let Ok(log_entry) = log_rx.try_recv()
        {
            self.add(pending, &log_entry);
        }
    }

    async fn flush(&self, pending: &mut Pending, stop: &StopSignal) -> bool {
        let delivered = flush_batch(
            &mut pending.entries,
            &self.reliability_manager,
            &self.sender_config,
            &self.otlp_transmitter,
            stop,
        )
        .await;
        if delivered {
            pending.delivered_through = pending.read_through;
        }
        delivered
    }
}

/// Parse a raw collected log entry into an `EnrichedLogEntry`, falling back to
/// a plain-text entry if parsing fails. Shared by the main select loop and the
/// shutdown drain path so both apply identical enrichment.
///
/// The container metadata and the stream both ride along on the collected
/// entry: discovery resolved the `rask.group` label and Docker demultiplexed
/// the stream, and neither can be reconstructed from the payload here.
fn enrich_log_entry(
    parser: &UniversalParser,
    log_entry: &crate::collector::LogEntry,
    redaction_patterns: &RedactionPatterns,
) -> EnrichedLogEntry {
    let mut entry = enrich_unredacted(parser, log_entry);
    entry.redact_sensitive(redaction_patterns);
    entry
}

fn enrich_unredacted(
    parser: &UniversalParser,
    log_entry: &crate::collector::LogEntry,
) -> EnrichedLogEntry {
    let container = &log_entry.container;
    match parser.parse_log_entry(log_entry) {
        Ok(enriched_entry) => enriched_entry,
        Err(e) => {
            error!("Failed to parse log entry: {}", e);
            // Fallback: create a plain text EnrichedLogEntry with bounded length and no NUL bytes
            let raw_slice = if log_entry.raw_bytes.len() > MAX_FALLBACK_MESSAGE_BYTES {
                &log_entry.raw_bytes[..MAX_FALLBACK_MESSAGE_BYTES]
            } else {
                log_entry.raw_bytes.as_ref()
            };
            let sanitized_message = String::from_utf8_lossy(raw_slice).replace('\0', "");
            let mut fields = std::collections::HashMap::new();
            let timestamp = if let Some(ts) = log_entry.timestamp {
                ts.to_rfc3339_opts(chrono::SecondsFormat::AutoSi, true)
            } else {
                fields.insert(
                    "timestamp_fallback".to_string(),
                    "processing_time".to_string(),
                );
                chrono::Utc::now().to_rfc3339()
            };
            EnrichedLogEntry {
                service_type: container.service_name.clone(),
                log_type: "plain".to_string(),
                message: sanitized_message,
                level: Some(crate::domain::LogLevel::Info),
                timestamp,
                stream: log_entry.stream.as_str().to_string(),
                method: None,
                path: None,
                status_code: None,
                response_size: None,
                ip_address: None,
                user_agent: None,
                container_id: container.id.clone(),
                service_name: container.service_name.clone(),
                service_group: container.group.clone(),
                trace_id: None,
                span_id: None,
                fields,
            }
        }
    }
}

/// Flush the accumulated batch through the `ReliabilityManager` (retry +
/// disk-fallback), instead of a bare single-attempt send. Only truly
/// unrecoverable failures (transmission AND disk fallback both failed) return `false`.
#[cfg_attr(
    not(feature = "otlp"),
    expect(
        unused_variables,
        reason = "sender_config and otlp_transmitter are only read when the otlp feature is enabled"
    )
)]
async fn flush_batch(
    log_batch: &mut Vec<EnrichedLogEntry>,
    reliability_manager: &Arc<ReliabilityManager>,
    sender_config: &SenderConfig,
    otlp_transmitter: &OtlpTransmitterHandle,
    stop: &StopSignal,
) -> bool {
    if log_batch.is_empty() {
        return true;
    }

    let entries = std::mem::take(log_batch);
    let entry_count = entries.len();

    info!("Flushing batch of {} log entries", entry_count);

    // Choose protocol based on configuration
    #[cfg(feature = "otlp")]
    {
        use super::config::Protocol;
        if matches!(sender_config.protocol, Protocol::Otlp) {
            return tokio::select! {
                delivered = flush_otlp_batch(entries, otlp_transmitter) => delivered,
                () = stop.expired.cancelled() => {
                    error!("Stopped before an answer for {entry_count} OTLP logs");
                    false
                }
            };
        }
    }

    // Default: NDJSON protocol, routed through the reliability manager so
    // transient failures are retried and, failing that, durably persisted to
    // disk instead of being dropped on the floor.
    let batch = Batch::new(entries, BatchType::SizeBased);
    match reliability_manager
        .send_batch_with_reliability(batch, stop)
        .await
    {
        Ok(()) => {
            info!(
                "Successfully delivered batch of {} logs (direct send or disk fallback)",
                entry_count
            );
            true
        }
        Err(e) => {
            error!("Batch of {entry_count} logs neither delivered nor stored: {e}");
            false
        }
    }
}

/// Send batch using OTLP protobuf format via the transmitter built once at
/// the start of `run_processing_loop` (see `otlp_transmitter`).
#[cfg(feature = "otlp")]
async fn flush_otlp_batch(
    entries: Vec<EnrichedLogEntry>,
    otlp_transmitter: &OtlpTransmitterHandle,
) -> bool {
    let batch = Batch::new(entries, BatchType::SizeBased);
    let entry_count = batch.size();

    let Some(otlp_transmitter) = otlp_transmitter else {
        error!(
            "OTLP transmitter unavailable (failed to initialize at startup); dropping batch of {entry_count} logs"
        );
        return false;
    };

    match otlp_transmitter.send_batch(batch).await {
        Ok(result) => {
            if result.success {
                info!(
                    "Successfully sent OTLP batch of {} logs in {:?}",
                    entry_count, result.latency
                );
            } else {
                error!(
                    "Failed to send OTLP logs, HTTP status: {}",
                    result.status_code
                );
            }
            result.success
        }
        Err(e) => {
            error!("Failed to send OTLP logs: {e}");
            false
        }
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::domain::{LogLevel, compile_patterns};
    use crate::reliability::{DiskConfig, HealthConfig, MetricsConfig, RetryConfig, RetryStrategy};
    use crate::sender::ClientConfig;
    use wiremock::matchers::method;
    use wiremock::{Mock, MockServer, ResponseTemplate};

    #[cfg(feature = "otlp")]
    fn default_otlp_handle() -> OtlpTransmitterHandle {
        None
    }

    #[cfg(not(feature = "otlp"))]
    fn default_otlp_handle() -> OtlpTransmitterHandle {
        OtlpTransmitterHandle
    }

    fn test_sender_config() -> SenderConfig {
        SenderConfig {
            #[cfg(feature = "otlp")]
            protocol: crate::app::config::Protocol::default(),
            #[cfg(feature = "otlp")]
            otlp_endpoint: String::new(),
        }
    }

    /// What `ServiceDiscovery::find_container_by_service` hands back for a
    /// container labelled `rask.group=alt-backend`.
    fn discovered_container() -> Arc<crate::collector::ContainerInfo> {
        Arc::new(crate::collector::ContainerInfo {
            id: "abc123def456".to_string(),
            service_name: "alt-backend".to_string(),
            labels: std::collections::HashMap::from([(
                "rask.group".to_string(),
                "alt-backend".to_string(),
            )]),
            group: Some("alt-backend".to_string()),
        })
    }

    fn test_entry(message: &str) -> EnrichedLogEntry {
        EnrichedLogEntry {
            service_type: "test".to_string(),
            log_type: "plain".to_string(),
            message: message.to_string(),
            level: Some(LogLevel::Info),
            timestamp: "2024-01-01T00:00:00Z".to_string(),
            stream: "stdout".to_string(),
            method: None,
            path: None,
            status_code: None,
            response_size: None,
            ip_address: None,
            user_agent: None,
            container_id: "container-1".to_string(),
            service_name: "test-service".to_string(),
            service_group: None,
            trace_id: None,
            span_id: None,
            fields: std::collections::HashMap::new(),
        }
    }

    async fn build_reliability_manager(
        endpoint: String,
        storage_path: std::path::PathBuf,
    ) -> ReliabilityManager {
        let client_config = ClientConfig {
            endpoint,
            timeout: Duration::from_millis(500),
            connection_timeout: Duration::from_millis(500),
            ingest_token: "test-token-valid".to_string(),
            ..Default::default()
        };
        let log_sender = LogSender::new(client_config).unwrap();

        let retry_config = RetryConfig {
            max_attempts: 1,
            base_delay: Duration::from_millis(1),
            max_delay: Duration::from_millis(5),
            strategy: RetryStrategy::FixedDelay,
            jitter: false,
        };
        let disk_config = DiskConfig {
            storage_path,
            ..Default::default()
        };

        ReliabilityManager::new(
            retry_config,
            disk_config,
            MetricsConfig::default(),
            HealthConfig::default(),
            log_sender,
        )
        .await
        .unwrap()
    }

    #[tokio::test]
    async fn flush_batch_persists_to_disk_instead_of_dropping_on_failure() {
        // The aggregator is unreachable (every request fails), so a naive
        // single-attempt send would just log-and-drop the batch. This test
        // pins down that flush_batch instead routes through the reliability
        // manager, which retries and then durably persists to disk.
        let mock_server = MockServer::start().await;
        Mock::given(method("POST"))
            .respond_with(ResponseTemplate::new(500))
            .mount(&mock_server)
            .await;

        let storage_dir = tempfile::tempdir().unwrap();
        let reliability_manager = Arc::new(
            build_reliability_manager(mock_server.uri(), storage_dir.path().to_path_buf()).await,
        );

        let mut log_batch = vec![test_entry("unreachable aggregator")];

        flush_batch(
            &mut log_batch,
            &reliability_manager,
            &test_sender_config(),
            &default_otlp_handle(),
            &StopSignal::default(),
        )
        .await;

        assert!(
            log_batch.is_empty(),
            "flush_batch should always drain the batch it was given"
        );

        let snapshot = reliability_manager.get_metrics_snapshot().await;
        assert_eq!(
            snapshot.disk_fallback_count, 1,
            "flush_batch must fall back to disk (via ReliabilityManager) rather than silently \
             dropping the batch when the aggregator is unreachable"
        );

        let stored = storage_dir.path().read_dir().unwrap().count();
        assert_eq!(
            stored, 1,
            "the failed batch should actually be persisted to disk, not just counted"
        );
    }

    /// Discovery resolves `rask.group` off the container's labels. An entry
    /// that reaches the aggregator without it is stored with `service_group` set
    /// to the literal `"unknown"` (`adapter/clickhouse/row.rs`), so every query or
    /// Grafana panel that groups by `service_group` collapses each such service
    /// into one shared bucket.
    ///
    /// Not a partitioning concern: `001_create_logs_table.sql` does partition by
    /// (`service_group`, `service_name`), but `entrypoint-wrapper.sh` rebuilds the
    /// table as `PARTITION BY toDate(timestamp)` on first boot, leaving
    /// `service_group` an ordinary `LowCardinality` column.
    #[tokio::test]
    async fn enriched_entries_keep_the_discovered_rask_group() {
        let parser = UniversalParser::new();

        let collected = crate::collector::LogEntry {
            container: discovered_container(),
            stream: crate::collector::LogStream::Stdout,
            timestamp: None,
            raw_bytes: bytes::Bytes::from_static(b"backend is up\n"),
        };

        let enriched = enrich_log_entry(
            &parser,
            &collected,
            &compile_patterns().expect("redaction patterns must compile"),
        );

        assert_eq!(
            enriched.service_group,
            Some("alt-backend".to_string()),
            "the rask.group discovery already resolved must survive to the aggregator, \
             otherwise every row lands in the 'unknown' partition"
        );
    }

    /// Docker demultiplexes stdout/stderr for us and bollard exposes it as the
    /// `LogOutput` variant. `into_bytes()` throws that away, and nothing
    /// downstream can recover it - `WHERE stream='stderr'` then returns zero
    /// rows for every service, panic backtraces included.
    #[tokio::test]
    async fn stderr_lines_are_recorded_as_stderr() {
        let parser = UniversalParser::new();

        let frame = bollard::container::LogOutput::StdErr {
            message: bytes::Bytes::from_static(b"thread 'main' panicked at src/main.rs:10:5\n"),
        };

        let collected = crate::collector::LogEntry {
            container: discovered_container(),
            stream: crate::collector::LogStream::from_log_output(&frame),
            timestamp: None,
            raw_bytes: frame.into_bytes(),
        };

        let enriched = enrich_log_entry(
            &parser,
            &collected,
            &compile_patterns().expect("redaction patterns must compile"),
        );

        assert_eq!(
            enriched.stream, "stderr",
            "a line Docker demultiplexed onto stderr must be recorded as stderr"
        );
    }

    #[tokio::test]
    async fn flush_batch_reports_success_on_healthy_aggregator() {
        let mock_server = MockServer::start().await;
        Mock::given(method("POST"))
            .respond_with(ResponseTemplate::new(200))
            .mount(&mock_server)
            .await;

        let storage_dir = tempfile::tempdir().unwrap();
        let reliability_manager = Arc::new(
            build_reliability_manager(mock_server.uri(), storage_dir.path().to_path_buf()).await,
        );

        let mut log_batch = vec![test_entry("all good")];

        flush_batch(
            &mut log_batch,
            &reliability_manager,
            &test_sender_config(),
            &default_otlp_handle(),
            &StopSignal::default(),
        )
        .await;

        let snapshot = reliability_manager.get_metrics_snapshot().await;
        assert_eq!(snapshot.successful_batches, 1);
        assert_eq!(snapshot.disk_fallback_count, 0);
    }

    fn collected(message: &str) -> LogEntry {
        LogEntry {
            container: discovered_container(),
            stream: crate::collector::LogStream::Stdout,
            timestamp: None,
            raw_bytes: bytes::Bytes::from(format!("{message}\n")),
        }
    }

    fn forwarder(reliability_manager: Arc<ReliabilityManager>, batch_size: usize) -> Forwarder {
        Forwarder {
            parser: Arc::new(UniversalParser::new()),
            redaction_patterns: Arc::new(
                compile_patterns().expect("redaction patterns must compile"),
            ),
            reliability_manager,
            sender_config: test_sender_config(),
            otlp_transmitter: default_otlp_handle(),
            batch_size,
            flush_interval: Duration::from_millis(1),
        }
    }

    #[tokio::test]
    async fn lines_that_queued_while_a_batch_was_sent_all_go_in_the_next_one() {
        const LINES: usize = 300;
        const BATCH_SIZE: usize = 10;
        let aggregator = MockServer::start().await;
        Mock::given(method("POST"))
            .respond_with(ResponseTemplate::new(200).set_delay(Duration::from_millis(5)))
            .mount(&aggregator)
            .await;
        let storage_dir = tempfile::tempdir().unwrap();
        let reliability_manager =
            build_reliability_manager(aggregator.uri(), storage_dir.path().to_path_buf()).await;
        let (log_tx, mut log_rx) = mpsc::channel(LINES);
        for n in 0..LINES {
            log_tx.send(collected(&format!("line {n}"))).await.unwrap();
        }
        drop(log_tx);
        let mut pending = Pending::after(Utc::now());

        forwarder(Arc::new(reliability_manager), BATCH_SIZE)
            .run(&mut log_rx, &mut pending, &StopSignal::default())
            .await;

        let sent = aggregator.received_requests().await.unwrap();
        assert_eq!(
            sent.len(),
            LINES / BATCH_SIZE,
            "requests used for {LINES} waiting lines"
        );
    }

    #[tokio::test]
    async fn a_quiet_moment_after_a_failed_batch_does_not_count_it_as_delivered() {
        let aggregator = MockServer::start().await;
        Mock::given(method("POST"))
            .respond_with(ResponseTemplate::new(503))
            .mount(&aggregator)
            .await;
        let client_config = ClientConfig {
            endpoint: aggregator.uri(),
            ingest_token: "test-token-valid".to_string(),
            ..Default::default()
        };
        let reliability_manager = ReliabilityManager::new(
            RetryConfig {
                max_attempts: 1,
                base_delay: Duration::from_millis(1),
                max_delay: Duration::from_millis(1),
                strategy: RetryStrategy::FixedDelay,
                jitter: false,
            },
            DiskConfig {
                enabled: false,
                ..Default::default()
            },
            MetricsConfig::default(),
            HealthConfig::default(),
            LogSender::new(client_config).unwrap(),
        )
        .await
        .unwrap();
        let started = Utc::now();
        let mut pending = Pending::after(started);
        let (log_tx, mut log_rx) = mpsc::channel(1);
        let line = LogEntry {
            timestamp: Some(started + chrono::TimeDelta::seconds(1)),
            ..collected("refused")
        };
        log_tx.send(line).await.unwrap();
        let stop = StopSignal::default();
        let stop_later = async {
            while aggregator.received_requests().await.unwrap().is_empty() {
                tokio::time::sleep(Duration::from_millis(5)).await;
            }
            tokio::time::sleep(Duration::from_millis(200)).await;
            stop.requested.cancel();
        };

        let forwarder = forwarder(Arc::new(reliability_manager), 10);
        tokio::join!(forwarder.run(&mut log_rx, &mut pending, &stop), stop_later);

        assert_eq!(pending.delivered_through, started);
    }

    #[tokio::test]
    async fn enrich_log_entry_redacts_credentials_in_parsed_entries() {
        let parser = UniversalParser::new();
        let collected = crate::collector::LogEntry {
            container: discovered_container(),
            stream: crate::collector::LogStream::Stdout,
            timestamp: None,
            raw_bytes: bytes::Bytes::from_static(
                b"GET /cb?access_token=PARSED-SECRET&page=2 Authorization: Bearer PARSED-BEARER\n",
            ),
        };

        let enriched = enrich_log_entry(
            &parser,
            &collected,
            &compile_patterns().expect("redaction patterns must compile"),
        );

        let rendered = serde_json::to_string(&enriched).unwrap();
        assert!(!rendered.contains("PARSED-SECRET"), "{rendered}");
        assert!(!rendered.contains("PARSED-BEARER"), "{rendered}");
        assert!(rendered.contains("page=2"));
    }

    #[tokio::test]
    async fn enrich_log_entry_redacts_credentials_in_fallback_entries() {
        let parser = UniversalParser::new();
        let mut raw = b"Authorization: Bearer FALLBACK-BEARER ?token=FALLBACK-SECRET ".to_vec();
        raw.extend(vec![b'x'; 65 * 1024]);
        let collected = crate::collector::LogEntry {
            container: discovered_container(),
            stream: crate::collector::LogStream::Stdout,
            timestamp: None,
            raw_bytes: bytes::Bytes::from(raw),
        };

        let enriched = enrich_log_entry(
            &parser,
            &collected,
            &compile_patterns().expect("redaction patterns must compile"),
        );

        assert_eq!(enriched.log_type, "plain");
        assert!(!enriched.message.contains("FALLBACK-BEARER"));
        assert!(!enriched.message.contains("FALLBACK-SECRET"));
    }

    #[tokio::test]
    async fn enrich_log_entry_fallback_preserves_docker_timestamp_on_oversized_line() {
        let parser = UniversalParser::new();
        let parsed_ts = chrono::DateTime::parse_from_rfc3339("2020-01-01T00:00:00.123456789Z")
            .unwrap()
            .with_timezone(&chrono::Utc);

        let collected = crate::collector::LogEntry {
            container: discovered_container(),
            stream: crate::collector::LogStream::Stderr,
            timestamp: Some(parsed_ts),
            raw_bytes: bytes::Bytes::from(vec![b'x'; 65 * 1024]),
        };

        let enriched = enrich_log_entry(
            &parser,
            &collected,
            &compile_patterns().expect("redaction patterns must compile"),
        );

        assert_eq!(
            enriched.timestamp, "2020-01-01T00:00:00.123456789Z",
            "parse-failure fallback must preserve the Docker frame timestamp when present, got {}",
            enriched.timestamp
        );
        assert!(!enriched.fields.contains_key("timestamp_fallback"));
    }

    #[tokio::test]
    async fn enrich_log_entry_fallback_marks_processing_time_when_docker_timestamp_missing() {
        let parser = UniversalParser::new();

        let collected = crate::collector::LogEntry {
            container: discovered_container(),
            stream: crate::collector::LogStream::Stderr,
            timestamp: None,
            raw_bytes: bytes::Bytes::from(vec![b'x'; 65 * 1024]),
        };

        let enriched = enrich_log_entry(
            &parser,
            &collected,
            &compile_patterns().expect("redaction patterns must compile"),
        );

        assert_eq!(
            enriched.fields.get("timestamp_fallback"),
            Some(&"processing_time".to_string()),
            "parse-failure fallback without a Docker timestamp must record timestamp_fallback"
        );
    }

    async fn setup_one_shot_docker_mock()
    -> (MockServer, std::sync::Arc<std::sync::atomic::AtomicBool>) {
        use std::sync::atomic::{AtomicBool, Ordering};
        use wiremock::matchers::{method, path, path_regex};
        use wiremock::{Request, Respond};

        struct OneShotLogStreamResponder {
            docker_host_enabled: Arc<AtomicBool>,
        }

        impl Respond for OneShotLogStreamResponder {
            fn respond(&self, _request: &Request) -> ResponseTemplate {
                // Disable DOCKER_HOST once the first stream is served so the
                // collector's subsequent reconnect hits a fatal EndpointError
                // and exits, dropping log_tx without a shutdown signal.
                self.docker_host_enabled.store(false, Ordering::SeqCst);
                let line = b"2024-01-01T00:00:00.000000000Z {\"level\":\"info\",\"msg\":\"pending before collector exit\"}\n";
                let mut frame = Vec::with_capacity(8 + line.len());
                frame.extend_from_slice(&[1, 0, 0, 0]);
                // Test payload is a fixed short byte literal whose length fits in `u32`.
                let len = u32::try_from(line.len()).unwrap_or(u32::MAX);
                frame.extend_from_slice(&len.to_be_bytes());
                frame.extend_from_slice(line);
                ResponseTemplate::new(200)
                    .set_body_raw(frame, "application/vnd.docker.multiplexed-stream")
            }
        }

        let mock_server = MockServer::start().await;
        let docker_host_enabled = Arc::new(AtomicBool::new(true));

        Mock::given(method("POST"))
            .and(path("/v1/aggregate"))
            .respond_with(ResponseTemplate::new(200))
            .mount(&mock_server)
            .await;

        Mock::given(method("GET"))
            .and(path_regex(r"/containers/json$"))
            .respond_with(ResponseTemplate::new(200).set_body_string(
                r#"[{"Id":"abc123def456","Names":["/alt-backend"],"Labels":{"com.docker.compose.service":"alt-backend","rask.group":"alt-backend"}}]"#,
            ))
            .mount(&mock_server)
            .await;

        Mock::given(method("GET"))
            .and(path_regex(r"/containers/abc123def456/logs$"))
            .respond_with(OneShotLogStreamResponder {
                docker_host_enabled: Arc::clone(&docker_host_enabled),
            })
            .mount(&mock_server)
            .await;

        (mock_server, docker_host_enabled)
    }

    #[tokio::test]
    async fn run_processing_loop_flushes_pending_batch_and_exits_when_collector_stops() {
        use crate::collector::{CollectorConfig, LogCollector};
        use std::sync::atomic::Ordering;

        let (mock_server, docker_host_enabled) = setup_one_shot_docker_mock().await;

        let docker_host = mock_server.uri();
        let enabled_for_lookup = Arc::clone(&docker_host_enabled);
        let collector = LogCollector::new_with_env_for_test(
            CollectorConfig {
                auto_discover: false,
                target_service: Some("alt-backend".to_string()),
                follow_rotations: true,
                buffer_size: 8192,
            },
            Arc::new(move |k| {
                (k == "DOCKER_HOST" && enabled_for_lookup.load(Ordering::SeqCst))
                    .then(|| docker_host.clone())
            }),
        )
        .expect("LogCollector::new_with_env_for_test should succeed with mock DOCKER_HOST");

        let aggregate_endpoint = format!("{}/v1/aggregate", mock_server.uri());
        let storage_dir = tempfile::tempdir().unwrap();
        let reliability_manager = Arc::new(
            build_reliability_manager(aggregate_endpoint.clone(), storage_dir.path().to_path_buf())
                .await,
        );
        let sender = Arc::new(
            LogSender::new(ClientConfig {
                endpoint: aggregate_endpoint,
                ingest_token: "test-token-valid".to_string(),
                ..Default::default()
            })
            .unwrap(),
        );

        let running = Arc::new(RwLock::new(true));
        let (_shutdown_tx, shutdown_rx) = mpsc::unbounded_channel();
        let cancel_token = CancellationToken::new();

        let params = ProcessingLoopParams {
            collector: Arc::new(tokio::sync::Mutex::new(collector)),
            parser: Arc::new(UniversalParser::new()),
            redaction_patterns: Arc::new(
                compile_patterns().expect("redaction patterns must compile"),
            ),
            reliability_manager: Arc::clone(&reliability_manager),
            sender,
            running: Arc::clone(&running),
            shutdown_rx,
            target_service: "alt-backend".to_string(),
            sender_config: test_sender_config(),
            // Keep batch_size > 1 and flush_interval long so the single
            // entry stays buffered in log_batch until the collector exits.
            batch_size: 10,
            flush_interval: Duration::from_secs(60),
            channel_capacity: 16,
            cancel_token: cancel_token.clone(),
            resume_point: ResumePoint::new(storage_dir.path().join("resume-point")),
        };

        let loop_result =
            tokio::time::timeout(Duration::from_secs(2), run_processing_loop(params)).await;

        assert!(
            loop_result.is_ok(),
            "run_processing_loop must terminate when the collector task exits and closes log_tx"
        );
        assert!(
            !*running.read().await,
            "running flag must be set to false when run_processing_loop exits"
        );
        assert!(
            cancel_token.is_cancelled(),
            "cancel_token must be cancelled when run_processing_loop exits"
        );
        let snapshot = reliability_manager.get_metrics_snapshot().await;
        assert_eq!(
            snapshot.successful_batches, 1,
            "pending log_batch must be flushed before run_processing_loop exits"
        );
    }
}
