#!/usr/bin/env python3
"""Benchmark Ollama and llama.cpp backends through news-creator's own pipeline.

Usage:
    cd news-creator/app

    # From an exported articles JSON file:
    uv run python scripts/benchmark_real_articles.py \\
      --backend llamacpp \\
      --url http://<host>:<port> \\
      --articles-file /path/to/articles.json \\
      --concurrency 1 \\
      --warmup 1 \\
      --out /path/to/results.json

    # From the database (requires DB_HOST, DB_PORT, DB_USER, DB_PASSWORD, DB_NAME):
    uv run python scripts/benchmark_real_articles.py \\
      --backend ollama \\
      --url http://<host>:<port> \\
      --from-db \\
      --out /path/to/results.json
"""

from __future__ import annotations

import argparse
import asyncio
import importlib
import json
import logging
import os
import shutil
import sys
import tempfile
import time
from contextlib import aclosing, suppress
from dataclasses import asdict, dataclass
from datetime import UTC, datetime
from pathlib import Path
from typing import TYPE_CHECKING, Any, Protocol

import aiohttp

if TYPE_CHECKING:
    from collections.abc import AsyncIterator, Callable

logger = logging.getLogger("benchmark_real_articles")

_SUPPORTED_BACKENDS = ("ollama", "llamacpp")
# Ollama rebuilds its runner when any of these differ from the loaded one; on a
# busy single GPU that rebuild can fail and orphan the running runner.
_RUNNER_PARAMS = ("num_ctx", "num_batch", "num_keep", "num_gpu")
_REQUIRED_RUNTIME_KEYS = ("LLM_MODEL", "LLM_NUM_CTX", "SUMMARY_NUM_PREDICT")
_DEFAULT_CONCURRENCY = 1
_DEFAULT_WARMUP = 1
_DEFAULT_GPU_SAMPLE_MS = 200
_DEFAULT_SMALL_COUNT = 3
_DEFAULT_MEDIUM_COUNT = 4
_DEFAULT_LARGE_COUNT = 3
_SIZE_SMALL_MAX = 3000
_SIZE_MEDIUM_MAX = 10000
_WARMUP_MAX_TOKENS = 16
_WARMUP_USER_PROMPT = "Reply with the single word OK."
_NS_PER_SECOND = 1_000_000_000.0
_MS_PER_SECOND = 1000.0
_PERCENT_SCALE = 100.0
_P50 = 50.0
_P95 = 95.0
_DB_CONNECT_TIMEOUT_S = 30

_REQUEST_ERRORS = (
    aiohttp.ClientError,
    TimeoutError,
    OSError,
    RuntimeError,
    ValueError,
    TypeError,
    KeyError,
    AssertionError,
)


class _StreamDriverProtocol(Protocol):
    async def initialize(self) -> None: ...
    async def cleanup(self) -> None: ...
    def generate_stream(
        self, payload: dict[str, Any]
    ) -> AsyncIterator[dict[str, Any]]: ...


@dataclass(frozen=True)
class Article:
    """Single article input for benchmarking."""

    id: str
    title: str
    content: str
    chars: int
    bucket: str


@dataclass(frozen=True)
class RunConfig:
    """CLI-resolved benchmark run settings."""

    backend: str
    url: str
    runtime_env: dict[str, str]
    print_runner_params: bool
    articles_file: Path | None
    from_db: bool
    concurrency: int
    warmup: int
    max_tokens: int | None
    out: Path | None
    gpu_sample_ms: int
    limit: int | None
    small_count: int
    medium_count: int
    large_count: int


@dataclass(frozen=True)
class RequestRecord:
    """Per-request measured timing, token counts, and error status."""

    article_id: str
    bucket: str
    chars: int
    ttft_s: float | None
    wall_s: float
    prompt_eval_count: int | None
    eval_count: int | None
    prompt_eval_duration: int | None
    eval_duration: int | None
    prefill_tok_per_sec: float | None
    decode_tok_per_sec: float | None
    output_chars: int
    done_reason: str | None
    error: str | None


