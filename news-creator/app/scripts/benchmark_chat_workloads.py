#!/usr/bin/env python3
"""Benchmark Ollama and llama.cpp non-streaming chat workloads via news-creator.

Usage:
    cd news-creator/app

    uv run python scripts/benchmark_chat_workloads.py run \\
      --workload plan-query \\
      --backend llamacpp \\
      --url http://<host>:<port> \\
      --runtime-env /path/to/runtime.env \\
      --input-file /path/to/golden_cases.json \\
      --fixed-date 2026-04-15 \\
      --warmup 1 \\
      --out /path/to/results.json
"""

from __future__ import annotations

import argparse
import asyncio
import importlib
import json
import logging
import os
import sys
import tempfile
import time
from dataclasses import asdict, dataclass
from datetime import UTC, date, datetime, tzinfo
from pathlib import Path
from typing import TYPE_CHECKING, Any, Protocol, cast

import aiohttp
from pydantic import ValidationError

if TYPE_CHECKING:
    from collections.abc import Sequence

    from news_creator.config.config import NewsCreatorConfig
    from news_creator.domain.models import RecapSummaryRequest

logger = logging.getLogger("benchmark_chat_workloads")

_SUPPORTED_BACKENDS = ("ollama", "llamacpp")
_SUPPORTED_WORKLOADS = ("plan-query", "recap-summary")
_REQUIRED_RUNTIME_KEYS = ("LLM_MODEL",)
_DEFAULT_WARMUP = 1
_DEFAULT_GPU_SAMPLE_MS = 200
_WARMUP_MAX_TOKENS = 16
_WARMUP_USER_PROMPT = "Reply with the single word OK."
_PLAN_QUERY_NUM_PREDICT = 2048
_NS_PER_SECOND = 1_000_000_000.0
_P50 = 50.0
_P95 = 95.0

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


class ChatDriverProtocol(Protocol):
    """Minimal chat driver interface implemented by production drivers and test fakes."""

    async def initialize(self) -> None: ...
    async def cleanup(self) -> None: ...
    async def chat_generate(self, payload: dict[str, Any]) -> dict[str, Any]: ...


@dataclass(frozen=True)
class PlanQueryCase:
    """Single plan-query evaluation input."""

    id: str
    query: str
    conversation_history: list[dict[str, str]] | None = None
    article_id: str | None = None
    article_title: str | None = None


@dataclass(frozen=True)
class RecapSummaryCase:
    """Single recap-summary evaluation input."""

    id: str
    request: RecapSummaryRequest


@dataclass(frozen=True)
class ChatItemRecord:
    """Per-item timing, token rate, thinking length, validation, and error record."""

    id: str
    wall_s: float
    prompt_eval_count: int | None
    prompt_eval_duration: int | None
    prefill_tok_per_sec: float | None
    eval_count: int | None
    eval_duration: int | None
    decode_tok_per_sec: float | None
    thinking_chars: int
    raw_content: str
    parsed_json: dict[str, Any] | None
    schema_valid: bool
    error: str | None


@dataclass(frozen=True)
class ChatAggregateStats:
    """Aggregated summary metrics for a chat benchmark run."""

    count: int
    errors: int
    schema_pass_rate: float
    wall_median_s: float | None
    wall_p95_s: float | None
    prefill_tok_s_median: float | None
    prefill_tok_s_p95: float | None
    decode_tok_s_median: float | None
    decode_tok_s_p95: float | None


@dataclass(frozen=True)
class _CliRunConfig:
    workload: str
    backend: str
    url: str
    runtime_env: dict[str, str]
    input_file: Path
    fixed_date: str | None
    warmup: int
    gpu_sample_ms: int
    out: Path


def _ensure_app_root_on_sys_path() -> None:
    app_root = str(Path(__file__).resolve().parent.parent)
    if app_root not in sys.path:
        sys.path.insert(0, app_root)


def _optional_int(value: object) -> int | None:
    if isinstance(value, int) and not isinstance(value, bool):
        return value
    return None


def _tokens_per_second(count: int | None, duration_ns: int | None) -> float | None:
    if count is None or duration_ns is None or duration_ns <= 0:
        return None
    return count / (duration_ns / _NS_PER_SECOND)


