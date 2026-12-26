pub mod discovery;
pub mod docker;

use std::sync::Arc;
use std::time::Duration;

use bollard::container::LogOutput;
use bytes::Bytes;
use chrono::{DateTime, Utc};
use thiserror::Error;
use tokio::sync::mpsc;
use tokio_util::sync::CancellationToken;

/// Initial delay before the first reconnect attempt after a Docker log
/// stream error, EOF (container restart), or discovery failure.
const INITIAL_RECONNECT_DELAY: Duration = Duration::from_millis(500);
/// Upper bound on the reconnect backoff so a persistently-missing container
/// doesn't grow the retry interval without limit.
const MAX_RECONNECT_DELAY: Duration = Duration::from_secs(30);

/// Doubles `current`, capped at `MAX_RECONNECT_DELAY`.
fn next_reconnect_delay(current: Duration) -> Duration {
    (current * 2).min(MAX_RECONNECT_DELAY)
}

/// Outcome of a single streaming attempt, distinguishing a deliberate
/// shutdown from the stream simply ending (e.g. the container stopped),
/// so the reconnect loop knows whether to give up or try again.
#[derive(Debug, PartialEq, Eq)]
enum StreamExit {
    Cancelled,
    StreamEnded,
}

pub type LogBytes = Bytes;
pub use discovery::{ContainerInfo, DiscoveryError, ServiceDiscovery, ServiceDiscoveryTrait};
pub use docker::{
    CollectorError as DockerError, DedupeFilter, DockerCollector, DockerConnectError,
    DockerContainerInfo, DockerEndpointError, LogStreamOptions, compute_resume_log_options,
    connect_docker, connect_docker_with, get_validated_docker_endpoint,
    get_validated_docker_endpoint_with, parse_log_timestamp_prefix, validate_docker_endpoint,
};

#[derive(Error, Debug)]
pub enum CollectorError {
    #[error("Discovery error: {0}")]
    DiscoveryError(#[from] discovery::DiscoveryError),
    #[error("Docker error: {0}")]
    DockerError(#[from] docker::CollectorError),
    #[error("Collection stopped")]
    CollectionStopped,
}

/// Which of the container's standard streams Docker demultiplexed a line
/// from. It has to be carried explicitly: `LogOutput::into_bytes()` drops the
/// variant, and the payload bollard hands us has no frame header left, so
/// nothing downstream can tell a panic backtrace from ordinary output.
#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub enum LogStream {
    Stdout,
    Stderr,
}

impl LogStream {
    /// Value written to the aggregator's `stream` column, which
    /// `WHERE stream='stderr'` matches against.
    #[must_use]
    pub fn as_str(self) -> &'static str {
        match self {
            Self::Stdout => "stdout",
            Self::Stderr => "stderr",
        }
    }

    /// Classify a Docker log frame. Variants are listed exhaustively rather
    /// than collapsed into `_` so a new bollard variant breaks the build
    /// instead of quietly being recorded as stdout.
    pub(crate) fn from_log_output(output: &LogOutput) -> Self {
        match output {
            LogOutput::StdErr { .. } => Self::Stderr,
            // Console (TTY-attached containers) and StdIn (attach input, never
            // produced by `docker logs`) both map to stdout.
            LogOutput::StdOut { .. } | LogOutput::Console { .. } | LogOutput::StdIn { .. } => {
                Self::Stdout
            }
        }
    }
}

/// Raw collected log line carrying the demultiplexed `stream`, resolved
/// `container` metadata, and the Docker RFC3339 prefix `timestamp` stripped
/// from the frame before `raw_bytes`.
#[derive(Debug, Clone)]
pub struct LogEntry {
    /// Container metadata discovery resolved for the connection this line
    /// arrived on, including the `rask.group` label. Shared per connection
    /// rather than cloned per line.
    pub container: Arc<ContainerInfo>,
    pub stream: LogStream,
    pub timestamp: Option<DateTime<Utc>>,
    pub raw_bytes: Bytes,
}