@dataclass(frozen=True)
class GroupStats:
    """Aggregated summary metrics for a bucket or overall run."""

    count: int
    errors: int
    ttft_median_s: float | None
    ttft_p95_s: float | None
    wall_median_s: float | None
    wall_p95_s: float | None
    prefill_tok_s_median: float | None
    prefill_tok_s_p95: float | None
    decode_tok_s_median: float | None
    decode_tok_s_p95: float | None


@dataclass(frozen=True)
class BenchmarkSummary:
    """Overall and per-bucket benchmark summary with wall time and GPU stats."""

    overall: GroupStats
    by_bucket: dict[str, GroupStats]
    measured_wall_s: float
    gpu_memory_baseline_mib: float | None
    gpu_memory_peak_mib: float | None


@dataclass(frozen=True)
class NewsCreatorRuntime:
    """Production news-creator components loaded after environment configuration."""

    config: Any
    driver: _StreamDriverProtocol
    payload_builder: Any
    prepare_stream_prompt: Callable[[str, str], str]
    build_attempt_options: Callable[[str, int, str | None, int], dict[str, float]]
    wrap_gemma_prompt: Callable[[str], str]


def _configure_logging() -> None:
    """Configure script logging to stderr while keeping driver info logs quiet."""
    logging.basicConfig(
        level=logging.WARNING,
        format="%(levelname)s %(name)s: %(message)s",
        stream=sys.stderr,
    )
    logger.setLevel(logging.INFO)


def _positive_int(raw: str) -> int:
    value = int(raw)
    if value < 1:
        msg = f"must be >= 1, got {value}"
        raise argparse.ArgumentTypeError(msg)
    return value


def _non_negative_int(raw: str) -> int:
    value = int(raw)
    if value < 0:
        msg = f"must be >= 0, got {value}"
        raise argparse.ArgumentTypeError(msg)
    return value


def parse_args(argv: list[str] | None = None) -> RunConfig:
    """Parse and validate CLI arguments."""
    parser = argparse.ArgumentParser(
        description=(
            "Benchmark Ollama and llama.cpp inference backends through "
            "news-creator's prompt preparation and streaming drivers."
        )
    )
    parser.add_argument(
        "--backend",
        choices=_SUPPORTED_BACKENDS,
        required=True,
        help="Target inference backend (ollama or llamacpp)",
    )
    parser.add_argument(
        "--url",
        required=True,
        help="Upstream backend base URL",
    )
    parser.add_argument(
        "--runtime-env",
        type=Path,
        required=True,
        help=(
            "KEY=VALUE file with the news-creator LLM settings to reproduce "
            f"(must define {', '.join(_REQUIRED_RUNTIME_KEYS)})"
        ),
    )
    parser.add_argument(
        "--print-runner-params",
        action="store_true",
        help="Print the model, keep_alive and runner params that would be sent, then exit",
    )
    source_group = parser.add_mutually_exclusive_group(required=True)
    source_group.add_argument(
        "--articles-file",
        type=Path,
        default=None,
        help="Path to JSON list of articles ({id, title, content, chars, bucket})",
    )
    source_group.add_argument(
        "--from-db",
        action="store_true",
        help="Fetch articles from the database using DB_* environment variables",
    )
    parser.add_argument(
        "--concurrency",
        type=_positive_int,
        default=_DEFAULT_CONCURRENCY,
        help=f"Maximum in-flight requests (default: {_DEFAULT_CONCURRENCY})",
    )
    parser.add_argument(
        "--warmup",
        type=_non_negative_int,
        default=_DEFAULT_WARMUP,
        help=(
            "Number of short templated warmup requests discarded before measuring "
            f"(default: {_DEFAULT_WARMUP})"
        ),
    )
    parser.add_argument(
        "--max-tokens",
        type=_positive_int,
        default=None,
        help="Optional override for num_predict (smoke runs only)",
    )
    parser.add_argument(
        "--out",
        type=Path,
        default=None,
        help="Output path for JSON benchmark results",
    )
    parser.add_argument(
        "--gpu-sample-ms",
        type=_non_negative_int,
        default=_DEFAULT_GPU_SAMPLE_MS,
        help=(
            "GPU memory sampling interval in ms via nvidia-smi; 0 disables "
            f"(default: {_DEFAULT_GPU_SAMPLE_MS})"
        ),
    )
    parser.add_argument(
        "--limit",
        type=_positive_int,
        default=None,
        help="Run only the first N loaded articles",
    )
    parser.add_argument(
        "--small-count",
        type=_non_negative_int,
        default=_DEFAULT_SMALL_COUNT,
        help=f"DB mode: small articles (<3K chars) to fetch (default: {_DEFAULT_SMALL_COUNT})",
    )
    parser.add_argument(
        "--medium-count",
        type=_non_negative_int,
        default=_DEFAULT_MEDIUM_COUNT,
        help=f"DB mode: medium articles (3K-10K chars) to fetch (default: {_DEFAULT_MEDIUM_COUNT})",
    )
    parser.add_argument(
        "--large-count",
        type=_non_negative_int,
        default=_DEFAULT_LARGE_COUNT,
        help=f"DB mode: large articles (>=10K chars) to fetch (default: {_DEFAULT_LARGE_COUNT})",
    )

    args = parser.parse_args(argv)
    runtime_env = _read_runtime_env(args.runtime_env)
    missing = [key for key in _REQUIRED_RUNTIME_KEYS if not runtime_env.get(key)]
    if missing:
        parser.error(f"--runtime-env is missing {', '.join(missing)}")
    return RunConfig(
        backend=args.backend,
        url=args.url,
        runtime_env=runtime_env,
        print_runner_params=args.print_runner_params,
        articles_file=args.articles_file,
        from_db=args.from_db,
        concurrency=args.concurrency,
        warmup=args.warmup,
        max_tokens=args.max_tokens,
        out=args.out,
        gpu_sample_ms=args.gpu_sample_ms,
        limit=args.limit,
        small_count=args.small_count,
        medium_count=args.medium_count,
        large_count=args.large_count,
    )


