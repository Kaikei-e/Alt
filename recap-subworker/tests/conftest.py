"""Shared test fixtures for recap-subworker tests."""

from __future__ import annotations

import ctypes
import hashlib
import os
import sys
import tempfile
from collections.abc import Iterator, Sequence
from dataclasses import dataclass
from pathlib import Path
from types import SimpleNamespace
from typing import TYPE_CHECKING, Never
from unittest.mock import AsyncMock

if TYPE_CHECKING:
    from fastapi import FastAPI
    from fastapi.testclient import TestClient

import numpy as np
import pytest

from recap_subworker.domain.models import (
    ClusterDocument,
    EvidenceConstraints,
    EvidenceRequest,
    HDBSCANSettings,
)
from recap_subworker.infra.config import Settings
from recap_subworker.port.clusterer import ClusterResult


@dataclass
class _RaskEnvState:
    test_directory: tempfile.TemporaryDirectory[str] | None = None
    original_rask_token_file: str | None = None
    original_otel_enabled: str | None = None


_RASK_ENV_STATE = _RaskEnvState()


def pytest_configure() -> None:
    """Provide a test-only credential before test-module application imports."""
    _RASK_ENV_STATE.original_rask_token_file = os.environ.get("RASK_INGEST_TOKEN_FILE")
    _RASK_ENV_STATE.original_otel_enabled = os.environ.get("OTEL_ENABLED")
    _RASK_ENV_STATE.test_directory = tempfile.TemporaryDirectory(prefix="recap-test-rask-")
    token_path = Path(_RASK_ENV_STATE.test_directory.name) / "ingest-token"
    token_path.write_text("TestRaskIngestToken1234567890", encoding="utf-8")
    os.environ["RASK_INGEST_TOKEN_FILE"] = str(token_path)
    # Wire tests explicitly enable the real SDK in isolated child processes.
    os.environ["OTEL_ENABLED"] = "false"
    _preload_venv_tbb()


def _preload_venv_tbb() -> None:
    # umap-learn >= 0.6 compiles a parallel Numba function on import, which loads
    # libtbb.so.12 via the TBB threading layer. The image puts <venv>/lib on
    # LD_LIBRARY_PATH; a bare pytest run does not, so load it by path here.
    libtbb = Path(sys.prefix) / "lib" / "libtbb.so.12"
    if sys.platform == "linux" and libtbb.is_file():
        ctypes.CDLL(str(libtbb), mode=ctypes.RTLD_GLOBAL)


def pytest_unconfigure() -> None:
    """Restore the caller environment and remove the test-only credential."""
    if _RASK_ENV_STATE.original_rask_token_file is None:
        os.environ.pop("RASK_INGEST_TOKEN_FILE", None)
    else:
        os.environ["RASK_INGEST_TOKEN_FILE"] = _RASK_ENV_STATE.original_rask_token_file
    if _RASK_ENV_STATE.original_otel_enabled is None:
        os.environ.pop("OTEL_ENABLED", None)
    else:
        os.environ["OTEL_ENABLED"] = _RASK_ENV_STATE.original_otel_enabled
    if _RASK_ENV_STATE.test_directory is not None:
        _RASK_ENV_STATE.test_directory.cleanup()


class HashEmbedder:
    """Deterministic fake embedder using xxhash-like hashing.

    Produces reproducible embeddings based on text content,
    satisfying EmbedderPort protocol.
    """

    def __init__(self, dim: int = 64) -> None:
        self.dim = dim
        self.config = type("Cfg", (), {"backend": "hash", "model_id": "hash-fake"})()

    def encode(self, sentences: Sequence[str]) -> np.ndarray:
        result = np.zeros((len(sentences), self.dim), dtype=np.float32)
        for i, text in enumerate(sentences):
            digest = hashlib.sha256(text.encode()).digest()
            for j in range(min(self.dim, 32)):
                result[i, j] = (digest[j] - 128) / 128.0
            # L2-normalize
            norm = np.linalg.norm(result[i])
            if norm > 0:
                result[i] /= norm
        return result

    def warmup(self, samples: Sequence[str]) -> int:
        return len(list(samples))

    def close(self) -> None:
        pass


