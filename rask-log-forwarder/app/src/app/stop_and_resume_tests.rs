//! What reaches the aggregator over a stop and the next start, driven through the real shutdown path.

use super::pipeline::{ProcessingLoopParams, run_processing_loop};
use super::protocol::SenderConfig;
use super::shutdown::{ShutdownHandle, SignalHandler};
use crate::collector::{CollectorConfig, LogCollector};
use crate::domain::compile_patterns;
use crate::parser::UniversalParser;
use crate::reliability::{
    DiskConfig, HealthConfig, MetricsConfig, ReliabilityManager, ResumePoint, RetryConfig,
    RetryStrategy,
};
use crate::sender::{ClientConfig, LogSender};
use chrono::{DateTime, Utc};
use std::sync::{Arc, Mutex, PoisonError};
use std::time::Duration;
use tokio::io::{AsyncReadExt, AsyncWriteExt};
use tokio::net::{TcpListener, TcpStream};
use tokio::sync::{RwLock, mpsc, watch};
use tokio_util::sync::CancellationToken;
use wiremock::matchers::method;
use wiremock::{Mock, MockServer, Request, Respond, ResponseTemplate};

/// How long a test waits for something that must happen, far above what it takes.
const PATIENCE: Duration = Duration::from_secs(20);

/// A Docker daemon with one container, whose log can be read from any point and followed.
#[derive(Clone)]
struct Docker {
    uri: String,
    lines: watch::Sender<Vec<(DateTime<Utc>, String)>>,
    readers: watch::Sender<usize>,
}

impl Docker {
    async fn start() -> Self {
        let listener = TcpListener::bind("127.0.0.1:0").await.unwrap();
        let docker = Self {
            uri: format!("http://{}", listener.local_addr().unwrap()),
            lines: watch::Sender::new(Vec::new()),
            readers: watch::Sender::new(0),
        };
        let serving = docker.clone();
        tokio::spawn(async move {
            while let Ok((socket, _)) = listener.accept().await {
                tokio::spawn(serving.clone().answer(socket));
            }
        });
        docker
    }

    fn write(&self, message: &str) {
        self.lines
            .send_modify(|lines| lines.push((Utc::now(), message.to_string())));
    }

    async fn wait_for_reader(&self, nth: usize) {
        let mut readers = self.readers.subscribe();
        let read = readers.wait_for(|n| *n >= nth);
        tokio::time::timeout(PATIENCE, read).await.unwrap().unwrap();
    }

    /// Ends when the client hangs up, like the daemon does.
    async fn answer(self, mut socket: TcpStream) -> std::io::Result<()> {
        let mut request = vec![0; 8192];
        let read = socket.read(&mut request).await?;
        let request = String::from_utf8_lossy(&request[..read]).into_owned();
        let target = request.split(' ').nth(1).unwrap_or_default();
        if target.contains("/containers/json") {
            let body = r#"[{"Id":"abc123def456","Names":["/writer"],"Labels":{"com.docker.compose.service":"writer"}}]"#;
            let head = "HTTP/1.1 200 OK\r\nconnection: close\r\ncontent-type: application/json";
            let answer = format!("{head}\r\ncontent-length: {}\r\n\r\n{body}", body.len());
            return socket.write_all(answer.as_bytes()).await;
        }
        let parameter = |name: &str| {
            let (_, query) = target.split_once('?')?;
            let prefix = format!("{name}=");
            query.split('&').find_map(|p| p.strip_prefix(&prefix))
        };
        let since: i64 = parameter("since").and_then(|s| s.parse().ok()).unwrap_or(0);
        let mut lines = self.lines.subscribe();
        let mut next = if parameter("tail") == Some("0") {
            lines.borrow().len()
        } else {
            let from = |(written, _): &(DateTime<Utc>, String)| written.timestamp() < since;
            lines.borrow().partition_point(from)
        };
        socket
            .write_all(b"HTTP/1.1 200 OK\r\nconnection: close\r\ncontent-type: application/vnd.docker.multiplexed-stream\r\n\r\n")
            .await?;
        self.readers.send_modify(|n| *n += 1);
        loop {
            let ready: Vec<_> = lines.borrow_and_update()[next..].to_vec();
            next += ready.len();
            for (written, message) in ready {
                let time = written.to_rfc3339_opts(chrono::SecondsFormat::Nanos, true);
                let line = format!("{time} {message}\n");
                socket.write_all(&[1, 0, 0, 0]).await?;
                let length = u32::try_from(line.len()).unwrap();
                socket.write_all(&length.to_be_bytes()).await?;
                socket.write_all(line.as_bytes()).await?;
            }
            if lines.changed().await.is_err() {
                return Ok(());
            }
        }
    }
}