def _make_fixed_datetime_class(fixed_date_str: str) -> type[datetime]:
    parsed_date = date.fromisoformat(fixed_date_str)
    fixed_utc = datetime(
        parsed_date.year, parsed_date.month, parsed_date.day, tzinfo=UTC
    )

    class _FixedDatetime(datetime):
        @classmethod
        def now(cls, tz: tzinfo | None = None) -> _FixedDatetime:
            base = (
                fixed_utc.replace(tzinfo=None)
                if tz is None
                else fixed_utc.astimezone(tz)
            )
            return cls(
                base.year,
                base.month,
                base.day,
                base.hour,
                base.minute,
                base.second,
                base.microsecond,
                tzinfo=base.tzinfo,
            )

    return _FixedDatetime


def build_plan_query_payload(
    case: PlanQueryCase,
    config: NewsCreatorConfig,
    *,
    fixed_date: str | None = None,
) -> dict[str, Any]:
    """Build the production /api/chat payload for PlanQueryUsecase."""
    _ensure_app_root_on_sys_path()
    models_mod: Any = importlib.import_module("news_creator.domain.models")
    plan_query_mod: Any = importlib.import_module(
        "news_creator.usecase.plan_query_usecase"
    )

    history = (
        [
            models_mod.ConversationMessage(role=m["role"], content=m["content"])
            for m in case.conversation_history
        ]
        if case.conversation_history
        else None
    )
    request = models_mod.PlanQueryRequest(
        query=case.query,
        conversation_history=history,
        article_id=case.article_id,
        article_title=case.article_title,
    )
    usecase = plan_query_mod.PlanQueryUsecase(config, cast("Any", None))

    if fixed_date is not None:
        # PlanQueryUsecase._build_prompt stamps Current Date from module-level datetime.now(UTC).
        fixed_dt_cls = _make_fixed_datetime_class(fixed_date)
        original_dt = plan_query_mod.datetime
        plan_query_mod.datetime = fixed_dt_cls
        try:
            prompt = usecase._build_prompt(request)
        finally:
            plan_query_mod.datetime = original_dt
    else:
        prompt = usecase._build_prompt(request)

    return {
        "model": usecase.PLANNING_MODEL,
        "messages": [{"role": "user", "content": prompt}],
        "stream": False,
        "options": {
            "temperature": 0,
            "num_predict": _PLAN_QUERY_NUM_PREDICT,
        },
    }


def build_recap_summary_payload(
    case: RecapSummaryCase,
    config: NewsCreatorConfig,
) -> dict[str, Any]:
    """Build the production attempt-0 /api/chat payload for RecapSummaryUsecase."""
    _ensure_app_root_on_sys_path()
    models_mod = importlib.import_module("news_creator.domain.models")
    recap_mod = importlib.import_module("news_creator.usecase.recap_summary_usecase")

    usecase = recap_mod.RecapSummaryUsecase(config, cast("Any", None))
    req = case.request
    max_bullets = usecase._resolve_max_bullets(req)
    messages = usecase._build_chat_messages(req, max_bullets)
    base_temp = usecase._resolve_generation_temperature(req)
    current_temp, current_repeat_penalty = usecase._compute_attempt_sampling(
        base_temp,
        0,
        is_3days=usecase._is_3days_request(req),
    )

    return {
        "model": config.model_name,
        "messages": messages,
        "stream": False,
        "format": models_mod.RecapSummary.model_json_schema(),
        "options": {
            "temperature": float(current_temp),
            "repeat_penalty": float(current_repeat_penalty),
            "num_predict": config.recap_summary_num_predict,
        },
    }


def load_plan_query_cases(path: Path) -> list[PlanQueryCase]:
    """Load plan-query evaluation cases from a JSON list (golden-cases or direct shape)."""
    raw = json.loads(path.read_text(encoding="utf-8"))
    if not isinstance(raw, list):
        msg = f"Expected JSON list in {path}, got {type(raw).__name__}"
        raise TypeError(msg)

    cases: list[PlanQueryCase] = []
    for index, item in enumerate(raw):
        if not isinstance(item, dict):
            msg = f"Expected object at index {index} in {path}"
            raise TypeError(msg)

        article_id = item.get("article_id")
        article_title = item.get("article_title")
        article_scope = item.get("article_scope")
        if isinstance(article_scope, dict):
            if article_id is None:
                article_id = article_scope.get("article_id")
            if article_title is None:
                article_title = article_scope.get("title") or article_scope.get(
                    "article_title"
                )

        raw_history = item.get("conversation_history")
        conversation_history: list[dict[str, str]] | None = None
        if isinstance(raw_history, list) and raw_history:
            conversation_history = [
                {"role": str(msg["role"]), "content": str(msg["content"])}
                for msg in raw_history
                if isinstance(msg, dict)
            ]

        cases.append(
            PlanQueryCase(
                id=str(item["id"]),
                query=str(item["query"]),
                conversation_history=conversation_history,
                article_id=str(article_id) if article_id is not None else None,
                article_title=str(article_title) if article_title is not None else None,
            )
        )
    return cases


