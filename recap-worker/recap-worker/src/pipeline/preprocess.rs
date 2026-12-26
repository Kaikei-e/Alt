use std::collections::HashMap;
use std::sync::Arc;

use ammonia::clean;
use anyhow::{Context, Result};
use async_trait::async_trait;
use chrono::{DateTime, Utc};
use regex::Regex;
use serde_json::json;
use std::sync::LazyLock;
use tokio::sync::Semaphore;
use tracing::{debug, info, warn};
use unicode_normalization::UnicodeNormalization;
use unicode_segmentation::UnicodeSegmentation;
use uuid::Uuid;
// whatlang is replaced with lingua in language_detection module

use crate::scheduler::JobContext;
use crate::store::{dao::RecapDao, models::PreprocessMetrics};

use super::fetch::{FetchedArticle, FetchedCorpus};
use super::tag_signal::TagSignal;
use crate::clients::SubworkerClient;
use serde::{Deserialize, Serialize};

/// 前処理後の記事データ。
#[derive(Debug, Clone, PartialEq, Serialize, Deserialize)]
pub(crate) struct PreprocessedArticle {
    pub(crate) id: String,
    pub(crate) title: Option<String>,
    pub(crate) body: String,
    pub(crate) language: String,
    pub(crate) char_count: usize,
    pub(crate) is_html_cleaned: bool,
    pub(crate) published_at: Option<DateTime<Utc>>,
    pub(crate) source_url: Option<String>,
    pub(crate) tokens: Vec<String>,
    pub(crate) tags: Vec<TagSignal>,
}

#[derive(Debug, Clone, PartialEq, Serialize, Deserialize)]
pub(crate) struct PreprocessedCorpus {
    pub(crate) job_id: Uuid,
    pub(crate) articles: Vec<PreprocessedArticle>,
}

#[async_trait]
pub(crate) trait PreprocessStage: Send + Sync {
    async fn preprocess(
        &self,
        job: &JobContext,
        corpus: FetchedCorpus,
    ) -> anyhow::Result<PreprocessedCorpus>;
}

/// CPU heavy前処理を行うステージ。
///
/// `spawn_blockingでCPUバインド処理をオフロードし、セマフォで同時実行数を制限します`。
#[derive(Clone)]
pub struct TextPreprocessStage {
    semaphore: Arc<Semaphore>,
    dao: Arc<dyn RecapDao>,
    subworker: Arc<SubworkerClient>,
}

impl TextPreprocessStage {
    /// `新しいPreprocessStageを作成する`。
    ///
    /// # Arguments
    /// * `max_concurrent` - 同時に処理できる記事の最大数
    /// * `dao` - データベースアクセスオブジェクト
    pub(crate) fn new(
        max_concurrent: usize,
        dao: Arc<dyn RecapDao>,
        subworker: Arc<SubworkerClient>,
    ) -> Self {
        Self {
            semaphore: Arc::new(Semaphore::new(max_concurrent)),
            dao,
            subworker,
        }
    }
}

