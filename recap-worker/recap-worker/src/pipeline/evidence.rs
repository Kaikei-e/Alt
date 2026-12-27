/// ジャンル別証拠コーパス構築モジュール。
///
/// GenreStageの出力から、各ジャンルごとに記事をグループ化し、
/// Subworkerに送信するための証拠コーパスを構築します。
use std::collections::{HashMap, HashSet};
use std::num::NonZeroUsize;

use chrono::{DateTime, Utc};
use serde::{Deserialize, Serialize};
use tracing::{debug, info, warn};
use uuid::Uuid;

use super::embedding::cosine_similarity;
use super::genre::{GenreAssignment, GenreBundle};

/// Subworkerが受け付ける文の最小文字数（空白除外）。
const MIN_SENTENCE_LENGTH_CHARS: usize = 20;

const MAX_OTHER_ARTICLES: usize = 5;

/// ジャンル別の証拠コーパス。
#[derive(Debug, Clone, Serialize, Deserialize)]
pub(crate) struct EvidenceCorpus {
    pub(crate) genre: String,
    pub(crate) articles: Vec<EvidenceArticle>,
    pub(crate) total_sentences: usize,
    pub(crate) metadata: CorpusMetadata,
}

/// 証拠コーパス内の記事情報。
#[derive(Debug, Clone, Serialize, Deserialize)]
pub(crate) struct EvidenceArticle {
    pub(crate) article_id: String,
    pub(crate) title: Option<String>,
    pub(crate) sentences: Vec<String>,
    pub(crate) language: String,
    pub(crate) published_at: Option<DateTime<Utc>>,
    pub(crate) source_url: Option<String>,
    pub(crate) score: f32,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub(crate) genre_scores: Option<HashMap<String, usize>>,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub(crate) confidence: Option<f32>,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub(crate) signals: Option<ArticleFeatureSignal>,
}

/// コーパスのメタデータ。
#[derive(Debug, Clone, Serialize, Deserialize)]
pub(crate) struct CorpusMetadata {
    pub(crate) article_count: usize,
    pub(crate) sentence_count: usize,
    pub(crate) primary_language: String,
    pub(crate) language_distribution: HashMap<String, usize>,
    pub(crate) character_count: usize,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub(crate) classifier: Option<ClassifierStats>,
}

#[derive(Debug, Clone, Serialize, Deserialize, Default)]
pub(crate) struct ArticleFeatureSignal {
    pub(crate) tfidf_sum: f32,
    pub(crate) bm25_peak: f32,
    pub(crate) token_count: usize,
    pub(crate) keyword_hits: usize,
}

#[derive(Debug, Clone, Serialize, Deserialize, Default)]
pub(crate) struct ClassifierStats {
    pub(crate) avg_confidence: f32,
    pub(crate) max_confidence: f32,
    pub(crate) min_confidence: f32,
    pub(crate) coverage_ratio: f32,
}

/// ジャンル別にグループ化された証拠コーパスのコレクション。
#[allow(dead_code)]
#[derive(Debug, Clone)]
pub(crate) struct EvidenceBundle {
    pub(crate) job_id: Uuid,
    pub(crate) corpora: HashMap<String, EvidenceCorpus>,
}

struct ScoredAssignment<'a> {
    assignment: &'a GenreAssignment,
    score: f32,
}

