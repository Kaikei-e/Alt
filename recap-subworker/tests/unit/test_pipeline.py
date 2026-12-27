"""Unit tests for the evidence pipeline."""

from __future__ import annotations

import os
import time
from collections.abc import Callable, Sequence

import numpy as np
import pytest

from recap_subworker.domain.models import (
    ClusterDocument,
    CorpusClassifierStats,
    CorpusMetadata,
    EvidenceCluster,
    EvidenceConstraints,
    EvidenceRequest,
)
from recap_subworker.infra.config import Settings
from recap_subworker.services.clusterer import ClusterResult, HDBSCANSettings
from recap_subworker.services.pipeline import EvidencePipeline, normalize_text

MIN_REPRESENTATIVE_CHARS = 20
BASE_DEDUP_THRESHOLD = 0.92
AI_DEDUP_THRESHOLD = 0.91
POLITICS_DEDUP_THRESHOLD = 0.94
MAX_DEDUP_THRESHOLD = 0.97
MIN_DEDUP_THRESHOLD = 0.82
HIGH_SIMILARITY_MIN = 0.9
LOW_SIMILARITY_MAX = 0.1
LAMBDA_TOLERANCE = 0.01
MAX_STACK_TRACE_CHECK_SECONDS = 0.1


class FakeEmbedder:
    def __init__(self) -> None:
        self.config = type("Cfg", (), {"backend": "sentence-transformers", "model_id": "fake"})()

    def encode(self, sentences: Sequence[str]) -> np.ndarray:
        size = max(1, len(sentences))
        return np.eye(size, dtype=np.float32)

    def warmup(self, samples: Sequence[str]) -> int:
        return len(list(samples))

    def close(self) -> None:
        pass


class FakeClusterer:
    def cluster(
        self, embeddings: np.ndarray, *, min_cluster_size: int, min_samples: int
    ) -> ClusterResult:
        labels = np.zeros((embeddings.shape[0],), dtype=int)
        probs = np.ones_like(labels, dtype=float)
        return ClusterResult(
            labels,
            probs,
            False,
            HDBSCANSettings(min_cluster_size=min_cluster_size, min_samples=min_samples),
        )

    def optimize_clustering(
        self,
        embeddings: np.ndarray,
        *,
        min_cluster_size_range: Sequence[int],
        min_samples_range: Sequence[int],
        **_kwargs: object,
    ) -> ClusterResult:
        return self.cluster(
            embeddings, min_cluster_size=min_cluster_size_range[0], min_samples=min_samples_range[0]
        )


class SplitClusterer:
    """Clusterer that forces each sentence into its own cluster."""

    def cluster(
        self, embeddings: np.ndarray, *, min_cluster_size: int, min_samples: int
    ) -> ClusterResult:
        labels = np.arange(embeddings.shape[0], dtype=int)
        probs = np.ones_like(labels, dtype=float)
        return ClusterResult(
            labels,
            probs,
            False,
            HDBSCANSettings(min_cluster_size=min_cluster_size, min_samples=min_samples),
        )

    def optimize_clustering(
        self,
        embeddings: np.ndarray,
        *,
        min_cluster_size_range: Sequence[int],
        min_samples_range: Sequence[int],
        **_kwargs: object,
    ) -> ClusterResult:
        return self.cluster(
            embeddings, min_cluster_size=min_cluster_size_range[0], min_samples=min_samples_range[0]
        )


class RisingCentralityEmbedder(FakeEmbedder):
    """Places each sentence closer to the cluster centre than the one before it.

    MMR therefore ranks the cluster in the reverse of its sentence order.
    """

    def encode(self, sentences: Sequence[str]) -> np.ndarray:
        centrality = np.linspace(0.2, 0.7, len(sentences), dtype=np.float32)
        own_direction = np.diag(np.sqrt(1.0 - centrality**2))
        return np.hstack([centrality[:, None], own_direction]).astype(np.float32)


def _document(article_id: str, paragraph: str) -> ClusterDocument:
    return ClusterDocument(article_id=article_id, paragraphs=[paragraph])