def _read_runtime_env(path: Path) -> dict[str, str]:
    values: dict[str, str] = {}
    for line in path.read_text(encoding="utf-8").splitlines():
        stripped = line.strip()
        if not stripped or stripped.startswith("#"):
            continue
        key, sep, value = stripped.partition("=")
        if not sep:
            msg = f"invalid line in {path}: {stripped!r}"
            raise SystemExit(msg)
        values[key.strip()] = value.strip()
    return values


def configure_runtime_env(run_config: RunConfig, temp_dir: Path) -> dict[str, str]:
    """Set explicit environment variables before importing news_creator config."""
    redis_password_file = temp_dir / "redis_password"
    # NewsCreatorConfig resolves REDIS_PASSWORD_FILE eagerly even when caching is off.
    redis_password_file.write_text("benchmark-placeholder\n", encoding="utf-8")

    # Clear REDIS_AUTH so NewsCreatorConfig exercises the explicit password file path.
    os.environ.pop("REDIS_AUTH", None)
    env_values = {
        **run_config.runtime_env,
        "LLM_BACKEND": run_config.backend,
        "LLM_SERVICE_URL": run_config.url,
        "INFERENCE_AUTH": "disabled",
        "REDIS_PASSWORD_FILE": str(redis_password_file),
        "MODEL_ROUTING_ENABLED": "false",
    }
    os.environ.update(env_values)
    logger.info(
        "Configured news-creator env: %s",
        ", ".join(f"{key}={value}" for key, value in env_values.items()),
    )
    return env_values


def load_news_creator_runtime(backend: str) -> NewsCreatorRuntime:
    """Import news_creator modules after env setup and build the stream driver."""
    app_root = str(Path(__file__).resolve().parent.parent)
    if app_root not in sys.path:
        sys.path.insert(0, app_root)

    config_mod = importlib.import_module("news_creator.config.config")
    prompts_mod = importlib.import_module("news_creator.domain.prompts")
    payload_mod = importlib.import_module("news_creator.gateway.payload_builder")
    usecase_mod = importlib.import_module("news_creator.usecase.summarize_usecase")

    config = config_mod.NewsCreatorConfig()
    if backend == "llamacpp":
        driver_mod = importlib.import_module(
            "news_creator.driver.llamacpp_stream_driver"
        )
        driver: _StreamDriverProtocol = driver_mod.LlamaCppStreamDriver(config)
    else:
        driver_mod = importlib.import_module("news_creator.driver.ollama_stream_driver")
        driver = driver_mod.OllamaStreamDriver(config)

    # SummarizeUsecase._build_attempt_options only reads self.config; passing None
    # avoids constructing an unused gateway or semaphore.
    usecase = usecase_mod.SummarizeUsecase(config, None)
    return NewsCreatorRuntime(
        config=config,
        driver=driver,
        payload_builder=payload_mod.PayloadBuilder(),
        prepare_stream_prompt=usecase_mod._prepare_stream_prompt,
        build_attempt_options=usecase._build_attempt_options,
        wrap_gemma_prompt=prompts_mod.wrap_gemma_prompt,
    )


