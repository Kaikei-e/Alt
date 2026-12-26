"""Tests for float32 DBCV scoring, missing-metric handling, and all-noise results."""

from __future__ import annotations

import types
from collections.abc import Callable, Sequence
from dataclasses import dataclass, field
from typing import ClassVar
from unittest.mock import MagicMock, patch

import numpy as np
import pytest

from recap_subworker.domain.models import ClusterDocument, EvidenceRequest, HDBSCANSettings
from recap_subworker.gateway.hdbscan_clusterer import HdbscanClustererGateway
from recap_subworker.infra.config import Settings
from recap_subworker.port.clusterer import ClusterResult as PortClusterResult
from recap_subworker.services.clusterer import Clusterer, ClusterResult
from recap_subworker.services.pipeline import EvidencePipeline

_MCS_NO_STRUCTURE = 5
_MCS_MISSING_DBCV = 6
_MCS_MEASURED = 7
_DOC_COUNT = 4


def _make_settings(*, use_bayes_opt: bool = False) -> MagicMock:
    settings = MagicMock(spec=Settings)
    settings.use_bayes_opt = use_bayes_opt
    settings.bayes_opt_trials = 3
    settings.bayes_opt_timeout_seconds = None
    settings.enable_umap_force = False
    settings.enable_umap_auto = False
    settings.umap_threshold_sentences = 100
    settings.umap_n_neighbors = 15
    settings.umap_n_components = 8
    settings.umap_min_dist = 0.0
    settings.hdbscan_min_cluster_size = 5
    settings.hdbscan_min_samples = 2
    settings.hdbscan_cluster_selection_method = "eom"
    settings.hdbscan_timeout_seconds = 30
    settings.noise_recluster_enabled = False
    settings.noise_recluster_min_points = 30
    settings.noise_recluster_max_clusters = 10
    settings.clustering_recursive_enabled = True
    return settings


class _AllNoiseHDBSCAN:
    labels_to_return: ClassVar[np.ndarray] = np.array([], dtype=int)
    probs_to_return: ClassVar[np.ndarray] = np.array([], dtype=float)

    def __init__(self, **kwargs: object) -> None:
        pass

    def fit(self, features: np.ndarray) -> _AllNoiseHDBSCAN:
        self.labels_ = _AllNoiseHDBSCAN.labels_to_return.copy()
        self.probabilities_ = _AllNoiseHDBSCAN.probs_to_return.copy()
        return self


def test_calculate_dbcv_accepts_float32_embeddings() -> None:
    rng = np.random.default_rng(7)
    c1 = rng.normal(loc=0.0, scale=0.1, size=(12, 8)).astype(np.float32)
    c2 = rng.normal(loc=4.0, scale=0.1, size=(12, 8)).astype(np.float32)
    embeddings = np.vstack([c1, c2]).astype(np.float32)
    assert embeddings.dtype == np.float32
    labels = np.array([0] * 12 + [1] * 12, dtype=int)

    clusterer = Clusterer(_make_settings())
    dbcv = clusterer._calculate_dbcv(embeddings, labels)

    assert dbcv is not None
    assert np.isfinite(dbcv)


def test_cluster_all_noise_returns_single_unstructured_cluster() -> None:
    rng = np.random.default_rng(11)
    embeddings = rng.normal(size=(12, 8)).astype(np.float32)
    _AllNoiseHDBSCAN.labels_to_return = np.full(12, -1, dtype=int)
    _AllNoiseHDBSCAN.probs_to_return = np.zeros(12, dtype=float)

    clusterer = Clusterer(_make_settings())
    with patch("recap_subworker.services.clusterer.HDBSCAN", _AllNoiseHDBSCAN):
        result = clusterer.cluster(embeddings, min_cluster_size=5, min_samples=2)

    assert result.found_clusters is False
    assert result.used_umap is False
    assert result.dbcv_score is None
    assert result.silhouette_score is None
    np.testing.assert_array_equal(result.labels, np.zeros(12, dtype=int))
    np.testing.assert_array_equal(result.probabilities, np.zeros(12, dtype=float))


def test_cluster_too_few_points_marks_found_clusters_false() -> None:
    embeddings = np.ones((3, 8), dtype=np.float32)
    clusterer = Clusterer(_make_settings())

    result = clusterer.cluster(embeddings, min_cluster_size=5, min_samples=2)

    assert result.found_clusters is False
    np.testing.assert_array_equal(result.labels, np.zeros(3, dtype=int))