impl EvidenceBundle {
    /// GenreBundleから証拠コーパスを構築する。
    pub(crate) fn from_genre_bundle(
        job_id: Uuid,
        bundle: GenreBundle,
        max_articles_per_genre: NonZeroUsize,
    ) -> Self {
        let genre_groups = group_assignments_by_genre(&bundle.assignments);

        let total_genres = genre_groups.len();
        info!(
            job_id = %job_id,
            total_assignments = bundle.assignments.len(),
            alt.processing.stage = "evidence",
            alt.processing.phase = "evidence_building",
            alt.processing.progress.total = total_genres,
            alt.processing.progress.current = 0,
            "starting evidence corpus construction for all genres"
        );

        let mut corpora = HashMap::new();
        let now = Utc::now();
        let mut completed_genres = 0usize;

        for (genre, assignments) in &genre_groups {
            let corpus = build_genre_corpus(genre, assignments, now, max_articles_per_genre.get());

            completed_genres += 1;
            info!(
                job_id = %job_id,
                alt.processing.stage = "evidence",
                alt.processing.phase = "evidence_building",
                alt.processing.genre = %genre,
                alt.processing.progress.current = completed_genres,
                alt.processing.progress.total = total_genres,
                article_count = corpus.articles.len(),
                sentence_count = corpus.total_sentences,
                character_count = corpus.metadata.character_count,
                "built evidence corpus for genre"
            );

            corpora.insert(genre.clone(), corpus);
        }

        let evidence_bundle = Self { job_id, corpora };

        let genres_with_articles = evidence_bundle.genres().len();

        info!(
            job_id = %job_id,
            alt.processing.stage = "evidence",
            alt.processing.phase = "evidence_building",
            alt.processing.status = "completed",
            alt.processing.progress.current = total_genres,
            alt.processing.progress.total = total_genres,
            genre_count = genres_with_articles,
            total_articles = evidence_bundle.total_articles(),
            total_sentences = evidence_bundle.total_sentences(),
            total_characters = evidence_bundle.total_characters(),
            "completed evidence corpus construction"
        );

        evidence_bundle
    }

    /// 特定のジャンルのコーパスを取得する。
    pub(crate) fn get_corpus(&self, genre: &str) -> Option<&EvidenceCorpus> {
        self.corpora.get(genre)
    }

    /// すべてのジャンルのリストを取得する。
    pub(crate) fn genres(&self) -> Vec<String> {
        self.corpora.keys().cloned().collect()
    }

    /// コーパスの総記事数を取得する。
    pub(crate) fn total_articles(&self) -> usize {
        self.corpora.values().map(|c| c.articles.len()).sum()
    }

    /// コーパスの総文数を取得する。
    pub(crate) fn total_sentences(&self) -> usize {
        self.corpora.values().map(|c| c.total_sentences).sum()
    }

    /// コーパスの総文字数を取得する。
    pub(crate) fn total_characters(&self) -> usize {
        self.corpora
            .values()
            .map(|c| c.metadata.character_count)
            .sum()
    }
}

fn group_assignments_by_genre(
    assignments: &[GenreAssignment],
) -> HashMap<String, Vec<&GenreAssignment>> {
    let mut genre_groups: HashMap<String, Vec<&GenreAssignment>> = HashMap::new();
    for assignment in assignments {
        if let Some(genre) = assignment.primary_genre() {
            genre_groups
                .entry(genre.to_string())
                .or_default()
                .push(assignment);
        }
    }
    genre_groups
}

fn article_limit(genre: &str, max_articles_per_genre: usize) -> usize {
    // "other" mixes unrelated stories, so a longer list only dilutes the summary.
    if genre == "other" {
        max_articles_per_genre.min(MAX_OTHER_ARTICLES)
    } else {
        max_articles_per_genre
    }
}

fn build_genre_corpus(
    genre: &str,
    assignments: &[&GenreAssignment],
    now: DateTime<Utc>,
    max_articles_per_genre: usize,
) -> EvidenceCorpus {
    let mut scored_assignments: Vec<ScoredAssignment> = assignments
        .iter()
        .filter(|a| {
            a.article
                .sentences
                .iter()
                .any(|sentence| sentence_has_required_length(sentence))
        })
        .map(|&a| {
            let score = calculate_score(a, genre, now, assignments);
            ScoredAssignment {
                assignment: a,
                score,
            }
        })
        .collect();

    scored_assignments.sort_by(|a, b| {
        b.score
            .partial_cmp(&a.score)
            .unwrap_or(std::cmp::Ordering::Equal)
    });

    let deduplicated = deduplicate_assignments(scored_assignments);
    let selected: Vec<&GenreAssignment> = deduplicated
        .into_iter()
        .take(article_limit(genre, max_articles_per_genre))
        .map(|sa| sa.assignment)
        .collect();

    if selected.len() < 3 {
        warn!(
            "Evidence corpus: genre '{}' has only {} articles (minimum recommended: 3)",
            genre,
            selected.len()
        );
    }

    build_corpus_for_genre(genre, &selected)
}

