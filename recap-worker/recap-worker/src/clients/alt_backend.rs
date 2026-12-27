/// alt-backend:9000からの記事取得クライアント。
///
/// ページング、タイムアウト、再試行をサポートします。
use std::collections::HashMap;
use std::time::Duration;

use anyhow::{Context, Result};
use chrono::{DateTime, Utc};
use reqwest::{Client, Url};
use serde::{Deserialize, Serialize};
use tracing::{debug, warn};
use uuid::Uuid;

use crate::pipeline::tag_signal::TagSignal;

/// alt-backendから取得した記事の構造。
///
/// Connect-RPC の JSON wire format は camelCase を使うため、proto フィールドの
/// snake_case (e.g. `article_id`) は JSON 上 `articleId` として現れる。
#[derive(Debug, Clone, PartialEq, Deserialize)]
#[serde(rename_all = "camelCase")]
pub(crate) struct AltBackendTag {
    pub(crate) label: String,
    #[serde(default)]
    pub(crate) confidence: Option<f32>,
    #[serde(default)]
    pub(crate) source: Option<String>,
    #[serde(default)]
    pub(crate) updated_at: Option<DateTime<Utc>>,
}

#[derive(Debug, Clone, PartialEq, Deserialize)]
#[serde(rename_all = "camelCase")]
pub(crate) struct AltBackendArticle {
    pub(crate) article_id: String,
    pub(crate) title: Option<String>,
    #[serde(default)]
    pub(crate) fulltext: String,
    pub(crate) published_at: Option<DateTime<Utc>>,
    pub(crate) source_url: Option<String>,
    pub(crate) lang_hint: Option<String>,
    #[serde(default)]
    pub(crate) tags: Vec<AltBackendTag>,
}

/// Feed item structure returned from alt-backend ListFeedsInWindow.
#[derive(Debug, Clone, PartialEq, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct AltBackendFeed {
    pub id: String,
    #[serde(default)]
    pub title: String,
    #[serde(default)]
    pub description: Option<String>,
    #[serde(default)]
    pub website_url: String,
    #[serde(default)]
    pub pub_date: Option<DateTime<Utc>>,
    #[serde(default)]
    pub created_at: Option<DateTime<Utc>>,
    #[serde(default)]
    pub updated_at: Option<DateTime<Utc>>,
    #[serde(default)]
    pub article_id: Option<String>,
    #[serde(default)]
    pub is_read: bool,
    #[serde(default)]
    pub feed_link_id: Option<String>,
    #[serde(default)]
    pub og_image_url: Option<String>,
}

/// Response shape for ListFeedsInWindow Connect-RPC.
#[derive(Debug, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct ListFeedsInWindowResponse {
    #[serde(default)]
    pub has_more: bool,
    #[serde(default)]
    pub feeds: Vec<AltBackendFeed>,
}

/// Request shape for ListFeedsInWindow Connect-RPC.
#[derive(Debug, Serialize)]
#[serde(rename_all = "camelCase")]
struct ListFeedsInWindowRequest {
    from: String,
    to: String,
    page: i32,
    page_size: i32,
}

/// alt-backendのページング付き応答。
///
/// protojson は zero-valued フィールドを省略するため、`total`・`page`・
/// `page_size`・`has_more` は欠落した JSON でも受理できるよう
/// `#[serde(default)]` を付与する。
#[derive(Debug, Deserialize)]
#[serde(rename_all = "camelCase")]
#[allow(dead_code)] // total, page, page_size は将来使用する可能性があるため
struct RecapArticlesResponse {
    #[serde(default)]
    total: i32,
    #[serde(default)]
    page: i32,
    #[serde(default)]
    page_size: i32,
    #[serde(default)]
    has_more: bool,
    #[serde(default)]
    articles: Vec<AltBackendArticle>,
}

/// ListRecapArticles Connect-RPC リクエスト。
///
/// Connect-RPC unary は POST + JSON body で wire 化される。protojson は
/// proto field の snake_case を camelCase に変換するため、ここでも同じ
/// エンコーディングを採用する。
#[derive(Debug, Serialize)]
#[serde(rename_all = "camelCase")]
struct ListRecapArticlesRequest {
    from: String,
    to: String,
    page: i32,
    page_size: i32,
}

/// Connect-RPC ListRecapArticles RPC のフルパス
/// (service-to-service RPC なので data-hub の DataHubService に居る)。
///
/// ADR-000954 D7: 旧 `services.backend.v1.BackendInternalService` から
/// `services.datahub.v1.DataHubService` へ一本化。RPC 名と protojson の wire
/// 形状は不変で、package / service prefix だけが移る。接続先 URL
/// (`ALT_BACKEND_MTLS_URL`) は Wave 2-A で alt-data-hub へ付け替え済み。
const LIST_RECAP_ARTICLES_PATH: &str = "services.datahub.v1.DataHubService/ListRecapArticles";

/// Connect-RPC ListFeedsInWindow RPC path.
const LIST_FEEDS_IN_WINDOW_PATH: &str = "services.datahub.v1.DataHubService/ListFeedsInWindow";

/// Connect-RPC GetAllReadFeedIDs RPC path.
const GET_ALL_READ_FEED_IDS_PATH: &str = "services.datahub.v1.DataHubService/GetAllReadFeedIDs";

/// Request shape for GetAllReadFeedIDs Connect-RPC.
#[derive(Debug, Serialize)]
#[serde(rename_all = "camelCase")]
struct GetAllReadFeedIDsRequest {
    user_id: String,
    #[serde(skip_serializing_if = "Option::is_none")]
    since: Option<String>,
}

/// Response shape for GetAllReadFeedIDs Connect-RPC.
#[derive(Debug, Deserialize)]
#[serde(rename_all = "camelCase")]
struct GetAllReadFeedIDsResponse {
    #[serde(default)]
    read_feed_ids: Vec<String>,
}

/// Connect-RPC BatchGetTagsByArticleIDs RPC path. Replaces the legacy
/// tag-generator /api/v1/tags/batch surface per ADR-000241 / ADR-000397.
const BATCH_GET_TAGS_BY_ARTICLE_IDS_PATH: &str =
    "services.datahub.v1.DataHubService/BatchGetTagsByArticleIDs";