class FakeClusterer:
    """Fake clusterer that assigns all items to n_clusters groups."""

    def __init__(self, n_clusters: int = 3) -> None:
        self.n_clusters = n_clusters

    def cluster(  # noqa: PLR0913 - matches ClustererPort.cluster signature
        self,
        embeddings: np.ndarray,
        *,
        min_cluster_size: int,
        min_samples: int,
        umap_n_neighbors: int | None = None,
        umap_n_components: int | None = None,
        umap_min_dist: float | None = None,
        hdbscan_cluster_selection_epsilon: float | None = None,
        hdbscan_cluster_selection_method: str | None = None,
        hdbscan_allow_single_cluster: bool | None = None,
    ) -> ClusterResult:
        n = embeddings.shape[0]
        labels = np.array([i % self.n_clusters for i in range(n)], dtype=int)
        probs = np.ones(n, dtype=float)
        return ClusterResult(
            labels,
            probs,
            False,
            HDBSCANSettings(
                min_cluster_size=min_cluster_size,
                min_samples=min_samples,
            ),
        )

    def optimize_clustering(  # noqa: PLR0913 - matches ClustererPort.optimize_clustering signature
        self,
        embeddings: np.ndarray,
        *,
        min_cluster_size_range: Sequence[int] | None = None,
        min_samples_range: Sequence[int | None] | None = None,
        umap_n_neighbors_range: Sequence[int | None] | None = None,
        umap_n_components_range: Sequence[int | None] | None = None,
        hdbscan_cluster_selection_method: str = "eom",
        hdbscan_allow_single_cluster: bool = False,
        token_counts: np.ndarray | None = None,
    ) -> ClusterResult:
        min_cluster_size = min_cluster_size_range[0] if min_cluster_size_range else 3
        first_samples = min_samples_range[0] if min_samples_range else None
        min_samples = first_samples if first_samples is not None else 2
        return self.cluster(
            embeddings,
            min_cluster_size=min_cluster_size,
            min_samples=min_samples,
        )

    def subcluster_other(
        self,
        embeddings: np.ndarray,
        token_counts: np.ndarray | Sequence[int] | None = None,
    ) -> ClusterResult:
        return self.cluster(embeddings, min_cluster_size=3, min_samples=2)

    def recursive_cluster(
        self,
        embeddings: np.ndarray,
        labels: np.ndarray,
        probabilities: np.ndarray,
        token_counts: np.ndarray | Sequence[int] | None,
    ) -> tuple[np.ndarray, np.ndarray]:
        return labels, probabilities


@pytest.fixture
def fake_embedder() -> HashEmbedder:
    """Deterministic fake embedder for unit tests."""
    return HashEmbedder(dim=64)


@pytest.fixture
def fake_clusterer() -> FakeClusterer:
    """Fake clusterer returning n_clusters groups."""
    return FakeClusterer(n_clusters=3)


@pytest.fixture(autouse=True, scope="session")
def _allow_embedding_drift_in_tests() -> None:
    """Disable the embedder fingerprint guard for the entire test session.

    Tests routinely construct ``Settings(model_id="fake")`` (or rely on
    HashEmbedder fixtures) while the recap-subworker repo carries a real
    BGE-M3 sidecar at ``data/genre_classifier_ja.meta.json``. The boot
    validator added in ADR-... compares those identities and would crash
    every test that touches Settings without this opt-out. Production is
    unaffected — the env var defaults to False and the validator runs.
    """
    os.environ.setdefault("RECAP_SUBWORKER_ALLOW_EMBEDDING_DRIFT", "true")


@pytest.fixture(autouse=True, scope="session")
def _default_admin_auth_disabled_in_tests() -> None:
    """Default `/admin/*` and `/v1/runs` to unauthenticated in the suite.

    `create_app()`'s lifespan calls `load_admin_auth_config()`, which raises
    unless `ADMIN_AUTH=disabled` or a real `ADMIN_TOKEN_FILE` is set (see
    `app/infra/admin_auth.py`). Every test that boots the app via
    `TestClient(create_app())` would otherwise fail fast on the missing
    token file. `tests/unit/test_admin_auth.py` opts back in per-test via
    `monkeypatch.setenv`, which overrides this default for that test only.
    """
    os.environ.setdefault("ADMIN_AUTH", "disabled")