def test_grid_prefers_negative_valid_score_over_no_structure() -> None:
    embeddings = np.ones((12, 8), dtype=np.float32)
    clusterer = Clusterer(_make_settings())

    def fake_cluster(
        emb: np.ndarray, *, min_cluster_size: int, min_samples: int, **kwargs: object
    ) -> ClusterResult:
        if min_cluster_size == _MCS_NO_STRUCTURE:
            return ClusterResult(
                labels=np.zeros(emb.shape[0], dtype=int),
                probabilities=np.zeros(emb.shape[0], dtype=float),
                used_umap=False,
                params=HDBSCANSettings(min_cluster_size=_MCS_NO_STRUCTURE, min_samples=min_samples),
                dbcv_score=None,
                silhouette_score=None,
                found_clusters=False,
            )
        return ClusterResult(
            labels=np.array([0] * 6 + [1] * 6, dtype=int),
            probabilities=np.ones(emb.shape[0], dtype=float),
            used_umap=False,
            params=HDBSCANSettings(min_cluster_size=min_cluster_size, min_samples=min_samples),
            dbcv_score=-0.25,
            silhouette_score=-0.10,
            found_clusters=True,
        )

    with patch.object(clusterer, "cluster", side_effect=fake_cluster):
        result = clusterer.optimize_clustering(
            embeddings,
            min_cluster_size_range=[_MCS_NO_STRUCTURE, _MCS_MEASURED],
            min_samples_range=[1],
            umap_n_neighbors_range=[None],
            umap_n_components_range=[8],
        )

    assert result.found_clusters is True
    assert result.params.min_cluster_size == _MCS_MEASURED


def test_grid_prefers_measured_negative_dbcv_over_missing_dbcv() -> None:
    embeddings = np.ones((12, 8), dtype=np.float32)
    clusterer = Clusterer(_make_settings())

    def fake_cluster(
        emb: np.ndarray, *, min_cluster_size: int, min_samples: int, **kwargs: object
    ) -> ClusterResult:
        if min_cluster_size == _MCS_NO_STRUCTURE:
            return ClusterResult(
                labels=np.array([0] * 6 + [1] * 6, dtype=int),
                probabilities=np.ones(emb.shape[0], dtype=float),
                used_umap=False,
                params=HDBSCANSettings(min_cluster_size=_MCS_NO_STRUCTURE, min_samples=min_samples),
                dbcv_score=None,
                silhouette_score=0.5,
                found_clusters=True,
            )
        return ClusterResult(
            labels=np.array([0] * 6 + [1] * 6, dtype=int),
            probabilities=np.ones(emb.shape[0], dtype=float),
            used_umap=False,
            params=HDBSCANSettings(min_cluster_size=min_cluster_size, min_samples=min_samples),
            dbcv_score=-0.3,
            silhouette_score=0.5,
            found_clusters=True,
        )

    with patch.object(clusterer, "cluster", side_effect=fake_cluster):
        result = clusterer.optimize_clustering(
            embeddings,
            min_cluster_size_range=[_MCS_NO_STRUCTURE, _MCS_MEASURED],
            min_samples_range=[1],
            umap_n_neighbors_range=[None],
            umap_n_components_range=[8],
        )

    assert result.params.min_cluster_size == _MCS_MEASURED
    assert result.dbcv_score == pytest.approx(-0.3)


def test_grid_skips_recursive_cluster_when_no_structure() -> None:
    embeddings = np.ones((12, 8), dtype=np.float32)
    token_counts = np.full(12, 100, dtype=int)
    clusterer = Clusterer(_make_settings())
    unstructured = ClusterResult(
        labels=np.zeros(12, dtype=int),
        probabilities=np.zeros(12, dtype=float),
        used_umap=False,
        params=HDBSCANSettings(min_cluster_size=_MCS_NO_STRUCTURE, min_samples=1),
        dbcv_score=None,
        silhouette_score=None,
        found_clusters=False,
    )

    with (
        patch.object(clusterer, "cluster", return_value=unstructured),
        patch.object(clusterer, "recursive_cluster") as mock_recursive,
    ):
        result = clusterer.optimize_clustering(
            embeddings,
            min_cluster_size_range=[_MCS_NO_STRUCTURE],
            min_samples_range=[1],
            umap_n_neighbors_range=[None],
            umap_n_components_range=[8],
            token_counts=token_counts,
        )

    assert result.found_clusters is False
    mock_recursive.assert_not_called()


@dataclass
class _SequentialTrial:
    number: int
    mcs: int
    ms: int = 1
    calls: list[str] = field(default_factory=list)

    def suggest_int(self, name: str, low: int, high: int) -> int:
        self.calls.append(name)
        if name == "min_cluster_size":
            return self.mcs
        return self.ms

    def suggest_categorical(self, name: str, choices: list[int]) -> int:
        self.calls.append(name)
        return choices[0]