def load_recap_summary_cases(path: Path) -> list[RecapSummaryCase]:
    """Load recap-summary evaluation cases from a JSON list of RecapSummaryRequest objects."""
    _ensure_app_root_on_sys_path()
    models_mod = importlib.import_module("news_creator.domain.models")

    raw = json.loads(path.read_text(encoding="utf-8"))
    if not isinstance(raw, list):
        msg = f"Expected JSON list in {path}, got {type(raw).__name__}"
        raise TypeError(msg)

    cases: list[RecapSummaryCase] = []
    for index, item in enumerate(raw):
        if not isinstance(item, dict):
            msg = f"Expected object at index {index} in {path}"
            raise TypeError(msg)

        payload_data = dict(item)
        explicit_id = payload_data.pop("id", None)
        req: RecapSummaryRequest = models_mod.RecapSummaryRequest.model_validate(
            payload_data
        )
        case_id = (
            explicit_id
            if isinstance(explicit_id, str) and explicit_id
            else f"{req.job_id}:{req.genre}"
        )
        cases.append(RecapSummaryCase(id=case_id, request=req))
    return cases


def validate_plan_query_output(content: str) -> tuple[dict[str, Any] | None, bool]:
    """Parse and validate raw model content against the production QueryPlan schema."""
    _ensure_app_root_on_sys_path()
    models_mod: Any = importlib.import_module("news_creator.domain.models")
    plan_query_mod: Any = importlib.import_module(
        "news_creator.usecase.plan_query_usecase"
    )

    if not isinstance(content, str) or not content.strip():
        return None, False

    json_str = plan_query_mod.PlanQueryUsecase._extract_json(content)
    try:
        parsed = json.loads(json_str)
    except json.JSONDecodeError:
        return None, False

    if not isinstance(parsed, dict):
        return None, False

    try:
        models_mod.QueryPlan.model_validate(parsed)
    except ValidationError, TypeError:
        return parsed, False
    return parsed, True


def validate_recap_summary_output(content: str) -> tuple[dict[str, Any] | None, bool]:
    """Parse and validate raw model content against the production RecapSummary schema."""
    _ensure_app_root_on_sys_path()
    models_mod = importlib.import_module("news_creator.domain.models")
    prompts_mod = importlib.import_module("news_creator.domain.prompts")

    if not isinstance(content, str) or not content.strip():
        return None, False

    cleaned = prompts_mod._THINKING_BLOCK_RE.sub("", content).strip()
    try:
        parsed = json.loads(cleaned)
    except json.JSONDecodeError:
        return None, False

    if not isinstance(parsed, dict):
        return None, False

    try:
        models_mod.RecapSummary.model_validate(parsed)
    except ValidationError, TypeError:
        return parsed, False
    return parsed, True


def compute_chat_stats(records: Sequence[ChatItemRecord]) -> ChatAggregateStats:
    """Compute count, errors, schema pass rate, and p50/p95 timings excluding errors."""
    _ensure_app_root_on_sys_path()
    bench_mod = importlib.import_module("scripts.benchmark_real_articles")
    percentile = bench_mod.percentile

    ok = [r for r in records if r.error is None]
    wall_vals = [r.wall_s for r in ok]
    prefill_vals = [
        r.prefill_tok_per_sec for r in ok if r.prefill_tok_per_sec is not None
    ]
    decode_vals = [r.decode_tok_per_sec for r in ok if r.decode_tok_per_sec is not None]
    valid_count = sum(1 for r in ok if r.schema_valid)
    schema_pass_rate = valid_count / len(records) if records else 0.0

    return ChatAggregateStats(
        count=len(records),
        errors=len(records) - len(ok),
        schema_pass_rate=schema_pass_rate,
        wall_median_s=percentile(wall_vals, _P50),
        wall_p95_s=percentile(wall_vals, _P95),
        prefill_tok_s_median=percentile(prefill_vals, _P50),
        prefill_tok_s_p95=percentile(prefill_vals, _P95),
        decode_tok_s_median=percentile(decode_vals, _P50),
        decode_tok_s_p95=percentile(decode_vals, _P95),
    )