#[derive(Debug)]
pub struct CollectorConfig {
    pub auto_discover: bool,
    pub target_service: Option<String>,
    pub follow_rotations: bool,
    pub buffer_size: usize,
}

impl Default for CollectorConfig {
    fn default() -> Self {
        Self {
            auto_discover: true,
            target_service: None,
            follow_rotations: true,
            buffer_size: 8192,
        }
    }
}

type EnvLookup = Arc<dyn Fn(&str) -> Option<String> + Send + Sync>;

pub struct LogCollector {
    config: CollectorConfig,
    discovery: discovery::ServiceDiscovery,
    container_info: Option<Arc<discovery::ContainerInfo>>,
    target_service: String,
    last_timestamp: Option<DateTime<Utc>>,
    warned_malformed_prefix: bool,
    env_lookup: EnvLookup,
    #[cfg(test)]
    allow_test_endpoint: bool,
}

impl std::fmt::Debug for LogCollector {
    fn fmt(&self, f: &mut std::fmt::Formatter<'_>) -> std::fmt::Result {
        f.debug_struct("LogCollector")
            .field("config", &self.config)
            .field("target_service", &self.target_service)
            .field("last_timestamp", &self.last_timestamp)
            .field("warned_malformed_prefix", &self.warned_malformed_prefix)
            .finish_non_exhaustive()
    }
}

impl LogCollector {
    /// Creates a [`LogCollector`] reading environment variables from the
    /// process environment.
    ///
    /// # Errors
    ///
    /// Returns [`CollectorError::DiscoveryError`] if Docker discovery setup or
    /// target service resolution fails.
    pub fn new(config: CollectorConfig) -> Result<Self, CollectorError> {
        Self::new_with_env(config, Arc::new(|k| std::env::var(k).ok()))
    }

    /// Creates a [`LogCollector`] using `env_lookup` as the sole source of
    /// environment variables for service discovery and Docker connections.
    ///
    /// # Errors
    ///
    /// Returns [`CollectorError::DiscoveryError`] if Docker discovery setup or
    /// target service resolution fails.
    pub fn new_with_env(
        config: CollectorConfig,
        env_lookup: EnvLookup,
    ) -> Result<Self, CollectorError> {
        let env_for_discovery = Arc::clone(&env_lookup);
        let discovery = discovery::ServiceDiscovery::new_with_env(move |k| env_for_discovery(k))?;

        let target_service = if let Some(ref service) = config.target_service {
            service.clone()
        } else if config.auto_discover {
            if let Some(service) = env_lookup("TARGET_SERVICE") {
                service
            } else {
                discovery.get_target_service()?
            }
        } else {
            return Err(CollectorError::DiscoveryError(
                discovery::DiscoveryError::NoTargetService,
            ));
        };

        Ok(Self {
            config,
            discovery,
            container_info: None,
            target_service,
            last_timestamp: None,
            warned_malformed_prefix: false,
            env_lookup,
            #[cfg(test)]
            allow_test_endpoint: false,
        })
    }

    /// Test-only constructor allowing local wiremock endpoints without
    /// loosening production `validate_docker_endpoint` pinning.
    #[cfg(test)]
    pub(crate) fn new_with_env_for_test(
        config: CollectorConfig,
        env_lookup: EnvLookup,
    ) -> Result<Self, CollectorError> {
        let env_for_discovery = Arc::clone(&env_lookup);
        let discovery =
            discovery::ServiceDiscovery::new_with_env_for_test(move |k| env_for_discovery(k))?;

        let target_service = if let Some(ref service) = config.target_service {
            service.clone()
        } else if config.auto_discover {
            if let Some(service) = env_lookup("TARGET_SERVICE") {
                service
            } else {
                discovery.get_target_service()?
            }
        } else {
            return Err(CollectorError::DiscoveryError(
                discovery::DiscoveryError::NoTargetService,
            ));
        };

        Ok(Self {
            config,
            discovery,
            container_info: None,
            target_service,
            last_timestamp: None,
            warned_malformed_prefix: false,
            env_lookup,
            allow_test_endpoint: true,
        })
    }

