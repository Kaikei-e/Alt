"""Tests for _run_extraction fallback threshold behaviour.

Verifies that primary extraction yielding fewer than min_primary_tags
triggers fallback augmentation, and that merge/dedup/cap logic works.
"""

import sys
from unittest.mock import MagicMock, patch

import pytest

from tag_extractor.config import TagExtractionConfig
from tag_extractor.extract import TagExtractor
from tag_generator.exceptions import ModelLoadError


@pytest.fixture
def extractor() -> TagExtractor:
    """Create a TagExtractor with min_primary_tags=3 and mocked models."""
    config = TagExtractionConfig(
        min_primary_tags=3,
        top_keywords=10,
        use_onnx_runtime=False,
    )
    mock_manager = MagicMock()
    mock_manager.get_models.return_value = (MagicMock(), MagicMock(), MagicMock())
    mock_manager.get_stopwords.return_value = (set(), set())
    mock_manager.get_runtime_metadata.return_value = {
        "embedder_backend": "test",
        "embedder_metadata": {},
    }
    ext = TagExtractor(config=config, model_manager=mock_manager)
    ext._models_loaded = True
    ext._stopwords_loaded = True
    ext._ja_stopwords = set()
    ext._en_stopwords = set()
    return ext


@pytest.fixture
def sklearn_stub(monkeypatch: pytest.MonkeyPatch) -> None:
    """Stand in for scikit-learn, which only the ml dependency group installs."""
    if "sklearn" not in sys.modules:
        mock_sklearn = MagicMock()
        monkeypatch.setitem(sys.modules, "sklearn", mock_sklearn)
        monkeypatch.setitem(sys.modules, "sklearn.feature_extraction", mock_sklearn.feature_extraction)
        monkeypatch.setitem(
            sys.modules,
            "sklearn.feature_extraction.text",
            mock_sklearn.feature_extraction.text,
        )