def _make_fake_optuna(study: object) -> tuple[types.ModuleType, types.ModuleType]:
    optuna_mod = types.ModuleType("optuna")
    samplers_mod = types.ModuleType("optuna.samplers")
    optuna_mod.create_study = lambda *, direction, sampler: study  # type: ignore[attr-defined]
    samplers_mod.TPESampler = lambda *, seed: None  # type: ignore[attr-defined]
    optuna_mod.samplers = samplers_mod  # type: ignore[attr-defined]
    return optuna_mod, samplers_mod


def test_optuna_prefers_negative_valid_score_over_no_structure_and_missing_dbcv() -> None:
    embeddings = np.ones((12, 8), dtype=np.float32)
    clusterer = Clusterer(_make_settings(use_bayes_opt=True))

    class _FakeStudy:
        def __init__(self) -> None:
            self.best_params: dict[str, int] = {}
            self.values: list[float] = []

        def optimize(
            self,
            func: Callable[[_SequentialTrial], float],
            *,
            n_trials: int,
            timeout: int | None = None,
        ) -> None:
            trials = [
                _SequentialTrial(0, _MCS_NO_STRUCTURE),
                _SequentialTrial(1, _MCS_MISSING_DBCV),
                _SequentialTrial(2, _MCS_MEASURED),
            ]
            best_val = float("-inf")
            for trial in trials:
                val = func(trial)
                self.values.append(val)
                if val > best_val or not self.best_params:
                    best_val = val
                    self.best_params = {"min_cluster_size": trial.mcs, "min_samples": trial.ms}

    study = _FakeStudy()
    optuna_mod, samplers_mod = _make_fake_optuna(study)

    def fake_cluster(
        emb: np.ndarray, *, min_cluster_size: int, min_samples: int, **kwargs: object
    ) -> ClusterResult:
        if min_cluster_size == _MCS_NO_STRUCTURE:
            return ClusterResult(
                labels=np.zeros(emb.shape[0], dtype=int),
                probabilities=np.zeros(emb.shape[0], dtype=float),
                used_umap=False,
                params=HDBSCANSettings(min_cluster_size=_MCS_NO_STRUCTURE, min_samples=min_samples),
                dbcv_score=None,
                silhouette_score=None,
                found_clusters=False,
            )
        if min_cluster_size == _MCS_MISSING_DBCV:
            return ClusterResult(
                labels=np.array([0] * 6 + [1] * 6, dtype=int),
                probabilities=np.ones(emb.shape[0], dtype=float),
                used_umap=False,
                params=HDBSCANSettings(min_cluster_size=_MCS_MISSING_DBCV, min_samples=min_samples),
                dbcv_score=None,
                silhouette_score=0.5,
                found_clusters=True,
            )
        return ClusterResult(
            labels=np.array([0] * 6 + [1] * 6, dtype=int),
            probabilities=np.ones(emb.shape[0], dtype=float),
            used_umap=False,
            params=HDBSCANSettings(min_cluster_size=min_cluster_size, min_samples=min_samples),
            dbcv_score=-0.3,
            silhouette_score=0.1,
            found_clusters=True,
        )

    with (
        patch.dict("sys.modules", {"optuna": optuna_mod, "optuna.samplers": samplers_mod}),
        patch.object(clusterer, "cluster", side_effect=fake_cluster),
    ):
        result = clusterer.optimize_clustering(
            embeddings,
            min_cluster_size_range=[_MCS_NO_STRUCTURE, _MCS_MISSING_DBCV, _MCS_MEASURED],
            min_samples_range=[1],
            umap_n_neighbors_range=[None],
            umap_n_components_range=[8],
        )

    assert study.values[0] == float("-inf")
    assert study.values[1] == float("-inf")
    assert study.values[2] == pytest.approx(0.6 * 0.1 + 0.4 * -0.3)
    assert result.params.min_cluster_size == _MCS_MEASURED
    assert result.found_clusters is True


