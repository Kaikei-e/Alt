//! What a stand-in `ClickHouse` receives and when callers are answered, on a paused clock and an in-memory pipe.

use axum::Router;
use axum::body::Bytes;
use axum::extract::{RawQuery, State};
use axum::http::{StatusCode, Uri};
use clickhouse::{Client, Compression};
use hyper_util::client::legacy::connect::{Connected, Connection};
use hyper_util::rt::{TokioExecutor, TokioIo};
use hyper_util::service::TowerToHyperService;
use rask::adapter::clickhouse::BatchWriter;
use rask::domain::{EnrichedLogEntry, LogLevel, OTelLog};
use rask::error::AggregatorError;
use rask::log_exporter::{LogExporter, OTelExporter};
use std::collections::HashMap;
use std::io;
use std::pin::Pin;
use std::sync::atomic::{AtomicUsize, Ordering};
use std::sync::{Arc, Mutex, PoisonError};
use std::task::{Context, Poll};
use std::time::Duration;
use tokio::io::{AsyncRead, AsyncWrite, DuplexStream, ReadBuf};
use tokio::task::{JoinHandle, JoinSet};
use tokio::time::Instant;
use tokio_util::sync::CancellationToken;

/// Long enough that "answered before the rows were stored" cannot pass by luck.
const STORE_DELAY: Duration = Duration::from_millis(50);

/// What a caller that must not wait for company has to stay well under.
const WINDOW: Duration = Duration::from_secs(2);

const LEVELS: &str = "Enum8('Debug' = 0, 'Info' = 1, 'Warn' = 2, 'Error' = 3, 'Fatal' = 4)";
const LEVELS_WITHOUT_FATAL: &str = "Enum8('Debug' = 0, 'Info' = 1, 'Warn' = 2, 'Error' = 3)";

struct Pipe(DuplexStream);

impl Connection for Pipe {
    fn connected(&self) -> Connected {
        Connected::new()
    }
}

impl AsyncRead for Pipe {
    fn poll_read(
        mut self: Pin<&mut Self>,
        cx: &mut Context<'_>,
        buf: &mut ReadBuf<'_>,
    ) -> Poll<io::Result<()>> {
        Pin::new(&mut self.0).poll_read(cx, buf)
    }
}

impl AsyncWrite for Pipe {
    fn poll_write(
        mut self: Pin<&mut Self>,
        cx: &mut Context<'_>,
        buf: &[u8],
    ) -> Poll<io::Result<usize>> {
        Pin::new(&mut self.0).poll_write(cx, buf)
    }

    fn poll_flush(mut self: Pin<&mut Self>, cx: &mut Context<'_>) -> Poll<io::Result<()>> {
        Pin::new(&mut self.0).poll_flush(cx)
    }

    fn poll_shutdown(mut self: Pin<&mut Self>, cx: &mut Context<'_>) -> Poll<io::Result<()>> {
        Pin::new(&mut self.0).poll_shutdown(cx)
    }
}

struct StoredInsert {
    body: Bytes,
    stored_at: Instant,
}

/// A `ClickHouse` that describes its tables, stores inserts, and refuses requests while told to.
#[derive(Clone)]
struct Server {
    levels: &'static str,
    refusals_left: Arc<AtomicUsize>,
    stored: Arc<Mutex<Vec<StoredInsert>>>,
}

impl Server {
    fn holding(levels: &'static str) -> Self {
        Self {
            levels,
            refusals_left: Arc::default(),
            stored: Arc::default(),
        }
    }

    fn refusing(requests: usize) -> Self {
        let server = Self::holding(LEVELS);
        server.refusals_left.store(requests, Ordering::SeqCst);
        server
    }

    fn inserts(&self) -> usize {
        self.stored
            .lock()
            .unwrap_or_else(PoisonError::into_inner)
            .len()
    }

    /// When each copy of `message` was stored.
    fn stored_at(&self, message: &str) -> Vec<Instant> {
        let stored = self.stored.lock().unwrap_or_else(PoisonError::into_inner);
        let needle = message.as_bytes();
        stored
            .iter()
            .flat_map(|i| {
                i.body
                    .windows(needle.len())
                    .filter(|w| *w == needle)
                    .map(|_| i.stored_at)
            })
            .collect()
    }