def load_articles_from_file(path: Path) -> list[Article]:
    """Load articles from a JSON list of {id, title, content, chars, bucket} objects."""
    raw = json.loads(path.read_text(encoding="utf-8"))
    if not isinstance(raw, list):
        msg = f"Expected JSON list in {path}, got {type(raw).__name__}"
        raise TypeError(msg)

    articles: list[Article] = []
    for index, item in enumerate(raw):
        if not isinstance(item, dict):
            msg = f"Expected object at index {index} in {path}"
            raise TypeError(msg)
        content = str(item["content"])
        raw_chars = item.get("chars")
        chars = int(raw_chars) if raw_chars is not None else len(content)
        articles.append(
            Article(
                id=str(item["id"]),
                title=str(item.get("title", "")),
                content=content,
                chars=chars,
                bucket=str(item["bucket"]),
            )
        )
    return articles


def fetch_articles_from_db(run_config: RunConfig) -> list[Article]:
    """Fetch small, medium, and large articles from the database."""
    psycopg2 = importlib.import_module("psycopg2")
    conn = psycopg2.connect(
        host=os.getenv("DB_HOST") or None,
        port=os.getenv("DB_PORT", "5432"),
        user=os.getenv("DB_USER", "alt_appuser"),
        password=os.getenv("DB_PASSWORD", ""),
        dbname=os.getenv("DB_NAME", "alt"),
        connect_timeout=_DB_CONNECT_TIMEOUT_S,
    )
    articles: list[Article] = []
    try:
        with conn.cursor() as cur:
            cur.execute(
                """
                SELECT id, title, content, LENGTH(content) as content_length
                FROM articles
                WHERE deleted_at IS NULL
                  AND LENGTH(content) >= 100
                  AND LENGTH(content) < %s
                ORDER BY created_at DESC
                LIMIT %s
                """,
                (_SIZE_SMALL_MAX, run_config.small_count),
            )
            articles.extend(
                Article(
                    id=str(row[0]),
                    title=str(row[1] or ""),
                    content=str(row[2]),
                    chars=int(row[3]),
                    bucket="small",
                )
                for row in cur.fetchall()
            )

            cur.execute(
                """
                SELECT id, title, content, LENGTH(content) as content_length
                FROM articles
                WHERE deleted_at IS NULL
                  AND LENGTH(content) >= %s
                  AND LENGTH(content) < %s
                ORDER BY created_at DESC
                LIMIT %s
                """,
                (_SIZE_SMALL_MAX, _SIZE_MEDIUM_MAX, run_config.medium_count),
            )
            articles.extend(
                Article(
                    id=str(row[0]),
                    title=str(row[1] or ""),
                    content=str(row[2]),
                    chars=int(row[3]),
                    bucket="medium",
                )
                for row in cur.fetchall()
            )

            cur.execute(
                """
                SELECT id, title, content, LENGTH(content) as content_length
                FROM articles
                WHERE deleted_at IS NULL
                  AND LENGTH(content) >= %s
                ORDER BY created_at DESC
                LIMIT %s
                """,
                (_SIZE_MEDIUM_MAX, run_config.large_count),
            )
            articles.extend(
                Article(
                    id=str(row[0]),
                    title=str(row[1] or ""),
                    content=str(row[2]),
                    chars=int(row[3]),
                    bucket="large",
                )
                for row in cur.fetchall()
            )
    finally:
        conn.close()
    return articles