/// Server-side invariant mirrored here so the chunked loop below never
/// sends more than what the provider enforces.
const BATCH_GET_TAGS_MAX_BATCH_SIZE: usize = 1000;

/// Hard ceiling on `fetch_articles` pagination (500/page, so 100k articles).
/// Without this, a server bug that keeps returning `has_more=true` turns
/// the paging loop and `all_articles` unbounded.
const MAX_ARTICLE_FETCH_PAGES: i32 = 200;

/// Request shape for BatchGetTagsByArticleIDs. protojson uses camelCase.
#[derive(Debug, Serialize)]
#[serde(rename_all = "camelCase")]
struct BatchGetTagsByArticleIDsRequest {
    article_ids: Vec<String>,
}

/// Response shape for BatchGetTagsByArticleIDs. `items` may be absent
/// when there are no tagged articles in the batch (protojson omits
/// zero-valued fields).
#[derive(Debug, Deserialize)]
#[serde(rename_all = "camelCase")]
struct BatchGetTagsByArticleIDsResponse {
    #[serde(default)]
    items: Vec<ArticleTagsEntry>,
}

#[derive(Debug, Deserialize)]
#[serde(rename_all = "camelCase")]
struct ArticleTagsEntry {
    article_id: String,
    #[serde(default)]
    tags: Vec<ArticleTagEntry>,
}

#[derive(Debug, Deserialize)]
#[serde(rename_all = "camelCase")]
struct ArticleTagEntry {
    tag_name: String,
    #[serde(default)]
    confidence: f32,
    #[serde(default)]
    source: String,
    #[serde(default)]
    updated_at: Option<DateTime<Utc>>,
}

const MAX_ERROR_BODY_CHARS: usize = 512;

#[derive(Debug, thiserror::Error)]
#[error("alt-backend returned error status {status}: {body}")]
pub(crate) struct AltBackendStatusError {
    pub(crate) status: reqwest::StatusCode,
    pub(crate) body: String,
}

impl AltBackendStatusError {
    fn new(status: reqwest::StatusCode, raw_body: &str) -> Self {
        let body: String = raw_body.chars().take(MAX_ERROR_BODY_CHARS).collect();
        Self { status, body }
    }
}

/// alt-backendクライアントの設定。
#[derive(Debug, Clone)]
pub(crate) struct AltBackendConfig {
    pub(crate) base_url: String,
    pub(crate) connect_timeout: Duration,
    pub(crate) total_timeout: Duration,
}

/// alt-backendとの通信を管理するクライアント。
#[derive(Debug, Clone)]
pub(crate) struct AltBackendClient {
    client: Client,
    base_url: Url,
}

impl AltBackendClient {
    /// 新しいalt-backendクライアントを作成する。
    ///
    /// # Errors
    /// URLのパースまたはHTTPクライアントの構築に失敗した場合はエラーを返します。
    pub(crate) fn new(config: AltBackendConfig) -> Result<Self> {
        let client = Client::builder()
            .connect_timeout(config.connect_timeout)
            .timeout(config.total_timeout)
            .build()
            .context("failed to build alt-backend HTTP client")?;
        Self::new_with_client(config, client)
    }

    /// 外部で構築済みの `reqwest::Client` を用いてクライアントを作成する。
    /// mTLS 経路では、identity と root cert を既に反映した client を注入する。
    ///
    /// # Errors
    /// URL のパースに失敗した場合はエラーを返します。
    pub(crate) fn new_with_client(config: AltBackendConfig, client: Client) -> Result<Self> {
        let base_url = Url::parse(&config.base_url).context("invalid alt-backend base URL")?;
        Ok(Self { client, base_url })
    }

    /// 指定された期間の記事を全件取得する。
    ///
    /// ページングを自動的に処理し、すべての記事を返します。
    ///
    /// # Arguments
    /// * `from` - 取得開始日時
    /// * `to` - 取得終了日時
    ///
    /// # Errors
    /// HTTPリクエストまたはレスポンスのパースに失敗した場合はエラーを返します。
    pub(crate) async fn fetch_articles(
        &self,
        from: DateTime<Utc>,
        to: DateTime<Utc>,
    ) -> Result<Vec<AltBackendArticle>> {
        let mut all_articles = Vec::new();
        let mut current_page = 1;

        loop {
            debug!(page = current_page, "fetching articles page");

            let response = self.fetch_page(from, to, current_page).await?;
            let articles_count = response.articles.len();

            all_articles.extend(response.articles);

            debug!(
                page = current_page,
                articles = articles_count,
                total = all_articles.len(),
                has_more = response.has_more,
                "fetched articles page"
            );

            if !response.has_more {
                break;
            }

            if current_page >= MAX_ARTICLE_FETCH_PAGES {
                warn!(
                    pages_fetched = current_page,
                    articles_so_far = all_articles.len(),
                    "reached max page limit for fetch_articles; stopping early instead of paging forever"
                );
                break;
            }

            current_page += 1;
        }

        Ok(all_articles)
    }

