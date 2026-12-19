"""Configuration loading for recap-subworker."""

from __future__ import annotations

import json
import os
import re
from collections.abc import Iterable
from functools import lru_cache
from pathlib import Path
from typing import Literal
from urllib.parse import urlparse, urlunparse

import structlog
from pydantic import AliasChoices, Field, SecretStr, model_validator
from pydantic_settings import BaseSettings, SettingsConfigDict

from recap_subworker.infra.embedding_identity import (
    DEFAULT_OLLAMA_EMBED_MODEL,
    DEFAULT_SENTENCE_TRANSFORMER_MODEL_ID,
    canonicalize_embedding_id,
)

_INFERENCE_TOKEN_PATTERN = re.compile(r"^[A-Za-z0-9._~+/-]+={0,2}$")


def _load_declared_classifier_classes(model_file: Path) -> Iterable[object] | None:
    """Return declared class labels from sidecar metadata or pickled model."""
    meta_file = model_file.with_suffix(".meta.json")
    if meta_file.is_file():
        try:
            meta_payload = json.loads(meta_file.read_text())
            if isinstance(meta_payload, dict) and isinstance(meta_payload.get("classes"), list):
                return meta_payload["classes"]
        except OSError, json.JSONDecodeError:
            pass

    import pickle  # noqa: PLC0415  # defer heavy joblib/pickle load unless sidecar metadata is missing

    try:
        import joblib  # noqa: PLC0415  # defer heavy joblib load unless sidecar metadata is missing

        model = joblib.load(model_file)
    except (
        OSError,
        ValueError,
        EOFError,
        ImportError,
        KeyError,
        TypeError,
        AttributeError,
        pickle.UnpicklingError,
    ):
        return None
    return getattr(model, "classes_", None)


def _load_thresholds_keys(thresholds_file: Path) -> set[str] | None:
    """Return covered class names from a thresholds JSON object, or None if unreadable."""
    try:
        payload = json.loads(thresholds_file.read_text())
    except OSError, json.JSONDecodeError:
        return None
    if not isinstance(payload, dict):
        return None
    return set(payload.keys())


def _load_sidecar_embedding_model_id(meta_path: Path) -> str | None:
    """Return non-empty embedding_model_id from classifier sidecar JSON, or None."""
    try:
        payload = json.loads(meta_path.read_text())
    except FileNotFoundError, IsADirectoryError, PermissionError, json.JSONDecodeError:
        return None
    if not isinstance(payload, dict):
        return None
    sidecar_id = payload.get("embedding_model_id")
    if not isinstance(sidecar_id, str) or not sidecar_id:
        return None
    return sidecar_id


