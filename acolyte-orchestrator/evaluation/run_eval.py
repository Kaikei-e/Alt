"""CLI entry point for offline evaluation runs.

Invocation::

    uv run python -m evaluation.run_eval \\
        --dataset evaluation/datasets/baseline.jsonl \\
        --generator fixture \\
        --fixtures evaluation/fixtures/2026-04-19 \\
        --output evaluation/results/ci.json

The runner expects a generation function that takes an EvalCase and returns
``(body, source_map, articles_by_id, evidence_by_short_id)``.

Supported modes:

- ``--generator fixture``: deterministic, loads JSON files from
  ``--fixtures``. Used by CI.
- ``--generator db-replay``: reconstructs past report output directly from
  the acolyte / alt databases. Used to measure the current baseline
  without regenerating reports. Requires ``ACOLYTE_DB_DSN`` and
  ``ARTICLES_DB_DSN`` env vars.
- ``--generator scaffold`` (default): raises a RuntimeError. Kept as the
  explicit "you have not wired a generator yet" signal.
"""

from __future__ import annotations

import argparse
import contextlib
import hashlib
import json
import math
import os
import statistics
import sys
from collections.abc import Callable
from datetime import UTC, datetime
from pathlib import Path
from typing import Any

from acolyte.domain.report_quality import SectionText
from evaluation.dataset import EvalCase, load_cases
from evaluation.metrics import (
    HIGHER_IS_BETTER_METRICS,
    NEUTRAL_METRICS,
    citation_precision,
    faithfulness,
    lang_mix_ratio,
    report_quality_metrics,
)

GenerateFn = Callable[[EvalCase], tuple[str, dict[str, dict], dict[str, dict], dict[str, str]]]
JudgeFn = Callable[[str], float | None]


def run(
    cases: list[EvalCase],
    generate: GenerateFn,
    judge: JudgeFn | None = None,
    section_key: str = "analysis",
) -> list[dict[str, Any]]:
    """Apply ``generate`` and score each case. Returns one result dict per case."""
    results: list[dict[str, Any]] = []
    for case in cases:
        body, source_map, articles_by_id, evidence = generate(case)
        precision = citation_precision(body, source_map, set(case.gold_source_ids))
        mix = lang_mix_ratio(body, source_map, articles_by_id)
        faith = faithfulness(body, evidence, judge) if judge is not None else None
        results.append(
            {
                "topic": case.topic,
                "query_lang": case.query_lang,
                "expected_lang_mix": case.expected_lang_mix,
                "citation_precision": precision,
                "lang_mix_ratio": mix,
                "faithfulness": faith,
                "quality": report_quality_metrics([SectionText(key=section_key, body=body)], case.topic).as_dict(),
            }
        )
    return results


def aggregate_quality(items: list[dict[str, Any]]) -> dict[str, dict[str, float | int]]:
    """Per-metric n / median / mean / worst over reports, skipping undefined (None) values.

    ``worst`` is the minimum for metrics where higher is better and the maximum otherwise; neutral
    metrics (sizes, style share) report ``min`` / ``max`` instead. Booleans aggregate as the share of true values.
    """
    summary: dict[str, dict[str, float | int]] = {}
    for name in sorted({key for item in items for key in item}):
        values = [float(item[name]) for item in items if item.get(name) is not None]
        if not values:
            continue
        entry: dict[str, float | int] = {
            "n": len(values),
            "median": statistics.median(values),
            "mean": sum(values) / len(values),
        }
        if name in NEUTRAL_METRICS:
            entry["min"] = min(values)
            entry["max"] = max(values)
        else:
            entry["worst"] = min(values) if name in HIGHER_IS_BETTER_METRICS else max(values)
        summary[name] = entry
    return summary


def _aggregate(results: list[dict[str, Any]]) -> dict[str, Any]:
    """Collapse per-case results into simple aggregates for gating."""
    precisions = [r["citation_precision"] for r in results if r["citation_precision"] is not None]
    faiths = [r["faithfulness"] for r in results if r["faithfulness"] is not None and not math.isnan(r["faithfulness"])]
    en_share = [r["lang_mix_ratio"].get("en", 0.0) for r in results if r["lang_mix_ratio"]]
    summary: dict[str, Any] = {
        "cases": len(results),
        "citation_precision_mean": sum(precisions) / len(precisions) if precisions else None,
        "faithfulness_mean": sum(faiths) / len(faiths) if faiths else None,
        "lang_en_share_mean": sum(en_share) / len(en_share) if en_share else None,
    }
    quality = [r["quality"] for r in results if "quality" in r]
    if quality:
        summary["quality"] = aggregate_quality(quality)
    return summary


def _dataset_digest(path: Path) -> str:
    """SHA-256 of the dataset file, used as tamper-evidence in the results."""
    return hashlib.sha256(path.read_bytes()).hexdigest()