fn calculate_score(
    assignment: &GenreAssignment,
    genre: &str,
    now: DateTime<Utc>,
    all_assignments: &[&GenreAssignment],
) -> f32 {
    let confidence = assignment
        .genre_confidence
        .get(genre)
        .copied()
        .unwrap_or(0.0);

    // Info Score: keyword_hits + token_count factor
    // Normalize token_count roughly (e.g. 1000 chars = 1.0)
    let info_score = {
        let keyword_factor = (assignment.feature_profile.tag_overlap_count as f32 * 0.1).min(1.0);
        let length_factor = (assignment.feature_profile.token_count as f32 / 2000.0).min(1.0);
        f32::midpoint(keyword_factor, length_factor)
    };

    // Freshness: exp(-age_days / 7)
    let fresh_score = if let Some(published_at) = assignment.article.published_at {
        let age = now.signed_duration_since(published_at).num_days().max(0) as f32;
        (-age / 7.0).exp()
    } else {
        0.5 // Default for unknown date
    };

    // Diversity Penalty
    // Calculate how many times this domain appears in the group (simplified check)
    // For a strictly correct penalty, we'd need to sort first, but here we can just punish "popular" domains
    // Or we can calculate this during the selection phase.
    // For now, let's use a simple heuristic: if domain is very frequent in the set, penalize slightly.
    // However, exact penalty requires the ordered list context which is circular.
    // Instead, let's penalize if we've seen this domain many times in `all_assignments`.
    let domain = extract_domain(assignment.article.source_url.as_deref());
    let domain_count = all_assignments
        .iter()
        .filter(|a| extract_domain(a.article.source_url.as_deref()) == domain)
        .count();

    let diversity_penalty = if domain_count > 3 { 0.2 } else { 0.0 };

    // Weighting: 0.5 * conf + 0.3 * info + 0.2 * fresh - diversity
    // Plan: 0.5 * confidence + 0.3 * info_score + 0.1 * fresh_score (modified to 0.2 here)
    let base_score = 0.5 * confidence + 0.3 * info_score + 0.2 * fresh_score;
    let final_score = base_score - diversity_penalty;

    final_score.max(0.0)
}

pub(crate) fn extract_domain(url: Option<&str>) -> Option<String> {
    url.and_then(|u| {
        u.split("://")
            .nth(1)
            .and_then(|h| h.split('/').next())
            .map(String::from)
    })
}

fn deduplicate_assignments(assignments: Vec<ScoredAssignment>) -> Vec<ScoredAssignment> {
    let assignments_len = assignments.len();
    let mut kept = Vec::with_capacity(assignments_len);
    let mut seen_embeddings: Vec<Vec<f32>> = Vec::with_capacity(assignments_len);
    let mut seen_titles = HashSet::with_capacity(assignments_len);
    let mut seen_urls = HashSet::with_capacity(assignments_len);

    for sa in assignments {
        // 1. Source/URL Check
        if let Some(url) = &sa.assignment.article.source_url {
            if seen_urls.contains(url) {
                continue;
            }
            seen_urls.insert(url.clone());
        }

        // 2. Title Check (Exact match for now, could be normalized)
        if let Some(title) = &sa.assignment.article.title {
            if seen_titles.contains(title) {
                continue;
            }
            seen_titles.insert(title.clone());
        }

        // 3. Embedding Similarity Check
        if let Some(embedding) = &sa.assignment.embedding {
            let mut is_similar = false;
            for seen in &seen_embeddings {
                let sim = cosine_similarity(embedding, seen);
                if sim > 0.9 {
                    is_similar = true;
                    break;
                }
            }
            if is_similar {
                continue;
            }
            seen_embeddings.push(embedding.clone());
        }

        // 4. Content Similarity (Optional/Heavy - skip for now as embedding covers most)

        kept.push(sa);
    }
    kept
}

/// 特定のジャンルに対する証拠コーパスを構築する。
fn build_corpus_for_genre(genre: &str, assignments: &[&GenreAssignment]) -> EvidenceCorpus {
    let (articles, stats) = process_assignments(genre, assignments);
    let metadata = build_metadata(&articles, &stats);

    EvidenceCorpus {
        genre: genre.to_string(),
        articles,
        total_sentences: stats.total_sentences,
        metadata,
    }
}