def _run_single_cluster(
    documents: list[ClusterDocument],
    *,
    embedder: FakeEmbedder | None = None,
    max_sentences_per_cluster: int = 7,
) -> EvidenceCluster:
    pipeline = EvidencePipeline(
        settings=Settings(model_id="fake"), embedder=embedder or FakeEmbedder(), process_pool=None
    )
    pipeline.clusterer = FakeClusterer()  # type: ignore[assignment]
    pipeline._compute_topics = lambda corpora: [[] for _ in corpora]  # type: ignore[attr-defined]
    response = pipeline.run(
        EvidenceRequest(
            job_id="job",
            genre="ai",
            documents=documents,
            constraints=EvidenceConstraints(max_sentences_per_cluster=max_sentences_per_cluster),
        )
    )
    (cluster,) = response.clusters
    return cluster


def _representative_articles(cluster: EvidenceCluster) -> list[str]:
    return [representative.source.source_id for representative in cluster.representatives]


def test_pipeline_basic_flow() -> None:
    settings = Settings(model_id="fake")
    pipeline = EvidencePipeline(settings=settings, embedder=FakeEmbedder(), process_pool=None)
    pipeline.clusterer = FakeClusterer()  # type: ignore[assignment]
    pipeline._compute_topics = lambda corpora: [[] for _ in corpora]  # type: ignore[attr-defined]

    request = EvidenceRequest(
        job_id="job",
        genre="ai",
        documents=[
            ClusterDocument(
                article_id="art1",
                paragraphs=["Paragraph one is sufficiently lengthy to satisfy validation."],
            ),
            ClusterDocument(
                article_id="art2",
                paragraphs=[
                    "Another qualifying document ensures topic extraction has enough data."
                ],
            ),
        ],
    )

    response = pipeline.run(request)

    assert response.job_id == "job"
    assert response.genre == "ai"
    assert response.clusters
    assert response.evidence_budget.sentences > 0


def test_headings_and_list_items_are_not_glued_to_a_sentence() -> None:
    documents = [
        _document(
            "en",
            "How the city library changes its opening hours\n"
            "Visitors can now borrow up to ten books at a time.\n"
            "Related: the best reading rooms in town",
        ),
        _document(
            "ja",
            "図書館の開館時間と貸出の決まりが来月から変わります\n"
            "市は利用者の声を受けて開館時間を延ばすと発表した。\n"
            "関連記事 市内の読書室を比べてみました",
        ),
        _document("list", "Opening hours of the reading rooms\nA list of the rooms by district"),
    ]

    cluster = _run_single_cluster(documents)

    assert {rep.source.source_id: rep.text for rep in cluster.representatives} == {
        "en": "Visitors can now borrow up to ten books at a time.",
        "ja": "市は利用者の声を受けて開館時間を延ばすと発表した。",
        "list": "Opening hours of the reading rooms A list of the rooms by district",
    }


def test_pipeline_keeps_clusters_non_empty_even_when_articles_reused() -> None:
    settings = Settings(model_id="fake", max_sentences_per_cluster=1)
    pipeline = EvidencePipeline(settings=settings, embedder=FakeEmbedder(), process_pool=None)
    pipeline.clusterer = SplitClusterer()  # type: ignore[assignment]
    pipeline._compute_topics = lambda corpora: [[] for _ in corpora]  # type: ignore[attr-defined]

    request = EvidenceRequest(
        job_id="job",
        genre="ai",
        documents=[
            ClusterDocument(
                article_id="dup",
                paragraphs=[
                    "First sentence easily exceeds thirty characters. Second sentence also satisfies the minimum length requirement. Third sentence keeps the cluster occupied when reuse is required."
                ],
            )
        ],
    )

    response = pipeline.run(request)

    min_clusters = 2
    assert len(response.clusters) >= min_clusters
    for cluster in response.clusters[:2]:
        assert cluster.representatives, (
            "cluster should retain at least one representative even after reuse"
        )
        assert cluster.supporting_ids == ["dup"], (
            "fallback should not introduce additional article ids"
        )


def test_normalize_text_url_replacement() -> None:
    """Test that URLs are replaced with placeholders."""
    text = "Visit https://example.com for more info."
    result = normalize_text(text)
    assert "<URL>" in result
    assert "https://example.com" not in result


def test_normalize_text_email_replacement() -> None:
    """Test that email addresses are replaced with placeholders."""
    text = "Contact us at user@example.com for support."
    result = normalize_text(text)
    assert "<EMAIL>" in result
    assert "user@example.com" not in result


def test_normalize_text_punctuation_reduction() -> None:
    """Test that excessive punctuation is reduced."""
    text = "This is important!!! Really important。。。"
    result = normalize_text(text)
    assert "!!!" not in result
    assert "。。。" not in result
    # Should have single punctuation
    assert "!" in result or "。" in result