    /// Makes the first connection read the lines written after `time` instead of new lines only.
    pub fn resume_after(&mut self, time: DateTime<Utc>) {
        self.last_timestamp = Some(time);
    }

    #[must_use]
    pub fn get_target_service(&self) -> &str {
        &self.target_service
    }

    /// Continuously discovers the target container and streams its Docker logs
    /// onto `tx` until cancelled or stopped.
    ///
    /// # Errors
    ///
    /// Returns [`CollectorError::DockerError`] on fatal Docker endpoint
    /// configuration errors, or [`CollectorError::CollectionStopped`] if `tx`
    /// is closed by the downstream consumer.
    pub async fn start_collection(
        &mut self,
        tx: mpsc::Sender<LogEntry>,
        cancel_token: CancellationToken,
    ) -> Result<(), CollectorError> {
        let mut reconnect_delay = INITIAL_RECONNECT_DELAY;

        loop {
            if cancel_token.is_cancelled() {
                return Ok(());
            }

            // (Re)discover the container on every attempt: a restarted
            // container commonly gets a new container ID, so re-resolving by
            // service name (rather than reusing a stale ID) is required for
            // reconnection to actually find it.
            let container_info = match self
                .discovery
                .find_container_by_service(&self.target_service)
                .await
            {
                // Shared with every entry streamed off this connection, so
                // the `rask.group` resolved here reaches the aggregator
                // instead of being rebuilt (and lost) further downstream.
                Ok(info) => Arc::new(info),
                Err(e) => {
                    tracing::warn!(
                        "Container discovery failed for service '{}': {e}; retrying in {:?}",
                        self.target_service,
                        reconnect_delay
                    );
                    if Self::sleep_or_cancelled(reconnect_delay, &cancel_token).await {
                        return Ok(());
                    }
                    reconnect_delay = next_reconnect_delay(reconnect_delay);
                    continue;
                }
            };
            if self.container_info.as_ref().map(|c| c.id.as_str()) != Some(&container_info.id) {
                self.warned_malformed_prefix = false;
            }
            self.container_info = Some(Arc::clone(&container_info));

            let docker_collector = match self.connect_collector() {
                Ok(c) => c,
                Err(e @ docker::CollectorError::EndpointError(_)) => {
                    tracing::error!(
                        "Fatal Docker endpoint configuration error for service '{}': {e}",
                        self.target_service
                    );
                    return Err(CollectorError::DockerError(e));
                }
                Err(e) => {
                    tracing::warn!(
                        "Failed to create Docker client for service '{}': {e}; retrying in {:?}",
                        self.target_service,
                        reconnect_delay
                    );
                    if Self::sleep_or_cancelled(reconnect_delay, &cancel_token).await {
                        return Ok(());
                    }
                    reconnect_delay = next_reconnect_delay(reconnect_delay);
                    continue;
                }
            };

            tracing::info!(
                "Starting log collection for service '{}' (container: {})",
                self.target_service,
                container_info.id
            );

            match self
                .start_docker_api_streaming(
                    docker_collector,
                    &container_info,
                    tx.clone(),
                    cancel_token.clone(),
                    &mut reconnect_delay,
                )
                .await
            {
                Ok(StreamExit::Cancelled) => return Ok(()),
                Ok(StreamExit::StreamEnded) => {
                    tracing::warn!(
                        "Docker log stream for service '{}' (container: {}) ended - \
                         reconnecting in {:?} (container likely restarted)",
                        self.target_service,
                        container_info.id,
                        reconnect_delay
                    );
                }
                Err(CollectorError::CollectionStopped) => {
                    // The receiver was dropped (pipeline shut down); no point retrying.
                    return Err(CollectorError::CollectionStopped);
                }
                Err(e) => {
                    tracing::warn!(
                        "Docker log stream error for service '{}' (container: {}): {e}; \
                         reconnecting in {:?}",
                        self.target_service,
                        container_info.id,
                        reconnect_delay
                    );
                }
            }

            if Self::sleep_or_cancelled(reconnect_delay, &cancel_token).await {
                return Ok(());
            }
            reconnect_delay = next_reconnect_delay(reconnect_delay);
        }
    }