struct CorpusBuildStats {
    total_sentences: usize,
    total_characters: usize,
    language_counts: HashMap<String, usize>,
    confidences: Vec<f32>,
    supporting_articles: usize,
}

fn process_assignments(
    genre: &str,
    assignments: &[&GenreAssignment],
) -> (Vec<EvidenceArticle>, CorpusBuildStats) {
    let assignments_len = assignments.len();
    let mut articles = Vec::with_capacity(assignments_len);
    let mut total_sentences = 0;
    let mut total_characters = 0;
    let mut language_counts: HashMap<String, usize> = HashMap::with_capacity(4); // ja, en, und, other
    let mut dropped_articles = 0usize;
    let mut dropped_sentences = 0usize;
    let mut confidences: Vec<f32> = Vec::with_capacity(assignments_len);
    let mut supporting_articles = 0usize;

    // Recalculate score for the record since we want it in EvidenceArticle
    let now = Utc::now();

    for assignment in assignments {
        let article = &assignment.article;
        let filtered_sentences: Vec<String> = article
            .sentences
            .iter()
            .filter(|sentence| sentence_has_required_length(sentence))
            .cloned()
            .collect();

        let original_count = article.sentences.len();
        if filtered_sentences.is_empty() {
            dropped_articles += 1;
            dropped_sentences += original_count;
            debug!(
                article_id = %article.id,
                genre = %genre,
                original_sentences = original_count,
                "skipped article: all sentences shorter than minimum length"
            );
            continue;
        }

        let removed_here = original_count.saturating_sub(filtered_sentences.len());
        if removed_here > 0 {
            dropped_sentences += removed_here;
        }
        total_sentences += filtered_sentences.len();
        total_characters += filtered_sentences
            .iter()
            .map(|sentence| sentence.chars().count())
            .sum::<usize>();

        *language_counts.entry(article.language.clone()).or_insert(0) += 1;

        let keyword_hits = assignment.genre_scores.get(genre).copied().unwrap_or(0);
        if keyword_hits > 0 {
            supporting_articles += 1;
        }

        let confidence = assignment.genre_confidence.get(genre).copied();
        if let Some(conf) = confidence {
            confidences.push(conf.clamp(0.0, 1.0));
        }

        let score = calculate_score(assignment, genre, now, assignments);

        articles.push(EvidenceArticle {
            article_id: article.id.clone(),
            title: article.title.clone(),
            sentences: filtered_sentences,
            language: article.language.clone(),
            published_at: article.published_at,
            source_url: article.source_url.clone(),
            score,
            genre_scores: Some(assignment.genre_scores.clone()),
            confidence,
            signals: Some(ArticleFeatureSignal {
                tfidf_sum: assignment.feature_profile.tfidf_sum,
                bm25_peak: assignment.feature_profile.bm25_peak,
                token_count: assignment.feature_profile.token_count,
                keyword_hits,
            }),
        });
    }

    if dropped_articles > 0 || dropped_sentences > 0 {
        debug!(
            genre = %genre,
            dropped_articles,
            dropped_sentences,
            "filtered short sentences before subworker dispatch"
        );
    }

    let stats = CorpusBuildStats {
        total_sentences,
        total_characters,
        language_counts,
        confidences,
        supporting_articles,
    };

    (articles, stats)
}

fn build_metadata(articles: &[EvidenceArticle], stats: &CorpusBuildStats) -> CorpusMetadata {
    let primary_language = stats
        .language_counts
        .iter()
        .max_by_key(|(_, count)| *count)
        .map_or_else(|| "und".to_string(), |(lang, _)| lang.clone());

    let classifier = if stats.confidences.is_empty() {
        None
    } else {
        let sum = stats.confidences.iter().sum::<f32>();
        let avg = sum / stats.confidences.len() as f32;
        let max = stats.confidences.iter().copied().fold(0.0, f32::max);
        let min = stats.confidences.iter().copied().fold(1.0, f32::min);
        let coverage_ratio = if articles.is_empty() {
            0.0
        } else {
            stats.supporting_articles as f32 / articles.len() as f32
        };
        Some(ClassifierStats {
            avg_confidence: avg,
            max_confidence: max,
            min_confidence: min,
            coverage_ratio,
        })
    };

    CorpusMetadata {
        article_count: articles.len(),
        sentence_count: stats.total_sentences,
        primary_language,
        language_distribution: stats.language_counts.clone(),
        character_count: stats.total_characters,
        classifier,
    }
}