#[async_trait]
impl PreprocessStage for TextPreprocessStage {
    async fn preprocess(
        &self,
        job: &JobContext,
        corpus: FetchedCorpus,
    ) -> Result<PreprocessedCorpus> {
        let total_articles = corpus.articles.len();
        info!(
            job_id = %job.job_id,
            count = total_articles,
            "starting text preprocessing"
        );

        let mut tasks = Vec::with_capacity(total_articles);

        for article in corpus.articles {
            let semaphore = Arc::clone(&self.semaphore);

            let subworker = Arc::clone(&self.subworker);

            let task = tokio::spawn(async move {
                // セマフォで同時実行数を制限
                #[expect(clippy::expect_used, reason = "private semaphore is never closed")]
                let _permit = semaphore
                    .acquire()
                    .await
                    .expect("private semaphore is never closed");

                preprocess_article(article, subworker).await
            });

            tasks.push(task);
        }

        // すべてのタスクを待機
        let results = futures::future::join_all(tasks).await;

        let mut articles = Vec::with_capacity(total_articles);
        let mut processed_count = 0;
        let mut dropped_count = 0;
        let mut html_cleaned_count = 0;
        let mut total_characters = 0;
        let mut language_counts: HashMap<String, usize> = HashMap::new();

        for (progress_counter, result) in results.into_iter().enumerate() {
            let current_progress = progress_counter + 1;

            // Log progress every 100 articles
            if current_progress.is_multiple_of(100) || current_progress == total_articles {
                info!(
                    job_id = %job.job_id,
                    processed = current_progress,
                    total = total_articles,
                    "preprocessing progress"
                );
            }
            match result {
                Ok(Ok(Some(article))) => {
                    total_characters += article.char_count;
                    if article.is_html_cleaned {
                        html_cleaned_count += 1;
                    }
                    *language_counts.entry(article.language.clone()).or_insert(0) += 1;

                    articles.push(article);
                    processed_count += 1;
                }
                Ok(Ok(None)) => {
                    dropped_count += 1;
                }
                Ok(Err(e)) if crate::clients::subworker::is_subworker_auth_error(&e) => {
                    return Err(e.context("text preprocessing failed"));
                }
                Ok(Err(e)) => {
                    warn!(error = ?e, "article preprocessing failed, dropping");
                    dropped_count += 1;
                }
                Err(e) => {
                    warn!(error = ?e, "spawn task failed, dropping");
                    dropped_count += 1;
                }
            }
        }

        // 統計を収集して保存
        let languages_json = json!(language_counts);
        let metrics = PreprocessMetrics::new(
            job.job_id,
            total_articles,
            processed_count,
            dropped_count,
            html_cleaned_count,
            total_characters,
            languages_json,
        );

        self.dao
            .save_preprocess_metrics(&metrics)
            .await
            .context("failed to save preprocessing metrics")?;

        info!(
            job_id = %job.job_id,
            processed = processed_count,
            dropped = dropped_count,
            html_cleaned = html_cleaned_count,
            total_chars = total_characters,
            "completed text preprocessing"
        );

        Ok(PreprocessedCorpus {
            job_id: job.job_id,
            articles,
        })
    }
}

/// 単一記事の前処理を実行する。
///
/// 1. Subworkerによる抽出 (Trafilatura)
/// 2. フォールバック処理 (Ammonia + html2text)
/// 3. Unicode正規化など
pub(crate) async fn preprocess_article(
    mut article: FetchedArticle,
    subworker: Arc<SubworkerClient>,
) -> Result<Option<PreprocessedArticle>> {
    // 1. Subworkerによる抽出
    let (cleaned_body, is_html_cleaned) = match subworker.extract_content(&article.body).await {
        Ok(text) if !text.trim().is_empty() => (text, true),
        Ok(_) => {
            // Extraction succeeded but returned nothing usable — fall back
            // to local cleaning (use spawn_blocking for CPU-bound work).
            let body = std::mem::take(&mut article.body);
            let (text, cleaned) = tokio::task::spawn_blocking(move || clean_html(&body)).await??;
            (text, cleaned)
        }
        Err(e) if crate::clients::subworker::is_subworker_auth_error(&e) => {
            return Err(e.context(format!(
                "subworker content extraction failed for article {}",
                article.id
            )));
        }
        Err(e) => {
            // Surface subworker extraction failures — silently falling back
            // here made a total subworker outage invisible.
            warn!(
                article_id = %article.id,
                error = %e,
                "subworker content extraction failed, falling back to local cleaning"
            );
            let body = std::mem::take(&mut article.body);
            let (text, cleaned) = tokio::task::spawn_blocking(move || clean_html(&body)).await??;
            (text, cleaned)
        }
    };

    // CPUバインド処理: 正規化、トークナイズ
    // 短いのでインラインで実行するか、必要ならブロック化
    // ここでは単純化のためインライン実行（必要に応じて最適化）
    let normalized = cleaned_body.nfc().collect::<String>();
    let trimmed = normalized.trim();

    if trimmed.is_empty() {
        return Ok(None);
    }

    // 3. 言語検出（linguaベース）
    let language = article
        .language
        .clone()
        .or_else(|| {
            use crate::classification::ClassificationLanguage;
            use crate::classification::tokenizer::TokenPipeline;
            let lang = TokenPipeline::resolve_language(ClassificationLanguage::Unknown, trimmed);
            Some(match lang {
                ClassificationLanguage::Japanese => "ja".to_string(),
                ClassificationLanguage::English => "en".to_string(),
                ClassificationLanguage::Unknown => "und".to_string(),
            })
        })
        .unwrap_or_else(|| "und".to_string());

    // 4. タイトル処理
    let title = article.title.clone().map(|t| {
        let cleaned_title = if contains_html_tags(&t) { clean(&t) } else { t };
        cleaned_title.nfc().collect::<String>()
    });

    let char_count = trimmed.chars().count();
    let tokens = tokenize_text(trimmed, &language);

    if !is_valid_content(trimmed, &language, char_count) {
        debug!(id = %article.id, lang = %language, len = char_count, "filtered out short content");
        return Ok(None);
    }

    Ok(Some(PreprocessedArticle {
        id: article.id,
        title,
        body: trimmed.to_string(),
        language,
        char_count,
        is_html_cleaned,
        published_at: article.published_at,
        source_url: article.source_url,
        tokens,
        tags: article.tags,
    }))
}

