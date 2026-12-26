//! How many `INSERT`s `ClickHouse` receives for logs, and when callers are answered.
//!
//! Runs the public `BatchWriter` against a local HTTP server standing in for
//! `ClickHouse`, so the assertions are about what the database sees.

use axum::Router;
use axum::body::Bytes;
use axum::extract::{RawQuery, State};
use clickhouse::{Client, Compression};
use rask::adapter::clickhouse::BatchWriter;
use rask::domain::{EnrichedLogEntry, LogLevel};
use rask::log_exporter::LogExporter;
use std::collections::HashMap;
use std::sync::{Arc, Mutex, PoisonError};
use std::time::Duration;
use tokio::task::{JoinHandle, JoinSet};
use tokio::time::Instant;
use tokio_util::sync::CancellationToken;

/// Long enough that "answered before the rows were stored" cannot pass by luck.
const STORE_DELAY: Duration = Duration::from_millis(50);

#[derive(Clone, Default)]
struct Received(Arc<Mutex<Vec<StoredInsert>>>);

struct StoredInsert {
    body: Bytes,
    stored_at: Instant,
}

impl Received {
    fn inserts(&self) -> usize {
        self.0.lock().unwrap_or_else(PoisonError::into_inner).len()
    }

    /// When the only insert carrying `message` was stored. Panics if the
    /// message is missing or was stored more than once.
    fn stored_at(&self, message: &str) -> Instant {
        let inserts = self.0.lock().unwrap_or_else(PoisonError::into_inner);
        let needle = message.as_bytes();
        let hits: Vec<Instant> = inserts
            .iter()
            .flat_map(|i| {
                i.body
                    .windows(needle.len())
                    .filter(|w| *w == needle)
                    .map(|_| i.stored_at)
            })
            .collect();
        assert_eq!(hits.len(), 1, "{message} must be stored exactly once");
        hits[0]
    }
}

async fn store(State(received): State<Received>, RawQuery(query): RawQuery, body: Bytes) {
    assert!(
        query.unwrap_or_default().contains("INSERT"),
        "the writer is expected to send nothing but inserts"
    );
    tokio::time::sleep(STORE_DELAY).await;
    received
        .0
        .lock()
        .unwrap_or_else(PoisonError::into_inner)
        .push(StoredInsert {
            body,
            stored_at: Instant::now(),
        });
}

struct Fixture {
    writer: Arc<BatchWriter>,
    received: Received,
    shutdown: CancellationToken,
    flush_loop: JoinHandle<()>,
}

async fn start() -> Fixture {
    let received = Received::default();
    let listener = tokio::net::TcpListener::bind("127.0.0.1:0").await.unwrap();
    let url = format!("http://{}", listener.local_addr().unwrap());
    let app = Router::new().fallback(store).with_state(received.clone());
    tokio::spawn(async move { axum::serve(listener, app).await });

    let client = Client::default()
        .with_url(url)
        .with_validation(false)
        .with_compression(Compression::None);
    let shutdown = CancellationToken::new();
    let (writer, flush_loop) = BatchWriter::spawn(client, shutdown.clone());
    // The loop's timers fire once immediately; let that pass so every test
    // starts between two flushes, as a running process does.
    tokio::time::sleep(Duration::from_millis(50)).await;
    Fixture {
        writer: Arc::new(writer),
        received,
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

/// Every insert becomes a part that `ClickHouse` has to merge into the day's
/// data, so callers a fraction of a second apart must not each cost one.
#[tokio::test]
async fn callers_close_together_share_an_insert_and_are_answered_after_it() {
    let fx = start().await;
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
            *answered_at >= fx.received.stored_at(message),
            "{message} was told its rows are safe before they were stored"
        );
    }
    // 1.2 s of callers can straddle one window boundary, never more.
    assert!(
        fx.received.inserts() <= 2,
        "10 one-row requests within 1.2 s cost {} inserts",
        fx.received.inserts()
    );
}

/// A forwarder has one request in flight at a time. If a full batch had to sit
/// out the window, a backlog would drain at one batch per window.
#[tokio::test]
async fn a_full_forwarder_batch_is_written_without_waiting() {
    let fx = start().await;
    let started = Instant::now();
    let rows: Vec<_> = (0..1000).map(|i| entry(&format!("row-{i:04}"))).collect();

    fx.writer.export_batch(rows).await.unwrap();

    assert!(
        started.elapsed() < Duration::from_secs(1),
        "a full batch waited {:?}",
        started.elapsed()
    );
    fx.received.stored_at("row-0999");
}

/// The process has a few seconds to exit. Callers still waiting for their
/// window must be written and answered at once.
#[tokio::test]
async fn shutdown_stores_and_answers_waiting_callers_at_once() {
    let fx = start().await;
    let writer = fx.writer.clone();
    let caller = tokio::spawn(async move { writer.export_batch(vec![entry("last-words")]).await });
    tokio::time::sleep(Duration::from_millis(20)).await;
    let started = Instant::now();

    fx.shutdown.cancel();

    caller.await.unwrap().unwrap();
    fx.flush_loop.await.unwrap();
    assert!(
        started.elapsed() < Duration::from_secs(1),
        "shutdown took {:?}",
        started.elapsed()
    );
    fx.received.stored_at("last-words");
}
