use axum::{Json, extract::State, http::StatusCode};
use serde::Serialize;
use tracing::error;

use crate::app::AppState;

#[derive(Debug, Serialize)]
#[serde(rename_all = "snake_case")]
pub(crate) struct HealthReport {
    status: &'static str,
    #[serde(skip_serializing_if = "Option::is_none")]
    detail: Option<String>,
}

impl HealthReport {
    fn ready() -> Self {
        Self {
            status: "ready",
            detail: None,
        }
    }

    fn degraded(detail: impl Into<String>) -> Self {
        Self {
            status: "degraded",
            detail: Some(detail.into()),
        }
    }
}

pub(crate) async fn ready(
    State(state): State<AppState>,
) -> Result<Json<HealthReport>, (StatusCode, Json<HealthReport>)> {
    state.telemetry().record_ready_probe();

    if let Err(error) = state.subworker_client().ping().await {
        error!(%error, "subworker readiness check failed");
        return Err((
            StatusCode::SERVICE_UNAVAILABLE,
            Json(HealthReport::degraded(format!("subworker: {error:#}"))),
        ));
    }

    if let Err(error) = state.news_creator_client().health_check().await {
        error!(%error, "news-creator readiness check failed");
        return Err((
            StatusCode::SERVICE_UNAVAILABLE,
            Json(HealthReport::degraded(format!("news_creator: {error:#}"))),
        ));
    }

    Ok(Json(HealthReport::ready()))
}

pub(crate) async fn live(State(state): State<AppState>) -> Json<HealthReport> {
    state.telemetry().record_live_probe();
    Json(HealthReport {
        status: "live",
        detail: None,
    })
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::{
        app::ComponentRegistry,
        config::{Config, ENV_MUTEX},
    };
    use axum::response::IntoResponse;

    #[tokio::test]
    async fn ready_failure_body_omits_internal_urls_and_error_chains() {
        let registry = std::thread::spawn(|| {
            let _lock = ENV_MUTEX
                .lock()
                .unwrap_or_else(std::sync::PoisonError::into_inner);
            let rt = tokio::runtime::Builder::new_current_thread()
                .enable_all()
                .build()
                .expect("runtime builds");
            rt.block_on(temp_env::async_with_vars(
                [
                    (
                        "RECAP_DB_DSN",
                        Some("postgres://recap:recap@localhost:5432/recap"),
                    ),
                    ("NEWS_CREATOR_BASE_URL", Some("http://127.0.0.1:2/")),
                    ("SUBWORKER_BASE_URL", Some("http://127.0.0.1:1/")),
                    ("ALT_BACKEND_BASE_URL", Some("http://127.0.0.1:3/")),
                    ("RECAP_KNOWLEDGE_EMIT", Some("false")),
                    ("RECAP_ADMIN_AUTH", Some("disabled")),
                    ("MTLS_ENFORCE", None),
                    ("MTLS_ALLOWED_PEERS", Some("disabled")),
                    ("RECAP_EVAL_LISTENER", Some("disabled")),
                    ("RECAP_CARDS_JOB", Some("disabled")),
                    ("RECAP_THEMES_ENABLED", Some("false")),
                    ("RECAP_FRESHNESS_THREE_DAY_RECAP_HOURS", Some("30")),
                    ("RECAP_FRESHNESS_TOPIC_CARDS_HOURS", Some("30")),
                    ("RECAP_FRESHNESS_MORNING_LETTER_HOURS", Some("3")),
                    ("RECAP_GENRES", Some("ai")),
                    ("RECAP_PRE_REFRESH_GRAPH_ENABLED", Some("false")),
                    (
                        "HUGGING_FACE_TOKEN_PATH",
                        Some("/tmp/test-token-which-does-not-exist"),
                    ),
                    ("TOKEN_COUNTER_ALLOW_DUMMY_FALLBACK", Some("true")),
                ],
                async {
                    let config = Config::from_env().expect("config loads");
                    ComponentRegistry::build(config)
                        .await
                        .expect("registry builds")
                },
            ))
        })
        .join()
        .expect("registry build thread succeeds");

        let resp = ready(State(AppState::new(registry))).await.into_response();
        assert_eq!(resp.status(), StatusCode::SERVICE_UNAVAILABLE);
        let body = axum::body::to_bytes(resp.into_body(), usize::MAX)
            .await
            .expect("body bytes");
        let text = String::from_utf8(body.to_vec()).expect("utf8 body");
        for forbidden in [
            "http://",
            "https://",
            "://",
            "127.0.0.1",
            "error sending request",
        ] {
            assert!(
                !text.contains(forbidden),
                "readiness failure body must not leak internal error details ({forbidden}): {text}"
            );
        }
    }
}