fn sentence_has_required_length(sentence: &str) -> bool {
    let non_whitespace_chars = sentence.chars().filter(|c| !c.is_whitespace()).count();
    non_whitespace_chars >= MIN_SENTENCE_LENGTH_CHARS
}

#[cfg(test)]
mod tests {
    use super::super::dedup::DeduplicatedArticle;
    use super::super::genre::{FeatureProfile, GenreCandidate};
    use super::*;

    const LIMIT: NonZeroUsize = NonZeroUsize::new(10).unwrap();

    fn create_assignment(
        id: &str,
        genres: Vec<&str>,
        sentences: Vec<&str>,
        language: &str,
    ) -> GenreAssignment {
        let genre_strings: Vec<String> = genres
            .iter()
            .map(std::string::ToString::to_string)
            .collect();
        let token_count = sentences.len();
        let article = DeduplicatedArticle {
            id: id.to_string(),
            title: Some(format!("Title {}", id)),
            sentences: sentences.into_iter().map(String::from).collect(),
            sentence_hashes: vec![],
            language: language.to_string(),
            published_at: Some(Utc::now()),
            source_url: Some(format!("https://example.com/{}", id)),
            tags: Vec::new(),
            duplicates: Vec::new(),
        };

        let genre_scores = genre_strings
            .iter()
            .enumerate()
            .map(|(i, g)| (g.clone(), 10 - i))
            .collect();
        let genre_confidence = genre_strings.iter().map(|g| (g.clone(), 0.8)).collect();
        let feature_profile = FeatureProfile {
            tfidf_sum: 1.0,
            bm25_peak: 0.9,
            token_count,
            tag_overlap_count: 0,
        };
        let candidates = genre_strings
            .iter()
            .map(|g| GenreCandidate {
                name: g.clone(),
                score: 0.8,
                keyword_support: 8,
                classifier_confidence: 0.75,
            })
            .collect();

        GenreAssignment {
            genres: genre_strings,
            candidates,
            genre_scores,
            genre_confidence,
            feature_profile,
            article,
            embedding: None,
        }
    }

    #[test]
    fn evidence_bundle_groups_by_genre() {
        let job_id = Uuid::new_v4();
        let assignments = vec![
            create_assignment(
                "art-1",
                vec!["ai"],
                vec!["This sentence is sufficiently descriptive for clustering validation."],
                "en",
            ),
            create_assignment(
                "art-2",
                vec!["tech"],
                vec![
                    "Another sentence that easily clears the minimum character threshold.",
                    "Yet another sentence that meets the subworker requirements for processing.",
                ],
                "en",
            ),
            create_assignment(
                "art-3",
                vec!["ai"],
                vec!["これは要件を満たす十分に長い日本語の文です。"],
                "ja",
            ),
        ];

        let bundle = GenreBundle {
            job_id,
            assignments,
            genre_distribution: HashMap::new(),
        };

        let evidence = EvidenceBundle::from_genre_bundle(job_id, bundle, LIMIT);

        // aiとtechの2つのジャンルがある
        assert_eq!(evidence.corpora.len(), 2);
        assert!(evidence.corpora.contains_key("ai"));
        assert!(evidence.corpora.contains_key("tech"));

        // aiジャンルには2つの記事（art-1とart-3）
        let ai_corpus = evidence.get_corpus("ai").unwrap();
        assert_eq!(ai_corpus.articles.len(), 2);
        assert_eq!(ai_corpus.total_sentences, 2);
        let expected_ai_chars: usize = ai_corpus
            .articles
            .iter()
            .map(|article| {
                article
                    .sentences
                    .iter()
                    .map(|sentence| sentence.chars().count())
                    .sum::<usize>()
            })
            .sum();
        assert_eq!(ai_corpus.metadata.character_count, expected_ai_chars);

        // techジャンルには1つの記事（art-2）
        let tech_corpus = evidence.get_corpus("tech").unwrap();
        assert_eq!(tech_corpus.articles.len(), 1);
        assert_eq!(tech_corpus.total_sentences, 2);
        let expected_tech_chars: usize = tech_corpus
            .articles
            .iter()
            .map(|article| {
                article
                    .sentences
                    .iter()
                    .map(|sentence| sentence.chars().count())
                    .sum::<usize>()
            })
            .sum();
        assert_eq!(tech_corpus.metadata.character_count, expected_tech_chars);
    }