def _build_payload_for_case(
    workload: str,
    case: PlanQueryCase | RecapSummaryCase,
    config: NewsCreatorConfig,
    fixed_date: str | None,
) -> dict[str, Any]:
    if workload == "plan-query":
        if not isinstance(case, PlanQueryCase):
            msg = f"Expected PlanQueryCase for workload {workload!r}"
            raise TypeError(msg)
        return build_plan_query_payload(case, config, fixed_date=fixed_date)
    if workload == "recap-summary":
        if not isinstance(case, RecapSummaryCase):
            msg = f"Expected RecapSummaryCase for workload {workload!r}"
            raise TypeError(msg)
        return build_recap_summary_payload(case, config)
    msg = f"Unsupported workload: {workload!r}"
    raise ValueError(msg)


def _validate_for_workload(
    workload: str, content: str
) -> tuple[dict[str, Any] | None, bool]:
    if workload == "plan-query":
        return validate_plan_query_output(content)
    if workload == "recap-summary":
        return validate_recap_summary_output(content)
    msg = f"Unsupported workload: {workload!r}"
    raise ValueError(msg)


async def _run_chat_warmup(
    driver: ChatDriverProtocol,
    config: NewsCreatorConfig,
    workload: str,
    warmup: int,
) -> None:
    if warmup <= 0:
        return
    model = (
        getattr(config, "rag_query_model", config.model_name)
        if workload == "plan-query"
        else config.model_name
    )
    payload: dict[str, Any] = {
        "model": model,
        "messages": [{"role": "user", "content": _WARMUP_USER_PROMPT}],
        "stream": False,
        "options": {"temperature": 0, "num_predict": _WARMUP_MAX_TOKENS},
    }
    for index in range(1, warmup + 1):
        try:
            await driver.chat_generate(payload)
            logger.info("Warmup %s/%s complete", index, warmup)
        except _REQUEST_ERRORS as exc:
            logger.warning(
                "Warmup %s/%s failed: %s: %s",
                index,
                warmup,
                type(exc).__name__,
                exc,
            )


async def _measure_single_case(
    workload: str,
    case: PlanQueryCase | RecapSummaryCase,
    config: NewsCreatorConfig,
    driver: ChatDriverProtocol,
    fixed_date: str | None,
) -> ChatItemRecord:
    start = time.perf_counter()
    try:
        payload = _build_payload_for_case(workload, case, config, fixed_date)
        start = time.perf_counter()
        response = await driver.chat_generate(payload)
        wall_s = time.perf_counter() - start
    except _REQUEST_ERRORS as exc:
        wall_s = time.perf_counter() - start
        return ChatItemRecord(
            id=case.id,
            wall_s=wall_s,
            prompt_eval_count=None,
            prompt_eval_duration=None,
            prefill_tok_per_sec=None,
            eval_count=None,
            eval_duration=None,
            decode_tok_per_sec=None,
            thinking_chars=0,
            raw_content="",
            parsed_json=None,
            schema_valid=False,
            error=f"{type(exc).__name__}: {exc}",
        )

    message = response.get("message")
    msg_dict = message if isinstance(message, dict) else {}
    raw_content_val = msg_dict.get("content")
    raw_content = raw_content_val if isinstance(raw_content_val, str) else ""
    thinking_val = msg_dict.get("thinking")
    thinking_chars = len(thinking_val) if isinstance(thinking_val, str) else 0

    prompt_eval_count = _optional_int(response.get("prompt_eval_count"))
    prompt_eval_duration = _optional_int(response.get("prompt_eval_duration"))
    eval_count = _optional_int(response.get("eval_count"))
    eval_duration = _optional_int(response.get("eval_duration"))

    parsed_json, schema_valid = _validate_for_workload(workload, raw_content)

    return ChatItemRecord(
        id=case.id,
        wall_s=wall_s,
        prompt_eval_count=prompt_eval_count,
        prompt_eval_duration=prompt_eval_duration,
        prefill_tok_per_sec=_tokens_per_second(prompt_eval_count, prompt_eval_duration),
        eval_count=eval_count,
        eval_duration=eval_duration,
        decode_tok_per_sec=_tokens_per_second(eval_count, eval_duration),
        thinking_chars=thinking_chars,
        raw_content=raw_content,
        parsed_json=parsed_json,
        schema_valid=schema_valid,
        error=None,
    )