@pytest.fixture(autouse=True, scope="session")
def _default_inference_auth_disabled_in_tests() -> None:
    """Let tests build ollama-remote Settings without a proxy token file.

    `Settings(model_backend="ollama-remote")` refuses to boot unless
    `INFERENCE_SERVICE_TOKEN_FILE` is set or `INFERENCE_AUTH=disabled`.
    `tests/unit/test_inference_auth_wiring.py` opts back in per-test via
    `monkeypatch.delenv`.
    """
    os.environ.setdefault("INFERENCE_AUTH", "disabled")


@pytest.fixture
def test_settings() -> Settings:
    """Minimal Settings instance for unit tests."""
    return Settings(model_id="fake")


def make_cluster_document(
    article_id: str = "art-1",
    paragraph_text: str = "x" * 80,
    n_paragraphs: int = 1,
) -> ClusterDocument:
    """Factory for ClusterDocument with valid defaults."""
    return ClusterDocument(
        article_id=article_id,
        title="Test Article",
        paragraphs=[paragraph_text] * n_paragraphs,
    )


def make_evidence_request(
    n_docs: int = 5,
    job_id: str = "test-job",
    genre: str = "tech",
) -> EvidenceRequest:
    """Factory for EvidenceRequest with valid defaults."""
    return EvidenceRequest(
        job_id=job_id,
        genre=genre,
        documents=[make_cluster_document(article_id=f"art-{i}") for i in range(n_docs)],
        constraints=EvidenceConstraints(),
    )


# ---------------------------------------------------------------------------
# Phase 1 unblock: prevent unit tests from triggering real ML / subprocess
# initialization through the ServiceContainer lazy properties.
#
# Root cause (see docs/ADR/000726 → 000727): once create_app() moved the
# ServiceContainer ownership into the FastAPI lifespan, every fresh app
# instance resolves container.run_manager on first request. That access
# transitively boots a spawn ProcessPoolExecutor (re-importing torch /
# sentence-transformers / numpy 2.x in the child) AND a real
# GenreClassifierService / Embedder. Dispatched through a single anyio
# worker thread, this stalls indefinitely — not a Starlette/anyio bug but
# a CPython spawn + torch import-lock interaction (cpython#105829).
#
# The fix for unit tests is to never let request handling reach those
# lazy properties. We install an autouse override that swaps every heavy
# FastAPI dependency used in the /v1/* routers with an in-memory fake.
# Individual tests can still override back to a purpose-built fake via
# app.dependency_overrides[...] inside the test itself.
# ---------------------------------------------------------------------------


class _StubRunManager:
    async def create_run(self, submission: object) -> Never:
        raise NotImplementedError(
            "Install a purpose-built RunManager stub via "
            "app.dependency_overrides[deps.get_submit_run_usecase_dep]"
        )

    async def create_classification_run(self, submission: object) -> Never:
        raise NotImplementedError(
            "Install a purpose-built RunManager stub via "
            "app.dependency_overrides[deps.get_submit_classification_run_usecase_dep]"
        )

    async def get_run(self, run_id: int) -> None:
        return None


class _StubClassifier:
    def predict_batch(
        self,
        *args: object,
        **kwargs: object,
    ) -> list[object]:
        return []


class _StubClassificationRunner:
    async def submit_run(
        self,
        *args: object,
        **kwargs: object,
    ) -> None:
        return None

    async def get_run(self, run_id: int) -> None:
        return None


class _StubContentExtractor:
    async def extract(
        self,
        *args: object,
        **kwargs: object,
    ) -> str:
        return ""


class _StubCoarseClassifier:
    def classify(
        self,
        *args: object,
        **kwargs: object,
    ) -> dict[str, object]:
        return {"top_genres": [], "confidence": 0.0}


class _StubAdminJobService:
    async def shutdown(self) -> None:
        return None

    async def enqueue_graph_job(self) -> str:
        return "stub-job"

    async def enqueue_learning_job(self) -> str:
        return "stub-job"

    async def get_job(self, job_id: str) -> None:
        return None


class _StubLearningClient:
    async def send_learning_payload(self, payload: object) -> SimpleNamespace:
        return SimpleNamespace(status_code=200, headers={}, json=dict)

    async def close(self) -> None:
        return None