    /// Sleeps for `delay`, returning early (with `true`) if cancelled first.
    fn connect_collector(&self) -> Result<DockerCollector, docker::CollectorError> {
        #[cfg(test)]
        if self.allow_test_endpoint {
            return DockerCollector::new_with_env_for_test(|k| (self.env_lookup)(k));
        }
        DockerCollector::new_with_env(|k| (self.env_lookup)(k))
    }

    async fn sleep_or_cancelled(delay: Duration, cancel_token: &CancellationToken) -> bool {
        tokio::select! {
            () = cancel_token.cancelled() => true,
            () = tokio::time::sleep(delay) => false,
        }
    }

    async fn start_docker_api_streaming(
        &mut self,
        docker_collector: DockerCollector,
        container: &Arc<ContainerInfo>,
        tx: mpsc::Sender<LogEntry>,
        cancel_token: CancellationToken,
        reconnect_delay: &mut Duration,
    ) -> Result<StreamExit, CollectorError> {
        use bollard::query_parameters::LogsOptions;
        use futures::StreamExt;

        // Reuse the DockerCollector's existing Docker client
        let docker = docker_collector.docker();

        let resume_options = compute_resume_log_options(self.last_timestamp);
        let options = LogsOptions {
            follow: resume_options.follow,
            stdout: resume_options.stdout,
            stderr: resume_options.stderr,
            since: resume_options.since,
            timestamps: resume_options.timestamps,
            tail: resume_options.tail,
            ..Default::default()
        };

        let mut dedupe_filter = DedupeFilter::new(self.last_timestamp);

        let mut stream = docker.logs(&container.id, Some(options));

        loop {
            tokio::select! {
                // Check for cancellation signal first
                () = cancel_token.cancelled() => {
                    tracing::info!("Collector received cancellation signal, stopping log collection");
                    return Ok(StreamExit::Cancelled);
                }
                // Process log stream
                log_output = stream.next() => {
                    match log_output {
                        Some(Ok(log_chunk)) => {
                            // Read the stream off the frame before into_bytes()
                            // discards the variant - it is the only place
                            // stderr is still distinguishable.
                            let stream = LogStream::from_log_output(&log_chunk);
                            let raw_bytes = log_chunk.into_bytes();

                            let (parsed_ts, payload) = parse_log_timestamp_prefix(raw_bytes);

                            if parsed_ts.is_none() && !self.warned_malformed_prefix {
                                tracing::warn!(
                                    container_id = %container.id,
                                    container_name = %container.service_name,
                                    "Malformed timestamp prefix in Docker log stream; forwarding line unchanged"
                                );
                                self.warned_malformed_prefix = true;
                            }

                            if dedupe_filter.should_drop(parsed_ts) {
                                tracing::debug!(
                                    container_id = %container.id,
                                    timestamp = ?parsed_ts,
                                    "Dropping duplicate boundary log line on reconnect"
                                );
                                continue;
                            }

                            // Create LogEntry with raw bytes - let the parser handle the actual parsing
                            let entry = LogEntry {
                                container: Arc::clone(container),
                                stream,
                                timestamp: parsed_ts,
                                raw_bytes: payload,
                            };

                            // Bounded channel: block (apply backpressure) rather than
                            // drop when the batching/send side can't keep up, while
                            // staying responsive to cancellation in the meantime.
                            tokio::select! {
                                () = cancel_token.cancelled() => {
                                    tracing::info!("Collector received cancellation signal while backpressured, stopping log collection");
                                    return Ok(StreamExit::Cancelled);
                                }
                                send_result = tx.send(entry) => {
                                    if send_result.is_err() {
                                        return Err(CollectorError::CollectionStopped);
                                    }
                                }
                            }

                            if let Some(ts) = parsed_ts {
                                self.last_timestamp = Some(ts);
                            }
                            *reconnect_delay = INITIAL_RECONNECT_DELAY;
                        }
                        Some(Err(e)) => {
                            tracing::error!("Docker log stream error: {e}");
                            return Err(CollectorError::DiscoveryError(
                                discovery::DiscoveryError::DockerError(e.into()),
                            ));
                        }
                        None => {
                            // Stream ended (e.g. the container stopped/restarted).
                            return Ok(StreamExit::StreamEnded);
                        }
                    }
                }
            }
        }
    }