def _build_generator(args: argparse.Namespace, stack: contextlib.ExitStack) -> GenerateFn:
    if args.generator == "fixture":
        if not args.fixtures:
            raise SystemExit("--generator fixture requires --fixtures <dir>")  # noqa: TRY003 — CLI usage error
        from evaluation.generators.recorded_fixture import RecordedFixtureGenerator  # noqa: PLC0415 — mode-gated import

        return RecordedFixtureGenerator(Path(args.fixtures))

    if args.generator == "db-replay":
        import psycopg  # noqa: PLC0415 — avoid a psycopg dep unless this mode is selected

        acolyte_dsn = os.environ.get("ACOLYTE_DB_DSN", "")
        alt_dsn = os.environ.get("ARTICLES_DB_DSN", "")
        if not acolyte_dsn or not alt_dsn:
            raise SystemExit(  # noqa: TRY003 — CLI usage error
                "db-replay requires ACOLYTE_DB_DSN and ARTICLES_DB_DSN env vars",
            )
        from evaluation.generators.db_replay import DBReplayGenerator  # noqa: PLC0415 — mode-gated import

        acolyte_conn = stack.enter_context(psycopg.connect(acolyte_dsn))
        alt_conn = stack.enter_context(psycopg.connect(alt_dsn))
        return DBReplayGenerator(acolyte_conn, alt_conn, section_key=args.section_key)

    def _scaffold(_case: EvalCase) -> tuple[str, dict, dict, dict]:
        raise RuntimeError(  # noqa: TRY003 — explicit "generator not wired" signal, see module docstring
            "run_eval CLI: no generator wired. Pass --generator fixture|db-replay or plug in a live generator.",
        )

    return _scaffold


def _build_judge(args: argparse.Namespace) -> JudgeFn | None:
    """Wire the faithfulness judge selected via --judge. None disables scoring."""
    if args.judge == "none":
        return None

    from evaluation.judge import StrictFaithfulnessJudge  # noqa: PLC0415 — skipped entirely when --judge none

    if args.judge == "mock":
        return StrictFaithfulnessJudge()

    if args.judge == "gemma4":
        import httpx  # noqa: PLC0415 — avoid an httpx/vllm dep unless this judge is selected

        from acolyte.config.settings import Settings  # noqa: PLC0415
        from acolyte.gateway.ollama_gw import OllamaGateway  # noqa: PLC0415
        from acolyte.gateway.vllm_gw import VllmGateway  # noqa: PLC0415
        from evaluation.judges.gemma4 import Gemma4FaithfulnessJudge  # noqa: PLC0415

        settings = Settings()
        # Short-lived CLI process: the client is released on exit rather than
        # via an explicit aclose(), since Gemma4FaithfulnessJudge owns a sync
        # event loop separate from this function's scope.
        http_client = httpx.AsyncClient(timeout=httpx.Timeout(connect=10, read=60, write=10, pool=10))
        llm = (
            VllmGateway(http_client, settings)
            if settings.llm_provider == "vllm"
            else OllamaGateway(http_client, settings)
        )
        return StrictFaithfulnessJudge(inner=Gemma4FaithfulnessJudge(llm))

    raise SystemExit(f"unknown --judge {args.judge!r}")  # noqa: TRY003 — CLI usage error


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(description="Run Acolyte evaluation harness")
    parser.add_argument("--dataset", required=True, help="Path to JSONL dataset")
    parser.add_argument(
        "--generator",
        choices=["fixture", "db-replay", "scaffold"],
        default="scaffold",
        help="How to obtain report outputs per case",
    )
    parser.add_argument("--fixtures", default="", help="Fixture directory for --generator fixture")
    parser.add_argument(
        "--section-key",
        default="analysis",
        help="report_section_versions.section_key for --generator db-replay",
    )
    parser.add_argument(
        "--output",
        default="-",
        help="Write JSON output to this path (default: stdout)",
    )
    parser.add_argument(
        "--judge",
        choices=["none", "mock", "gemma4"],
        default="none",
        help="Faithfulness judge to score generated bodies with (default: none/disabled)",
    )
    args = parser.parse_args(argv)

    dataset_path = Path(args.dataset)
    cases = load_cases(dataset_path)

    with contextlib.ExitStack() as stack:
        generator = _build_generator(args, stack)
        judge = _build_judge(args)

        results = run(cases, generator, judge, args.section_key)

    payload = {
        "metadata": {
            "dataset": str(dataset_path),
            "dataset_sha256": _dataset_digest(dataset_path),
            "generator": args.generator,
            "section_key": args.section_key,
            "judge": args.judge,
            "generated_at": datetime.now(UTC).isoformat(),
        },
        "results": results,
        "summary": _aggregate(results),
    }
    text = json.dumps(payload, ensure_ascii=False, indent=2)
    if args.output == "-":
        sys.stdout.write(text + "\n")
    else:
        Path(args.output).write_text(text + "\n", encoding="utf-8")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