    fn assert_stored_once(&self, message: &str) -> Instant {
        let copies = self.stored_at(message);
        assert_eq!(copies.len(), 1, "copies of {message} in ClickHouse");
        copies[0]
    }
}

async fn answer(
    State(server): State<Server>,
    RawQuery(query): RawQuery,
    body: Bytes,
) -> (StatusCode, Vec<u8>) {
    let refused = server
        .refusals_left
        .try_update(Ordering::SeqCst, Ordering::SeqCst, |n| n.checked_sub(1))
        .is_ok();
    if refused {
        return (StatusCode::SERVICE_UNAVAILABLE, b"starting up".to_vec());
    }
    if !query.unwrap_or_default().contains("INSERT") {
        let about_otel = String::from_utf8_lossy(&body).contains("otel_logs");
        let columns = if about_otel {
            OTEL_LOG_COLUMNS.to_vec()
        } else {
            log_columns(server.levels)
        };
        return (StatusCode::OK, describe(&columns));
    }
    tokio::time::sleep(STORE_DELAY).await;
    server
        .stored
        .lock()
        .unwrap_or_else(PoisonError::into_inner)
        .push(StoredInsert {
            body,
            stored_at: Instant::now(),
        });
    (StatusCode::OK, Vec::new())
}

fn log_columns(levels: &'static str) -> Vec<(&'static str, &'static str)> {
    vec![
        ("service_type", "LowCardinality(String)"),
        ("log_type", "LowCardinality(String)"),
        ("message", "String"),
        ("level", levels),
        ("timestamp", "DateTime64(3, 'UTC')"),
        ("stream", "LowCardinality(String)"),
        ("container_id", "String"),
        ("service_name", "LowCardinality(String)"),
        ("service_group", "LowCardinality(String)"),
        ("TraceId", "FixedString(32)"),
        ("SpanId", "FixedString(16)"),
        ("fields", "Map(String, String)"),
    ]
}

const OTEL_LOG_COLUMNS: [(&str, &str); 15] = [
    ("Timestamp", "DateTime64(9, 'UTC')"),
    ("ObservedTimestamp", "DateTime64(9, 'UTC')"),
    ("TraceId", "FixedString(32)"),
    ("SpanId", "FixedString(16)"),
    ("TraceFlags", "UInt8"),
    ("SeverityText", "LowCardinality(String)"),
    ("SeverityNumber", "UInt8"),
    ("Body", "String"),
    ("ResourceSchemaUrl", "String"),
    ("ResourceAttributes", "Map(LowCardinality(String), String)"),
    ("ScopeSchemaUrl", "String"),
    ("ScopeName", "String"),
    ("ScopeVersion", "String"),
    ("ScopeAttributes", "Map(LowCardinality(String), String)"),
    ("LogAttributes", "Map(LowCardinality(String), String)"),
];

/// The table's answer to `DESCRIBE TABLE`, which the client asks for before its first insert.
fn describe(columns: &[(&str, &str)]) -> Vec<u8> {
    let header = [
        "name",
        "type",
        "default_type",
        "default_expression",
        "comment",
        "codec_expression",
        "ttl_expression",
    ];
    let mut out = vec![7];
    let mut put = |s: &str| {
        out.push(u8::try_from(s.len()).unwrap());
        out.extend_from_slice(s.as_bytes());
    };
    for name in header {
        put(name);
    }
    for _ in header {
        put("String");
    }
    for (name, data_type) in columns {
        put(name);
        put(data_type);
        for _ in 2..header.len() {
            put("");
        }
    }
    out
}

struct Fixture {
    writer: Arc<BatchWriter>,
    server: Server,
    shutdown: CancellationToken,
    flush_loop: JoinHandle<()>,
}

impl Fixture {
    fn send(&self, entries: Vec<EnrichedLogEntry>) -> JoinHandle<Result<(), AggregatorError>> {
        let writer = self.writer.clone();
        tokio::spawn(async move { writer.export_batch(entries).await })
    }
}