fn tokenize_text(text: &str, lang: &str) -> Vec<String> {
    if lang.starts_with("ja") {
        return tokenize_japanese(text);
    }

    tokenize_latin_like(text)
}

fn tokenize_japanese(text: &str) -> Vec<String> {
    let filtered: Vec<char> = text
        .chars()
        .filter(|c| !c.is_whitespace() && c.is_alphanumeric())
        .collect();

    if filtered.is_empty() {
        return Vec::new();
    }

    if filtered.len() == 1 {
        return vec![filtered.into_iter().collect()];
    }

    let mut tokens = Vec::with_capacity(filtered.len().saturating_sub(1));
    for window in filtered.windows(2) {
        let token: String = window.iter().collect();
        tokens.push(token);
    }
    tokens
}

fn tokenize_latin_like(text: &str) -> Vec<String> {
    let mut results = Vec::new();
    for word in text.unicode_words() {
        let cleaned = NON_WORD_BOUNDARY.replace_all(word, "");
        let candidate = cleaned.trim().to_lowercase();
        if candidate.len() >= 2 {
            results.push(candidate);
        }
    }
    results
}

#[expect(
    clippy::expect_used,
    reason = "compile-time literal regex is valid by construction"
)]
static NON_WORD_BOUNDARY: LazyLock<Regex> = LazyLock::new(|| {
    Regex::new(r"^[\p{Punctuation}\p{Symbol}]+|[\p{Punctuation}\p{Symbol}]+$")
        .expect("compile-time literal regex is valid by construction")
});

/// Drop the zero-width code points that make a string's display width differ
/// from the sum of its characters' widths.
///
/// html2text 0.17.1 budgets a word by `UnicodeWidthStr::width` but spends that
/// budget with per-character `UnicodeWidthChar::width`, and the two disagree for
/// emoji presentation and ZWJ sequences: `\u{2600}\u{FE0F}` is two columns as a
/// string but one as a char sum. A word whose string width lands just past the
/// wrap width then underflows an unsigned subtraction inside
/// `flush_word_hard_wrap`. `overflow-checks = true` makes that a panic and
/// `panic = "abort"` makes the panic process death, so a single article could
/// take the whole worker down on every boot. Removing the selectors makes both
/// accountings agree; the base characters survive, which is all the tokenizer
/// and the summariser need.
fn align_width_accounting(text: &str) -> String {
    text.chars()
        .filter(|c| !matches!(c, '\u{FE00}'..='\u{FE0F}' | '\u{200D}'))
        .collect()
}

/// Wider than any paragraph, so that html2text never wraps a line.
const UNWRAPPED_WIDTH: usize = 1_000_000;

/// How html2text writes a superscript footnote link, for example `^{[2]}`.
#[expect(
    clippy::expect_used,
    reason = "compile-time literal regex is valid by construction"
)]
static FOOTNOTE_MARK: LazyLock<Regex> = LazyLock::new(|| {
    Regex::new(r"\^\{\[[^\]]*\]\}").expect("compile-time literal regex is valid by construction")
});

/// HTMLをサニタイズしてプレーンテキストに変換する。
///
/// # Returns
/// (`cleaned_text`, `was_html`) のタプル
pub(crate) fn clean_html(text: &str) -> Result<(String, bool)> {
    if !contains_html_tags(text) {
        return Ok((text.to_string(), false));
    }

    // ammoniaで安全にHTMLタグを除去
    let sanitized = align_width_accounting(&clean(text));

    // `html2text::from_read` adds Markdown and wraps; each wrapped line would become a "sentence".
    let plain = html2text::config::with_decorator(html2text::render::TrivialDecorator::new())
        .raw_mode(true)
        .string_from_read(sanitized.as_bytes(), UNWRAPPED_WIDTH)
        .map_err(|e| anyhow::anyhow!("html2text conversion failed: {e}"))?;

    Ok((FOOTNOTE_MARK.replace_all(&plain, "").into_owned(), true))
}