def test_normalize_text_whitespace_normalization() -> None:
    """Test that excessive whitespace is normalized."""
    text = "This   has    multiple    spaces\n\nand newlines."
    result = normalize_text(text)
    # Should not have multiple consecutive spaces
    assert "  " not in result
    # Newlines should be collapsed to spaces
    assert "\n" not in result


def test_normalize_text_unicode_normalization() -> None:
    """Test that full-width characters are normalized."""
    text = "Ｈｅｌｌｏ　Ｗｏｒｌｄ"  # Full-width
    result = normalize_text(text)
    # Should be normalized to half-width (NFKC)
    assert "Ｈ" not in result  # Full-width H should be normalized


def test_normalize_text_preserves_content() -> None:
    """Test that normalization doesn't remove important content."""
    text = "This is a sentence with important information. It should remain readable."
    result = normalize_text(text)
    assert "important information" in result
    assert len(result) > MIN_REPRESENTATIVE_CHARS  # Should not be too short


def test_normalize_text_empty_string() -> None:
    """Test that empty strings are handled."""
    assert normalize_text("") == ""
    assert normalize_text("   ") == ""


@pytest.mark.parametrize(
    "factory",
    [
        lambda n: "a" * n,
        lambda n: "a" * n + "@",
        lambda n: "a@" + "a." * (n // 2),
        lambda n: "a@b.www." * (n // 8) + "x",
    ],
)
def test_normalize_text_scales_linearly_on_email_like_inputs(
    factory: Callable[[int], str],
) -> None:
    """Comparing 8*f(n) with f(8n) is ~1x for linear time and ~8x for quadratic time."""
    n = 2_500
    small_payload = factory(n)
    large_payload = factory(n * 8)

    def _min_elapsed(payload: str, repeats: int) -> float:
        best = float("inf")
        for _ in range(3):
            start = time.perf_counter()
            for _ in range(repeats):
                normalize_text(payload)
            best = min(best, time.perf_counter() - start)
        return best

    t_small_x8 = _min_elapsed(small_payload, repeats=8)
    t_large = _min_elapsed(large_payload, repeats=1)

    assert t_large < 3.5 * t_small_x8


def test_normalize_text_url_and_email_overlap_edge_cases() -> None:
    """Pin URL/email precedence and adjacent-match boundaries."""
    assert normalize_text("a@b.com1c@d.com") == "<EMAIL><EMAIL>"
    assert normalize_text("a@b.https://example.com") == "<EMAIL>://example.com"
    assert normalize_text("abcwww.example.com@x.com") == "<EMAIL>"
    assert normalize_text("https://example.com/a@b.com") == "<URL>"
    assert normalize_text("www.example.com/a@b.com") == "<URL>"
    assert normalize_text("a@b.cd.1") == "<EMAIL>.1"
    assert normalize_text("a@.bc") == "a@.bc"
    assert normalize_text("a@b..bc") == "<EMAIL>"


def test_adjust_dedup_threshold_genre_override() -> None:
    """Test that genre-specific dedup thresholds override base threshold."""
    # Temporarily clear environment variable to avoid interference
    old_val = os.environ.pop("RECAP_SUBWORKER_GENRE_DEDUP_THRESHOLDS", None)
    try:
        # Create settings and directly set the field
        settings = Settings(model_id="fake")
        settings.genre_dedup_thresholds = '{"ai": 0.91, "politics": 0.94}'
        # Verify the property works
        assert settings.genre_dedup_thresholds_dict == {
            "ai": AI_DEDUP_THRESHOLD,
            "politics": POLITICS_DEDUP_THRESHOLD,
        }

        pipeline = EvidencePipeline(settings=settings, embedder=FakeEmbedder(), process_pool=None)

        # Test genre override
        threshold_ai = pipeline._adjust_dedup_threshold(BASE_DEDUP_THRESHOLD, None, "ai")
        assert threshold_ai == AI_DEDUP_THRESHOLD

        threshold_politics = pipeline._adjust_dedup_threshold(
            BASE_DEDUP_THRESHOLD, None, "politics"
        )
        assert threshold_politics == POLITICS_DEDUP_THRESHOLD

        # Test genre without override (should use base)
        threshold_other = pipeline._adjust_dedup_threshold(BASE_DEDUP_THRESHOLD, None, "other")
        assert threshold_other == BASE_DEDUP_THRESHOLD
    finally:
        if old_val is not None:
            os.environ["RECAP_SUBWORKER_GENRE_DEDUP_THRESHOLDS"] = old_val


def test_adjust_dedup_threshold_classifier_adjustment() -> None:
    """Test that classifier-based adjustment works when genre override is not set."""
    # Temporarily clear environment variable
    old_val = os.environ.pop("RECAP_SUBWORKER_GENRE_DEDUP_THRESHOLDS", None)
    try:
        settings = Settings(model_id="fake")
        settings.genre_dedup_thresholds = "{}"
        pipeline = EvidencePipeline(settings=settings, embedder=FakeEmbedder(), process_pool=None)

        # Low confidence: should increase threshold
        low_conf_metadata = CorpusMetadata(
            article_count=10,
            sentence_count=100,
            primary_language="ja",
            character_count=5000,
            classifier=CorpusClassifierStats(
                avg_confidence=0.30, max_confidence=0.40, min_confidence=0.20, coverage_ratio=0.5
            ),
        )
        threshold_low = pipeline._adjust_dedup_threshold(
            BASE_DEDUP_THRESHOLD, low_conf_metadata, "ai"
        )
        assert threshold_low > BASE_DEDUP_THRESHOLD
        assert threshold_low <= MAX_DEDUP_THRESHOLD

        # High confidence: should decrease threshold
        high_conf_metadata = CorpusMetadata(
            article_count=10,
            sentence_count=100,
            primary_language="ja",
            character_count=5000,
            classifier=CorpusClassifierStats(
                avg_confidence=0.80, max_confidence=0.90, min_confidence=0.70, coverage_ratio=0.7
            ),
        )
        threshold_high = pipeline._adjust_dedup_threshold(
            BASE_DEDUP_THRESHOLD, high_conf_metadata, "ai"
        )
        assert threshold_high < BASE_DEDUP_THRESHOLD
        assert threshold_high >= MIN_DEDUP_THRESHOLD
    finally:
        if old_val is not None:
            os.environ["RECAP_SUBWORKER_GENRE_DEDUP_THRESHOLDS"] = old_val


def test_adjust_dedup_threshold_genre_override_priority() -> None:
    """Test that genre override takes priority over classifier adjustment."""
    # Temporarily clear environment variable
    old_val = os.environ.pop("RECAP_SUBWORKER_GENRE_DEDUP_THRESHOLDS", None)
    try:
        settings = Settings(model_id="fake")
        settings.genre_dedup_thresholds = '{"ai": 0.91}'
        pipeline = EvidencePipeline(settings=settings, embedder=FakeEmbedder(), process_pool=None)

        # Even with low confidence (which would normally increase threshold),
        # genre override should be used
        low_conf_metadata = CorpusMetadata(
            article_count=10,
            sentence_count=100,
            primary_language="ja",
            character_count=5000,
            classifier=CorpusClassifierStats(
                avg_confidence=0.30, max_confidence=0.40, min_confidence=0.20, coverage_ratio=0.5
            ),
        )
        threshold = pipeline._adjust_dedup_threshold(BASE_DEDUP_THRESHOLD, low_conf_metadata, "ai")
        assert threshold == AI_DEDUP_THRESHOLD  # Genre override, not classifier adjustment
    finally:
        if old_val is not None:
            os.environ["RECAP_SUBWORKER_GENRE_DEDUP_THRESHOLDS"] = old_val


def test_avg_pairwise_cosine_sim_high_similarity() -> None:
    """Test avg_sim calculation for highly similar (homogeneous) cluster."""
    settings = Settings(model_id="fake")
    pipeline = EvidencePipeline(settings=settings, embedder=FakeEmbedder(), process_pool=None)

    # Create nearly identical embeddings (high similarity)
    base_vec = np.array([1.0, 0.0, 0.0], dtype=np.float32)
    # Normalize
    base_vec = base_vec / np.linalg.norm(base_vec)
    # Add small variations
    embeddings = np.array(
        [
            base_vec,
            base_vec + np.array([0.01, 0.0, 0.0], dtype=np.float32),
            base_vec + np.array([0.02, 0.0, 0.0], dtype=np.float32),
        ],
        dtype=np.float32,
    )
    # Normalize each row
    norms = np.linalg.norm(embeddings, axis=1, keepdims=True)
    embeddings = embeddings / norms

    avg_sim = pipeline._avg_pairwise_cosine_sim(embeddings)
    assert avg_sim is not None
    assert avg_sim > HIGH_SIMILARITY_MIN  # High similarity


def test_avg_pairwise_cosine_sim_low_similarity() -> None:
    """Test avg_sim calculation for diverse (orthogonal-like) cluster."""
    settings = Settings(model_id="fake")
    pipeline = EvidencePipeline(settings=settings, embedder=FakeEmbedder(), process_pool=None)

    # Create orthogonal embeddings (low similarity)
    embeddings = np.array(
        [
            [1.0, 0.0, 0.0],
            [0.0, 1.0, 0.0],
            [0.0, 0.0, 1.0],
        ],
        dtype=np.float32,
    )
    # Normalize each row
    norms = np.linalg.norm(embeddings, axis=1, keepdims=True)
    embeddings = embeddings / norms

    avg_sim = pipeline._avg_pairwise_cosine_sim(embeddings)
    assert avg_sim is not None
    assert avg_sim < LOW_SIMILARITY_MAX  # Low similarity (orthogonal vectors have cos=0)


def test_avg_pairwise_cosine_sim_single_vector() -> None:
    """Test avg_sim returns None for single vector."""
    settings = Settings(model_id="fake")
    pipeline = EvidencePipeline(settings=settings, embedder=FakeEmbedder(), process_pool=None)

    embeddings = np.array([[1.0, 0.0, 0.0]], dtype=np.float32)
    avg_sim = pipeline._avg_pairwise_cosine_sim(embeddings)
    assert avg_sim is None


def test_lambda_from_avg_sim_high_similarity() -> None:
    """Test lambda calculation for high avg_sim (homogeneous cluster)."""
    settings = Settings(model_id="fake")
    pipeline = EvidencePipeline(settings=settings, embedder=FakeEmbedder(), process_pool=None)

    base_lambda = 0.7
    avg_sim = 0.95
    expected_lambda = 0.5 + 0.3 * (1 - avg_sim)
    lambda_param = pipeline._lambda_from_avg_sim(avg_sim, base_lambda)
    assert abs(lambda_param - expected_lambda) < LAMBDA_TOLERANCE


def test_lambda_from_avg_sim_low_similarity() -> None:
    """Test lambda calculation for low avg_sim (diverse cluster)."""
    settings = Settings(model_id="fake")
    pipeline = EvidencePipeline(settings=settings, embedder=FakeEmbedder(), process_pool=None)

    base_lambda = 0.7
    avg_sim = 0.1
    expected_lambda = 0.5 + 0.3 * (1 - avg_sim)
    lambda_param = pipeline._lambda_from_avg_sim(avg_sim, base_lambda)
    assert abs(lambda_param - expected_lambda) < LAMBDA_TOLERANCE


def test_lambda_from_avg_sim_none() -> None:
    """Test lambda calculation falls back to base_lambda when avg_sim is None."""
    settings = Settings(model_id="fake")
    pipeline = EvidencePipeline(settings=settings, embedder=FakeEmbedder(), process_pool=None)

    base_lambda = 0.7
    lambda_param = pipeline._lambda_from_avg_sim(None, base_lambda)
    assert lambda_param == base_lambda


def test_lambda_from_avg_sim_clipping() -> None:
    """Test lambda parameter is clipped to [0.0, 1.0] range."""
    settings = Settings(model_id="fake")
    pipeline = EvidencePipeline(settings=settings, embedder=FakeEmbedder(), process_pool=None)

    base_lambda = 0.7
    # Extreme values should be clipped
    lambda_param_high = pipeline._lambda_from_avg_sim(-1.5, base_lambda)
    lambda_param_low = pipeline._lambda_from_avg_sim(2.0, base_lambda)

    assert 0.0 <= lambda_param_high <= 1.0
    assert 0.0 <= lambda_param_low <= 1.0


def test_is_valid_representative_text_short_text() -> None:
    """Test that text shorter than 20 characters is rejected."""
    settings = Settings(model_id="fake")
    pipeline = EvidencePipeline(settings=settings, embedder=FakeEmbedder(), process_pool=None)

    assert not pipeline._is_valid_representative_text("short")
    assert not pipeline._is_valid_representative_text("x" * 19)
    assert pipeline._is_valid_representative_text("x" * 20)
    assert pipeline._is_valid_representative_text("This is a valid sentence with enough length.")


def test_is_valid_representative_text_stack_trace() -> None:
    """Test that stack trace-like text is rejected."""
    settings = Settings(model_id="fake")
    pipeline = EvidencePipeline(settings=settings, embedder=FakeEmbedder(), process_pool=None)

    assert not pipeline._is_valid_representative_text("stackTrace, }){ ...")
    assert not pipeline._is_valid_representative_text("Traceback (most recent call last):")
    assert not pipeline._is_valid_representative_text("Exception occurred at line 42")
    assert not pipeline._is_valid_representative_text('File "/path/to/file.py", line 10')
    assert not pipeline._is_valid_representative_text("Error: something went wrong")


def test_is_valid_representative_text_code_fragments() -> None:
    """Test that code fragment-like text is rejected."""
    settings = Settings(model_id="fake")
    pipeline = EvidencePipeline(settings=settings, embedder=FakeEmbedder(), process_pool=None)

    # High symbol density
    assert not pipeline._is_valid_representative_text("function() { return {}; }")
    # Code-like patterns
    assert not pipeline._is_valid_representative_text("stackTrace, }){ ...")
    assert not pipeline._is_valid_representative_text("});")
    assert not pipeline._is_valid_representative_text("() { }")


ORDINARY_PROSE = [
    pytest.param("The airline said that profits rose twelve percent this year.", id="that"),
    pytest.param("Regulators want to know what the company did with the money.", id="what"),
    pytest.param("Shares closed higher at the end of a volatile trading week.", id="at"),
    pytest.param("Shoppers moved online as the holiday weekend approached.", id="online"),
    pytest.param("Hundreds of people stood in line for the new library.", id="line"),
    pytest.param("Investigators blamed human error for the train delay.", id="error"),
    pytest.param(
        "The review found one cause of the outage, human error: a typo.", id="error-colon"
    ),
    pytest.param("The mayor made an exception for small family businesses.", id="exception"),
    pytest.param("Terror: how the city rebuilt after the attack.", id="terror-colon"),
    pytest.param(
        "Error handling in the subway disrupted line 3 service during rush hour.",
        id="error-line-prose",
    ),
    pytest.param(
        "Every case works except ValueError: the caller is notified immediately.",
        id="except-prose",
    ),
    pytest.param("The museum is easy to reach (the 9:30 train stops at noon).", id="parentheses"),
    pytest.param("The rocket lifted off at 12:30:45 and reached orbit safely.", id="clock-time"),
    pytest.param(
        "新しいスマートフォンは、au Online Shopで来週の木曜日から予約を受け付けます。",
        id="ja-online-shop",
    ),
    pytest.param(
        "開発元は、Example Chat に会話の要約機能を加えたと発表しました。", id="ja-latin-name"
    ),
    pytest.param(
        "接続が切れると、エラー（java.net.SocketException: Connection reset）が記録されます。",
        id="ja-quoted-exception",
    ),
    pytest.param(
        "すべてのケースが動作するが、except ValueError: の場合のみ呼び出し元に通知します。",
        id="ja-except-prose",
    ),
    pytest.param(
        "アプリは起動時に ValueError や TimeoutError を検知すると安全に停止します。",
        id="ja-error-names",
    ),
    pytest.param(
        "市は来年度の予算案をまとめ、子育て支援と防災に重点を置く方針を示した。", id="ja-plain"
    ),
]


@pytest.mark.parametrize("sentence", ORDINARY_PROSE)
def test_ordinary_prose_can_be_a_representative(sentence: str) -> None:
    cluster = _run_single_cluster([_document("prose", sentence)])

    assert _representative_articles(cluster) == ["prose"]


def test_stack_trace_patterns_finish_quickly_on_repeated_except_text() -> None:
    pipeline = EvidencePipeline(
        settings=Settings(model_id="fake"), embedder=FakeEmbedder(), process_pool=None
    )
    text = ("except ValueError " * 3334)[:60000]

    start = time.perf_counter()
    result = pipeline._is_valid_representative_text(text)
    elapsed = time.perf_counter() - start

    assert result is True
    assert elapsed < MAX_STACK_TRACE_CHECK_SECONDS


PYTHON_TRACE = """Traceback (most recent call last):
  File "/srv/app/main.py", line 10, in <module>
    main()
  File "/srv/app/main.py", line 6, in main
    return total / count
ZeroDivisionError: division by zero"""

JAVA_TRACE = """Exception in thread "main" java.lang.IllegalStateException: order is closed
    at com.example.shop.OrderService.load(OrderService.java:42)
    at jdk.internal.reflect.GeneratedMethodAccessor1.invoke(Unknown Source)
    at java.base/java.lang.Thread.run(Thread.java:1583)
Caused by: java.io.IOException: No space left on device
    at java.base/java.io.FileOutputStream.writeBytes(Native Method)
    ... 12 more"""

NODE_TRACE = """TypeError: Cannot read properties of undefined (reading 'total')
    at renderOrder (/srv/app/src/order.js:42:17)
    at Array.map (<anonymous>)
    at async handleRequest (file:///srv/app/src/server.mjs:88:9)
    at Module._compile (node:internal/modules/cjs/loader:1376:14)"""

BROWSER_TRACE = """TypeError: Cannot read properties of undefined (reading 'total')
    at renderOrder (https://shop.example.com/assets/order.js:42:17)
    at renderPage (https://shop.example.com/assets/page.js:7:3)"""

GO_TRACE = """panic: runtime error: index out of range [5] with length 3

goroutine 1 [running]:
main.pick(0xc000012345, 0x5)
	/srv/app/main.go:12 +0x1d
main.main()
	/srv/app/main.go:25 +0x85
exit status 2"""


@pytest.mark.parametrize("heading", ["", "Console output "], ids=["alone", "after-heading"])
@pytest.mark.parametrize(
    "trace",
    [PYTHON_TRACE, JAVA_TRACE, NODE_TRACE, BROWSER_TRACE, GO_TRACE],
    ids=["python", "java", "node", "browser", "go"],
)
def test_stack_trace_is_never_a_representative(trace: str, heading: str) -> None:
    cluster = _run_single_cluster(
        [
            _document("trace", heading + trace),
            _document("prose", "The team fixed the crash and shipped a new release."),
        ]
    )

    assert _representative_articles(cluster) == ["prose"]


@pytest.mark.parametrize(
    "line",
    [
        'File "/srv/app/main.py", line 10, in <module>',
        "at com.example.shop.OrderService.load(OrderService.java:42)",
        "at jdk.internal.reflect.GeneratedMethodAccessor1.invoke(Unknown Source)",
        "at java.base/java.io.FileOutputStream.writeBytes(Native Method)",
        "at Object.<anonymous> (/srv/app/src/index.js:10:3)",
        "at async handleRequest (file:///srv/app/src/server.mjs:88:9)",
        "at Module._compile (node:internal/modules/cjs/loader:1376:14)",
        "at /srv/app/src/background/worker.js:10:3",
        "Caused by: java.io.IOException: No space left on device",
        'Exception in thread "main" java.lang.NullPointerException: name is null',
        "Uncaught (in promise) TypeError: Failed to fetch dynamically",
        "requests.exceptions.ConnectionError: connection refused by peer",
        "panic: runtime error: index out of range [5] with length 3",
        "fatal error: all goroutines are asleep - deadlock!",
    ],
)
def test_single_stack_trace_line_is_never_a_representative(line: str) -> None:
    cluster = _run_single_cluster([_document("trace", line)])

    assert not cluster.representatives


@pytest.mark.parametrize(
    "code",
    [
        "if (items.length > 0) { return renderItems(items); }",
        "const total = await loadOrders(customerId); render(total);",
        "if err := run(ctx); err != nil { log.Fatal(err) }",
        'throw new IllegalStateException("order is already closed")',
        'raise InvalidImageException("unsupported image header")',
        "except (OSError, HTTPException): return fallback_response",
    ],
)
def test_code_fragment_is_never_a_representative(code: str) -> None:
    cluster = _run_single_cluster([_document("code", code)])

    assert not cluster.representatives


@pytest.mark.parametrize(
    ("cap", "expected"),
    [
        (1, ["art-5"]),
        (3, ["art-5", "art-4", "art-3"]),
        (20, ["art-5", "art-4", "art-3", "art-2", "art-1", "art-0"]),
    ],
)
def test_representatives_follow_mmr_order_up_to_the_cap(cap: int, expected: list[str]) -> None:
    documents = [
        _document(f"art-{i}", f"Report number {i} covers a separate topic in detail.")
        for i in range(6)
    ]

    cluster = _run_single_cluster(
        documents, embedder=RisingCentralityEmbedder(), max_sentences_per_cluster=cap
    )

    assert _representative_articles(cluster) == expected


def test_representatives_backfill_only_the_shortfall_after_mmr() -> None:
    documents = [
        _document(f"art-{i}", f"Report number {i} covers a separate topic in detail.")
        for i in range(4)
    ]
    documents.append(
        _document(
            "art-pair",
            "The last report opens with its main finding. It then repeats the finding in full.",
        )
    )

    cluster = _run_single_cluster(
        documents, embedder=RisingCentralityEmbedder(), max_sentences_per_cluster=3
    )

    # MMR picks both art-pair sentences, then art-3; one per article leaves one backfill slot.
    assert _representative_articles(cluster) == ["art-pair", "art-3", "art-0"]


def test_pipeline_filters_short_sentences() -> None:
    """Test that pipeline filters out short sentences from representatives."""
    settings = Settings(model_id="fake")
    pipeline = EvidencePipeline(settings=settings, embedder=FakeEmbedder(), process_pool=None)
    pipeline.clusterer = FakeClusterer()  # type: ignore[assignment]
    pipeline._compute_topics = lambda corpora: [[] for _ in corpora]  # type: ignore[attr-defined]

    request = EvidenceRequest(
        job_id="job",
        genre="ai",
        documents=[
            ClusterDocument(
                article_id="art1",
                paragraphs=[
                    # Paragraph contains a short sentence that should be filtered out
                    "This is a valid sentence with sufficient length to pass validation. short. Another valid sentence that exceeds the minimum length requirement.",
                ],
            ),
            ClusterDocument(
                article_id="art2",
                paragraphs=["Yet another valid sentence that meets the length criteria."],
            ),
        ],
    )

    response = pipeline.run(request)

    assert response.job_id == "job"
    assert response.genre == "ai"
    # All representatives should have valid text (>= 20 chars)
    for cluster in response.clusters:
        for rep in cluster.representatives:
            assert len(rep.text) >= MIN_REPRESENTATIVE_CHARS, (
                f"Representative text too short: {rep.text}"
            )


def test_pipeline_filters_code_fragments() -> None:
    """Test that pipeline filters out code fragment-like sentences from representatives."""
    settings = Settings(model_id="fake")
    pipeline = EvidencePipeline(settings=settings, embedder=FakeEmbedder(), process_pool=None)
    pipeline.clusterer = FakeClusterer()  # type: ignore[assignment]
    pipeline._compute_topics = lambda corpora: [[] for _ in corpora]  # type: ignore[attr-defined]

    request = EvidenceRequest(
        job_id="job",
        genre="ai",
        documents=[
            ClusterDocument(
                article_id="art1",
                paragraphs=[
                    # Paragraph contains a code fragment-like sentence that should be filtered out
                    "This is a valid sentence with sufficient length to pass validation. stackTrace, }){ ... Another valid sentence that exceeds the minimum length requirement.",
                ],
            ),
            ClusterDocument(
                article_id="art2",
                paragraphs=["Yet another valid sentence that meets the length criteria."],
            ),
        ],
    )

    response = pipeline.run(request)

    assert response.job_id == "job"
    assert response.genre == "ai"
    # All representatives should have valid text (no code fragments)
    for cluster in response.clusters:
        for rep in cluster.representatives:
            assert len(rep.text) >= MIN_REPRESENTATIVE_CHARS, (
                f"Representative text too short: {rep.text}"
            )
            assert "stackTrace" not in rep.text.lower()
            assert "}){" not in rep.text


def test_pipeline_succeeds_when_genre_reduces_to_single_sentence_after_dedup() -> None:
    """A genre that deduplicates down to one sentence must succeed with one cluster."""

    class DuplicateEmbedder(FakeEmbedder):
        def encode(self, sentences: Sequence[str]) -> np.ndarray:
            vec = np.array([[1.0, 0.0, 0.0, 0.0]], dtype=np.float32)
            return np.repeat(vec, max(1, len(sentences)), axis=0)

    settings = Settings(model_id="fake")
    pipeline = EvidencePipeline(settings=settings, embedder=DuplicateEmbedder(), process_pool=None)

    request = EvidenceRequest(
        job_id="job-single",
        genre="ai",
        documents=[
            ClusterDocument(
                article_id="art1",
                paragraphs=[
                    "New product launch highlights artificial intelligence roadmap and research."
                ],
            ),
            ClusterDocument(
                article_id="art2",
                paragraphs=[
                    "New product launch highlights artificial intelligence roadmap and research."
                ],
            ),
        ],
    )

    response = pipeline.run(request)

    assert response.job_id == "job-single"
    assert response.genre == "ai"
    assert response.diagnostics.dedup_pairs == 1
    assert len(response.clusters) == 1
    assert response.clusters[0].size == 1
    assert len(response.clusters[0].representatives) == 1
    assert response.clusters[0].label.top_terms
    assert response.evidence_budget.sentences == 1