class Settings(BaseSettings):
    """Runtime configuration derived from environment variables."""

    model_config = SettingsConfigDict(
        env_prefix="RECAP_SUBWORKER_",
        env_file=".env",
        extra="ignore",
        secrets_dir="/run/secrets",
        populate_by_name=True,
    )

    recap_db_password: SecretStr | None = Field(default=None)
    inference_service_token: SecretStr | None = Field(default=None)

    @model_validator(mode="after")
    def inject_db_password(self) -> Settings:
        # If RECAP_SUBWORKER_DB_PASSWORD_FILE is set, read password from that file
        password_file = os.getenv("RECAP_SUBWORKER_DB_PASSWORD_FILE")
        if password_file and not self.recap_db_password:
            try:
                password = Path(password_file).read_text(encoding="utf-8").strip()
            except OSError as exc:
                msg = f"RECAP_SUBWORKER_DB_PASSWORD_FILE {password_file} not found or unreadable: {exc}"
                raise ValueError(msg) from exc
            if not password:
                msg = f"RECAP_SUBWORKER_DB_PASSWORD_FILE {password_file} is empty"
                raise ValueError(msg)
            self.recap_db_password = SecretStr(password)

        if self.recap_db_password and self.recap_db_password.get_secret_value():
            db_url_str = (
                self.db_url.get_secret_value()
                if isinstance(self.db_url, SecretStr)
                else self.db_url
            )
            u = urlparse(db_url_str)
            # u.netloc is "user:pass@host:port"
            if "@" in u.netloc:
                user_pass, host_port = u.netloc.rsplit("@", 1)
                password_val = self.recap_db_password.get_secret_value()
                if ":" in user_pass:
                    user, _ = user_pass.split(":", 1)
                    new_netloc = f"{user}:{password_val}@{host_port}"
                else:
                    new_netloc = f"{user_pass}:{password_val}@{host_port}"

                self.db_url = SecretStr(
                    urlunparse((u.scheme, new_netloc, u.path, u.params, u.query, u.fragment))
                )

        # classification_device defaults to device if not explicitly set
        if self.classification_device is None:
            self.classification_device = self.device

        # Classification runs are throttled by RunManager. A larger worker pool
        # than the number of background slots only pre-loads duplicate models and
        # increases RSS without improving throughput.
        self.classification_worker_processes = min(
            self.classification_worker_processes, self.max_background_runs
        )

        # Parse genre threshold overrides once at startup (fail-fast on bad JSON).
        raw_overrides = self.genre_subworker_threshold_overrides or "{}"
        try:
            parsed = json.loads(raw_overrides)
        except json.JSONDecodeError as exc:
            msg = f"genre_subworker_threshold_overrides must be valid JSON: {exc}"
            raise ValueError(msg) from exc
        if not isinstance(parsed, dict):
            msg = "genre_subworker_threshold_overrides must be a JSON object"
            raise ValueError(msg)  # noqa: TRY004  # Pydantic validator contract uses ValueError
        try:
            self.genre_threshold_overrides_parsed = {str(k): float(v) for k, v in parsed.items()}
        except (TypeError, ValueError) as exc:
            msg = f"genre_subworker_threshold_overrides values must be numeric: {exc}"
            raise ValueError(msg) from exc

        return self

    @model_validator(mode="after")
    def _resolve_inference_auth(self) -> Settings:
        """Resolve the embedding-proxy bearer for the ollama-remote backend.

        embedding-proxy rejects unauthenticated calls, so a missing token file
        must stop the boot instead of turning every embed call into a 401.
        INFERENCE_AUTH=disabled is the only explicit opt-out.
        """
        if self.model_backend != "ollama-remote":
            return self

        logger = structlog.get_logger(__name__)

        if os.getenv("INFERENCE_AUTH", "").strip().lower() == "disabled":
            self.inference_service_token = None
            logger.warning(
                "inference_auth_disabled",
                detail="INFERENCE_AUTH=disabled was set explicitly; embedding requests carry no Authorization header",
            )
            return self

        token_file = os.getenv("INFERENCE_SERVICE_TOKEN_FILE", "").strip()
        if not token_file:
            msg = (
                "model_backend='ollama-remote' requires INFERENCE_SERVICE_TOKEN_FILE "
                "or INFERENCE_AUTH=disabled"
            )
            raise ValueError(msg)

        try:
            token = Path(token_file).read_text(encoding="utf-8").strip()
        except OSError as exc:
            msg = f"Inference token file {token_file} not found or unreadable: {exc}"
            raise ValueError(msg) from exc
        if not token:
            msg = f"Inference token file {token_file} is empty"
            raise ValueError(msg)
        if not _INFERENCE_TOKEN_PATTERN.match(token):
            msg = f"Invalid token format in {token_file}"
            raise ValueError(msg)

        self.inference_service_token = SecretStr(token)
        logger.info("inference_auth_enabled", token_file=token_file)
        return self

    @model_validator(mode="after")
    def _validate_learning_machine_artifacts(self) -> Settings:
        if self.classification_backend != "learning_machine":
            return self

        ja_ok = (
            bool(self.learning_machine_student_ja_dir)
            and Path(self.learning_machine_student_ja_dir).is_dir()
        )
        en_ok = (
            bool(self.learning_machine_student_en_dir)
            and Path(self.learning_machine_student_en_dir).is_dir()
        )

        if not (ja_ok or en_ok):
            msg = (
                "learning_machine artifacts missing: "
                f"tried ja={self.learning_machine_student_ja_dir}, "
                f"en={self.learning_machine_student_en_dir}"
            )
            raise ValueError(msg)
        return self

    @model_validator(mode="after")
    def _validate_joblib_artifacts(self) -> Settings:
        # file-scoped bind mounts in docker-compose create an empty directory
        # at the target path if the host source file is missing — the
        # container then starts up "healthy" but joblib.load() raises
        # IsADirectoryError at first request, cascading into
        # "classification returned 0 results" with a 300s worker-pool init
        # timeout. Catch that footgun at Settings() construction so the
        # container crashes visibly at boot instead.
        if self.classification_backend != "joblib":
            return self

        joblib_paths = (
            "genre_classifier_model_path",
            "genre_classifier_model_path_ja",
            "genre_classifier_model_path_en",
            "tfidf_vectorizer_path_ja",
            "tfidf_vectorizer_path_en",
            "genre_thresholds_path_ja",
            "genre_thresholds_path_en",
        )

        misconfigured: list[str] = []
        for field in joblib_paths:
            value: str | None = getattr(self, field, None)
            if not value:
                continue
            path = Path(value)
            if path.is_dir():
                misconfigured.append(f"{field}={value} is a directory")

        if misconfigured:
            raise ValueError(
                "joblib artefact path resolves to a directory instead of a "
                "file. This is almost always a docker-compose file-scoped "
                "bind mount whose host source file is missing, which docker "
                "silently replaces with an empty directory. Offenders: " + "; ".join(misconfigured)
            )
        return self

    @model_validator(mode="after")
    def _validate_classifier_cardinality(self) -> Settings:
        """ADR-000835 stage 3: fail-closed when the loaded classifier covers
        fewer canonical genres than the operator's baseline.

        The earlier 2-bucket collapse shipped a 17-class classifier against a
        30-genre kick; the pipeline passed shape checks and only failed at the
        downstream clustering step, 15+ minutes into every run. Loading the
        joblib at boot is cheap (< 1 MiB, < 100 ms) compared to the CrashLoop
        incident it prevents.
        """
        if self.classification_backend != "joblib":
            return self
        if self.genre_baseline_cardinality <= 0:
            return self

        fields_to_check = (
            "genre_classifier_model_path_ja",
            "genre_classifier_model_path_en",
        )
        for field_name in fields_to_check:
            value: str | None = getattr(self, field_name, None)
            if not value:
                continue
            path = Path(value)
            if not path.is_file():
                # The file-scoped bind-mount guard above handles directory
                # cases; missing files are caught at load time by
                # GenreClassifierService._ensure_model.
                continue

            classes = None
            meta_path = path.with_suffix(".meta.json")
            if meta_path.is_file():
                try:
                    meta_payload = json.loads(meta_path.read_text())
                    if isinstance(meta_payload, dict) and isinstance(
                        meta_payload.get("classes"), list
                    ):
                        classes = meta_payload["classes"]
                except OSError, json.JSONDecodeError:
                    classes = None

            if classes is None:
                import pickle  # noqa: PLC0415  # defer heavy joblib/pickle load unless sidecar metadata is missing

                try:
                    import joblib  # noqa: PLC0415  # defer heavy joblib load unless sidecar metadata is missing

                    model = joblib.load(path)
                except (
                    OSError,
                    ValueError,
                    EOFError,
                    ImportError,
                    KeyError,
                    TypeError,
                    AttributeError,
                    pickle.UnpicklingError,
                ):
                    # Corrupt / non-joblib payloads are not this validator's
                    # concern: the peer ``_validate_joblib_artifacts`` catches
                    # directory-shaped bind-mounts, and runtime ``_ensure_model``
                    # surfaces real load errors. Cardinality check only applies
                    # to loadable models — skip otherwise.
                    continue
                classes = getattr(model, "classes_", None)

            if classes is None:
                continue
            cardinality = len(classes)
            if cardinality < self.genre_baseline_cardinality:
                msg = (
                    f"{field_name}: classifier classes_ cardinality {cardinality} "
                    f"< baseline {self.genre_baseline_cardinality}. "
                    "Model is collapsed or not retrained for the canonical "
                    "30-genre taxonomy. See ADR-000835 stage 3."
                )
                raise ValueError(msg)
        return self

    @model_validator(mode="after")
    def _validate_threshold_coverage(self) -> Settings:
        """Refuse to boot when the classifier emits classes that have no entry
        in the JA thresholds file.

        Without this guard, ``GenreClassifierService.predict_batch`` falls back
        to a hard-coded 0.5 threshold for every uncovered class. Combined with
        skewed ``predict_proba`` (HF transformers issue #44534, observed
        2026-04-14..2026-04-27) the uncovered classes silently dropped out of
        the candidate set, producing the ``no_evidence`` cascade visible in
        ``recap_failed_tasks``. Boot-time fail-closed forces every retrain to
        update the thresholds artefact in lockstep.
        """
        if self.classification_backend != "joblib":
            return self

        classifier_path: str | None = getattr(self, "genre_classifier_model_path_ja", None)
        thresholds_path: str | None = getattr(self, "genre_thresholds_path_ja", None)
        if not classifier_path or not thresholds_path:
            return self

        model_file = Path(classifier_path)
        thresholds_file = Path(thresholds_path)
        if not model_file.is_file() or not thresholds_file.is_file():
            # Missing file is handled by neighbouring validators (joblib path
            # check, runtime _ensure_model). Coverage check has nothing to
            # compare against — skip silently rather than double-firing.
            return self

        classes = _load_declared_classifier_classes(model_file)
        covered = _load_thresholds_keys(thresholds_file) if classes is not None else None
        if classes is None or covered is None:
            return self

        declared = {str(c) for c in classes}
        missing = sorted(declared - covered)
        if missing:
            msg = (
                "genre_thresholds_path_ja: threshold coverage gap — classifier "  # noqa: S608  # not-sql (trusted internal error message text)
                f"declares {len(declared)} classes but {len(missing)} have no "
                f"threshold entry: {missing}. Update {thresholds_file} so every "
                "class in classes_ has a threshold (or set classification_backend "
                "to a non-joblib value to bypass)."
            )
            raise ValueError(msg)
        return self

    @model_validator(mode="after")
    def _validate_classifier_embedding_consistency(self) -> Settings:
        """Refuse to boot when the classifier sidecar's ``embedding_model_id``
        disagrees with the runtime embedder identity.

        The 2026-04-14..30 silent classification collapse landed because the
        30-class head was trained on ``BAAI/bge-m3`` (sidecar) but production
        had drifted to Ollama-served ``mxbai-embed-large`` (env override).
        Both produce 1024-dim vectors, so neither ``feature_dim`` nor
        ``n_features_in_`` raises — the LogReg head silently collapses to a
        small subset of genres in the wrong vector space.

        ADR-000835 stage 3 sklearn-version drift validator at runtime is the
        prior art; this peer validator extends the same posture to embedder
        identity at boot time so the deploy fails-closed instead of shipping
        degraded predictions.
        """
        if self.classification_backend != "joblib" or self.allow_embedding_drift:
            return self

        classifier_path: str | None = getattr(self, "genre_classifier_model_path_ja", None)
        if not classifier_path:
            return self

        meta_path = Path(classifier_path).with_suffix(".meta.json")
        sidecar_id = _load_sidecar_embedding_model_id(meta_path)
        runtime_id = self._effective_runtime_embedder_identity() if sidecar_id else None
        if not sidecar_id or runtime_id is None:
            return self

        if canonicalize_embedding_id(sidecar_id) == canonicalize_embedding_id(runtime_id):
            return self

        msg = (
            f"{meta_path}: embedding_model_id mismatch — sidecar={sidecar_id!r} "
            f"runtime={runtime_id!r} (model_backend={self.model_backend}). The "
            "classifier head was trained against a different encoder than the "
            "runtime embedder. Both encoders may emit the same vector dimension "
            "but they occupy different vector spaces; the LogReg head silently "
            "collapses to a small subset of classes when fed cross-encoder "
            "vectors. Either restore the runtime embedder to match the sidecar, "
            "retrain the classifier on the current encoder, or set "
            "RECAP_SUBWORKER_ALLOW_EMBEDDING_DRIFT=true to override."
        )
        raise ValueError(msg)

    def _effective_runtime_embedder_identity(self) -> str | None:
        """Return the runtime embedder identity for the configured backend.

        Mirrors the resolution map in
        ``recap_subworker.services.classifier._resolve_runtime_embedder_identity``
        but operates on Settings directly so the boot-time validator does not
        instantiate an Embedder. ``hash`` backend has no comparable identity.
        """
        backend = self.model_backend
        if backend == "sentence-transformers":
            return self.model_id or None
        if backend == "onnx":
            return self.onnx_tokenizer_name or self.model_id or None
        if backend == "ollama-remote":
            return self.ollama_embed_model or None
        return None

    @property
    def db_url_str(self) -> str:
        """Return the DB URL as a plain string for SQLAlchemy."""
        if isinstance(self.db_url, SecretStr):
            return self.db_url.get_secret_value()
        return self.db_url

    @property
    def db_url_sync(self) -> str:
        """Return synchronous connection string (for logging)."""
        return self.db_url_str.replace("postgresql+asyncpg://", "postgresql://")

    db_url: SecretStr = Field(
        # No password in the default: the real credential is injected at startup
        # by inject_db_password() from RECAP_SUBWORKER_DB_PASSWORD_FILE / secrets_dir.
        # Without either, the DB connection fails fast instead of silently using
        # a shipped default credential.
        default=SecretStr("postgresql+asyncpg://recap_user@recap-db:5432/recap"),
        description="Async SQLAlchemy connection string (SecretStr to prevent log leakage)",
        validation_alias=AliasChoices("RECAP_DB_URL", "RECAP_SUBWORKER_DB_URL"),
    )
    enable_umap_auto: bool = Field(
        True,
        validation_alias=AliasChoices("RECAP_ENABLE_UMAP_AUTO", "RECAP_SUBWORKER_ENABLE_UMAP_AUTO"),
    )
    enable_umap_force: bool = Field(
        False,
        description="Force UMAP usage regardless of sentence count threshold",
        validation_alias=AliasChoices(
            "RECAP_ENABLE_UMAP_FORCE", "RECAP_SUBWORKER_ENABLE_UMAP_FORCE"
        ),
    )
    umap_threshold_sentences: int = Field(
        10,
        validation_alias=AliasChoices(
            "RECAP_UMAP_THRESHOLD_SENTENCES", "RECAP_SUBWORKER_UMAP_THRESHOLD_SENTENCES"
        ),
    )

    # UMAP Parameters
    umap_n_components: int = Field(
        20,
        validation_alias=AliasChoices(
            "RECAP_UMAP_N_COMPONENTS", "RECAP_SUBWORKER_UMAP_N_COMPONENTS"
        ),
    )
    umap_n_neighbors: int = Field(
        30,
        validation_alias=AliasChoices("RECAP_UMAP_N_NEIGHBORS", "RECAP_SUBWORKER_UMAP_N_NEIGHBORS"),
    )
    umap_min_dist: float = Field(
        0.0, validation_alias=AliasChoices("RECAP_UMAP_MIN_DIST", "RECAP_SUBWORKER_UMAP_MIN_DIST")
    )

    # HDBSCAN Parameters
    hdbscan_min_cluster_size: int = Field(
        5,
        validation_alias=AliasChoices(
            "RECAP_HDBSCAN_MIN_CLUSTER_SIZE", "RECAP_SUBWORKER_HDBSCAN_MIN_CLUSTER_SIZE"
        ),
    )
    hdbscan_min_samples: int = Field(
        5,
        validation_alias=AliasChoices(
            "RECAP_HDBSCAN_MIN_SAMPLES", "RECAP_SUBWORKER_HDBSCAN_MIN_SAMPLES"
        ),
    )
    process_pool_size: int = Field(
        2,  # 2 * 6 workers = 12 total concurrent processes
        ge=1,
        description="Number of worker processes in the process pool",
        validation_alias=AliasChoices(
            "RECAP_PROCESS_POOL_SIZE", "RECAP_SUBWORKER_PROCESS_POOL_SIZE"
        ),
    )
    pipeline_worker_processes: int = Field(
        2,  # 2 * 6 workers = 12 total concurrent pipeline workers
        ge=1,
        description="Number of worker processes to use for pipeline execution",
        validation_alias=AliasChoices(
            "RECAP_PIPELINE_WORKER_PROCESSES", "RECAP_SUBWORKER_PIPELINE_WORKER_PROCESSES"
        ),
    )
    classification_worker_processes: int = Field(
        2,
        ge=1,
        description="Number of worker processes to use for classification execution",
        validation_alias=AliasChoices(
            "RECAP_CLASSIFICATION_WORKER_PROCESSES",
            "RECAP_SUBWORKER_CLASSIFICATION_WORKER_PROCESSES",
        ),
    )
    classification_worker_max_tasks_per_child: int = Field(
        50,
        ge=1,
        description="Maximum number of tasks a classification worker process handles before being replaced (prevents memory leaks)",
        validation_alias=AliasChoices(
            "RECAP_CLASSIFICATION_WORKER_MAX_TASKS_PER_CHILD",
            "RECAP_SUBWORKER_CLASSIFICATION_WORKER_MAX_TASKS_PER_CHILD",
        ),
    )
    classification_worker_init_timeout_seconds: int = Field(
        300,
        ge=10,
        description="Timeout in seconds for classification worker process initialization",
        validation_alias=AliasChoices(
            "RECAP_CLASSIFICATION_WORKER_INIT_TIMEOUT_SECONDS",
            "RECAP_SUBWORKER_CLASSIFICATION_WORKER_INIT_TIMEOUT_SECONDS",
        ),
    )
    classification_pool_idle_timeout_seconds: int = Field(
        60,
        ge=10,
        description="Seconds of idle time before shutting down classification worker pool",
        validation_alias=AliasChoices(
            "RECAP_CLASSIFICATION_POOL_IDLE_TIMEOUT_SECONDS",
            "RECAP_SUBWORKER_CLASSIFICATION_POOL_IDLE_TIMEOUT_SECONDS",
        ),
    )
    max_background_runs: int = Field(
        2,  # Limit concurrent runs per worker to prevent overload
        ge=1,
        description="Maximum number of concurrent classification runs per worker",
        validation_alias=AliasChoices(
            "RECAP_MAX_BACKGROUND_RUNS", "RECAP_SUBWORKER_MAX_BACKGROUND_RUNS"
        ),
    )
    hdbscan_cluster_selection_method: Literal["eom", "leaf"] = Field(
        "eom",
        validation_alias=AliasChoices(
            "RECAP_HDBSCAN_SELECTION_METHOD", "RECAP_SUBWORKER_HDBSCAN_SELECTION_METHOD"
        ),
    )
    http_host: str = Field(
        "0.0.0.0",  # noqa: S104  # container HTTP server binds all interfaces
        description="Bind host for the HTTP server",
        validation_alias=AliasChoices("HOST", "RECAP_SUBWORKER_HOST"),
    )
    http_port: int = Field(
        8002,
        ge=1,
        le=65535,
        description="Bind port for the HTTP server",
        validation_alias=AliasChoices("PORT", "RECAP_SUBWORKER_PORT"),
    )
    model_id: str = Field(
        DEFAULT_SENTENCE_TRANSFORMER_MODEL_ID,
        description="Primary sentence-transformer model identifier",
    )
    distill_model_id: str = Field(
        "BAAI/bge-m3-distill-8l",
        description="Fallback model identifier for reduced CPU usage",
    )
    model_backend: Literal["sentence-transformers", "onnx", "hash", "ollama-remote"] = Field(
        "sentence-transformers",
        description="Embedding backend selection",
    )
    device: str = Field("cpu", description="Primary device for embedding inference")
    classification_device: str | None = Field(
        None,
        description="Device for classification model inference. Defaults to 'device' if not set.",
        validation_alias=AliasChoices(
            "classification_device",
            "RECAP_CLASSIFICATION_DEVICE",
            "RECAP_SUBWORKER_CLASSIFICATION_DEVICE",
        ),
    )
    onnx_model_path: str | None = Field(
        None,
        description="Path to ONNX model file (.onnx). Required when model_backend='onnx'",
        validation_alias=AliasChoices("RECAP_ONNX_MODEL_PATH", "RECAP_SUBWORKER_ONNX_MODEL_PATH"),
    )
    onnx_tokenizer_name: str | None = Field(
        None,
        description="HuggingFace tokenizer name for ONNX model. Defaults to model_id if not set",
        validation_alias=AliasChoices(
            "RECAP_ONNX_TOKENIZER_NAME", "RECAP_SUBWORKER_ONNX_TOKENIZER_NAME"
        ),
    )
    onnx_pooling: Literal["cls", "mean"] = Field(
        "mean",
        description="Pooling strategy for ONNX embeddings: 'cls' uses first token, 'mean' averages all tokens",
        validation_alias=AliasChoices("RECAP_ONNX_POOLING", "RECAP_SUBWORKER_ONNX_POOLING"),
    )
    onnx_max_length: int = Field(
        512,
        ge=32,
        le=1024,
        description="Maximum sequence length for ONNX tokenizer",
        validation_alias=AliasChoices("RECAP_ONNX_MAX_LENGTH", "RECAP_SUBWORKER_ONNX_MAX_LENGTH"),
    )
    # Ollama remote embedding settings
    ollama_embed_url: str | None = Field(
        None,
        description="Remote Ollama API URL for embeddings (e.g., http://host:11436). Required when model_backend='ollama-remote'",
        validation_alias=AliasChoices("OLLAMA_EMBED_URL", "RECAP_SUBWORKER_OLLAMA_EMBED_URL"),
    )
    ollama_embed_model: str = Field(
        DEFAULT_OLLAMA_EMBED_MODEL,
        description="Ollama embedding model name",
        validation_alias=AliasChoices("OLLAMA_EMBED_MODEL", "RECAP_SUBWORKER_OLLAMA_EMBED_MODEL"),
    )
    ollama_embed_timeout: float = Field(
        # ADR-890 followup: bge-m3 (8192 token) + cold model load を見越して 120s。
        # production の 5/12 事故は 30s では足りずに全 chunk timeout した。
        120.0,
        ge=1.0,
        description="Timeout in seconds for Ollama embedding API calls",
        validation_alias=AliasChoices(
            "OLLAMA_EMBED_TIMEOUT", "RECAP_SUBWORKER_OLLAMA_EMBED_TIMEOUT"
        ),
    )
    batch_size: int = Field(64, ge=1, description="Maximum sentences per embedding batch")
    max_total_sentences: int = Field(
        6000,
        ge=1,
        description="Service-side guardrail for the total number of sentences per request",
    )
    max_docs_per_genre: int = Field(
        5000, ge=10, description="Maximum allowed documents per request"
    )
    max_sentences_per_doc: int = Field(
        200,
        ge=10,
        description="Maximum sentences sampled from a single document",
    )
    max_sentences_per_cluster: int = Field(
        8,
        ge=1,
        le=50,
        description="Maximum representative sentences per cluster",
    )
    max_genre_sentences: int = Field(
        15,
        ge=1,
        le=50,
        description="Maximum sentences for genre-level highlight summary",
    )
    default_hdbscan_min_cluster_size: int = Field(5, ge=2)
    default_hdbscan_min_samples: int | None = Field(default=None, ge=1)
    default_umap_n_components: int = Field(25, ge=0)
    clustering_search_range_mcs_window_lower: int = Field(
        2,
        ge=0,
        description="Lower bound window size for min_cluster_size grid search (base - lower)",
    )
    clustering_search_range_mcs_window_upper: int = Field(
        5,
        ge=0,
        description="Upper bound window size for min_cluster_size grid search (base + upper)",
    )
    clustering_search_range_ms_max: int = Field(
        6,
        description="Max value for min_samples search range",
    )
    clustering_max_tokens_per_cluster: int = Field(
        1500,
        description="Soft limit for tokens per cluster to trigger recursive splitting (1500 est ~= 5k real ja-tokens)",
    )
    clustering_recursive_enabled: bool = Field(
        True,
        description="Enable recursive sub-clustering for large clusters",
    )
    clustering_min_split_size: int = Field(
        10,
        description="Minimum number of items required to attempt a recursive split",
    )
    use_bayes_opt: bool = Field(
        True,
        description="Use Optuna (TPE sampler) for Bayesian hyperparameter optimization instead of grid search",
        validation_alias=AliasChoices("RECAP_USE_BAYES_OPT", "RECAP_SUBWORKER_USE_BAYES_OPT"),
    )
    bayes_opt_trials: int = Field(
        50,
        ge=1,
        description="Number of trials for Optuna Bayesian optimization",
        validation_alias=AliasChoices("RECAP_BAYES_OPT_TRIALS", "RECAP_SUBWORKER_BAYES_OPT_TRIALS"),
    )
    bayes_opt_timeout_seconds: int | None = Field(
        None,
        ge=1,
        description="Optional timeout in seconds for Optuna optimization (None = no timeout)",
    )
    hdbscan_timeout_seconds: int = Field(
        300,
        ge=30,
        description="Timeout in seconds for HDBSCAN clustering before fallback to MiniBatchKMeans",
        validation_alias=AliasChoices(
            "RECAP_HDBSCAN_TIMEOUT_SECS", "RECAP_SUBWORKER_HDBSCAN_TIMEOUT_SECS"
        ),
    )
    noise_recluster_enabled: bool = Field(
        True,
        description="Enable KMeans reclustering of HDBSCAN noise points (-1)",
    )
    noise_recluster_min_points: int = Field(
        30,
        ge=2,
        description="Minimum number of noise points required to attempt reclustering",
    )
    noise_recluster_max_clusters: int = Field(
        8,
        ge=2,
        description="Maximum number of clusters to create from noise points",
    )
    recursive_dynamic_thresholds: bool = Field(
        True,
        description="Use dynamic thresholds for recursive clustering based on data distribution",
    )
    recursive_max_tokens_floor: int = Field(
        400,
        ge=100,
        description="Minimum value for dynamic max_tokens calculation in recursive clustering",
    )
    recursive_max_tokens_ceil: int = Field(
        4000,
        ge=1000,
        description="Maximum value for dynamic max_tokens calculation in recursive clustering",
    )
    max_tokens_budget: int = Field(12_000, ge=512, description="Token budget per request")
    dedup_threshold: float = Field(0.92, ge=0.0, le=1.0)
    embed_cache_size: int = Field(
        256,
        ge=0,
        description="Maximum cached embedding entries when cache is enabled",
    )
    prometheus_namespace: str = Field(
        "recap_subworker",
        description="Prefix for exported Prometheus metrics",
    )
    log_level: str = Field("INFO", description="Application log level")
    warmup_parallelism: int = Field(
        2,
        ge=1,
        description="Number of concurrent batches during warmup prime",
    )
    # Duplicate fields removed (process_pool_size, pipeline_worker_processes, max_background_runs)
    # Using the values defined earlier in the file (defaults: 2)

    pipeline_mode: Literal["inprocess", "processpool"] = Field(
        "inprocess",
        description="Execution strategy for recap pipeline workloads",
    )
    pipeline_worker_max_tasks_per_child: int = Field(
        50,
        ge=1,
        description="Maximum number of tasks a pipeline worker process handles before being replaced (prevents memory leaks)",
    )
    pipeline_worker_init_timeout_seconds: int = Field(
        300,
        ge=10,
        description="Timeout in seconds for pipeline worker process initialization",
    )
    run_execution_timeout_seconds: int = Field(
        2400,  # 40 minutes - matches recap-worker's MAX_POLL_ATTEMPTS (40 × 60s)
        ge=60,
        description="Hard timeout for a single genre run before it is aborted",
    )
    queue_warning_threshold: int = Field(
        25,
        ge=1,
        description="Log a warning when more than this many background runs are queued",
    )
    gunicorn_workers: int | None = Field(
        default=None,
        ge=1,
        description="Override for gunicorn worker processes; defaults to 2*CPU+1 when unset",
    )
    gunicorn_max_requests: int = Field(
        10000,
        ge=50,
        description="Number of requests a worker serves before recycling",
    )
    gunicorn_max_requests_jitter: int = Field(
        50,
        ge=0,
        description="Jitter added to max_requests to stagger worker recycling",
    )
    gunicorn_worker_timeout: int = Field(
        120,
        ge=30,
        description="Seconds before gunicorn kills an unresponsive worker",
    )
    gunicorn_graceful_timeout: int = Field(
        30,
        ge=5,
        description="Grace period for gracefully shutting down workers",
    )
    random_seed: int = Field(42, description="Random seed for stochastic components")
    otel_exporter_otlp_endpoint: str | None = Field(
        default=None,
        description="Optional OTLP endpoint for OpenTelemetry traces",
    )
    learning_graph_margin: float = Field(
        0.15,
        ge=0.0,
        description="Graph margin applied when building learning snapshot summaries",
    )
    learning_snapshot_days: int = Field(
        7,
        ge=1,
        le=30,
        description="Lookback window in days when generating learning snapshots (based on article published_at)",
    )
    learning_cluster_genres: str = Field(
        "",
        description="Comma-separated genres used when generating cluster drafts. If empty or '*', automatically detects all available genres from database (default behavior)",
    )
    learning_auto_detect_genres: bool = Field(
        True,
        description="If True, automatically detect and use all genres from database instead of using learning_cluster_genres. Default is True.",
    )
    recap_worker_learning_url: str = Field(
        "https://recap-worker:9443/admin/genre-learning",
        description="Full endpoint to POST genre learning payloads",
    )
    learning_request_timeout_seconds: float = Field(
        5.0,
        ge=0.5,
        description="Timeout for HTTP requests sending learning payloads",
    )
    learning_scheduler_enabled: bool = Field(
        True,
        description="Enable automatic periodic learning task execution",
    )
    learning_scheduler_interval_hours: float = Field(
        4.0,
        ge=0.001,
        le=168.0,
        description="Interval between learning task executions (hours)",
    )
    learning_bayes_enabled: bool = Field(
        True,
        description="Enable Bayes optimization for threshold tuning",
    )
    learning_bayes_iterations: int = Field(
        30,
        ge=10,
        le=100,
        description="Number of iterations for Bayes optimization",
    )
    learning_bayes_seed: int = Field(
        42,
        description="Random seed for Bayes optimization",
    )
    learning_bayes_min_samples: int = Field(
        100,
        ge=50,
        description="Minimum number of entries required to run Bayes optimization",
    )
    graph_build_enabled: bool = Field(
        True,
        description="Enable tag_label_graph rebuild before learning",
    )
    graph_build_windows: str = Field(
        "7,30",
        description="Comma-separated window days for graph building",
    )
    graph_build_max_tags: int = Field(
        6,
        ge=1,
        description="Maximum tags per article to consider",
    )
    graph_build_min_confidence: float = Field(
        0.3,
        ge=0.0,
        le=1.0,
        description="Minimum tag confidence to include",
    )
    graph_build_min_support: int = Field(
        3,
        ge=1,
        description="Minimum article count for an edge",
    )
    graph_build_max_concurrency: int = Field(
        10,
        ge=1,
        description="Maximum concurrent admin jobs (graph/learning) using the shared semaphore",
    )
    classification_concurrency: int = Field(
        8,
        ge=1,
        description="Maximum concurrent classification submissions (front-door throttle)",
    )
    extract_concurrency_max: int = Field(
        20,
        ge=1,
        description="Maximum concurrent /v1/extract requests",
    )
    genre_classifier_model_path: str = Field(
        "data/genre_classifier_ja.joblib",
        description=(
            "Path to the trained genre classifier model loaded by the inprocess "
            "container and the multiprocess classification worker. Defaults to "
            "the 30-class Japanese artefact retrained on 2026-04-23 (sklearn 1.8.0). "
            "Override with RECAP_SUBWORKER_GENRE_CLASSIFIER_MODEL_PATH for "
            "language-specific deployments."
        ),
        validation_alias=AliasChoices(
            "RECAP_GENRE_CLASSIFIER_MODEL_PATH",
            "RECAP_SUBWORKER_GENRE_CLASSIFIER_MODEL_PATH",
        ),
    )
    genre_classifier_model_path_ja: str = Field(
        "data/genre_classifier_ja.joblib",
        description="Path to the trained Japanese genre classifier model",
        validation_alias=AliasChoices(
            "RECAP_GENRE_CLASSIFIER_MODEL_PATH_JA", "RECAP_SUBWORKER_GENRE_CLASSIFIER_MODEL_PATH_JA"
        ),
    )
    genre_classifier_model_path_en: str = Field(
        "data/genre_classifier_en.joblib",
        description="Path to the trained English genre classifier model",
        validation_alias=AliasChoices(
            "RECAP_GENRE_CLASSIFIER_MODEL_PATH_EN", "RECAP_SUBWORKER_GENRE_CLASSIFIER_MODEL_PATH_EN"
        ),
    )
    genre_thresholds_path_ja: str = Field(
        "data/genre_thresholds_ja.json",
        description="Path to the Japanese genre thresholds file",
        validation_alias=AliasChoices(
            "RECAP_GENRE_THRESHOLDS_PATH_JA", "RECAP_SUBWORKER_GENRE_THRESHOLDS_PATH_JA"
        ),
    )
    genre_thresholds_path_en: str = Field(
        "data/genre_thresholds_en.json",
        description="Path to the English genre thresholds file",
        validation_alias=AliasChoices(
            "RECAP_GENRE_THRESHOLDS_PATH_EN", "RECAP_SUBWORKER_GENRE_THRESHOLDS_PATH_EN"
        ),
    )
    tfidf_vectorizer_path_ja: str = Field(
        "data/tfidf_vectorizer_ja.joblib",
        description="Path to the Japanese TF-IDF vectorizer",
        validation_alias=AliasChoices(
            "RECAP_TFIDF_VECTORIZER_PATH_JA", "RECAP_SUBWORKER_TFIDF_VECTORIZER_PATH_JA"
        ),
    )
    tfidf_vectorizer_path_en: str = Field(
        "data/tfidf_vectorizer_en.joblib",
        description="Path to the English TF-IDF vectorizer",
        validation_alias=AliasChoices(
            "RECAP_TFIDF_VECTORIZER_PATH_EN", "RECAP_SUBWORKER_TFIDF_VECTORIZER_PATH_EN"
        ),
    )
    genre_subworker_threshold_overrides: str = Field(
        "{}",
        description="JSON string mapping genres to custom threshold values (overrides defaults and model-specific thresholds)",
        validation_alias=AliasChoices("RECAP_GENRE_THRESHOLDS", "RECAP_SUBWORKER_GENRE_THRESHOLDS"),
    )
    genre_threshold_overrides_parsed: dict[str, float] = Field(
        default_factory=dict,
        description="Parsed genre threshold overrides (populated at startup)",
        exclude=True,
    )
    enable_sudachi_preprocessing: bool = Field(
        False,
        description="Enable Sudachi morphological normalization for text preprocessing (experimental, may reduce readability)",
        validation_alias=AliasChoices(
            "RECAP_ENABLE_SUDACHI_PREPROCESSING", "RECAP_SUBWORKER_ENABLE_SUDACHI_PREPROCESSING"
        ),
    )
    genre_dedup_thresholds: str = Field(
        "{}",
        description="JSON string mapping genres to custom deduplication threshold values (overrides base threshold and classifier-based adjustments)",
        validation_alias=AliasChoices(
            "RECAP_GENRE_DEDUP_THRESHOLDS", "RECAP_SUBWORKER_GENRE_DEDUP_THRESHOLDS"
        ),
    )
    filler_phrases: str | None = Field(
        default=None,
        description="Optional comma-separated speculation/filler phrases overriding default list",
        validation_alias=AliasChoices("RECAP_FILLER_PHRASES", "RECAP_SUBWORKER_FILLER_PHRASES"),
    )
    max_request_body_bytes: int = Field(
        default=96 * 1024 * 1024,
        gt=0,
        description=(
            "Maximum request body size in bytes accepted by RequestSizeLimitMiddleware "
            "(default: 96 MiB, bounded by quadratic story-clustering memory)"
        ),
        validation_alias=AliasChoices(
            "RECAP_SUBWORKER_MAX_REQUEST_BODY_BYTES",
            "RECAP_MAX_REQUEST_BODY_BYTES",
        ),
    )
    classification_backend: Literal["joblib", "learning_machine"] = Field(
        "joblib",
        description="Classification backend: 'joblib' for traditional classifier, 'learning_machine' for student models",
        validation_alias=AliasChoices(
            "RECAP_CLASSIFICATION_BACKEND", "RECAP_SUBWORKER_CLASSIFICATION_BACKEND"
        ),
    )
    genre_baseline_cardinality: int = Field(
        30,
        ge=0,
        description=(
            "Minimum classifier.classes_ cardinality enforced at boot. "
            "ADR-000835 stage 3: fail-closed when a retrain regressed below this. "
            "30 is the canonical taxonomy; set to 0 to disable the check during recovery."
        ),
        validation_alias=AliasChoices(
            "RECAP_GENRE_BASELINE_CARDINALITY",
            "RECAP_SUBWORKER_GENRE_BASELINE_CARDINALITY",
        ),
    )
    allow_embedding_drift: bool = Field(
        False,
        description=(
            "Operator escape hatch for the embedder fingerprint guard. "
            "When True, sidecar↔runtime embedding_model_id drift downgrades "
            "to a warning instead of ConfigValidationError at boot. Default "
            "False. Flip on only during emergency rollback when classifier "
            "predictions are knowingly degraded."
        ),
        validation_alias=AliasChoices(
            "RECAP_SUBWORKER_ALLOW_EMBEDDING_DRIFT",
        ),
    )
    learning_machine_student_ja_dir: str | None = Field(
        "recap_subworker/learning_machine/artifacts/student/v0_ja",
        description="Path to Japanese student model directory (required when classification_backend='learning_machine')",
        validation_alias=AliasChoices(
            "RECAP_LEARNING_MACHINE_STUDENT_JA_DIR",
            "RECAP_SUBWORKER_LEARNING_MACHINE_STUDENT_JA_DIR",
        ),
    )
    learning_machine_student_en_dir: str | None = Field(
        "recap_subworker/learning_machine/artifacts/student/v0_en",
        description="Path to English student model directory (optional, fallback to JA if not set)",
        validation_alias=AliasChoices(
            "RECAP_LEARNING_MACHINE_STUDENT_EN_DIR",
            "RECAP_SUBWORKER_LEARNING_MACHINE_STUDENT_EN_DIR",
        ),
    )
    learning_machine_taxonomy_path: str | None = Field(
        "recap_subworker/learning_machine/taxonomy/genres.yaml",
        description="Path to genres.yaml taxonomy file (default: recap_subworker/learning_machine/taxonomy/genres.yaml)",
        validation_alias=AliasChoices(
            "RECAP_LEARNING_MACHINE_TAXONOMY_PATH", "RECAP_SUBWORKER_LEARNING_MACHINE_TAXONOMY_PATH"
        ),
    )
    loop_watchdog_timeout_seconds: int = Field(
        360,
        ge=30,
        le=900,
        description="Event-loop watchdog timeout in seconds (30..900); process aborts if loop freezes",
        validation_alias=AliasChoices(
            "RECAP_SUBWORKER_LOOP_WATCHDOG_TIMEOUT_SECONDS",
        ),
    )

    @model_validator(mode="after")
    def _validate_watchdog_vs_hdbscan_timeout(self) -> Settings:
        """Refuse to boot when loop watchdog timeout is <= HDBSCAN timeout.

        The watchdog must not preempt the HDBSCAN timeout fallback.
        """
        if self.loop_watchdog_timeout_seconds <= self.hdbscan_timeout_seconds:
            msg = (
                f"loop_watchdog_timeout_seconds ({self.loop_watchdog_timeout_seconds}) "
                f"must be greater than hdbscan_timeout_seconds ({self.hdbscan_timeout_seconds}): "
                "the watchdog must not preempt the HDBSCAN timeout fallback."
            )
            raise ValueError(msg)
        return self

    @property
    def genre_dedup_thresholds_dict(self) -> dict[str, float]:
        """Parse genre_dedup_thresholds JSON string into a dictionary."""
        if not self.genre_dedup_thresholds or self.genre_dedup_thresholds == "{}":
            return {}
        try:
            parsed = json.loads(self.genre_dedup_thresholds)
            if not isinstance(parsed, dict):
                return {}
            # Validate that all values are floats in valid range [0.0, 1.0]
            result: dict[str, float] = {}
            for genre, value in parsed.items():
                if isinstance(value, (int, float)) and 0.0 <= float(value) <= 1.0:
                    result[str(genre)] = float(value)
        except json.JSONDecodeError, ValueError, TypeError:
            return {}
        else:
            return result


@lru_cache(maxsize=1)
def get_settings() -> Settings:
    """Return cached settings instance."""

    return Settings()  # type: ignore[call-arg]