def build_generation_options(
    runtime: NewsCreatorRuntime,
    article_id: str,
    max_tokens: int | None,
) -> dict[str, Any]:
    """Build first-attempt production summary options, then pin temperature=0 and seed=0."""
    options: dict[str, Any] = runtime.config.get_llm_options()
    attempt_options = runtime.build_attempt_options(article_id, 0, None, 0)
    options.update(attempt_options)
    options["num_predict"] = (
        max_tokens if max_tokens is not None else runtime.config.summary_num_predict
    )
    options["temperature"] = 0
    options["seed"] = 0
    return options


def print_runner_params(runtime: NewsCreatorRuntime) -> None:
    """Print what decides whether Ollama reuses the loaded runner."""
    base = runtime.config.get_llm_options()
    model = runtime.config.model_name
    report = {
        "model": model,
        "keep_alive": runtime.config.get_keep_alive_for_model(model),
        "runner_params": {key: base[key] for key in _RUNNER_PARAMS if key in base},
    }
    sys.stdout.write(json.dumps(report, indent=2) + "\n")


def build_stream_payload(
    runtime: NewsCreatorRuntime,
    prompt: str,
    options: dict[str, Any],
) -> dict[str, Any]:
    """Build raw=True, stream=True generation payload through PayloadBuilder."""
    model = runtime.config.model_name
    keep_alive = runtime.config.get_keep_alive_for_model(model)
    built = runtime.payload_builder.build(
        prompt=prompt,
        model=model,
        options=options,
        keep_alive=keep_alive,
        stream=True,
        raw=True,
    )
    return built.to_dict()


async def sample_gpu_memory_mib(nvidia_smi_path: str) -> float | None:
    """Return total GPU memory used in MiB across all visible GPUs."""
    try:
        proc = await asyncio.create_subprocess_exec(
            nvidia_smi_path,
            "--query-gpu=memory.used",
            "--format=csv,noheader,nounits",
            stdout=asyncio.subprocess.PIPE,
            stderr=asyncio.subprocess.PIPE,
        )
        stdout, _ = await proc.communicate()
    except OSError:
        return None

    if proc.returncode != 0:
        return None

    total = 0.0
    parsed_any = False
    for raw_line in stdout.decode("utf-8", errors="replace").splitlines():
        stripped = raw_line.strip()
        if not stripped:
            continue
        try:
            total += float(stripped)
            parsed_any = True
        except ValueError:
            return None
    return total if parsed_any else None


class GpuMemoryMonitor:
    """Background GPU memory sampler recording peak MiB during measured requests."""

    def __init__(self, sample_ms: int) -> None:
        self._sample_ms = sample_ms
        self._nvidia_smi = shutil.which("nvidia-smi") if sample_ms > 0 else None
        self.baseline_mib: float | None = None
        self.peak_mib: float | None = None
        self._stop_event = asyncio.Event()
        self._task: asyncio.Task[None] | None = None
        if sample_ms > 0 and self._nvidia_smi is None:
            logger.warning("nvidia-smi not found on PATH; GPU sampling disabled")

    async def capture_baseline(self) -> None:
        """Capture baseline GPU memory right before warmup."""
        if self._nvidia_smi is None:
            return
        self.baseline_mib = await sample_gpu_memory_mib(self._nvidia_smi)

    async def start_measured_sampling(self) -> None:
        """Start periodic sampling during the measured phase."""
        if self._nvidia_smi is None:
            return
        initial = await sample_gpu_memory_mib(self._nvidia_smi)
        if initial is not None:
            self.peak_mib = initial
        self._stop_event.clear()
        self._task = asyncio.create_task(self._sample_loop())

    async def stop_measured_sampling(self) -> None:
        """Stop background sampling and wait for the sampler task to finish."""
        if self._task is None:
            return
        self._stop_event.set()
        await self._task
        self._task = None

    async def _sample_loop(self) -> None:
        if self._nvidia_smi is None:
            return
        interval_s = self._sample_ms / _MS_PER_SECOND
        while not self._stop_event.is_set():
            with suppress(TimeoutError):
                await asyncio.wait_for(self._stop_event.wait(), timeout=interval_s)
            if self._stop_event.is_set():
                break
            sample = await sample_gpu_memory_mib(self._nvidia_smi)
            if sample is not None:
                self.peak_mib = (
                    sample if self.peak_mib is None else max(self.peak_mib, sample)
                )