    #[must_use]
    pub fn get_container_info(&self) -> Option<&discovery::ContainerInfo> {
        self.container_info.as_deref()
    }
}

#[cfg(test)]
mod log_stream_tests {
    use super::*;

    fn frame_of(output: &LogOutput) -> &'static str {
        LogStream::from_log_output(output).as_str()
    }

    #[test]
    fn docker_frame_variant_decides_the_stream() {
        let message = Bytes::from_static(b"boom\n");

        assert_eq!(
            frame_of(&LogOutput::StdErr {
                message: message.clone()
            }),
            "stderr"
        );
        assert_eq!(
            frame_of(&LogOutput::StdOut {
                message: message.clone()
            }),
            "stdout"
        );
        // TTY containers only ever produce Console frames; Docker itself
        // reports those as stdout.
        assert_eq!(
            frame_of(&LogOutput::Console {
                message: message.clone()
            }),
            "stdout"
        );
        assert_eq!(frame_of(&LogOutput::StdIn { message }), "stdout");
    }
}

#[cfg(test)]
mod reconnect_tests {
    use super::*;

    #[test]
    fn backoff_doubles_up_to_the_cap() {
        let mut delay = INITIAL_RECONNECT_DELAY;
        assert_eq!(delay, Duration::from_millis(500));

        delay = next_reconnect_delay(delay);
        assert_eq!(delay, Duration::from_millis(1000));

        delay = next_reconnect_delay(delay);
        assert_eq!(delay, Duration::from_millis(2000));

        // Keep doubling well past the cap and confirm it never exceeds it.
        for _ in 0..10 {
            delay = next_reconnect_delay(delay);
            assert!(
                delay <= MAX_RECONNECT_DELAY,
                "reconnect backoff must never exceed the cap, got {delay:?}"
            );
        }
        assert_eq!(delay, MAX_RECONNECT_DELAY);
    }

    #[tokio::test]
    async fn sleep_or_cancelled_returns_true_immediately_when_already_cancelled() {
        let token = CancellationToken::new();
        token.cancel();

        let cancelled = tokio::time::timeout(
            Duration::from_millis(200),
            LogCollector::sleep_or_cancelled(Duration::from_secs(30), &token),
        )
        .await
        .expect(
            "sleep_or_cancelled must return promptly once cancelled, not wait out the full delay",
        );

        assert!(
            cancelled,
            "sleep_or_cancelled must report cancellation, not a timed-out sleep"
        );
    }

    #[tokio::test]
    async fn sleep_or_cancelled_returns_false_after_the_delay_elapses() {
        let token = CancellationToken::new();

        let cancelled = LogCollector::sleep_or_cancelled(Duration::from_millis(10), &token).await;

        assert!(
            !cancelled,
            "an uncancelled sleep must report false once the delay elapses"
        );
    }