/// テキストがHTMLタグを含むかどうかを簡易チェック。
fn contains_html_tags(text: &str) -> bool {
    let bytes = text.as_bytes();
    let len = bytes.len();
    let mut i = 0;

    while i < len {
        if bytes[i] == b'<' {
            if i + 1 >= len {
                i += 1;
                continue;
            }

            let next = bytes[i + 1];
            if next.is_ascii_whitespace() {
                i += 1;
                continue;
            }

            if next == b'/' || next == b'!' || next == b'?' || next.is_ascii_alphabetic() {
                let mut j = i + 2;
                while j < len {
                    if bytes[j] == b'>' {
                        return true;
                    }
                    j += 1;
                }
            }
        }
        i += 1;
    }

    false
}

/// コンテンツが有効（短すぎない、または例外条件を満たす）かどうかを判定する。
fn is_valid_content(text: &str, _lang: &str, char_count: usize) -> bool {
    let ja_ratio = calculate_ja_ratio(text);
    let min_len = if ja_ratio >= 0.3 { 10 } else { 20 };

    if char_count >= min_len {
        return true;
    }

    // Exception: Ends with a Japanese period (likely a complete sentence)
    if text.trim().ends_with('。') {
        return true;
    }

    // Exception: Contains numbers (likely data-heavy or specific info)
    if text.chars().any(char::is_numeric) {
        return true;
    }

    false
}