def _optional_int(value: object) -> int | None:
    if isinstance(value, int) and not isinstance(value, bool):
        return value
    return None


def _tokens_per_second(count: int | None, duration_ns: int | None) -> float | None:
    if count is None or duration_ns is None or duration_ns <= 0:
        return None
    return count / (duration_ns / _NS_PER_SECOND)


async def _run_warmup(
    runtime: NewsCreatorRuntime,
    run_config: RunConfig,
) -> None:
    if run_config.warmup <= 0:
        return
    warmup_prompt = runtime.wrap_gemma_prompt(_WARMUP_USER_PROMPT)
    effective_cap = (
        min(run_config.max_tokens, _WARMUP_MAX_TOKENS)
        if run_config.max_tokens is not None
        else _WARMUP_MAX_TOKENS
    )
    options = build_generation_options(runtime, "warmup", effective_cap)
    payload = build_stream_payload(runtime, warmup_prompt, options)

    for index in range(1, run_config.warmup + 1):
        try:
            stream = runtime.driver.generate_stream(payload)
            async with aclosing(stream):
                async for _ in stream:
                    pass
            logger.info("Warmup %s/%s complete", index, run_config.warmup)
        except _REQUEST_ERRORS as exc:
            logger.warning(
                "Warmup %s/%s failed: %s: %s",
                index,
                run_config.warmup,
                type(exc).__name__,
                exc,
            )


async def _measure_single_article(
    runtime: NewsCreatorRuntime,
    article: Article,
    max_tokens: int | None,
    semaphore: asyncio.Semaphore,
) -> RequestRecord:
    async with semaphore:
        start = time.perf_counter()
        ttft_s: float | None = None
        output_chars = 0
        final_chunk: dict[str, Any] | None = None
        try:
            prompt = runtime.prepare_stream_prompt(article.id, article.content)
            options = build_generation_options(runtime, article.id, max_tokens)
            payload = build_stream_payload(runtime, prompt, options)
            start = time.perf_counter()
            stream = runtime.driver.generate_stream(payload)
            async with aclosing(stream):
                async for chunk in stream:
                    text = chunk.get("response")
                    if isinstance(text, str) and text:
                        if ttft_s is None:
                            ttft_s = time.perf_counter() - start
                        output_chars += len(text)
                    if chunk.get("done"):
                        final_chunk = chunk
            wall_s = time.perf_counter() - start
        except _REQUEST_ERRORS as exc:
            wall_s = time.perf_counter() - start
            return RequestRecord(
                article_id=article.id,
                bucket=article.bucket,
                chars=article.chars,
                ttft_s=ttft_s,
                wall_s=wall_s,
                prompt_eval_count=None,
                eval_count=None,
                prompt_eval_duration=None,
                eval_duration=None,
                prefill_tok_per_sec=None,
                decode_tok_per_sec=None,
                output_chars=output_chars,
                done_reason=None,
                error=f"{type(exc).__name__}: {exc}",
            )

    prompt_eval_count = (
        _optional_int(final_chunk.get("prompt_eval_count")) if final_chunk else None
    )
    eval_count = _optional_int(final_chunk.get("eval_count")) if final_chunk else None
    prompt_eval_duration = (
        _optional_int(final_chunk.get("prompt_eval_duration")) if final_chunk else None
    )
    eval_duration = (
        _optional_int(final_chunk.get("eval_duration")) if final_chunk else None
    )
    raw_done_reason = final_chunk.get("done_reason") if final_chunk else None
    done_reason = str(raw_done_reason) if raw_done_reason is not None else None

    return RequestRecord(
        article_id=article.id,
        bucket=article.bucket,
        chars=article.chars,
        ttft_s=ttft_s,
        wall_s=wall_s,
        prompt_eval_count=prompt_eval_count,
        eval_count=eval_count,
        prompt_eval_duration=prompt_eval_duration,
        eval_duration=eval_duration,
        prefill_tok_per_sec=_tokens_per_second(prompt_eval_count, prompt_eval_duration),
        decode_tok_per_sec=_tokens_per_second(eval_count, eval_duration),
        output_chars=output_chars,
        done_reason=done_reason,
        error=None,
    )