    /// 記事IDの配列に紐づくタグをバッチ取得する (Connect-RPC unary, JSON body)。
    ///
    /// 旧 tag-generator `/api/v1/tags/batch` の置き換え (ADR-000241 /
    /// ADR-000397)。alt-backend を唯一のデータオーナーとして、articles /
    /// article_tags / feed_tags JOIN を alt-backend 側で実行する。
    ///
    /// 空入力では HTTP 呼び出しを行わず空 map を返す。1000件を超える ids
    /// は `BATCH_GET_TAGS_MAX_BATCH_SIZE` チャンクで分割送信する。
    ///
    /// # Errors
    /// HTTP リクエストまたはレスポンスのデシリアライズに失敗した場合。
    pub(crate) async fn batch_get_tags_by_article_ids(
        &self,
        article_ids: &[String],
    ) -> Result<HashMap<String, Vec<TagSignal>>> {
        if article_ids.is_empty() {
            return Ok(HashMap::new());
        }

        let url = self
            .base_url
            .join(BATCH_GET_TAGS_BY_ARTICLE_IDS_PATH)
            .context("failed to build batch tags Connect-RPC URL")?;

        let mut result: HashMap<String, Vec<TagSignal>> = HashMap::new();

        for chunk in article_ids.chunks(BATCH_GET_TAGS_MAX_BATCH_SIZE) {
            debug!(
                chunk_size = chunk.len(),
                total = article_ids.len(),
                "fetching tags in batch chunk via alt-backend"
            );

            let body = BatchGetTagsByArticleIDsRequest {
                article_ids: chunk.to_vec(),
            };

            // Auth is established at the TLS transport layer (mTLS).
            let response = self
                .client
                .post(url.clone())
                .header("Content-Type", "application/json")
                .json(&body)
                .send()
                .await
                .context("alt-backend batch tags request failed")?;

            let status = response.status();
            if !status.is_success() {
                let error_body = response.text().await.unwrap_or_default();
                return Err(AltBackendStatusError::new(status, &error_body).into());
            }

            let batch: BatchGetTagsByArticleIDsResponse = response
                .json()
                .await
                .context("failed to deserialize alt-backend batch tags response")?;

            for entry in batch.items {
                let signals: Vec<TagSignal> = entry
                    .tags
                    .into_iter()
                    .map(|t| {
                        let source = if t.source.is_empty() {
                            None
                        } else {
                            Some(t.source)
                        };
                        TagSignal::new(t.tag_name, t.confidence, source, t.updated_at)
                    })
                    .collect();
                result.insert(entry.article_id, signals);
            }
        }

        debug!(
            count = result.len(),
            total_requested = article_ids.len(),
            "fetched tags for articles via alt-backend",
        );
        Ok(result)
    }

    /// 単一ページの記事を取得する (Connect-RPC unary, JSON body)。
    async fn fetch_page(
        &self,
        from: DateTime<Utc>,
        to: DateTime<Utc>,
        page: i32,
    ) -> Result<RecapArticlesResponse> {
        let url = self
            .base_url
            .join(LIST_RECAP_ARTICLES_PATH)
            .context("failed to build recap articles Connect-RPC URL")?;

        let body = ListRecapArticlesRequest {
            from: from.to_rfc3339(),
            to: to.to_rfc3339(),
            page,
            page_size: 500,
        };

        // Auth is established at the TLS transport layer (mTLS).
        let response = self
            .client
            .post(url)
            .header("Content-Type", "application/json")
            .json(&body)
            .send()
            .await
            .context("alt-backend articles request failed")?;

        let status = response.status();

        if !status.is_success() {
            let error_body = response.text().await.unwrap_or_default();
            return Err(AltBackendStatusError::new(status, &error_body).into());
        }

        response
            .json::<RecapArticlesResponse>()
            .await
            .context("failed to deserialize alt-backend articles response")
    }

    /// List feeds in window (Connect-RPC unary, JSON body).
    pub(crate) async fn list_feeds_in_window(
        &self,
        from: DateTime<Utc>,
        to: DateTime<Utc>,
        page: i32,
        page_size: i32,
    ) -> Result<ListFeedsInWindowResponse> {
        let url = self
            .base_url
            .join(LIST_FEEDS_IN_WINDOW_PATH)
            .context("failed to build list feeds in window Connect-RPC URL")?;

        let body = ListFeedsInWindowRequest {
            from: from.to_rfc3339(),
            to: to.to_rfc3339(),
            page,
            page_size,
        };

        let response = self
            .client
            .post(url)
            .header("Content-Type", "application/json")
            .json(&body)
            .send()
            .await
            .context("alt-backend list feeds in window request failed")?;

        let status = response.status();
        if !status.is_success() {
            let error_body = response.text().await.unwrap_or_default();
            anyhow::bail!("alt-backend returned error status {status}: {error_body}");
        }

        response
            .json::<ListFeedsInWindowResponse>()
            .await
            .context("failed to deserialize alt-backend list feeds in window response")
    }

    /// Fetch all feeds in window by splitting the requested range into consecutive
    /// half-open sub-ranges of at most 7 days, paginating each until has_more is false (page_size 500),
    /// and concatenating in order.
    ///
    /// The result is ordered oldest-chunk-first, preserving the provider's per-chunk order
    /// (`created_at` DESC) within each chunk, rather than being globally chronological.
    pub(crate) async fn fetch_all_feeds_in_window(
        &self,
        from: DateTime<Utc>,
        to: DateTime<Utc>,
    ) -> Result<Vec<AltBackendFeed>> {
        const MAX_CHUNK_DAYS: i64 = 7;
        let chunk_duration = chrono::Duration::days(MAX_CHUNK_DAYS);

        let mut chunks = Vec::new();
        let mut cur = from;
        while cur < to {
            let next = (cur + chunk_duration).min(to);
            chunks.push((cur, next));
            cur = next;
        }

        let mut all_feeds = Vec::new();

        for (chunk_from, chunk_to) in chunks {
            let mut current_page = 1;

            loop {
                debug!(
                    from = %chunk_from,
                    to = %chunk_to,
                    page = current_page,
                    "fetching feeds in window page"
                );

                let response = self
                    .list_feeds_in_window(chunk_from, chunk_to, current_page, 500)
                    .await?;
                let feeds_count = response.feeds.len();

                all_feeds.extend(response.feeds);

                debug!(
                    from = %chunk_from,
                    to = %chunk_to,
                    page = current_page,
                    feeds = feeds_count,
                    total = all_feeds.len(),
                    has_more = response.has_more,
                    "fetched feeds in window page"
                );

                if !response.has_more {
                    break;
                }

                if current_page >= MAX_ARTICLE_FETCH_PAGES {
                    anyhow::bail!(
                        "reached max page limit ({}) for fetch_all_feeds_in_window with more items remaining in chunk [{} to {}) (feeds so far: {})",
                        MAX_ARTICLE_FETCH_PAGES,
                        chunk_from,
                        chunk_to,
                        all_feeds.len()
                    );
                }

                current_page += 1;
            }
        }

        Ok(all_feeds)
    }