async def run_chat_benchmark(
    *,
    workload: str,
    cases: Sequence[PlanQueryCase | RecapSummaryCase],
    config: NewsCreatorConfig,
    driver: ChatDriverProtocol,
    fixed_date: str | None = None,
) -> tuple[list[ChatItemRecord], ChatAggregateStats]:
    """Execute a chat workload benchmark sequentially through an injectable driver."""
    if workload not in _SUPPORTED_WORKLOADS:
        msg = f"Unsupported workload: {workload!r}"
        raise ValueError(msg)

    await driver.initialize()
    try:
        records = [
            await _measure_single_case(workload, case, config, driver, fixed_date)
            for case in cases
        ]
    finally:
        await driver.cleanup()

    stats = compute_chat_stats(records)
    return records, stats


def _non_negative_int(raw: str) -> int:
    value = int(raw)
    if value < 0:
        msg = f"must be >= 0, got {value}"
        raise argparse.ArgumentTypeError(msg)
    return value


def _iso_date(raw: str) -> str:
    try:
        date.fromisoformat(raw)
    except ValueError as exc:
        msg = f"must be YYYY-MM-DD, got {raw!r}"
        raise argparse.ArgumentTypeError(msg) from exc
    return raw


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


def _configure_runtime_env(cli_config: _CliRunConfig, temp_dir: Path) -> dict[str, str]:
    redis_password_file = temp_dir / "redis_password"
    # NewsCreatorConfig resolves REDIS_PASSWORD_FILE eagerly even when caching is off.
    redis_password_file.write_text("benchmark-placeholder\n", encoding="utf-8")
    os.environ.pop("REDIS_AUTH", None)
    env_values = {
        **cli_config.runtime_env,
        "LLM_BACKEND": cli_config.backend,
        "LLM_SERVICE_URL": cli_config.url,
        "INFERENCE_AUTH": "disabled",
        "REDIS_PASSWORD_FILE": str(redis_password_file),
        "MODEL_ROUTING_ENABLED": "false",
    }
    os.environ.update(env_values)
    return env_values


def _load_config_and_driver(
    backend: str,
) -> tuple[NewsCreatorConfig, ChatDriverProtocol]:
    _ensure_app_root_on_sys_path()
    config_mod = importlib.import_module("news_creator.config.config")
    config: NewsCreatorConfig = config_mod.NewsCreatorConfig()
    if backend == "llamacpp":
        driver_mod = importlib.import_module(
            "news_creator.driver.llamacpp_stream_driver"
        )
        driver: ChatDriverProtocol = driver_mod.LlamaCppStreamDriver(config)
    else:
        driver_mod = importlib.import_module("news_creator.driver.ollama_stream_driver")
        driver = driver_mod.OllamaStreamDriver(config)
    return config, driver


def _parse_cli_args(argv: list[str] | None = None) -> _CliRunConfig:
    parser = argparse.ArgumentParser(
        description="Benchmark Ollama and llama.cpp chat workloads via news-creator."
    )
    subparsers = parser.add_subparsers(dest="command", required=True)
    run_parser = subparsers.add_parser(
        "run", help="Run a chat workload benchmark and write JSON results."
    )
    run_parser.add_argument(
        "--workload",
        choices=_SUPPORTED_WORKLOADS,
        required=True,
        help="Chat workload to benchmark",
    )
    run_parser.add_argument(
        "--backend",
        choices=_SUPPORTED_BACKENDS,
        required=True,
        help="Target inference backend (ollama or llamacpp)",
    )
    run_parser.add_argument(
        "--url",
        required=True,
        help="Upstream backend base URL",
    )
    run_parser.add_argument(
        "--runtime-env",
        type=Path,
        required=True,
        help=(
            "KEY=VALUE file with news-creator LLM settings "
            f"(must define {', '.join(_REQUIRED_RUNTIME_KEYS)})"
        ),
    )
    run_parser.add_argument(
        "--input-file",
        type=Path,
        required=True,
        help="Path to JSON input cases file",
    )
    run_parser.add_argument(
        "--fixed-date",
        type=_iso_date,
        default=None,
        help="Optional YYYY-MM-DD override for plan-query Current Date",
    )
    run_parser.add_argument(
        "--warmup",
        type=_non_negative_int,
        default=_DEFAULT_WARMUP,
        help=f"Warmup requests discarded before measuring (default: {_DEFAULT_WARMUP})",
    )
    run_parser.add_argument(
        "--gpu-sample-ms",
        type=_non_negative_int,
        default=_DEFAULT_GPU_SAMPLE_MS,
        help=(
            "GPU memory sampling interval in ms via nvidia-smi; 0 disables "
            f"(default: {_DEFAULT_GPU_SAMPLE_MS})"
        ),
    )
    run_parser.add_argument(
        "--out",
        type=Path,
        required=True,
        help="Output path for JSON benchmark results",
    )

    args = parser.parse_args(argv)
    runtime_env = _read_runtime_env(args.runtime_env)
    missing = [key for key in _REQUIRED_RUNTIME_KEYS if not runtime_env.get(key)]
    if missing:
        parser.error(f"--runtime-env is missing {', '.join(missing)}")

    return _CliRunConfig(
        workload=args.workload,
        backend=args.backend,
        url=args.url,
        runtime_env=runtime_env,
        input_file=args.input_file,
        fixed_date=args.fixed_date,
        warmup=args.warmup,
        gpu_sample_ms=args.gpu_sample_ms,
        out=args.out,
    )