    #[test]
    fn corpus_metadata_tracks_languages() {
        let job_id = Uuid::new_v4();
        let assignments = vec![
            create_assignment(
                "art-1",
                vec!["ai"],
                vec!["This sentence comfortably exceeds the minimum character count required."],
                "en",
            ),
            create_assignment(
                "art-2",
                vec!["ai"],
                vec![
                    "Another sentence that easily passes the minimum length check for the worker.",
                ],
                "en",
            ),
            create_assignment(
                "art-3",
                vec!["ai"],
                vec!["こちらも条件を満たす十分な長さの日本語の文です。"],
                "ja",
            ),
        ];

        let bundle = GenreBundle {
            job_id,
            assignments,
            genre_distribution: HashMap::new(),
        };

        let evidence = EvidenceBundle::from_genre_bundle(job_id, bundle, LIMIT);
        let ai_corpus = evidence.get_corpus("ai").unwrap();

        assert_eq!(ai_corpus.metadata.article_count, 3);
        assert_eq!(ai_corpus.metadata.sentence_count, 3);
        assert_eq!(ai_corpus.metadata.primary_language, "en");
        assert_eq!(ai_corpus.metadata.language_distribution.get("en"), Some(&2));
        assert_eq!(ai_corpus.metadata.language_distribution.get("ja"), Some(&1));
        let expected_characters: usize = ai_corpus
            .articles
            .iter()
            .map(|article| {
                article
                    .sentences
                    .iter()
                    .map(|sentence| sentence.chars().count())
                    .sum::<usize>()
            })
            .sum();
        assert_eq!(ai_corpus.metadata.character_count, expected_characters);
    }

    #[test]
    fn evidence_bundle_utility_methods() {
        let job_id = Uuid::new_v4();
        let assignments = vec![
            create_assignment(
                "art-1",
                vec!["ai"],
                vec![
                    "First sentence that meets the threshold with comfortable margin for safety.",
                    "Second sentence that is also long enough to stay compliant with validation rules.",
                ],
                "en",
            ),
            create_assignment(
                "art-2",
                vec!["tech"],
                vec!["Third sentence that is sufficiently verbose for the new validation checks."],
                "en",
            ),
        ];

        let bundle = GenreBundle {
            job_id,
            assignments,
            genre_distribution: HashMap::new(),
        };

        let evidence = EvidenceBundle::from_genre_bundle(job_id, bundle, LIMIT);

        assert_eq!(evidence.genres().len(), 2);
        assert_eq!(evidence.total_articles(), 2);
        assert_eq!(evidence.total_sentences(), 3);
        let expected_characters: usize = evidence
            .corpora
            .values()
            .flat_map(|corpus| corpus.articles.iter())
            .map(|article| {
                article
                    .sentences
                    .iter()
                    .map(|sentence| sentence.chars().count())
                    .sum::<usize>()
            })
            .sum();
        assert_eq!(evidence.total_characters(), expected_characters);
    }

    #[test]
    fn evidence_article_includes_genre_scores() {
        let job_id = Uuid::new_v4();
        let assignments = vec![create_assignment(
            "art-1",
            vec!["ai", "tech"],
            vec!["This sentence is long enough to survive filtering before subworker dispatch."],
            "en",
        )];

        let bundle = GenreBundle {
            job_id,
            assignments,
            genre_distribution: HashMap::new(),
        };

        let evidence = EvidenceBundle::from_genre_bundle(job_id, bundle, LIMIT);
        let ai_corpus = evidence.get_corpus("ai").unwrap();
        let article = &ai_corpus.articles[0];

        assert!(article.genre_scores.is_some());
        let scores = article.genre_scores.as_ref().unwrap();
        assert!(scores.contains_key("ai"));
        assert!(scores.contains_key("tech"));
    }