#[derive(Clone, Copy)]
enum Mood {
    Stores,
    Refuses,
    NeverAnswers,
}

/// An aggregator that keeps the messages it answered for.
#[derive(Clone)]
struct Aggregator {
    mood: Arc<Mutex<Mood>>,
    requests: watch::Sender<usize>,
    stored: watch::Sender<Vec<String>>,
}

impl Respond for Aggregator {
    fn respond(&self, request: &Request) -> ResponseTemplate {
        let mood = *self.mood.lock().unwrap_or_else(PoisonError::into_inner);
        self.requests.send_modify(|n| *n += 1);
        match mood {
            Mood::Refuses => ResponseTemplate::new(503),
            Mood::NeverAnswers => ResponseTemplate::new(200).set_delay(PATIENCE * 10),
            Mood::Stores => {
                let body = String::from_utf8_lossy(&request.body).into_owned();
                let messages = body.lines().map(|line| {
                    let entry: serde_json::Value = serde_json::from_str(line).unwrap();
                    entry["message"].as_str().unwrap().to_string()
                });
                self.stored.send_modify(|stored| stored.extend(messages));
                ResponseTemplate::new(200)
            }
        }
    }
}

impl Aggregator {
    fn set(&self, mood: Mood) {
        *self.mood.lock().unwrap_or_else(PoisonError::into_inner) = mood;
    }

    async fn wait_for_a_request(&self) {
        let mut requests = self.requests.subscribe();
        let asked = requests.wait_for(|n| *n > 0);
        tokio::time::timeout(PATIENCE, asked)
            .await
            .unwrap()
            .unwrap();
    }

    async fn wait_until_stored(&self, message: &str) -> Vec<String> {
        let mut stored = self.stored.subscribe();
        let arrived = stored.wait_for(|all| all.iter().any(|m| m == message));
        tokio::time::timeout(PATIENCE, arrived)
            .await
            .unwrap()
            .unwrap()
            .clone()
    }
}

struct Host {
    docker: Docker,
    aggregator: Aggregator,
    server: MockServer,
    disk: tempfile::TempDir,
}

impl Host {
    async fn with_aggregator_that(mood: Mood) -> Self {
        let aggregator = Aggregator {
            mood: Arc::new(Mutex::new(mood)),
            requests: watch::Sender::new(0),
            stored: watch::Sender::new(Vec::new()),
        };
        let server = MockServer::start().await;
        Mock::given(method("POST"))
            .respond_with(aggregator.clone())
            .mount(&server)
            .await;
        Self {
            docker: Docker::start().await,
            aggregator,
            server,
            disk: tempfile::tempdir().unwrap(),
        }
    }