async fn start(server: Server) -> Fixture {
    let app = Router::new().fallback(answer).with_state(server.clone());
    let connect = tower::service_fn(move |_: Uri| {
        let (client_end, server_end) = tokio::io::duplex(64 * 1024);
        tokio::spawn(hyper::server::conn::http1::Builder::new().serve_connection(
            TokioIo::new(server_end),
            TowerToHyperService::new(app.clone()),
        ));
        std::future::ready(Ok::<_, io::Error>(TokioIo::new(Pipe(client_end))))
    });
    let http = hyper_util::client::legacy::Client::builder(TokioExecutor::new()).build(connect);
    let client = Client::with_http_client(http)
        .with_url("http://clickhouse")
        .with_compression(Compression::None);
    let shutdown = CancellationToken::new();
    let (writer, flush_loop) = BatchWriter::spawn(client, shutdown.clone());
    // The loop's timers fire once immediately; start between two flushes, as a running process does.
    tokio::time::sleep(Duration::from_millis(50)).await;
    Fixture {
        writer: Arc::new(writer),
        server,
        shutdown,
        flush_loop,
    }
}

fn entry(message: &str) -> EnrichedLogEntry {
    EnrichedLogEntry {
        service_type: "app".to_string(),
        log_type: "plain".to_string(),
        message: message.to_string(),
        level: Some(LogLevel::Info),
        timestamp: "2026-01-15T10:30:00.000Z".to_string(),
        stream: "stdout".to_string(),
        container_id: "container-1".to_string(),
        service_name: "svc-1".to_string(),
        service_group: None,
        fields: HashMap::new(),
        method: None,
        path: None,
        status_code: None,
        response_size: None,
        ip_address: None,
        user_agent: None,
        trace_id: None,
        span_id: None,
    }
}

/// Every insert is a part `ClickHouse` has to merge, so callers close together must not each cost one.
#[tokio::test(start_paused = true)]
async fn callers_close_together_share_an_insert_and_are_answered_after_it() {
    let fx = start(Server::holding(LEVELS)).await;
    let mut callers = JoinSet::new();
    for i in 0..10 {
        let writer = fx.writer.clone();
        callers.spawn(async move {
            let message = format!("caller-{i:02}");
            writer.export_batch(vec![entry(&message)]).await.unwrap();
            (message, Instant::now())
        });
        tokio::time::sleep(Duration::from_millis(120)).await;
    }
    let answered = callers.join_all().await;

    for (message, answered_at) in &answered {
        assert!(
            *answered_at >= fx.server.assert_stored_once(message),
            "{message} was told its rows are safe before they were stored"
        );
    }
    assert_eq!(
        fx.server.inserts(),
        1,
        "inserts for 10 one-row requests within one window"
    );
}

/// A forwarder has one request in flight, so a held full batch would throttle its backlog.
#[tokio::test(start_paused = true)]
async fn a_full_forwarder_batch_is_written_without_waiting() {
    let fx = start(Server::holding(LEVELS)).await;
    let started = Instant::now();
    let rows: Vec<_> = (0..1000).map(|i| entry(&format!("row-{i:04}"))).collect();

    fx.writer.export_batch(rows).await.unwrap();

    assert!(
        started.elapsed() < WINDOW / 2,
        "a full batch waited {:?}",
        started.elapsed()
    );
    fx.server.assert_stored_once("row-0999");
}

/// The process has a few seconds to exit and must not spend them on the window.
#[tokio::test(start_paused = true)]
async fn shutdown_stores_and_answers_waiting_callers_at_once() {
    let fx = start(Server::holding(LEVELS)).await;
    let caller = fx.send(vec![entry("last-words")]);
    tokio::time::sleep(Duration::from_millis(20)).await;
    let started = Instant::now();

    fx.shutdown.cancel();

    caller.await.unwrap().unwrap();
    fx.flush_loop.await.unwrap();
    assert!(
        started.elapsed() < WINDOW / 2,
        "shutdown took {:?}",
        started.elapsed()
    );
    fx.server.assert_stored_once("last-words");
}

/// The forwarder drops its copy on Ok, so Ok for a row that was skipped loses the row.
#[tokio::test(start_paused = true)]
async fn ok_means_the_callers_own_rows_are_stored_when_clickhouse_comes_up_mid_batch() {
    let fx = start(Server::refusing(1)).await;
    let first = fx.send(vec![entry("first-sender")]);
    let second = fx.send(vec![entry("second-sender")]);

    first.await.unwrap().unwrap();
    second.await.unwrap().unwrap();

    fx.server.assert_stored_once("first-sender");
    fx.server.assert_stored_once("second-sender");
}