def test_optuna_prefers_unscored_found_clusters_over_no_structure_when_all_unscored() -> None:
    embeddings = np.ones((12, 8), dtype=np.float32)
    clusterer = Clusterer(_make_settings(use_bayes_opt=True))

    class _FakeStudy:
        def __init__(self) -> None:
            self.best_params: dict[str, int] = {}

        def optimize(
            self,
            func: Callable[[_SequentialTrial], float],
            *,
            n_trials: int,
            timeout: int | None = None,
        ) -> None:
            # Deliberately pick trial 0 (no structure) in Optuna when both return -inf.
            func(_SequentialTrial(0, _MCS_NO_STRUCTURE))
            func(_SequentialTrial(1, _MCS_MEASURED))
            self.best_params = {"min_cluster_size": _MCS_NO_STRUCTURE, "min_samples": 1}

    study = _FakeStudy()
    optuna_mod, samplers_mod = _make_fake_optuna(study)

    def fake_cluster(
        emb: np.ndarray, *, min_cluster_size: int, min_samples: int, **kwargs: object
    ) -> ClusterResult:
        if min_cluster_size == _MCS_NO_STRUCTURE:
            return ClusterResult(
                labels=np.zeros(emb.shape[0], dtype=int),
                probabilities=np.zeros(emb.shape[0], dtype=float),
                used_umap=False,
                params=HDBSCANSettings(min_cluster_size=_MCS_NO_STRUCTURE, min_samples=min_samples),
                dbcv_score=None,
                silhouette_score=None,
                found_clusters=False,
            )
        return ClusterResult(
            labels=np.zeros(emb.shape[0], dtype=int),
            probabilities=np.ones(emb.shape[0], dtype=float),
            used_umap=False,
            params=HDBSCANSettings(min_cluster_size=min_cluster_size, min_samples=min_samples),
            dbcv_score=None,
            silhouette_score=None,
            found_clusters=True,
        )

    with (
        patch.dict("sys.modules", {"optuna": optuna_mod, "optuna.samplers": samplers_mod}),
        patch.object(clusterer, "cluster", side_effect=fake_cluster),
    ):
        result = clusterer.optimize_clustering(
            embeddings,
            min_cluster_size_range=[_MCS_NO_STRUCTURE, _MCS_MEASURED],
            min_samples_range=[1],
            umap_n_neighbors_range=[None],
            umap_n_components_range=[8],
        )

    assert result.found_clusters is True
    assert result.params.min_cluster_size == _MCS_MEASURED


class _FakeEmbedder:
    def __init__(self) -> None:
        self.config = type("Cfg", (), {"backend": "fake", "model_id": "fake"})()

    def encode(self, sentences: Sequence[str]) -> np.ndarray:
        rng = np.random.default_rng(1)
        vecs = rng.normal(size=(len(sentences), 16)).astype(np.float32)
        norms = np.linalg.norm(vecs, axis=1, keepdims=True)
        return vecs / np.where(norms == 0, 1.0, norms)

    def warmup(self, samples: Sequence[str]) -> int:
        return len(list(samples))

    def close(self) -> None:
        pass


class _UnstructuredClusterer:
    def optimize_clustering(self, embeddings: np.ndarray, **kwargs: object) -> ClusterResult:
        n = embeddings.shape[0]
        return ClusterResult(
            labels=np.zeros(n, dtype=int),
            probabilities=np.zeros(n, dtype=float),
            used_umap=False,
            params=HDBSCANSettings(min_cluster_size=_MCS_NO_STRUCTURE, min_samples=2),
            dbcv_score=None,
            silhouette_score=None,
            found_clusters=False,
        )

    def subcluster_other(
        self, embeddings: np.ndarray, token_counts: np.ndarray | None = None
    ) -> ClusterResult:
        return self.optimize_clustering(embeddings)


def test_pipeline_no_structure_emits_single_cluster_with_noise_ratio_one() -> None:
    settings = Settings(model_id="fake")
    pipeline = EvidencePipeline(settings=settings, embedder=_FakeEmbedder(), process_pool=None)
    pipeline.clusterer = _UnstructuredClusterer()  # type: ignore[assignment]
    pipeline._compute_topics = lambda corpora: [["fallback"] for _ in corpora]  # type: ignore[assignment]

    docs = [
        ClusterDocument(
            article_id=f"art-{i}",
            source_url=f"https://example.com/{i}",
            paragraphs=[f"Sentence {i} with sufficient length for representative selection."],
        )
        for i in range(_DOC_COUNT)
    ]
    request = EvidenceRequest(job_id="job-no-struct", genre="tech", documents=docs)

    response = pipeline.run(request)

    assert len(response.clusters) == 1
    assert response.clusters[0].cluster_id == 0
    assert response.clusters[0].size == _DOC_COUNT
    assert len(response.clusters[0].representatives) == _DOC_COUNT
    assert response.diagnostics.noise_ratio == 1.0
    assert response.diagnostics.dbcv_score is None
    assert response.diagnostics.silhouette_score is None


def test_gateway_preserves_found_clusters_flag() -> None:
    gateway = HdbscanClustererGateway(_make_settings())
    rng = np.random.default_rng(3)
    embeddings = rng.normal(size=(8, 8)).astype(np.float32)
    _AllNoiseHDBSCAN.labels_to_return = np.full(8, -1, dtype=int)
    _AllNoiseHDBSCAN.probs_to_return = np.zeros(8, dtype=float)

    with patch("recap_subworker.services.clusterer.HDBSCAN", _AllNoiseHDBSCAN):
        result = gateway.cluster(embeddings, min_cluster_size=5, min_samples=2)

    assert isinstance(result, PortClusterResult)
    assert result.found_clusters is False