fn calculate_ja_ratio(text: &str) -> f32 {
    let mut ja_count = 0;
    let mut total = 0;

    for c in text.chars() {
        if c.is_whitespace() {
            continue;
        }
        total += 1;
        // Simple range check for Hiragana, Katakana, Kanji
        // Hiragana: 3040-309F
        // Katakana: 30A0-30FF
        // Kanji: 4E00-9FAF (Common)
        if matches!(c, '\u{3040}'..='\u{309F}' | '\u{30A0}'..='\u{30FF}' | '\u{4E00}'..='\u{9FAF}')
        {
            ja_count += 1;
        }
    }

    if total == 0 {
        0.0
    } else {
        ja_count as f32 / total as f32
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use chrono::Utc;

    fn article(
        id: &str,
        body: &str,
        title: Option<&str>,
        language: Option<&str>,
    ) -> FetchedArticle {
        FetchedArticle {
            id: id.to_string(),
            title: title.map(std::string::ToString::to_string),
            body: body.to_string(),
            language: language.map(std::string::ToString::to_string),
            published_at: Some(Utc::now()),
            source_url: Some("https://example.com".to_string()),
            tags: Vec::new(),
        }
    }

    #[tokio::test]
    async fn preprocess_article_trims_and_detects_language_case_1() {
        let body = "  正規化テキストの処理を実行します。これは日本語のテストです。  ";
        let language = Some("ja");
        let subworker = Arc::new(SubworkerClient::new("http://127.0.0.1:9", 10, None).unwrap());
        let fetched = article("art-1", body, Some("Title"), language);
        let result = preprocess_article(fetched, subworker)
            .await
            .expect("preprocessing should succeed")
            .expect("article should remain");
        assert_eq!(result.body, body.trim());
        if let Some(lang) = language {
            assert_eq!(result.language, lang);
        } else {
            assert!(!result.language.is_empty());
        }
        assert!(!result.tokens.is_empty());
    }

    #[tokio::test]
    async fn preprocess_article_trims_and_detects_language_case_2() {
        let body = "This is a longer text with spaces that meets the minimum length requirement for English content.";
        let language = None;
        let subworker = Arc::new(SubworkerClient::new("http://127.0.0.1:9", 10, None).unwrap());
        let fetched = article("art-2", body, Some("Title"), language);
        let result = preprocess_article(fetched, subworker)
            .await
            .expect("preprocessing should succeed")
            .expect("article should remain");
        assert_eq!(result.body, body.trim());
        assert!(!result.language.is_empty());
        assert!(!result.tokens.is_empty());
    }

    #[tokio::test]
    async fn preprocess_article_drops_empty() {
        let subworker = Arc::new(SubworkerClient::new("http://127.0.0.1:9", 10, None).unwrap());
        let result = preprocess_article(article("art-1", "   ", None, None), subworker)
            .await
            .expect("preprocessing should succeed");
        assert!(result.is_none());
    }

    #[tokio::test]
    async fn preprocess_article_tokenizes_japanese() {
        let subworker = Arc::new(SubworkerClient::new("http://127.0.0.1:9", 10, None).unwrap());
        let fetched = article(
            "art-ja",
            "東京大学で量子コンピューターの研究が進んでいます。",
            Some("タイトル"),
            Some("ja"),
        );
        let result = preprocess_article(fetched, subworker)
            .await
            .expect("preprocessing should succeed")
            .expect("article should remain");
        assert!(result.tokens.iter().any(|t| t.contains("東京")));
    }

    #[test]
    fn clean_html_removes_tags() {
        let html = "<p>This is <strong>bold</strong> text.</p>";
        let (cleaned, was_html) = clean_html(html).unwrap();
        assert!(was_html);
        assert!(!cleaned.contains("<p>"));
        assert!(!cleaned.contains("<strong>"));
    }

    #[test]
    fn clean_html_preserves_plain_text() {
        let plain = "This is plain text.";
        let (cleaned, was_html) = clean_html(plain).unwrap();
        assert!(!was_html);
        assert_eq!(cleaned, plain);
    }

    #[test]
    fn clean_html_emits_text_without_markup() {
        let html = concat!(
            "<h2>記事の見出し</h2>",
            "<p>これは<strong>強調</strong>を含む<a href=\"https://example.com/a\">最初の段落</a>です",
            "<sup><a href=\"https://example.com/note\">[1]</a></sup>。</p>",
            "<ul><li>一つ目の項目</li><li>二つ目の項目</li></ul>",
            "<ol><li>最初の手順</li></ol>",
            "<blockquote><p>引用した発言です。</p></blockquote>",
            "<table><tr><td>左の値</td><td>右の値</td></tr></table>",
            "<p>面積は10<sup>2</sup>です。</p>",
        );

        let (cleaned, was_html) = clean_html(html).unwrap();

        assert!(was_html);
        let lines: Vec<&str> = cleaned
            .lines()
            .map(str::trim)
            .filter(|line| !line.is_empty())
            .collect();
        assert_eq!(
            lines,
            vec![
                "記事の見出し",
                "これは強調を含む最初の段落です。",
                "一つ目の項目",
                "二つ目の項目",
                "最初の手順",
                "引用した発言です。",
                "左の値",
                "右の値",
                "面積は10²です。",
            ]
        );
    }

    #[test]
    fn clean_html_keeps_a_long_sentence_in_one_piece() {
        let sentence = format!(
            "{}は、来年度の計画を公表した。",
            "架空の自治体と企業".repeat(12)
        );
        let html = format!("<p>{sentence}</p><p>次の段落です。</p>");

        let (cleaned, _) = clean_html(&html).unwrap();

        assert_eq!(
            crate::util::text::split_sentences(&cleaned),
            vec![sentence, "次の段落です。".to_string()]
        );
    }

    /// html2text 0.17.1 subtracts an unsigned string width from a budget it
    /// decremented by per-character widths, and the two disagree for an emoji
    /// presentation sequence: `\u{26A0}\u{FE0F}` is two cells as a string but
    /// one as a char sum. A word whose string width just exceeds the render
    /// width therefore leaves the budget one cell short and the subtraction
    /// wraps. `overflow-checks = true` turns that into a panic and
    /// `panic = "abort"` turns the panic into process death.
    #[test]
    fn clean_html_survives_emoji_presentation_sequence_at_wrap_boundary() {
        // The leading `x ` puts something on the line so the word takes the
        // hard-wrap branch. The word itself is 79 filler cells plus a 2-cell /
        // 1-char-sum sequence: 80 columns by char sum, 81 by string width.
        let body = format!("<p>x {}\u{2600}\u{FE0F}</p>", "a".repeat(79));

        let (cleaned, was_html) = clean_html(&body).unwrap();

        assert!(was_html);
        assert!(cleaned.contains("aaa"));
    }

    #[test]
    fn align_width_accounting_removes_width_divergent_selectors() {
        use unicode_width::{UnicodeWidthChar, UnicodeWidthStr};

        for raw in [
            "\u{2600}\u{FE0F}",
            "\u{26A0}\u{FE0F}",
            "\u{2B07}\u{FE0F}",
            "\u{1F647}\u{200D}\u{2640}\u{FE0F}",
            "\u{2600}\u{FE0E}",
        ] {
            let aligned = align_width_accounting(raw);
            let char_sum: usize = aligned
                .chars()
                .map(|c| UnicodeWidthChar::width(c).unwrap_or(0))
                .sum();
            assert_eq!(
                UnicodeWidthStr::width(aligned.as_str()),
                char_sum,
                "width accounting still diverges for {raw:?} -> {aligned:?}"
            );
        }

        // Base characters must survive — only the zero-width selectors go.
        assert_eq!(align_width_accounting("a\u{2600}\u{FE0F}b"), "a\u{2600}b");
    }

    /// The panic only fires when the word's string width lands exactly one
    /// column past the wrap width, so sweep the offset instead of pinning it.
    #[test]
    fn clean_html_survives_width_divergent_sequences_at_any_offset() {
        for seq in ["\u{2600}\u{FE0F}", "\u{1F647}\u{200D}\u{2640}\u{FE0F}"] {
            for n in 0usize..=120 {
                let filler = "a".repeat(n);
                for body in [
                    format!("<p>x {filler}{seq}</p>"),
                    format!("<p>x {filler}<strong>{seq}</strong></p>"),
                    format!("<pre><code>  {filler}{seq}\n</code></pre>"),
                    format!("<table><tr><td>x {filler}{seq}</td><td>b</td></tr></table>"),
                ] {
                    // A panic here aborts the process in release; failing the
                    // test is the point.
                    assert!(
                        clean_html(&body).is_ok(),
                        "clean_html failed for offset {n}: {body}"
                    );
                }
            }
        }
    }

    #[test]
    fn contains_html_tags_detects_tags() {
        assert!(contains_html_tags("<div>test</div>"));
        assert!(contains_html_tags("text <span>with</span> tags"));
        assert!(!contains_html_tags("plain text"));
        assert!(!contains_html_tags("text with < and > but not tags"));
    }

    /// `TextPreprocessStage::preprocess` を丸ごと通し、空/短すぎる記事が
    /// 落とされ、有効な記事だけが `PreprocessedCorpus` に残ることを検証する。
    /// (以前は本文が空のstub — 何もアサートせずGREEN扱いになっていた。)
    #[tokio::test]
    async fn preprocess_filters_empty_articles() {
        use crate::store::dao::mock::MockRecapDao;

        let dao: Arc<dyn RecapDao> = Arc::new(MockRecapDao::new());
        let subworker = Arc::new(SubworkerClient::new("http://127.0.0.1:9", 10, None).unwrap());
        let stage = TextPreprocessStage::new(4, dao, subworker);

        let job_id = Uuid::new_v4();
        let job = JobContext::new(job_id, vec!["general".to_string()]);
        let corpus = FetchedCorpus {
            job_id,
            articles: vec![
                article(
                    "keep-me",
                    "This is a longer article body that clears the minimum length filter.",
                    Some("Title"),
                    Some("en"),
                ),
                article("blank", "   ", None, None),
                article("too-short", "hi", None, Some("en")),
            ],
        };

        let result = stage
            .preprocess(&job, corpus)
            .await
            .expect("preprocess should succeed even when some articles are dropped");

        assert_eq!(
            result.articles.len(),
            1,
            "blank and too-short articles must be filtered out, only 1 of 3 should remain"
        );
        assert_eq!(result.articles[0].id, "keep-me");
    }

    /// `TextPreprocessStage::preprocess` を通した記事にHTMLタグが含まれる場合、
    /// サブワーカーが到達不能な環境ではローカルfallback(`clean_html`)を経由して
    /// `is_html_cleaned = true` になり、タグが本文から除去されることを検証する。
    #[tokio::test]
    async fn preprocess_handles_html_content() {
        use crate::store::dao::mock::MockRecapDao;

        let dao: Arc<dyn RecapDao> = Arc::new(MockRecapDao::new());
        // Unreachable subworker forces the local ammonia/html2text fallback
        // path in `preprocess_article`, exercising the same branch other
        // preprocess_article_* tests rely on.
        let subworker = Arc::new(SubworkerClient::new("http://127.0.0.1:9", 10, None).unwrap());
        let stage = TextPreprocessStage::new(4, dao, subworker);

        let job_id = Uuid::new_v4();
        let job = JobContext::new(job_id, vec!["general".to_string()]);
        let corpus = FetchedCorpus {
            job_id,
            articles: vec![article(
                "html-art",
                "<p>This is <strong>bold</strong> article content with enough length.</p>",
                Some("Title"),
                Some("en"),
            )],
        };

        let result = stage
            .preprocess(&job, corpus)
            .await
            .expect("preprocess should succeed for HTML content");

        assert_eq!(
            result.articles.len(),
            1,
            "the HTML article must survive filtering"
        );
        let processed = &result.articles[0];
        assert!(
            processed.is_html_cleaned,
            "article containing HTML tags must be flagged as html-cleaned"
        );
        assert!(
            !processed.body.contains("<p>") && !processed.body.contains("<strong>"),
            "sanitized body must not retain HTML tags, got: {}",
            processed.body
        );
        assert!(
            processed.body.contains("bold"),
            "plain text content must survive sanitization"
        );
    }

    #[tokio::test]
    async fn preprocess_fails_on_subworker_401_without_local_cleaning_fallback() {
        use crate::store::dao::mock::MockRecapDao;
        use wiremock::matchers::{method, path};
        use wiremock::{Mock, MockServer, ResponseTemplate};

        let server = MockServer::start().await;
        Mock::given(method("POST"))
            .and(path("/v1/extract"))
            .respond_with(
                ResponseTemplate::new(401).set_body_string(r#"{"detail":"Unauthorized"}"#),
            )
            .expect(1)
            .mount(&server)
            .await;

        let dao: Arc<dyn RecapDao> = Arc::new(MockRecapDao::new());
        let subworker = Arc::new(SubworkerClient::new(server.uri(), 10, None).unwrap());
        let stage = TextPreprocessStage::new(4, dao, subworker);

        let job_id = Uuid::new_v4();
        let job = JobContext::new(job_id, vec!["general".to_string()]);
        let corpus = FetchedCorpus {
            job_id,
            articles: vec![article(
                "html-art",
                "<p>This is <strong>bold</strong> article content with enough length.</p>",
                Some("Title"),
                Some("en"),
            )],
        };

        let err = stage.preprocess(&job, corpus).await.expect_err(
            "401 from subworker extract must fail preprocessing instead of falling back",
        );

        assert!(crate::clients::subworker::is_subworker_auth_error(&err));
        let chain = format!("{err:#}");
        assert!(chain.contains("401"));
        assert!(chain.contains("Unauthorized"));
        server.verify().await;
    }

    #[tokio::test]
    async fn preprocess_falls_back_to_local_cleaning_on_non_auth_error() {
        use crate::store::dao::mock::MockRecapDao;
        use wiremock::matchers::{method, path};
        use wiremock::{Mock, MockServer, ResponseTemplate};

        let server = MockServer::start().await;
        Mock::given(method("POST"))
            .and(path("/v1/extract"))
            .respond_with(
                ResponseTemplate::new(500).set_body_string(r#"{"detail":"Internal Server Error"}"#),
            )
            .expect(1)
            .mount(&server)
            .await;

        let dao: Arc<dyn RecapDao> = Arc::new(MockRecapDao::new());
        let subworker = Arc::new(SubworkerClient::new(server.uri(), 10, None).unwrap());
        let stage = TextPreprocessStage::new(4, dao, subworker);

        let job_id = Uuid::new_v4();
        let job = JobContext::new(job_id, vec!["general".to_string()]);
        let corpus = FetchedCorpus {
            job_id,
            articles: vec![article(
                "html-art",
                "<p>This is <strong>bold</strong> article content with enough length.</p>",
                Some("Title"),
                Some("en"),
            )],
        };

        let result = stage
            .preprocess(&job, corpus)
            .await
            .expect("non-auth subworker error must still fall back to local cleaning");

        assert_eq!(result.articles.len(), 1);
        assert!(result.articles[0].is_html_cleaned);
        server.verify().await;
    }
}