async def _run_cli(cli_config: _CliRunConfig) -> int:
    _ensure_app_root_on_sys_path()
    bench_mod = importlib.import_module("scripts.benchmark_real_articles")
    gpu_monitor = bench_mod.GpuMemoryMonitor(cli_config.gpu_sample_ms)

    cases: list[PlanQueryCase] | list[RecapSummaryCase]
    if cli_config.workload == "plan-query":
        cases = load_plan_query_cases(cli_config.input_file)
    else:
        cases = load_recap_summary_cases(cli_config.input_file)

    if not cases:
        sys.stderr.write("Error: No cases loaded for benchmark\n")
        return 1

    with tempfile.TemporaryDirectory(prefix="bench_chat_workloads_") as tmp_dir:
        _configure_runtime_env(cli_config, Path(tmp_dir))
        config, driver = _load_config_and_driver(cli_config.backend)

        await gpu_monitor.capture_baseline()
        await driver.initialize()
        records: list[ChatItemRecord] = []
        measured_wall_s = 0.0
        try:
            await _run_chat_warmup(
                driver, config, cli_config.workload, cli_config.warmup
            )
            await gpu_monitor.start_measured_sampling()
            measured_start = time.perf_counter()
            try:
                records = [
                    await _measure_single_case(
                        cli_config.workload,
                        case,
                        config,
                        driver,
                        cli_config.fixed_date,
                    )
                    for case in cases
                ]
            finally:
                measured_wall_s = time.perf_counter() - measured_start
                await gpu_monitor.stop_measured_sampling()
        finally:
            await driver.cleanup()

    stats = compute_chat_stats(records)
    model_name = (
        getattr(config, "rag_query_model", config.model_name)
        if cli_config.workload == "plan-query"
        else config.model_name
    )
    payload = {
        "timestamp": datetime.now(UTC).isoformat(),
        "config": {
            "backend": cli_config.backend,
            "workload": cli_config.workload,
            "model": model_name,
            "warmup": cli_config.warmup,
            "fixed_date": cli_config.fixed_date,
            "gpu_sample_ms": cli_config.gpu_sample_ms,
        },
        "results": [asdict(record) for record in records],
        "summary": {
            "overall": asdict(stats),
            "measured_wall_s": measured_wall_s,
            "gpu_memory_baseline_mib": gpu_monitor.baseline_mib,
            "gpu_memory_peak_mib": gpu_monitor.peak_mib,
        },
    }
    cli_config.out.parent.mkdir(parents=True, exist_ok=True)
    cli_config.out.write_text(
        json.dumps(payload, indent=2, ensure_ascii=False) + "\n",
        encoding="utf-8",
    )
    sys.stdout.write(f"Results saved to: {cli_config.out}\n")
    return 0


def main(argv: list[str] | None = None) -> int:
    """CLI entry point."""
    logging.basicConfig(
        level=logging.WARNING,
        format="%(levelname)s %(name)s: %(message)s",
        stream=sys.stderr,
    )
    logger.setLevel(logging.INFO)
    cli_config = _parse_cli_args(argv)
    return asyncio.run(_run_cli(cli_config))


if __name__ == "__main__":
    raise SystemExit(main())