    #[test]
    fn short_sentences_are_filtered_out() {
        let job_id = Uuid::new_v4();
        let assignments = vec![create_assignment(
            "art-1",
            vec!["ai"],
            vec![
                "Apple Inc.",
                "Short.",
                "これは短い。",
                "This sentence clearly satisfies the minimum length requirement imposed by the subworker schema.",
            ],
            "en",
        )];

        let bundle = GenreBundle {
            job_id,
            assignments,
            genre_distribution: HashMap::new(),
        };

        let evidence = EvidenceBundle::from_genre_bundle(job_id, bundle, LIMIT);
        let ai_corpus = evidence.get_corpus("ai").unwrap();

        assert_eq!(ai_corpus.articles.len(), 1);
        assert_eq!(ai_corpus.articles[0].sentences.len(), 1);
        assert_eq!(
            ai_corpus.articles[0].sentences[0],
            "This sentence clearly satisfies the minimum length requirement imposed by the subworker schema."
        );
        assert_eq!(ai_corpus.total_sentences, 1);
    }

    const USABLE_SENTENCE: &str =
        "This sentence is long enough to survive the subworker length filter.";

    fn bundle_of(assignments: Vec<GenreAssignment>) -> GenreBundle {
        GenreBundle {
            job_id: Uuid::nil(),
            assignments,
            genre_distribution: HashMap::new(),
        }
    }

    fn articles_in(evidence: &EvidenceBundle, genre: &str) -> Vec<String> {
        evidence
            .get_corpus(genre)
            .map(|corpus| {
                corpus
                    .articles
                    .iter()
                    .map(|article| article.article_id.clone())
                    .collect()
            })
            .unwrap_or_default()
    }

    #[test]
    fn every_selected_article_of_a_small_genre_reaches_the_corpus() {
        let assignments = (0..8)
            .map(|i| {
                let id = format!("art-{i}");
                create_assignment(&id, vec!["ai"], vec![USABLE_SENTENCE], "en")
            })
            .collect();

        let evidence =
            EvidenceBundle::from_genre_bundle(Uuid::nil(), bundle_of(assignments), LIMIT);

        assert_eq!(articles_in(&evidence, "ai").len(), 8);
    }

    #[test]
    fn a_large_genre_stops_at_the_article_limit() {
        let assignments = (0..14)
            .map(|i| {
                let id = format!("art-{i}");
                create_assignment(&id, vec!["ai"], vec![USABLE_SENTENCE], "en")
            })
            .collect();

        let evidence =
            EvidenceBundle::from_genre_bundle(Uuid::nil(), bundle_of(assignments), LIMIT);

        assert_eq!(articles_in(&evidence, "ai").len(), 10);
    }

    #[test]
    fn an_article_without_usable_sentences_does_not_take_a_slot() {
        let mut assignments: Vec<GenreAssignment> = (0..5)
            .map(|i| {
                let id = format!("empty-{i}");
                let mut empty = create_assignment(&id, vec!["other"], vec!["Short."], "en");
                empty.genre_confidence.insert("other".to_string(), 1.0);
                empty
            })
            .collect();
        assignments.push(create_assignment(
            "usable",
            vec!["other"],
            vec![USABLE_SENTENCE],
            "en",
        ));

        let evidence =
            EvidenceBundle::from_genre_bundle(Uuid::nil(), bundle_of(assignments), LIMIT);

        assert_eq!(articles_in(&evidence, "other"), vec!["usable"]);
    }

    #[test]
    fn a_subgenre_article_is_not_counted_again_under_its_parent() {
        let assignments = vec![
            create_assignment(
                "split",
                vec!["software_dev_001", "software_dev"],
                vec![USABLE_SENTENCE],
                "en",
            ),
            create_assignment("kept", vec!["software_dev"], vec![USABLE_SENTENCE], "en"),
        ];

        let evidence =
            EvidenceBundle::from_genre_bundle(Uuid::nil(), bundle_of(assignments), LIMIT);

        assert_eq!(articles_in(&evidence, "software_dev_001"), vec!["split"]);
        assert_eq!(articles_in(&evidence, "software_dev"), vec!["kept"]);
    }
}