def percentile(values: list[float], pct: float) -> float | None:
    """Calculate linearly interpolated percentile; return None when empty."""
    if not values:
        return None
    sorted_vals = sorted(values)
    rank = (len(sorted_vals) - 1) * pct / _PERCENT_SCALE
    low = int(rank)
    high = min(low + 1, len(sorted_vals) - 1)
    return sorted_vals[low] + (sorted_vals[high] - sorted_vals[low]) * (rank - low)


def compute_group_stats(records: list[RequestRecord]) -> GroupStats:
    """Compute count, errors, median and p95 metrics for a list of request records."""
    ok = [r for r in records if r.error is None]
    ttft_vals = [r.ttft_s for r in ok if r.ttft_s is not None]
    wall_vals = [r.wall_s for r in ok]
    prefill_vals = [
        r.prefill_tok_per_sec for r in ok if r.prefill_tok_per_sec is not None
    ]
    decode_vals = [r.decode_tok_per_sec for r in ok if r.decode_tok_per_sec is not None]

    return GroupStats(
        count=len(records),
        errors=len(records) - len(ok),
        ttft_median_s=percentile(ttft_vals, _P50),
        ttft_p95_s=percentile(ttft_vals, _P95),
        wall_median_s=percentile(wall_vals, _P50),
        wall_p95_s=percentile(wall_vals, _P95),
        prefill_tok_s_median=percentile(prefill_vals, _P50),
        prefill_tok_s_p95=percentile(prefill_vals, _P95),
        decode_tok_s_median=percentile(decode_vals, _P50),
        decode_tok_s_p95=percentile(decode_vals, _P95),
    )


def build_summary(
    records: list[RequestRecord],
    measured_wall_s: float,
    gpu_monitor: GpuMemoryMonitor,
) -> BenchmarkSummary:
    """Aggregate overall and per-bucket summary statistics."""
    buckets: dict[str, list[RequestRecord]] = {}
    for record in records:
        buckets.setdefault(record.bucket, []).append(record)

    by_bucket = {
        bucket: compute_group_stats(group) for bucket, group in buckets.items()
    }
    return BenchmarkSummary(
        overall=compute_group_stats(records),
        by_bucket=by_bucket,
        measured_wall_s=measured_wall_s,
        gpu_memory_baseline_mib=gpu_monitor.baseline_mib,
        gpu_memory_peak_mib=gpu_monitor.peak_mib,
    )


def _fmt_pair(p50: float | None, p95: float | None, precision: int) -> str:
    left = f"{p50:.{precision}f}" if p50 is not None else "n/a"
    right = f"{p95:.{precision}f}" if p95 is not None else "n/a"
    return f"{left} / {right}"


def _fmt_mib(value: float | None) -> str:
    return f"{value:.0f}" if value is not None else "n/a"


def print_summary_table(
    run_config: RunConfig,
    summary: BenchmarkSummary,
) -> None:
    """Print a compact human-readable benchmark summary table."""
    header = (
        f"{'Bucket':<10} {'Count':>5} {'Err':>4} "
        f"{'TTFT p50/p95 (s)':>18} {'Wall p50/p95 (s)':>18} "
        f"{'Prefill p50/p95':>19} {'Decode p50/p95':>18}"
    )
    sys.stdout.write(
        f"\nBackend: {run_config.backend} | Concurrency: {run_config.concurrency} | "
        f"Warmup: {run_config.warmup} | Max tokens: {run_config.max_tokens or 'default'}\n"
    )
    sys.stdout.write(f"{header}\n")
    sys.stdout.write(f"{'-' * len(header)}\n")

    rows: list[tuple[str, GroupStats]] = [
        *list(summary.by_bucket.items()),
        ("overall", summary.overall),
    ]
    for label, stats in rows:
        sys.stdout.write(
            f"{label:<10} {stats.count:>5} {stats.errors:>4} "
            f"{_fmt_pair(stats.ttft_median_s, stats.ttft_p95_s, 3):>18} "
            f"{_fmt_pair(stats.wall_median_s, stats.wall_p95_s, 3):>18} "
            f"{_fmt_pair(stats.prefill_tok_s_median, stats.prefill_tok_s_p95, 1):>19} "
            f"{_fmt_pair(stats.decode_tok_s_median, stats.decode_tok_s_p95, 1):>18}\n"
        )

    sys.stdout.write(
        f"\nMeasured wall: {summary.measured_wall_s:.3f}s | "
        f"GPU MiB baseline={_fmt_mib(summary.gpu_memory_baseline_mib)} "
        f"peak={_fmt_mib(summary.gpu_memory_peak_mib)}\n"
    )