    /// Runs a forwarder as `compose/logging.yaml` does: no disk fallback, and one request at a time.
    async fn start_forwarder(&self) -> ShutdownHandle {
        let docker_host = self.docker.uri.clone();
        let collector = LogCollector::new_with_env_for_test(
            CollectorConfig {
                auto_discover: false,
                target_service: Some("writer".to_string()),
                follow_rotations: true,
                buffer_size: 8192,
            },
            Arc::new(move |k| (k == "DOCKER_HOST").then(|| docker_host.clone())),
        )
        .unwrap();
        let sender = LogSender::new(ClientConfig {
            endpoint: self.server.uri(),
            timeout: Duration::from_secs(30),
            ingest_token: "test-token-valid".to_string(),
            ..Default::default()
        })
        .unwrap();
        let reliability_manager = ReliabilityManager::new(
            RetryConfig {
                max_attempts: 5,
                base_delay: Duration::from_secs(30),
                max_delay: Duration::from_secs(30),
                strategy: RetryStrategy::FixedDelay,
                jitter: false,
            },
            DiskConfig {
                enabled: false,
                ..Default::default()
            },
            MetricsConfig::default(),
            HealthConfig::default(),
            sender.clone(),
        )
        .await
        .unwrap();
        let (shutdown_tx, shutdown_rx) = mpsc::unbounded_channel();
        let params = ProcessingLoopParams {
            collector: Arc::new(tokio::sync::Mutex::new(collector)),
            parser: Arc::new(UniversalParser::new()),
            redaction_patterns: Arc::new(compile_patterns().unwrap()),
            reliability_manager: Arc::new(reliability_manager),
            sender: Arc::new(sender),
            running: Arc::new(RwLock::new(true)),
            shutdown_rx,
            target_service: "writer".to_string(),
            sender_config: SenderConfig {
                #[cfg(feature = "otlp")]
                protocol: crate::app::config::Protocol::default(),
                #[cfg(feature = "otlp")]
                otlp_endpoint: String::new(),
            },
            batch_size: 1000,
            flush_interval: Duration::from_millis(20),
            channel_capacity: 1000,
            cancel_token: CancellationToken::new(),
            resume_point: ResumePoint::new(self.disk.path().join("resume-point")),
        };
        ShutdownHandle::new(
            shutdown_tx.clone(),
            SignalHandler::new(shutdown_tx),
            tokio::spawn(run_processing_loop(params)),
        )
    }
}

#[tokio::test]
async fn lines_the_aggregator_refused_are_sent_after_the_next_start() {
    let host = Host::with_aggregator_that(Mood::Refuses).await;
    let forwarder = host.start_forwarder().await;
    host.docker.wait_for_reader(1).await;
    host.docker.write("held");
    host.aggregator.wait_for_a_request().await;

    forwarder.shutdown().await.unwrap();
    host.aggregator.set(Mood::Stores);
    let _forwarder = host.start_forwarder().await;
    host.docker.wait_for_reader(2).await;
    host.docker.write("later");

    let stored = host.aggregator.wait_until_stored("later").await;
    assert_eq!(stored, ["held", "later"]);
}

#[tokio::test]
async fn a_request_that_is_never_answered_does_not_outlast_the_stop() {
    let host = Host::with_aggregator_that(Mood::NeverAnswers).await;
    let forwarder = host.start_forwarder().await;
    host.docker.wait_for_reader(1).await;
    host.docker.write("held");
    host.aggregator.wait_for_a_request().await;

    forwarder.shutdown().await.unwrap();
    host.aggregator.set(Mood::Stores);
    let _forwarder = host.start_forwarder().await;
    host.docker.wait_for_reader(2).await;
    host.docker.write("later");

    let stored = host.aggregator.wait_until_stored("later").await;
    assert_eq!(stored, ["held", "later"]);
}

#[tokio::test]
async fn lines_written_while_the_forwarder_is_stopped_are_sent_after_the_next_start() {
    let host = Host::with_aggregator_that(Mood::Stores).await;
    let forwarder = host.start_forwarder().await;
    host.docker.wait_for_reader(1).await;
    host.docker.write("before the stop");
    host.aggregator.wait_until_stored("before the stop").await;

    forwarder.shutdown().await.unwrap();
    host.docker.write("while stopped");
    let _forwarder = host.start_forwarder().await;
    host.docker.wait_for_reader(2).await;
    host.docker.write("later");

    let stored = host.aggregator.wait_until_stored("later").await;
    assert_eq!(stored, ["before the stop", "while stopped", "later"]);
}

/// The first start of a container must not send the whole history Docker keeps.
#[tokio::test]
async fn a_first_start_leaves_older_lines_alone() {
    let host = Host::with_aggregator_that(Mood::Stores).await;
    host.docker.write("history");

    let _forwarder = host.start_forwarder().await;
    host.docker.wait_for_reader(1).await;
    host.docker.write("later");

    let stored = host.aggregator.wait_until_stored("later").await;
    assert_eq!(stored, ["later"]);
}