class TestRunExtractionFallbackThreshold:
    """Tests for _run_extraction min_primary_tags threshold."""

    def test_no_fallback_when_primary_returns_enough_tags(self, extractor: TagExtractor) -> None:
        """Primary returns >= min_primary_tags → no fallback invoked."""
        primary_tags = ["python", "machine-learning", "nlp"]
        primary_conf = {"python": 0.9, "machine-learning": 0.8, "nlp": 0.7}

        with (
            patch.object(extractor, "_extract_keywords_english", return_value=(primary_tags, primary_conf)),
            patch.object(extractor, "_fallback_extraction") as mock_fallback,
        ):
            tags, confidences = extractor._run_extraction("some english text", "en")

        assert tags == primary_tags
        assert confidences == primary_conf
        mock_fallback.assert_not_called()

    def test_fallback_invoked_when_primary_returns_one_tag(self, extractor: TagExtractor) -> None:
        """Primary returns 1 tag (< 3) → fallback invoked, results merged with primary first."""
        primary_tags = ["sapporo"]
        primary_conf = {"sapporo": 0.9}
        fallback_tags = ["hokkaido", "japan", "travel", "beer"]

        with (
            patch.object(extractor, "_extract_keywords_english", return_value=(primary_tags, primary_conf)),
            patch.object(extractor, "_fallback_extraction", return_value=fallback_tags),
        ):
            tags, confidences = extractor._run_extraction("text about sapporo", "en")

        assert tags[0] == "sapporo"  # Primary tag comes first
        assert "hokkaido" in tags
        assert "japan" in tags
        assert len(tags) == len(primary_tags) + len(fallback_tags)  # 1 primary + 4 fallback
        assert confidences["sapporo"] == primary_conf["sapporo"]  # Primary confidence preserved

    def test_fallback_invoked_when_primary_returns_zero_tags(self, extractor: TagExtractor) -> None:
        """Primary returns 0 tags → fallback invoked (existing behaviour preserved)."""
        fallback_tags = ["technology", "software"]

        with (
            patch.object(extractor, "_extract_keywords_english", return_value=([], {})),
            patch.object(extractor, "_fallback_extraction", return_value=fallback_tags),
        ):
            tags, confidences = extractor._run_extraction("some text", "en")

        assert tags == ["technology", "software"]
        assert len(confidences) == len(fallback_tags)

    def test_merged_results_capped_at_top_keywords(self, extractor: TagExtractor) -> None:
        """Primary (2) + fallback (8) merged and capped at top_keywords=10."""
        primary_tags = ["ai", "deep-learning"]
        primary_conf = {"ai": 0.95, "deep-learning": 0.85}
        fallback_tags = ["neural", "tensorflow", "pytorch", "gpu", "cuda", "training", "model", "data"]

        with (
            patch.object(extractor, "_extract_keywords_english", return_value=(primary_tags, primary_conf)),
            patch.object(extractor, "_fallback_extraction", return_value=fallback_tags),
        ):
            tags, _confidences = extractor._run_extraction("text about AI", "en")

        assert len(tags) <= extractor.config.top_keywords
        assert tags[0] == "ai"
        assert tags[1] == "deep-learning"
        assert len(tags) == extractor.config.top_keywords  # 2 primary + 8 fallback = 10 = top_keywords

    def test_graceful_degradation_when_fallback_fails(self, extractor: TagExtractor) -> None:
        """Primary returns 1 tag + fallback raises → return the 1 primary tag."""
        primary_tags = ["sapporo"]
        primary_conf = {"sapporo": 0.9}

        with (
            patch.object(extractor, "_extract_keywords_english", return_value=(primary_tags, primary_conf)),
            patch.object(extractor, "_fallback_extraction", side_effect=Exception("fallback broke")),
        ):
            tags, confidences = extractor._run_extraction("text", "en")

        assert tags == ["sapporo"]
        assert confidences == {"sapporo": 0.9}

    def test_deduplication_between_primary_and_fallback(self, extractor: TagExtractor) -> None:
        """Shared tags between primary and fallback → no duplicates, primary confidence kept."""
        primary_tags = ["python", "ml"]
        primary_conf = {"python": 0.9, "ml": 0.8}
        fallback_tags = ["python", "data-science", "ml", "tensorflow"]  # "python" and "ml" overlap

        with (
            patch.object(extractor, "_extract_keywords_english", return_value=(primary_tags, primary_conf)),
            patch.object(extractor, "_fallback_extraction", return_value=fallback_tags),
        ):
            tags, confidences = extractor._run_extraction("text", "en")

        assert tags.count("python") == 1
        assert tags.count("ml") == 1
        assert tags == ["python", "ml", "data-science", "tensorflow"]
        assert confidences["python"] == primary_conf["python"]  # Primary confidence preserved, not overwritten

    def test_extract_tags_with_metrics_raises_when_model_loader_raises_model_load_error(self) -> None:
        """ModelLoadError from model_manager must propagate out of extract_tags_with_metrics."""
        config = TagExtractionConfig(use_onnx_runtime=False)
        failing_manager = MagicMock()
        failing_manager.get_models.side_effect = ModelLoadError("Missing ML dependency")
        failing_manager.get_stopwords.return_value = (set(), set())
        ext = TagExtractor(config=config, model_manager=failing_manager)

        with pytest.raises(ModelLoadError, match="Missing ML dependency"):
            ext.extract_tags_with_metrics(
                "Machine Learning Overview",
                "Machine learning and artificial intelligence are transforming software engineering.",
            )

    @pytest.mark.usefixtures("sklearn_stub")
    def test_extract_tags_with_metrics_propagates_unexpected_runtime_error(self) -> None:
        """Runtime faults in KeyBERT.extract_keywords (English) must propagate rather than fall back or return []."""
        config = TagExtractionConfig(use_onnx_runtime=False)
        mock_keybert = MagicMock()
        mock_keybert.extract_keywords.side_effect = RuntimeError("OOM during embedding")
        mock_manager = MagicMock()
        mock_manager.get_models.return_value = (MagicMock(), mock_keybert, MagicMock())
        mock_manager.get_stopwords.return_value = (set(), set())
        mock_manager.get_runtime_metadata.return_value = {
            "embedder_backend": "test",
            "embedder_metadata": {},
        }
        ext = TagExtractor(config=config, model_manager=mock_manager)

        with (
            patch.object(ext, "_detect_language", return_value="en"),
            pytest.raises(RuntimeError, match="OOM during embedding"),
        ):
            ext.extract_tags_with_metrics(
                "Machine Learning Overview",
                "Machine learning and artificial intelligence are transforming software engineering.",
            )

    @pytest.mark.usefixtures("sklearn_stub")
    def test_extract_tags_with_metrics_propagates_japanese_keybert_runtime_error(self) -> None:
        """Runtime faults in KeyBERT.extract_keywords (Japanese) must propagate rather than fall back to frequency."""
        config = TagExtractionConfig(use_onnx_runtime=False, use_japanese_semantic=True)
        mock_keybert = MagicMock()
        mock_keybert.extract_keywords.side_effect = RuntimeError("ONNX session failed")

        def _tok(surface: str) -> MagicMock:
            tok = MagicMock()
            tok.surface = surface
            tok.feature.pos1 = "名詞"
            tok.feature.pos2 = "一般"
            return tok

        tokens = [
            _tok("機械学習"),
            _tok("は"),
            _tok("機械学習"),
            _tok("と"),
            _tok("人工知能"),
            _tok("の"),
            _tok("人工知能"),
        ]
        mock_tagger = MagicMock(side_effect=lambda _text: list(tokens))

        mock_manager = MagicMock()
        mock_manager.get_models.return_value = (MagicMock(), mock_keybert, mock_tagger)
        mock_manager.get_stopwords.return_value = ({"は", "と", "の"}, set())
        mock_manager.get_runtime_metadata.return_value = {
            "embedder_backend": "test",
            "embedder_metadata": {},
        }
        ext = TagExtractor(config=config, model_manager=mock_manager)

        with (
            patch.object(ext, "_detect_language", return_value="ja"),
            pytest.raises(RuntimeError, match="ONNX session failed"),
        ):
            ext.extract_tags_with_metrics(
                "機械学習と人工知能の展望",
                "機械学習は機械学習と人工知能の人工知能による技術革新です。",
            )

    def test_extract_tags_with_metrics_returns_empty_when_text_legitimately_yields_no_tags(self) -> None:
        """Input that legitimately produces no primary or fallback tags still returns [] without raising."""
        config = TagExtractionConfig(use_onnx_runtime=False)
        mock_keybert = MagicMock()
        mock_keybert.extract_keywords.return_value = []
        mock_manager = MagicMock()
        mock_manager.get_models.return_value = (MagicMock(), mock_keybert, MagicMock())
        mock_manager.get_stopwords.return_value = (
            set(),
            {"the", "and", "is", "to", "of", "in", "for", "on", "at", "by", "with", "from"},
        )
        mock_manager.get_runtime_metadata.return_value = {
            "embedder_backend": "test",
            "embedder_metadata": {},
        }
        ext = TagExtractor(config=config, model_manager=mock_manager)

        outcome = ext.extract_tags_with_metrics(
            "the and is",
            "to of in for on at by with from",
        )

        assert outcome.tags == []
        assert outcome.tag_count == 0