    #[tokio::test]
    async fn start_collection_resets_reconnect_delay_after_established_stream() {
        use std::sync::atomic::{AtomicUsize, Ordering};
        use wiremock::matchers::{method, path_regex};
        use wiremock::{Mock, MockServer, Request, Respond, ResponseTemplate};

        struct CountingDiscoveryResponder {
            calls: Arc<AtomicUsize>,
        }

        impl Respond for CountingDiscoveryResponder {
            fn respond(&self, _request: &Request) -> ResponseTemplate {
                let call = self.calls.fetch_add(1, Ordering::SeqCst);
                if call < 2 {
                    // Fail the first two discovery attempts so reconnect_delay
                    // ratchets from 500ms -> 1000ms -> 2000ms before the first
                    // stream is established.
                    ResponseTemplate::new(500)
                } else {
                    ResponseTemplate::new(200).set_body_string(
                        r#"[{"Id":"abc123def456","Names":["/alt-backend"],"Labels":{"com.docker.compose.service":"alt-backend","rask.group":"alt-backend"}}]"#,
                    )
                }
            }
        }

        struct IncrementalLogStreamResponder {
            stream_num: Arc<AtomicUsize>,
        }

        impl Respond for IncrementalLogStreamResponder {
            fn respond(&self, _request: &Request) -> ResponseTemplate {
                let n = self.stream_num.fetch_add(1, Ordering::SeqCst) + 1;
                let line = format!("2024-01-01T00:00:0{n}.000000000Z stream-{n}\n");
                let bytes = line.as_bytes();
                let mut frame = Vec::with_capacity(8 + bytes.len());
                frame.extend_from_slice(&[1, 0, 0, 0]);
                // Formatted test log line is under 64 bytes and always fits in `u32`.
                let len = u32::try_from(bytes.len()).unwrap_or(u32::MAX);
                frame.extend_from_slice(&len.to_be_bytes());
                frame.extend_from_slice(bytes);
                ResponseTemplate::new(200)
                    .set_body_raw(frame, "application/vnd.docker.multiplexed-stream")
            }
        }

        let mock_server = MockServer::start().await;

        Mock::given(method("GET"))
            .and(path_regex(r"/containers/json$"))
            .respond_with(CountingDiscoveryResponder {
                calls: Arc::new(AtomicUsize::new(0)),
            })
            .mount(&mock_server)
            .await;

        Mock::given(method("GET"))
            .and(path_regex(r"/containers/abc123def456/logs$"))
            .respond_with(IncrementalLogStreamResponder {
                stream_num: Arc::new(AtomicUsize::new(0)),
            })
            .mount(&mock_server)
            .await;

        let docker_host = mock_server.uri();
        let mut collector = LogCollector::new_with_env_for_test(
            CollectorConfig {
                auto_discover: false,
                target_service: Some("alt-backend".to_string()),
                follow_rotations: true,
                buffer_size: 8192,
            },
            Arc::new(move |k| (k == "DOCKER_HOST").then(|| docker_host.clone())),
        )
        .expect("LogCollector::new_with_env_for_test should succeed with mock DOCKER_HOST");

        let (tx, mut rx) = mpsc::channel(16);
        let cancel_token = CancellationToken::new();
        let cancel_for_task = cancel_token.clone();

        let handle =
            tokio::spawn(async move { collector.start_collection(tx, cancel_for_task).await });

        // Wait for the first stream's log frame (arrives after the two 500ms + 1000ms backoffs).
        let first = tokio::time::timeout(Duration::from_secs(5), rx.recv())
            .await
            .expect("first stream should deliver a frame within timeout")
            .expect("channel should remain open");
        assert_eq!(first.raw_bytes.as_ref(), b"stream-1\n");

        // The first stream ends immediately after that frame. Measure how long
        // start_collection waits before reconnecting and delivering the second
        // stream's frame: if reconnect_delay was reset to INITIAL_RECONNECT_DELAY
        // (500ms), this takes ~500ms; if not reset, it sleeps the ratcheted 2000ms.
        let after_first_frame = tokio::time::Instant::now();
        let second = tokio::time::timeout(Duration::from_secs(5), rx.recv())
            .await
            .expect("second stream should deliver a frame within timeout")
            .expect("channel should remain open");
        let reconnect_elapsed = after_first_frame.elapsed();
        assert_eq!(second.raw_bytes.as_ref(), b"stream-2\n");

        cancel_token.cancel();
        if let Err(err) = tokio::time::timeout(Duration::from_secs(2), handle).await {
            tracing::debug!(
                ?err,
                "collector task did not finish within shutdown timeout"
            );
        }

        assert!(
            reconnect_elapsed < Duration::from_millis(1200),
            "reconnect_delay must reset to INITIAL_RECONNECT_DELAY (500ms) after a stream \
             delivers frames, instead of keeping the pre-stream 2000ms backoff \
             (took {reconnect_elapsed:?})"
        );
    }
}