#[tokio::test(start_paused = true)]
async fn an_insert_clickhouse_keeps_refusing_is_reported_to_every_caller() {
    let fx = start(Server::refusing(usize::MAX)).await;
    let first = fx.send(vec![entry("first-sender")]);
    let second = fx.send(vec![entry("second-sender")]);

    assert!(first.await.unwrap().is_err());
    assert!(second.await.unwrap().is_err());
    assert_eq!(fx.server.inserts(), 0);
}

/// A row that can never be written costs its window, not the log: nobody is told Ok for it.
#[tokio::test(start_paused = true)]
async fn a_row_the_table_cannot_hold_fails_its_window_and_not_the_next() {
    let fx = start(Server::holding(LEVELS_WITHOUT_FATAL)).await;
    let neighbour = fx.send(vec![entry("neighbour")]);
    let unwritable = fx.send(vec![EnrichedLogEntry {
        level: Some(LogLevel::Fatal),
        ..entry("unwritable")
    }]);

    assert!(neighbour.await.unwrap().is_err());
    assert!(unwritable.await.unwrap().is_err());
    assert_eq!(fx.server.inserts(), 0);

    fx.send(vec![entry("neighbour")]).await.unwrap().unwrap();
    fx.server.assert_stored_once("neighbour");
}

/// A forwarder that gave up sends the same rows again, so writing them here would duplicate them.
#[tokio::test(start_paused = true)]
async fn a_caller_that_leaves_during_the_window_takes_only_its_own_rows_with_it() {
    let fx = start(Server::holding(LEVELS)).await;
    let gone = fx.send(vec![entry("gave-up")]);
    let waiting = fx.send(vec![entry("still-waiting")]);
    tokio::time::sleep(Duration::from_millis(20)).await;

    gone.abort();

    waiting.await.unwrap().unwrap();
    fx.server.assert_stored_once("still-waiting");
    assert_eq!(fx.server.stored_at("gave-up").len(), 0);
}

/// `app::run` gives the flush loop this long before the process exits.
const EXIT_BUDGET: Duration = Duration::from_secs(8);

/// Seven refusals put the loop into its longest wait, 10 s, by this time after the rows arrive.
const REFUSALS: usize = 7;
const INTO_THE_LONGEST_WAIT: Duration = Duration::from_secs(22);

fn otel_log(body: &str) -> OTelLog {
    OTelLog {
        timestamp: 1_767_225_600_000_000_000,
        observed_timestamp: 1_767_225_600_000_000_000,
        trace_id: "0".repeat(32),
        span_id: "0".repeat(16),
        trace_flags: 0,
        severity_text: "INFO".to_string(),
        severity_number: 9,
        body: body.to_string(),
        resource_schema_url: String::new(),
        resource_attributes: Arc::default(),
        scope_schema_url: String::new(),
        scope_name: String::new(),
        scope_version: String::new(),
        scope_attributes: Arc::default(),
        log_attributes: HashMap::new(),
        service_name: "svc-1".to_string(),
    }
}

/// The sender of an `OTel` row was told Ok on arrival, so nobody else holds a copy.
#[tokio::test(start_paused = true)]
async fn shutdown_during_an_outage_wait_still_stores_accepted_otel_rows() {
    let fx = start(Server::refusing(REFUSALS)).await;
    let row = otel_log("accepted-before-the-stop");
    fx.writer.export_otel_logs(vec![row]).await.unwrap();
    tokio::time::sleep(INTO_THE_LONGEST_WAIT).await;
    assert_eq!(
        fx.server.inserts(),
        0,
        "the outage must still be waited out"
    );

    fx.shutdown.cancel();

    let stopped = tokio::time::timeout(EXIT_BUDGET, fx.flush_loop).await;
    assert!(stopped.is_ok(), "still waiting when the process exits");
    fx.server.assert_stored_once("accepted-before-the-stop");
}

/// The process is killed at the end of its budget, so a loop that is still waiting never says what was lost.
#[tokio::test(start_paused = true)]
async fn shutdown_during_an_outage_that_lasts_ends_in_time_to_say_what_is_lost() {
    let fx = start(Server::refusing(usize::MAX)).await;
    let row = otel_log("never-accepted");
    fx.writer.export_otel_logs(vec![row]).await.unwrap();
    tokio::time::sleep(INTO_THE_LONGEST_WAIT).await;

    fx.shutdown.cancel();

    let stopped = tokio::time::timeout(EXIT_BUDGET, fx.flush_loop).await;
    assert!(stopped.is_ok(), "still waiting when the process exits");
}