@pytest.fixture(autouse=True)
def _override_heavy_dependencies(request: pytest.FixtureRequest) -> Iterator[None]:
    """Default unit-test dependency overrides.

    Applied to every test that instantiates ``create_app()`` unless the test
    explicitly opts out with the ``no_heavy_override`` marker. Prevents the
    TestClient from resolving ``container.run_manager`` / ``.classifier`` /
    ``.process_pool`` on the request path — which is what locks up the
    event loop worker thread on Python 3.14 + spawn PPE bootstrap.
    """
    if "no_heavy_override" in request.keywords:
        yield
        return

    # Lazy import inside the fixture so test files that never spin up the
    # app do not pay the import cost.
    import asyncio as _asyncio  # noqa: PLC0415 - lazy import avoids FastAPI/app cost in non-app tests

    from fastapi import (  # noqa: PLC0415 - lazy import avoids FastAPI/app cost in non-app tests
        FastAPI as _FastAPI,
    )
    from fastapi.testclient import (  # noqa: PLC0415 - lazy import avoids FastAPI/app cost in non-app tests
        TestClient as _TestClient,
    )

    from recap_subworker.app import (  # noqa: PLC0415 - lazy import avoids FastAPI/app cost in non-app tests
        deps as _deps,
    )
    from recap_subworker.app.main import (  # noqa: PLC0415 - lazy import avoids FastAPI/app cost in non-app tests
        create_app as _create_app,
    )

    # Patch TestClient to inject the overrides the moment an app is built.
    original_create_app = _deps.__dict__.get("__create_app_sentinel__")
    if original_create_app is None:
        original_create_app = _create_app

    def _install(app: FastAPI) -> None:
        # Per-operation usecase stubs delegate to the same _StubRunManager
        # so handler tests never hit the container's heavy properties.
        stub_manager = _StubRunManager()

        from recap_subworker.usecase.submit_run import (  # noqa: PLC0415 - lazy import avoids FastAPI/app cost in non-app tests
            GetClassificationRunUsecase,
            GetRunUsecase,
            SubmitClassificationRunUsecase,
            SubmitRunUsecase,
        )

        overrides = {
            _deps.get_run_manager_dep: lambda: stub_manager,
            _deps.get_submit_run_usecase_dep: lambda: SubmitRunUsecase(
                submitter=stub_manager,
            ),
            _deps.get_get_run_usecase_dep: lambda: GetRunUsecase(reader=stub_manager),
            _deps.get_submit_classification_run_usecase_dep: lambda: SubmitClassificationRunUsecase(
                submitter=stub_manager
            ),
            _deps.get_get_classification_run_usecase_dep: lambda: GetClassificationRunUsecase(
                reader=stub_manager
            ),
            _deps.get_classifier_dep: _StubClassifier,
            _deps.get_classification_runner_dep: _StubClassificationRunner,
            _deps.get_content_extractor_dep: _StubContentExtractor,
            _deps.get_coarse_classifier_dep: _StubCoarseClassifier,
            _deps.get_admin_job_service_dep: _StubAdminJobService,
            _deps.get_learning_client: _StubLearningClient,
            _deps.get_extract_semaphore_dep: lambda: _asyncio.Semaphore(1),
        }
        for key, value in overrides.items():
            app.dependency_overrides.setdefault(key, value)

    # Hook TestClient so any app it wraps receives the overrides
    # before lifespan startup proceeds.
    original_enter = _TestClient.__enter__

    def _patched_enter(
        self: TestClient,
        *args: object,
        **kwargs: object,
    ) -> TestClient:
        assert isinstance(self.app, _FastAPI)
        _install(self.app)
        return original_enter(self, *args, **kwargs)

    _TestClient.__enter__ = _patched_enter
    try:
        yield
    finally:
        _TestClient.__enter__ = original_enter


@pytest.fixture
def stub_startup_sweep(monkeypatch: pytest.MonkeyPatch) -> AsyncMock:
    """Stub the narrow startup orphan sweep for tests booting the app.

    Avoids connecting to a real database during lifespan startup.
    """
    mock = AsyncMock(return_value=0)
    monkeypatch.setattr("recap_subworker.app.main.sweep_orphaned_runs", mock)
    return mock