    /// Fetch all read feed IDs, optionally filtered by `since` timestamp.
    pub(crate) async fn get_all_read_feed_ids(
        &self,
        user_id: Uuid,
        since: Option<DateTime<Utc>>,
    ) -> Result<Vec<Uuid>> {
        let url = self
            .base_url
            .join(GET_ALL_READ_FEED_IDS_PATH)
            .context("failed to build GetAllReadFeedIDs Connect-RPC URL")?;

        let body = GetAllReadFeedIDsRequest {
            user_id: user_id.to_string(),
            since: since.map(|dt| dt.to_rfc3339()),
        };

        let response = self
            .client
            .post(url)
            .header("Content-Type", "application/json")
            .json(&body)
            .send()
            .await
            .context("alt-backend GetAllReadFeedIDs request failed")?;

        let status = response.status();
        if !status.is_success() {
            let error_body = response.text().await.unwrap_or_default();
            anyhow::bail!(
                "alt-backend GetAllReadFeedIDs returned error status {status}: {error_body}"
            );
        }

        let resp = response
            .json::<GetAllReadFeedIDsResponse>()
            .await
            .context("failed to deserialize alt-backend GetAllReadFeedIDs response")?;

        let mut read_uuids = Vec::with_capacity(resp.read_feed_ids.len());
        for id_str in resp.read_feed_ids {
            let u = Uuid::parse_str(&id_str).map_err(|e| {
                anyhow::anyhow!("contract violation: unparseable read feed id '{id_str}': {e}")
            })?;
            read_uuids.push(u);
        }

        Ok(read_uuids)
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use wiremock::matchers::{body_json, method, path};
    use wiremock::{Mock, MockServer, ResponseTemplate};

    fn test_config(base_url: String) -> AltBackendConfig {
        AltBackendConfig {
            base_url,
            connect_timeout: Duration::from_secs(3),
            total_timeout: Duration::from_secs(30),
        }
    }

    const RPC_PATH: &str = "/services.datahub.v1.DataHubService/ListRecapArticles";
    const BATCH_TAGS_RPC_PATH: &str =
        "/services.datahub.v1.DataHubService/BatchGetTagsByArticleIDs";

    #[tokio::test]
    async fn fetch_articles_returns_single_page() {
        let server = MockServer::start().await;
        let from = Utc::now();
        let to = Utc::now();

        // Connect-RPC JSON uses camelCase for proto snake_case fields.
        let body = serde_json::json!({
            "range": {
                "from": from.to_rfc3339(),
                "to": to.to_rfc3339()
            },
            "total": 1,
            "page": 1,
            "pageSize": 500,
            "hasMore": false,
            "articles": [
                {
                    "articleId": "art-1",
                    "title": "Article 1",
                    "fulltext": "Content 1",
                    "publishedAt": "2025-01-01T00:00:00Z",
                    "sourceUrl": "https://example.com/1",
                    "langHint": "en"
                }
            ]
        });

        Mock::given(method("POST"))
            .and(path(RPC_PATH))
            .respond_with(ResponseTemplate::new(200).set_body_json(body))
            .mount(&server)
            .await;

        let client = AltBackendClient::new(test_config(server.uri())).expect("client should build");
        let articles = client
            .fetch_articles(from, to)
            .await
            .expect("fetch should succeed");

        assert_eq!(articles.len(), 1);
        assert_eq!(articles[0].article_id, "art-1");
        assert_eq!(articles[0].title.as_deref(), Some("Article 1"));
    }

    #[tokio::test]
    async fn fetch_articles_paginates_multiple_pages() {
        let server = MockServer::start().await;
        let from = Utc::now();
        let to = Utc::now();

        let body1 = serde_json::json!({
            "range": {"from": from.to_rfc3339(), "to": to.to_rfc3339()},
            "total": 2,
            "page": 1,
            "pageSize": 1,
            "hasMore": true,
            "articles": [{"articleId": "art-1", "title": "Article 1", "fulltext": "C1", "publishedAt": null, "sourceUrl": null, "langHint": "en"}]
        });

        let expected_req1 = serde_json::json!({
            "from": from.to_rfc3339(),
            "to": to.to_rfc3339(),
            "page": 1,
            "pageSize": 500,
        });

        Mock::given(method("POST"))
            .and(path(RPC_PATH))
            .and(body_json(&expected_req1))
            .respond_with(ResponseTemplate::new(200).set_body_json(body1))
            .mount(&server)
            .await;

        let body2 = serde_json::json!({
            "range": {"from": from.to_rfc3339(), "to": to.to_rfc3339()},
            "total": 2,
            "page": 2,
            "pageSize": 1,
            "hasMore": false,
            "articles": [{"articleId": "art-2", "title": "Article 2", "fulltext": "C2", "publishedAt": null, "sourceUrl": null, "langHint": "ja"}]
        });

        let expected_req2 = serde_json::json!({
            "from": from.to_rfc3339(),
            "to": to.to_rfc3339(),
            "page": 2,
            "pageSize": 500,
        });

        Mock::given(method("POST"))
            .and(path(RPC_PATH))
            .and(body_json(&expected_req2))
            .respond_with(ResponseTemplate::new(200).set_body_json(body2))
            .mount(&server)
            .await;

        let client = AltBackendClient::new(test_config(server.uri())).expect("client should build");
        let articles = client
            .fetch_articles(from, to)
            .await
            .expect("fetch should succeed");

        assert_eq!(articles.len(), 2);
        assert_eq!(articles[0].article_id, "art-1");
        assert_eq!(articles[1].article_id, "art-2");
    }

    #[tokio::test]
    async fn batch_get_tags_by_article_ids_returns_tags() {
        let server = MockServer::start().await;

        let expected_req = serde_json::json!({
            "articleIds": ["a1", "a2"]
        });

        let body = serde_json::json!({
            "items": [
                {
                    "articleId": "a1",
                    "tags": [
                        {
                            "tagName": "technology",
                            "confidence": 0.95,
                            "source": "ml_model",
                            "updatedAt": "2026-03-26T00:00:00Z"
                        }
                    ]
                },
                {
                    "articleId": "a2",
                    "tags": [
                        {
                            "tagName": "ai",
                            "confidence": 0.9,
                            "source": "",
                            "updatedAt": "2026-03-26T00:00:00Z"
                        }
                    ]
                }
            ]
        });

        Mock::given(method("POST"))
            .and(path(BATCH_TAGS_RPC_PATH))
            .and(body_json(&expected_req))
            .respond_with(ResponseTemplate::new(200).set_body_json(body))
            .mount(&server)
            .await;

        let client = AltBackendClient::new(test_config(server.uri())).expect("client should build");
        let tags = client
            .batch_get_tags_by_article_ids(&["a1".to_string(), "a2".to_string()])
            .await
            .expect("batch tags should succeed");

        assert_eq!(tags.len(), 2);
        let a1 = tags.get("a1").expect("a1 present");
        assert_eq!(a1.len(), 1);
        assert_eq!(a1[0].label, "technology");
        assert!((a1[0].confidence - 0.95).abs() < 1e-4);
        assert_eq!(a1[0].source.as_deref(), Some("ml_model"));

        let a2 = tags.get("a2").expect("a2 present");
        assert_eq!(a2.len(), 1);
        // Empty source string collapses to None to match the existing
        // TagSignal semantics used by alt-backend ListRecapArticles tags.
        assert_eq!(a2[0].source, None);
    }

    #[tokio::test]
    async fn batch_get_tags_by_article_ids_handles_empty_list() {
        let client = AltBackendClient::new(test_config("http://localhost:0".to_string()))
            .expect("client should build");
        let tags = client
            .batch_get_tags_by_article_ids(&[])
            .await
            .expect("empty call short-circuits");
        assert!(tags.is_empty());
    }

    #[tokio::test]
    async fn batch_get_tags_by_article_ids_propagates_server_error() {
        let server = MockServer::start().await;
        Mock::given(method("POST"))
            .and(path(BATCH_TAGS_RPC_PATH))
            .respond_with(ResponseTemplate::new(500).set_body_string("boom"))
            .mount(&server)
            .await;

        let client = AltBackendClient::new(test_config(server.uri())).expect("client should build");
        let err = client
            .batch_get_tags_by_article_ids(&["a1".to_string()])
            .await
            .expect_err("should fail on 500");
        assert!(err.to_string().contains("error status"));
    }

    #[tokio::test]
    async fn fetch_all_feeds_in_window_returns_single_page() {
        let server = MockServer::start().await;
        let from = Utc::now();
        let to = Utc::now();

        let body = serde_json::json!({
            "total": 1,
            "page": 1,
            "pageSize": 500,
            "hasMore": false,
            "feeds": [
                {
                    "id": "feed-001",
                    "title": "Example headline",
                    "description": "<p>Example lede.</p>",
                    "websiteUrl": "https://example.com/post",
                    "pubDate": "2026-03-20T12:00:00Z",
                    "createdAt": "2026-03-20T12:05:00Z",
                    "updatedAt": "2026-03-20T12:05:00Z",
                    "articleId": "art-001",
                    "isRead": false,
                    "feedLinkId": "link-001",
                    "ogImageUrl": "https://example.com/image.png"
                }
            ]
        });

        Mock::given(method("POST"))
            .and(path(format!("/{LIST_FEEDS_IN_WINDOW_PATH}")))
            .respond_with(ResponseTemplate::new(200).set_body_json(body))
            .mount(&server)
            .await;

        let client = AltBackendClient::new(test_config(server.uri())).expect("client should build");
        let feeds = client
            .fetch_all_feeds_in_window(from, to)
            .await
            .expect("fetch should succeed");

        assert_eq!(feeds.len(), 1);
        assert_eq!(feeds[0].id, "feed-001");
        assert_eq!(feeds[0].title, "Example headline");
        assert_eq!(feeds[0].website_url, "https://example.com/post");
    }

    #[tokio::test]
    async fn fetch_all_feeds_in_window_paginates_multiple_pages() {
        let server = MockServer::start().await;
        let from = Utc::now();
        let to = Utc::now();

        let body1 = serde_json::json!({
            "total": 2,
            "page": 1,
            "pageSize": 500,
            "hasMore": true,
            "feeds": [
                {
                    "id": "feed-001",
                    "title": "Headline 1",
                    "description": "<p>Lede 1</p>",
                    "websiteUrl": "https://example.com/1",
                    "isRead": false
                }
            ]
        });

        let body2 = serde_json::json!({
            "total": 2,
            "page": 2,
            "pageSize": 500,
            "hasMore": false,
            "feeds": [
                {
                    "id": "feed-002",
                    "title": "Headline 2",
                    "description": "<p>Lede 2</p>",
                    "websiteUrl": "https://example.com/2",
                    "isRead": true
                }
            ]
        });

        let req1 = serde_json::json!({
            "from": from.to_rfc3339(),
            "to": to.to_rfc3339(),
            "page": 1,
            "pageSize": 500,
        });

        let req2 = serde_json::json!({
            "from": from.to_rfc3339(),
            "to": to.to_rfc3339(),
            "page": 2,
            "pageSize": 500,
        });

        Mock::given(method("POST"))
            .and(path(format!("/{LIST_FEEDS_IN_WINDOW_PATH}")))
            .and(body_json(&req1))
            .respond_with(ResponseTemplate::new(200).set_body_json(body1))
            .mount(&server)
            .await;

        Mock::given(method("POST"))
            .and(path(format!("/{LIST_FEEDS_IN_WINDOW_PATH}")))
            .and(body_json(&req2))
            .respond_with(ResponseTemplate::new(200).set_body_json(body2))
            .mount(&server)
            .await;

        let client = AltBackendClient::new(test_config(server.uri())).expect("client should build");
        let feeds = client
            .fetch_all_feeds_in_window(from, to)
            .await
            .expect("fetch should succeed");

        assert_eq!(feeds.len(), 2);
        assert_eq!(feeds[0].id, "feed-001");
        assert_eq!(feeds[1].id, "feed-002");
    }

    /// The provider's JSON leaves out empty strings.
    #[tokio::test]
    async fn a_feed_without_title_or_url_does_not_fail_the_window() {
        let server = MockServer::start().await;
        Mock::given(method("POST"))
            .and(path(format!("/{LIST_FEEDS_IN_WINDOW_PATH}")))
            .respond_with(ResponseTemplate::new(200).set_body_json(serde_json::json!({
                "feeds": [
                    { "id": "feed-001", "title": "Headline", "websiteUrl": "https://example.com/1" },
                    { "id": "feed-002", "websiteUrl": "https://example.com/2" },
                    { "id": "feed-003", "title": "No link" },
                ]
            })))
            .mount(&server)
            .await;

        let client = AltBackendClient::new(test_config(server.uri())).expect("client should build");
        let feeds = client
            .fetch_all_feeds_in_window(Utc::now(), Utc::now())
            .await
            .expect("fetch should succeed");

        let read: Vec<(&str, &str, &str)> = feeds
            .iter()
            .map(|f| (f.id.as_str(), f.title.as_str(), f.website_url.as_str()))
            .collect();
        assert_eq!(
            read,
            [
                ("feed-001", "Headline", "https://example.com/1"),
                ("feed-002", "", "https://example.com/2"),
                ("feed-003", "No link", ""),
            ]
        );
    }

    #[tokio::test]
    async fn an_article_without_a_body_does_not_fail_the_window() {
        let server = MockServer::start().await;
        Mock::given(method("POST"))
            .and(path(RPC_PATH))
            .respond_with(ResponseTemplate::new(200).set_body_json(serde_json::json!({
                "articles": [
                    { "articleId": "art-1", "fulltext": "Content 1" },
                    { "articleId": "art-2" },
                ]
            })))
            .mount(&server)
            .await;

        let client = AltBackendClient::new(test_config(server.uri())).expect("client should build");
        let articles = client
            .fetch_articles(Utc::now(), Utc::now())
            .await
            .expect("fetch should succeed");

        let read: Vec<(&str, &str)> = articles
            .iter()
            .map(|a| (a.article_id.as_str(), a.fulltext.as_str()))
            .collect();
        assert_eq!(read, [("art-1", "Content 1"), ("art-2", "")]);
    }

    #[tokio::test]
    async fn get_all_read_feed_ids_returns_uuids_with_since() {
        let server = MockServer::start().await;
        let user_id = Uuid::new_v4();
        let since = Utc::now();

        let id1 = Uuid::new_v4();
        let id2 = Uuid::new_v4();

        let body = serde_json::json!({
            "readFeedIds": [id1.to_string(), id2.to_string()]
        });

        let expected_req = serde_json::json!({
            "userId": user_id.to_string(),
            "since": since.to_rfc3339()
        });

        Mock::given(method("POST"))
            .and(path(format!("/{GET_ALL_READ_FEED_IDS_PATH}")))
            .and(body_json(&expected_req))
            .respond_with(ResponseTemplate::new(200).set_body_json(body))
            .mount(&server)
            .await;

        let client = AltBackendClient::new(test_config(server.uri())).expect("client should build");
        let read_ids = client
            .get_all_read_feed_ids(user_id, Some(since))
            .await
            .expect("fetch should succeed");

        assert_eq!(read_ids.len(), 2);
        assert_eq!(read_ids[0], id1);
        assert_eq!(read_ids[1], id2);
    }

    #[tokio::test]
    async fn get_all_read_feed_ids_unparseable_uuid_fails_loud() {
        let server = MockServer::start().await;
        let user_id = Uuid::new_v4();

        let body = serde_json::json!({
            "readFeedIds": ["invalid-uuid"]
        });

        Mock::given(method("POST"))
            .and(path(format!("/{GET_ALL_READ_FEED_IDS_PATH}")))
            .respond_with(ResponseTemplate::new(200).set_body_json(body))
            .mount(&server)
            .await;

        let client = AltBackendClient::new(test_config(server.uri())).expect("client should build");
        let err = client
            .get_all_read_feed_ids(user_id, None)
            .await
            .unwrap_err();
        assert!(
            err.to_string()
                .contains("contract violation: unparseable read feed id")
        );
    }

    #[tokio::test]
    async fn get_all_read_feed_ids_handles_empty_response() {
        let server = MockServer::start().await;
        let user_id = Uuid::new_v4();

        let body = serde_json::json!({
            "readFeedIds": []
        });

        Mock::given(method("POST"))
            .and(path(format!("/{GET_ALL_READ_FEED_IDS_PATH}")))
            .respond_with(ResponseTemplate::new(200).set_body_json(body))
            .mount(&server)
            .await;

        let client = AltBackendClient::new(test_config(server.uri())).expect("client should build");
        let read_ids = client
            .get_all_read_feed_ids(user_id, None)
            .await
            .expect("fetch should succeed");

        assert!(read_ids.is_empty());
    }

    #[tokio::test]
    async fn fetch_all_feeds_in_window_chunked_30_days_produces_5_contiguous_subranges() {
        let server = MockServer::start().await;
        let from = DateTime::parse_from_rfc3339("2026-03-01T00:00:00Z")
            .unwrap()
            .with_timezone(&Utc);
        let to = DateTime::parse_from_rfc3339("2026-03-31T00:00:00Z")
            .unwrap()
            .with_timezone(&Utc);

        // Expected 5 contiguous chunks:
        // Chunk 0: [2026-03-01T00:00:00Z, 2026-03-08T00:00:00Z) (7 days)
        // Chunk 1: [2026-03-08T00:00:00Z, 2026-03-15T00:00:00Z) (7 days)
        // Chunk 2: [2026-03-15T00:00:00Z, 2026-03-22T00:00:00Z) (7 days)
        // Chunk 3: [2026-03-22T00:00:00Z, 2026-03-29T00:00:00Z) (7 days)
        // Chunk 4: [2026-03-29T00:00:00Z, 2026-03-31T00:00:00Z) (2 days)
        let chunk_boundaries = [
            (from, from + chrono::Duration::days(7)),
            (
                from + chrono::Duration::days(7),
                from + chrono::Duration::days(14),
            ),
            (
                from + chrono::Duration::days(14),
                from + chrono::Duration::days(21),
            ),
            (
                from + chrono::Duration::days(21),
                from + chrono::Duration::days(28),
            ),
            (from + chrono::Duration::days(28), to),
        ];

        for (i, (c_from, c_to)) in chunk_boundaries.iter().enumerate() {
            let req_matcher = serde_json::json!({
                "from": c_from.to_rfc3339(),
                "to": c_to.to_rfc3339(),
                "page": 1,
                "pageSize": 500,
            });

            let resp_body = serde_json::json!({
                "total": 1,
                "page": 1,
                "pageSize": 500,
                "hasMore": false,
                "feeds": [
                    {
                        "id": format!("feed-chunk-{i}"),
                        "title": format!("Headline chunk {i}"),
                        "description": format!("<p>Lede chunk {i}</p>"),
                        "websiteUrl": format!("https://example.com/chunk-{i}"),
                        "isRead": false
                    }
                ]
            });

            Mock::given(method("POST"))
                .and(path(format!("/{LIST_FEEDS_IN_WINDOW_PATH}")))
                .and(body_json(&req_matcher))
                .respond_with(ResponseTemplate::new(200).set_body_json(resp_body))
                .mount(&server)
                .await;
        }

        let client = AltBackendClient::new(test_config(server.uri())).expect("client should build");
        let feeds = client
            .fetch_all_feeds_in_window(from, to)
            .await
            .expect("fetch should succeed");

        // Verify all 5 chunks are concatenated in order
        assert_eq!(feeds.len(), 5);
        for (i, feed) in feeds.iter().enumerate() {
            assert_eq!(feed.id, format!("feed-chunk-{i}"));
            assert_eq!(feed.title, format!("Headline chunk {i}"));
            assert_eq!(feed.website_url, format!("https://example.com/chunk-{i}"));
        }

        // Verify exactly 5 requests with contiguous boundaries
        let requests = server.received_requests().await.unwrap();
        assert_eq!(
            requests.len(),
            5,
            "expected 5 sub-range requests for 30-day range"
        );

        let mut prev_to: Option<String> = None;
        for (i, req) in requests.iter().enumerate() {
            let body: serde_json::Value = req.body_json().unwrap();
            let req_from = body["from"].as_str().unwrap();
            let req_to = body["to"].as_str().unwrap();

            if i == 0 {
                assert_eq!(req_from, from.to_rfc3339());
            } else {
                assert_eq!(
                    req_from,
                    prev_to.as_deref().unwrap(),
                    "chunk {i} boundary must match preceding chunk end"
                );
            }
            if i == 4 {
                assert_eq!(req_to, to.to_rfc3339());
            }

            let start_dt = DateTime::parse_from_rfc3339(req_from)
                .unwrap()
                .with_timezone(&Utc);
            let end_dt = DateTime::parse_from_rfc3339(req_to)
                .unwrap()
                .with_timezone(&Utc);
            assert!(
                (end_dt - start_dt) <= chrono::Duration::days(7),
                "sub-range must be at most 7 days"
            );

            prev_to = Some(req_to.to_string());
        }
    }

    #[tokio::test]
    async fn fetch_all_feeds_in_window_3_days_produces_single_request() {
        let server = MockServer::start().await;
        let from = DateTime::parse_from_rfc3339("2026-03-01T00:00:00Z")
            .unwrap()
            .with_timezone(&Utc);
        let to = DateTime::parse_from_rfc3339("2026-03-04T00:00:00Z")
            .unwrap()
            .with_timezone(&Utc);

        let req_matcher = serde_json::json!({
            "from": from.to_rfc3339(),
            "to": to.to_rfc3339(),
            "page": 1,
            "pageSize": 500,
        });

        let resp_body = serde_json::json!({
            "total": 1,
            "page": 1,
            "pageSize": 500,
            "hasMore": false,
            "feeds": [
                {
                    "id": "feed-single",
                    "title": "Headline single",
                    "description": "<p>Lede single</p>",
                    "websiteUrl": "https://example.com/single",
                    "isRead": false
                }
            ]
        });

        Mock::given(method("POST"))
            .and(path(format!("/{LIST_FEEDS_IN_WINDOW_PATH}")))
            .and(body_json(&req_matcher))
            .respond_with(ResponseTemplate::new(200).set_body_json(resp_body))
            .mount(&server)
            .await;

        let client = AltBackendClient::new(test_config(server.uri())).expect("client should build");
        let feeds = client
            .fetch_all_feeds_in_window(from, to)
            .await
            .expect("fetch should succeed");

        assert_eq!(feeds.len(), 1);
        assert_eq!(feeds[0].id, "feed-single");

        let requests = server.received_requests().await.unwrap();
        assert_eq!(requests.len(), 1, "expected single request for 3-day range");
        let req_body: serde_json::Value = requests[0].body_json().unwrap();
        assert_eq!(req_body["from"].as_str().unwrap(), from.to_rfc3339());
        assert_eq!(req_body["to"].as_str().unwrap(), to.to_rfc3339());
    }

    #[tokio::test]
    async fn fetch_all_feeds_in_window_exactly_7_days_produces_single_request() {
        let server = MockServer::start().await;
        let from = DateTime::parse_from_rfc3339("2026-03-01T00:00:00Z")
            .unwrap()
            .with_timezone(&Utc);
        let to = DateTime::parse_from_rfc3339("2026-03-08T00:00:00Z")
            .unwrap()
            .with_timezone(&Utc);

        let req_matcher = serde_json::json!({
            "from": from.to_rfc3339(),
            "to": to.to_rfc3339(),
            "page": 1,
            "pageSize": 500,
        });

        let resp_body = serde_json::json!({
            "total": 1,
            "page": 1,
            "pageSize": 500,
            "hasMore": false,
            "feeds": [
                {
                    "id": "feed-7d",
                    "title": "Headline 7d",
                    "description": "<p>Lede 7d</p>",
                    "websiteUrl": "https://example.com/7d",
                    "isRead": false
                }
            ]
        });

        Mock::given(method("POST"))
            .and(path(format!("/{LIST_FEEDS_IN_WINDOW_PATH}")))
            .and(body_json(&req_matcher))
            .respond_with(ResponseTemplate::new(200).set_body_json(resp_body))
            .mount(&server)
            .await;

        let client = AltBackendClient::new(test_config(server.uri())).expect("client should build");
        let feeds = client
            .fetch_all_feeds_in_window(from, to)
            .await
            .expect("fetch should succeed");

        assert_eq!(feeds.len(), 1);
        assert_eq!(feeds[0].id, "feed-7d");

        let requests = server.received_requests().await.unwrap();
        assert_eq!(
            requests.len(),
            1,
            "expected single request for exactly 7-day range"
        );
        let req_body: serde_json::Value = requests[0].body_json().unwrap();
        assert_eq!(req_body["from"].as_str().unwrap(), from.to_rfc3339());
        assert_eq!(req_body["to"].as_str().unwrap(), to.to_rfc3339());
    }

    #[tokio::test]
    async fn fetch_all_feeds_in_window_7_days_plus_1_second_produces_two_contiguous_requests() {
        let server = MockServer::start().await;
        let from = DateTime::parse_from_rfc3339("2026-03-01T00:00:00Z")
            .unwrap()
            .with_timezone(&Utc);
        let mid = from + chrono::Duration::days(7);
        let to = mid + chrono::Duration::seconds(1);

        // Chunk 1: [from, mid)
        let req_matcher_1 = serde_json::json!({
            "from": from.to_rfc3339(),
            "to": mid.to_rfc3339(),
            "page": 1,
            "pageSize": 500,
        });
        let resp_body_1 = serde_json::json!({
            "total": 1,
            "page": 1,
            "pageSize": 500,
            "hasMore": false,
            "feeds": [
                {
                    "id": "feed-chunk-1",
                    "title": "Headline 1",
                    "description": "<p>Lede 1</p>",
                    "websiteUrl": "https://example.com/1",
                    "isRead": false
                }
            ]
        });
        Mock::given(method("POST"))
            .and(path(format!("/{LIST_FEEDS_IN_WINDOW_PATH}")))
            .and(body_json(&req_matcher_1))
            .respond_with(ResponseTemplate::new(200).set_body_json(resp_body_1))
            .mount(&server)
            .await;

        // Chunk 2: [mid, to)
        let req_matcher_2 = serde_json::json!({
            "from": mid.to_rfc3339(),
            "to": to.to_rfc3339(),
            "page": 1,
            "pageSize": 500,
        });
        let resp_body_2 = serde_json::json!({
            "total": 1,
            "page": 1,
            "pageSize": 500,
            "hasMore": false,
            "feeds": [
                {
                    "id": "feed-chunk-2",
                    "title": "Headline 2",
                    "description": "<p>Lede 2</p>",
                    "websiteUrl": "https://example.com/2",
                    "isRead": false
                }
            ]
        });
        Mock::given(method("POST"))
            .and(path(format!("/{LIST_FEEDS_IN_WINDOW_PATH}")))
            .and(body_json(&req_matcher_2))
            .respond_with(ResponseTemplate::new(200).set_body_json(resp_body_2))
            .mount(&server)
            .await;

        let client = AltBackendClient::new(test_config(server.uri())).expect("client should build");
        let feeds = client
            .fetch_all_feeds_in_window(from, to)
            .await
            .expect("fetch should succeed");

        assert_eq!(feeds.len(), 2);
        assert_eq!(feeds[0].id, "feed-chunk-1");
        assert_eq!(feeds[1].id, "feed-chunk-2");

        let requests = server.received_requests().await.unwrap();
        assert_eq!(
            requests.len(),
            2,
            "expected exactly two requests for 7 days + 1 second"
        );
        let body1: serde_json::Value = requests[0].body_json().unwrap();
        let body2: serde_json::Value = requests[1].body_json().unwrap();
        assert_eq!(body1["from"].as_str().unwrap(), from.to_rfc3339());
        assert_eq!(body1["to"].as_str().unwrap(), mid.to_rfc3339());
        assert_eq!(body2["from"].as_str().unwrap(), mid.to_rfc3339());
        assert_eq!(body2["to"].as_str().unwrap(), to.to_rfc3339());
    }

    #[tokio::test]
    async fn fetch_all_feeds_in_window_per_chunk_page_cap_exhaustion_fails_loudly() {
        let server = MockServer::start().await;
        let from = DateTime::parse_from_rfc3339("2026-03-01T00:00:00Z")
            .unwrap()
            .with_timezone(&Utc);
        let to = DateTime::parse_from_rfc3339("2026-03-02T00:00:00Z")
            .unwrap()
            .with_timezone(&Utc);

        // Always return hasMore = true to simulate infinite pagination / page-cap exhaustion
        let resp_body = serde_json::json!({
            "total": 999_999,
            "page": 1,
            "pageSize": 500,
            "hasMore": true,
            "feeds": [
                {
                    "id": "feed-endless",
                    "title": "Endless feed",
                    "description": "<p>Endless lede</p>",
                    "websiteUrl": "https://example.com/endless",
                    "isRead": false
                }
            ]
        });

        Mock::given(method("POST"))
            .and(path(format!("/{LIST_FEEDS_IN_WINDOW_PATH}")))
            .respond_with(ResponseTemplate::new(200).set_body_json(resp_body))
            .mount(&server)
            .await;

        let client = AltBackendClient::new(test_config(server.uri())).expect("client should build");
        let err = client
            .fetch_all_feeds_in_window(from, to)
            .await
            .expect_err("should bail loudly when page limit is reached");

        let err_msg = err.to_string();
        assert!(
            err_msg.contains("reached max page limit"),
            "expected error to mention max page limit exhaustion, got: {err_msg}"
        );
    }
}
