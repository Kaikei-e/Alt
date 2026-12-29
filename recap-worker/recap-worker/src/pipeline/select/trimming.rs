//! Assignment trimming for the select stage.

use std::collections::{HashMap, VecDeque};

use crate::pipeline::evidence::extract_domain;
use crate::pipeline::genre::{GenreAssignment, GenreBundle};

use super::scoring::calculate_score;

/// Trim assignments based on max/min document thresholds.
pub(crate) fn trim_assignments(
    max_articles_per_genre: usize,
    min_documents_per_genre: usize,
    bundle: GenreBundle,
    thresholds: &HashMap<String, usize>,
) -> Vec<GenreAssignment> {
    let mut selected = Vec::new();

    // Group by genre
    let mut by_genre: HashMap<String, Vec<GenreAssignment>> = HashMap::new();
    for assignment in bundle.assignments {
        let g = assignment
            .primary_genre()
            .map_or("other".to_string(), ToString::to_string);
        by_genre.entry(g).or_default().push(assignment);
    }

    for (genre, candidates) in by_genre {
        let mut scored: Vec<(f32, GenreAssignment)> = candidates
            .into_iter()
            .map(|assignment| (calculate_score(&assignment), assignment))
            .collect();
        scored.sort_by(|(score_a, a), (score_b, b)| {
            score_b
                .total_cmp(score_a)
                .then_with(|| b.article.published_at.cmp(&a.article.published_at))
                .then_with(|| a.article.id.cmp(&b.article.id))
        });

        // Determine limits
        let total_in_genre = scored.len() as f64;
        let computed_f64 = (total_in_genre * 0.1).ceil().max(0.0);
        // computed_f64は既に非負（.max(0.0)で保証）かつusize::MAX以下であることを確認済み
        let dynamic_min = if computed_f64 <= usize::MAX as f64 && computed_f64 >= 0.0 {
            // f64をfloor()で整数に丸めてからi64に変換し、usizeに変換（符号損失を回避）
            let value_i64 = computed_f64.floor() as i64;
            usize::try_from(value_i64).unwrap_or(0)
        } else {
            usize::MAX
        };

        let base_min = thresholds
            .get(&genre)
            .copied()
            .unwrap_or(min_documents_per_genre);
        let effective_min = base_min.max(dynamic_min);
        let adjusted_max = max_articles_per_genre.max(effective_min * 2);

        // Publishers take turns, in the order of their best article.
        let mut publishers: Vec<VecDeque<GenreAssignment>> = Vec::new();
        let mut publisher_index: HashMap<Option<String>, usize> = HashMap::new();
        for (_, assignment) in scored {
            let host = extract_domain(assignment.article.source_url.as_deref());
            let index = *publisher_index.entry(host).or_insert_with(|| {
                publishers.push(VecDeque::new());
                publishers.len() - 1
            });
            publishers[index].push_back(assignment);
        }

        let mut genre_selected = Vec::new();
        while genre_selected.len() < adjusted_max && !publishers.is_empty() {
            for queue in publishers
                .iter_mut()
                .take(adjusted_max - genre_selected.len())
            {
                genre_selected.extend(queue.pop_front());
            }
            publishers.retain(|queue| !queue.is_empty());
        }
        selected.append(&mut genre_selected);
    }
    selected
}

#[cfg(test)]
mod tests {
    use chrono::{Duration, Utc};
    use uuid::Uuid;

    use super::*;
    use crate::pipeline::dedup::DeduplicatedArticle;
    use crate::pipeline::genre::FeatureProfile;

    fn candidate(id: &str, url: &str, confidence: f32) -> GenreAssignment {
        GenreAssignment {
            genres: vec!["software_dev".to_string()],
            candidates: vec![],
            genre_scores: HashMap::new(),
            genre_confidence: HashMap::from([("software_dev".to_string(), confidence)]),
            feature_profile: FeatureProfile::default(),
            article: DeduplicatedArticle {
                id: id.to_string(),
                published_at: Some(Utc::now() - Duration::minutes(5)),
                source_url: Some(url.to_string()),
                ..Default::default()
            },
            embedding: None,
        }
    }

    fn trim(max: usize, assignments: Vec<GenreAssignment>) -> Vec<String> {
        let bundle = GenreBundle {
            job_id: Uuid::nil(),
            assignments,
            genre_distribution: HashMap::new(),
        };
        trim_assignments(max, 1, bundle, &HashMap::new())
            .into_iter()
            .map(|assignment| assignment.article.id)
            .collect()
    }

    #[test]
    fn an_oversized_genre_keeps_its_highest_scoring_articles() {
        let kept = trim(
            2,
            vec![
                candidate("weak-a", "https://a.example.com/1", 0.1),
                candidate("weak-b", "https://b.example.com/1", 0.2),
                candidate("strong-y", "https://y.example.com/1", 0.9),
                candidate("strong-z", "https://z.example.com/1", 0.8),
            ],
        );

        assert_eq!(kept, vec!["strong-y", "strong-z"]);
    }

    #[test]
    fn one_publisher_does_not_fill_a_genre_while_others_wait() {
        let kept = trim(
            2,
            vec![
                candidate("busy-1", "https://busy.example.com/1", 0.9),
                candidate("busy-2", "https://busy.example.com/2", 0.8),
                candidate("busy-3", "https://busy.example.com/3", 0.7),
                candidate("quiet-1", "https://quiet.example.com/1", 0.3),
            ],
        );

        assert_eq!(kept, vec!["busy-1", "quiet-1"]);
    }

    #[test]
    fn a_genre_under_the_limit_keeps_every_article() {
        let mut kept = trim(
            20,
            vec![
                candidate("one", "https://a.example.com/1", 0.1),
                candidate("two", "https://a.example.com/2", 0.9),
                candidate("three", "https://b.example.com/1", 0.5),
            ],
        );
        kept.sort();

        assert_eq!(kept, vec!["one", "three", "two"]);
    }
}