def save_results_json(
    run_config: RunConfig,
    articles: list[Article],
    records: list[RequestRecord],
    summary: BenchmarkSummary,
) -> None:
    """Write run config, per-request rows, and summary statistics to JSON."""
    if run_config.out is None:
        return
    run_config.out.parent.mkdir(parents=True, exist_ok=True)
    payload = {
        "timestamp": datetime.now(UTC).isoformat(),
        "config": {
            "backend": run_config.backend,
            "model": run_config.runtime_env["LLM_MODEL"],
            "concurrency": run_config.concurrency,
            "warmup": run_config.warmup,
            "max_tokens": run_config.max_tokens,
            "gpu_sample_ms": run_config.gpu_sample_ms,
            "article_ids": [article.id for article in articles],
        },
        "results": [asdict(record) for record in records],
        "summary": {
            "overall": asdict(summary.overall),
            "by_bucket": {
                bucket: asdict(stats) for bucket, stats in summary.by_bucket.items()
            },
            "measured_wall_s": summary.measured_wall_s,
            "gpu_memory_baseline_mib": summary.gpu_memory_baseline_mib,
            "gpu_memory_peak_mib": summary.gpu_memory_peak_mib,
        },
    }
    run_config.out.write_text(
        json.dumps(payload, indent=2, ensure_ascii=False) + "\n",
        encoding="utf-8",
    )
    sys.stdout.write(f"Results saved to: {run_config.out}\n")


async def run_benchmark(
    run_config: RunConfig,
    runtime: NewsCreatorRuntime,
    articles: list[Article],
) -> tuple[list[RequestRecord], BenchmarkSummary]:
    """Execute baseline GPU probe, warmup, measured requests, and summary."""
    gpu_monitor = GpuMemoryMonitor(run_config.gpu_sample_ms)
    await runtime.driver.initialize()
    try:
        await gpu_monitor.capture_baseline()
        await _run_warmup(runtime, run_config)

        semaphore = asyncio.Semaphore(run_config.concurrency)
        await gpu_monitor.start_measured_sampling()
        measured_start = time.perf_counter()
        try:
            tasks = [
                asyncio.create_task(
                    _measure_single_article(
                        runtime, article, run_config.max_tokens, semaphore
                    )
                )
                for article in articles
            ]
            records = list(await asyncio.gather(*tasks))
        finally:
            measured_wall_s = time.perf_counter() - measured_start
            await gpu_monitor.stop_measured_sampling()
    finally:
        await runtime.driver.cleanup()

    summary = build_summary(records, measured_wall_s, gpu_monitor)
    return records, summary


def _load_articles(run_config: RunConfig) -> list[Article]:
    if run_config.articles_file is not None:
        articles = load_articles_from_file(run_config.articles_file)
    else:
        articles = fetch_articles_from_db(run_config)

    if run_config.limit is not None:
        articles = articles[: run_config.limit]
    return articles


async def main(argv: list[str] | None = None) -> None:
    """CLI entry point."""
    _configure_logging()
    run_config = parse_args(argv)
    articles = _load_articles(run_config)
    if not articles:
        sys.stderr.write("Error: No articles loaded for benchmark\n")
        sys.exit(1)

    with tempfile.TemporaryDirectory(prefix="bench_news_creator_") as tmp_dir:
        configure_runtime_env(run_config, Path(tmp_dir))
        runtime = load_news_creator_runtime(run_config.backend)
        if run_config.print_runner_params:
            print_runner_params(runtime)
            return
        records, summary = await run_benchmark(run_config, runtime, articles)

    print_summary_table(run_config, summary)
    save_results_json(run_config, articles, records, summary)


if __name__ == "__main__":
    asyncio.run(main())
