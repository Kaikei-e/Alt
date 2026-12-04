#!/usr/bin/env python3
"""Compare Ollama and llama.cpp benchmark runs against ADR-001067 §3 gates.

Usage:
    cd news-creator/app

    uv run python scripts/compare_backend_runs.py \\
      --articles-ollama /path/to/articles_ollama.json \\
      --articles-llamacpp /path/to/articles_llamacpp.json \\
      --plan-query-ollama /path/to/plan_query_ollama.json \\
      --plan-query-llamacpp /path/to/plan_query_llamacpp.json \\
      --recap-summary-ollama /path/to/recap_ollama.json \\
      --recap-summary-llamacpp /path/to/recap_llamacpp.json \\
      --augur-ollama /path/to/augur_ollama.json \\
      --augur-llamacpp /path/to/augur_llamacpp.json \\
      --verdict-out /path/to/verdict.json \\
      --markdown-out /path/to/review.md
"""

from __future__ import annotations

import argparse
import json
import math
import sys
from dataclasses import asdict, dataclass
from pathlib import Path
from typing import Any

_REGRESSION_TOLERANCE = 0.05
_FLOAT_REL_TOL = 1e-9
_FLOAT_ABS_TOL = 1e-12
_PERCENT_SCALE = 100.0


@dataclass(frozen=True)
class GateVerdict:
    """Pass/fail evaluation of a single workload metric gate."""

    workload: str
    metric: str
    passed: bool
    baseline: float | int | None
    candidate: float | int | None
    delta_pct: float | None
    rule: str


@dataclass(frozen=True)
class ComparisonReport:
    """Aggregated pass/fail verdict across all evaluated gates."""

    passed: bool
    gates: list[GateVerdict]

    def to_dict(self) -> dict[str, Any]:
        """Serialize report to a JSON-compatible dictionary."""
        return {
            "passed": self.passed,
            "gates": [asdict(gate) for gate in self.gates],
        }


def _optional_int(value: object) -> int | None:
    if isinstance(value, int) and not isinstance(value, bool):
        return value
    return None


def _optional_float(value: object) -> float | None:
    if isinstance(value, (int, float)) and not isinstance(value, bool):
        return float(value)
    return None


def _relative_delta_pct(
    baseline: float | None, candidate: float | None
) -> float | None:
    if baseline is None or candidate is None or baseline == 0.0:
        return None
    return ((candidate - baseline) / baseline) * _PERCENT_SCALE


def _gate_zero_errors(
    workload: str,
    baseline: int | None,
    candidate: int | None,
) -> GateVerdict:
    passed = baseline == 0 and candidate == 0
    return GateVerdict(
        workload=workload,
        metric="errors",
        passed=passed,
        baseline=baseline,
        candidate=candidate,
        delta_pct=None,
        rule="zero errors on both backends",
    )


def _gate_lower_is_better(
    workload: str,
    metric: str,
    baseline: float | None,
    candidate: float | None,
) -> GateVerdict:
    if baseline is None or candidate is None:
        passed = False
    else:
        limit = baseline * (1.0 + _REGRESSION_TOLERANCE)
        passed = candidate <= limit or math.isclose(
            candidate, limit, rel_tol=_FLOAT_REL_TOL, abs_tol=_FLOAT_ABS_TOL
        )
    return GateVerdict(
        workload=workload,
        metric=metric,
        passed=passed,
        baseline=baseline,
        candidate=candidate,
        delta_pct=_relative_delta_pct(baseline, candidate),
        rule="candidate <= baseline * 1.05",
    )


def _gate_higher_is_better(
    workload: str,
    metric: str,
    baseline: float | None,
    candidate: float | None,
) -> GateVerdict:
    if baseline is None or candidate is None:
        passed = False
    else:
        limit = baseline * (1.0 - _REGRESSION_TOLERANCE)
        passed = candidate >= limit or math.isclose(
            candidate, limit, rel_tol=_FLOAT_REL_TOL, abs_tol=_FLOAT_ABS_TOL
        )
    return GateVerdict(
        workload=workload,
        metric=metric,
        passed=passed,
        baseline=baseline,
        candidate=candidate,
        delta_pct=_relative_delta_pct(baseline, candidate),
        rule="candidate >= baseline * 0.95",
    )


def _gate_equal_rate(
    workload: str,
    metric: str,
    baseline: float | None,
    candidate: float | None,
) -> GateVerdict:
    passed = (
        baseline is not None
        and candidate is not None
        and math.isclose(
            baseline, candidate, rel_tol=_FLOAT_REL_TOL, abs_tol=_FLOAT_ABS_TOL
        )
    )
    return GateVerdict(
        workload=workload,
        metric=metric,
        passed=passed,
        baseline=baseline,
        candidate=candidate,
        delta_pct=_relative_delta_pct(baseline, candidate),
        rule="candidate == baseline",
    )


def _gate_candidate_gte(
    workload: str,
    metric: str,
    baseline: float | None,
    candidate: float | None,
) -> GateVerdict:
    passed = (
        baseline is not None
        and candidate is not None
        and (
            candidate >= baseline
            or math.isclose(
                candidate, baseline, rel_tol=_FLOAT_REL_TOL, abs_tol=_FLOAT_ABS_TOL
            )
        )
    )
    return GateVerdict(
        workload=workload,
        metric=metric,
        passed=passed,
        baseline=baseline,
        candidate=candidate,
        delta_pct=_relative_delta_pct(baseline, candidate),
        rule="candidate >= baseline",
    )


def _overall_summary(run: dict[str, Any]) -> dict[str, Any]:
    summary = run.get("summary")
    if isinstance(summary, dict):
        overall = summary.get("overall")
        if isinstance(overall, dict):
            return overall
    return {}


def _evaluate_articles(
    baseline: dict[str, Any], candidate: dict[str, Any]
) -> list[GateVerdict]:
    base_overall = _overall_summary(baseline)
    cand_overall = _overall_summary(candidate)
    return [
        _gate_zero_errors(
            "articles",
            _optional_int(base_overall.get("errors")),
            _optional_int(cand_overall.get("errors")),
        ),
        _gate_lower_is_better(
            "articles",
            "ttft_median_s",
            _optional_float(base_overall.get("ttft_median_s")),
            _optional_float(cand_overall.get("ttft_median_s")),
        ),
        _gate_lower_is_better(
            "articles",
            "wall_median_s",
            _optional_float(base_overall.get("wall_median_s")),
            _optional_float(cand_overall.get("wall_median_s")),
        ),
        _gate_higher_is_better(
            "articles",
            "decode_tok_s_median",
            _optional_float(base_overall.get("decode_tok_s_median")),
            _optional_float(cand_overall.get("decode_tok_s_median")),
        ),
    ]


def _evaluate_chat_workload(
    workload: str, baseline: dict[str, Any], candidate: dict[str, Any]
) -> list[GateVerdict]:
    base_overall = _overall_summary(baseline)
    cand_overall = _overall_summary(candidate)
    return [
        _gate_zero_errors(
            workload,
            _optional_int(base_overall.get("errors")),
            _optional_int(cand_overall.get("errors")),
        ),
        _gate_lower_is_better(
            workload,
            "wall_median_s",
            _optional_float(base_overall.get("wall_median_s")),
            _optional_float(cand_overall.get("wall_median_s")),
        ),
        _gate_higher_is_better(
            workload,
            "decode_tok_s_median",
            _optional_float(base_overall.get("decode_tok_s_median")),
            _optional_float(cand_overall.get("decode_tok_s_median")),
        ),
        _gate_equal_rate(
            workload,
            "schema_pass_rate",
            _optional_float(base_overall.get("schema_pass_rate")),
            _optional_float(cand_overall.get("schema_pass_rate")),
        ),
    ]


def _augur_pass_rate(report: dict[str, Any]) -> float | None:
    case_count = _optional_int(report.get("case_count"))
    pass_count = _optional_int(report.get("pass_count"))
    if case_count is None or case_count <= 0 or pass_count is None:
        return None
    return pass_count / case_count


def _evaluate_augur(
    baseline: dict[str, Any], candidate: dict[str, Any]
) -> list[GateVerdict]:
    return [
        _gate_candidate_gte(
            "augur",
            "augur_pass_rate",
            _augur_pass_rate(baseline),
            _augur_pass_rate(candidate),
        )
    ]


def evaluate_runs(
    *,
    articles: tuple[dict[str, Any], dict[str, Any]] | None = None,
    plan_query: tuple[dict[str, Any], dict[str, Any]] | None = None,
    recap_summary: tuple[dict[str, Any], dict[str, Any]] | None = None,
    augur: tuple[dict[str, Any], dict[str, Any]] | None = None,
) -> ComparisonReport:
    """Evaluate Ollama (baseline) vs llama.cpp (candidate) runs against ADR-001067 §3."""
    gates: list[GateVerdict] = []
    if articles is not None:
        gates.extend(_evaluate_articles(articles[0], articles[1]))
    if plan_query is not None:
        gates.extend(
            _evaluate_chat_workload("plan-query", plan_query[0], plan_query[1])
        )
    if recap_summary is not None:
        gates.extend(
            _evaluate_chat_workload("recap-summary", recap_summary[0], recap_summary[1])
        )
    if augur is not None:
        gates.extend(_evaluate_augur(augur[0], augur[1]))

    if not gates:
        msg = "At least one workload pair must be provided"
        raise ValueError(msg)

    return ComparisonReport(
        passed=all(gate.passed for gate in gates),
        gates=gates,
    )


def _fmt_value(value: float | int | None) -> str:
    if value is None:
        return "n/a"
    if isinstance(value, int) and not isinstance(value, bool):
        return str(value)
    return f"{value:.4f}"


def _fmt_delta(delta_pct: float | None) -> str:
    if delta_pct is None:
        return "n/a"
    return f"{delta_pct:+.2f}%"


def _ordered_by_key(
    base_items: list[dict[str, Any]],
    cand_items: list[dict[str, Any]],
    key: str,
) -> list[tuple[str, dict[str, Any] | None, dict[str, Any] | None]]:
    base_map: dict[str, dict[str, Any]] = {}
    cand_map: dict[str, dict[str, Any]] = {}
    order: list[str] = []

    for item in base_items:
        item_id = str(item.get(key, ""))
        if item_id not in base_map:
            order.append(item_id)
        base_map[item_id] = item
    for item in cand_items:
        item_id = str(item.get(key, ""))
        if item_id not in base_map and item_id not in cand_map:
            order.append(item_id)
        cand_map[item_id] = item

    return [
        (item_id, base_map.get(item_id), cand_map.get(item_id)) for item_id in order
    ]


def _render_articles_section(
    articles: tuple[dict[str, Any], dict[str, Any]],
) -> list[str]:
    base_results = articles[0].get("results") or []
    cand_results = articles[1].get("results") or []
    lines = [
        "## Articles Comparison",
        "",
        "| Article ID | Bucket | Ollama TTFT (s) | llama.cpp TTFT (s) | Ollama Wall (s) | llama.cpp Wall (s) |",
        "| --- | --- | ---: | ---: | ---: | ---: |",
    ]
    for item_id, base_row, cand_row in _ordered_by_key(
        base_results, cand_results, "article_id"
    ):
        bucket = (base_row or cand_row or {}).get("bucket", "")
        b_ttft = _fmt_value(
            _optional_float(base_row.get("ttft_s")) if base_row else None
        )
        c_ttft = _fmt_value(
            _optional_float(cand_row.get("ttft_s")) if cand_row else None
        )
        b_wall = _fmt_value(
            _optional_float(base_row.get("wall_s")) if base_row else None
        )
        c_wall = _fmt_value(
            _optional_float(cand_row.get("wall_s")) if cand_row else None
        )
        lines.append(
            f"| {item_id} | {bucket} | {b_ttft} | {c_ttft} | {b_wall} | {c_wall} |"
        )
    lines.append("")
    return lines


def _render_chat_section(
    title: str,
    pair: tuple[dict[str, Any], dict[str, Any]],
) -> list[str]:
    base_results = pair[0].get("results") or []
    cand_results = pair[1].get("results") or []
    lines = [f"## {title}", ""]

    for item_id, base_row, cand_row in _ordered_by_key(
        base_results, cand_results, "id"
    ):
        lines.append(f"### {item_id}")
        lines.append("")
        for label, row in (("Ollama", base_row), ("llama.cpp", cand_row)):
            if row is None:
                lines.append(f"**{label}**: _(missing)_")
                lines.append("")
                continue
            wall_s = _fmt_value(_optional_float(row.get("wall_s")))
            schema_valid = row.get("schema_valid")
            thinking_chars = row.get("thinking_chars", 0)
            error = row.get("error")
            meta = (
                f"wall={wall_s}s, schema_valid={schema_valid}, "
                f"thinking_chars={thinking_chars}"
            )
            if error:
                meta += f", error={error}"
            lines.append(f"**{label}** ({meta})")
            lines.append("")
            raw_content = str(row.get("raw_content", ""))
            lines.append("```text")
            lines.append(raw_content)
            lines.append("```")
            lines.append("")

    return lines


def _render_augur_section(
    augur: tuple[dict[str, Any], dict[str, Any]],
) -> list[str]:
    base_report, cand_report = augur
    lines = [
        "## Augur Evaluation Comparison",
        "",
        (
            f"- Ollama: {base_report.get('pass_count', 0)}/{base_report.get('case_count', 0)} passed"
        ),
        (
            f"- llama.cpp: {cand_report.get('pass_count', 0)}/{cand_report.get('case_count', 0)} passed"
        ),
        "",
        "| Case ID | Category | Ollama | llama.cpp |",
        "| --- | --- | --- | --- |",
    ]
    base_verdicts = base_report.get("verdicts") or []
    cand_verdicts = cand_report.get("verdicts") or []
    for case_id, base_v, cand_v in _ordered_by_key(
        base_verdicts, cand_verdicts, "case_id"
    ):
        category = (base_v or cand_v or {}).get("category", "")
        b_cell = _format_augur_cell(base_v)
        c_cell = _format_augur_cell(cand_v)
        lines.append(f"| {case_id} | {category} | {b_cell} | {c_cell} |")
    lines.append("")
    return lines


def _format_augur_cell(verdict: dict[str, Any] | None) -> str:
    if verdict is None:
        return "missing"
    if verdict.get("passed"):
        return "PASS"
    failures = verdict.get("failures") or []
    detail = "; ".join(str(item) for item in failures)
    return f"FAIL ({detail})" if detail else "FAIL"


def render_markdown_review(
    report: ComparisonReport,
    *,
    articles: tuple[dict[str, Any], dict[str, Any]] | None = None,
    plan_query: tuple[dict[str, Any], dict[str, Any]] | None = None,
    recap_summary: tuple[dict[str, Any], dict[str, Any]] | None = None,
    augur: tuple[dict[str, Any], dict[str, Any]] | None = None,
) -> str:
    """Render a human-readable Markdown side-by-side comparison review."""
    verdict_label = "PASS" if report.passed else "FAIL"
    lines = [
        f"# Backend Comparison Review: {verdict_label}",
        "",
        "## Gate Summary",
        "",
        "| Workload | Metric | Ollama | llama.cpp | Delta | Rule | Result |",
        "| --- | --- | ---: | ---: | ---: | --- | --- |",
    ]
    for gate in report.gates:
        status = "PASS" if gate.passed else "FAIL"
        lines.append(
            f"| {gate.workload} | {gate.metric} | {_fmt_value(gate.baseline)} "
            f"| {_fmt_value(gate.candidate)} | {_fmt_delta(gate.delta_pct)} "
            f"| {gate.rule} | {status} |"
        )
    lines.append("")

    if articles is not None:
        lines.extend(_render_articles_section(articles))
    if plan_query is not None:
        lines.extend(_render_chat_section("Plan Query Side-by-Side", plan_query))
    if recap_summary is not None:
        lines.extend(_render_chat_section("Recap Summary Side-by-Side", recap_summary))
    if augur is not None:
        lines.extend(_render_augur_section(augur))

    return "\n".join(lines).rstrip() + "\n"


def _load_json_pair(
    parser: argparse.ArgumentParser,
    name: str,
    ollama_path: Path | None,
    llamacpp_path: Path | None,
) -> tuple[dict[str, Any], dict[str, Any]] | None:
    if ollama_path is None and llamacpp_path is None:
        return None
    if ollama_path is None or llamacpp_path is None:
        parser.error(
            f"Both --{name}-ollama and --{name}-llamacpp must be specified together"
        )
    base = json.loads(ollama_path.read_text(encoding="utf-8"))
    cand = json.loads(llamacpp_path.read_text(encoding="utf-8"))
    return base, cand


def _build_parser() -> argparse.ArgumentParser:
    parser = argparse.ArgumentParser(
        description="Compare Ollama and llama.cpp benchmark runs against ADR-001067 §3 gates."
    )
    for name in ("articles", "plan-query", "recap-summary", "augur"):
        parser.add_argument(
            f"--{name}-ollama",
            type=Path,
            default=None,
            help=f"Ollama baseline JSON for {name}",
        )
        parser.add_argument(
            f"--{name}-llamacpp",
            type=Path,
            default=None,
            help=f"llama.cpp candidate JSON for {name}",
        )
    parser.add_argument(
        "--verdict-out",
        type=Path,
        default=None,
        help="Output path for machine-readable JSON verdict",
    )
    parser.add_argument(
        "--markdown-out",
        type=Path,
        default=None,
        help="Output path for side-by-side Markdown review",
    )
    return parser


def main(argv: list[str] | None = None) -> int:
    """CLI entry point returning 0 on PASS and 1 on FAIL."""
    parser = _build_parser()
    args = parser.parse_args(argv)

    articles = _load_json_pair(
        parser, "articles", args.articles_ollama, args.articles_llamacpp
    )
    plan_query = _load_json_pair(
        parser, "plan-query", args.plan_query_ollama, args.plan_query_llamacpp
    )
    recap_summary = _load_json_pair(
        parser,
        "recap-summary",
        args.recap_summary_ollama,
        args.recap_summary_llamacpp,
    )
    augur = _load_json_pair(parser, "augur", args.augur_ollama, args.augur_llamacpp)

    if not any((articles, plan_query, recap_summary, augur)):
        parser.error("At least one workload pair must be provided")

    report = evaluate_runs(
        articles=articles,
        plan_query=plan_query,
        recap_summary=recap_summary,
        augur=augur,
    )

    if args.verdict_out is not None:
        args.verdict_out.parent.mkdir(parents=True, exist_ok=True)
        args.verdict_out.write_text(
            json.dumps(report.to_dict(), indent=2, ensure_ascii=False) + "\n",
            encoding="utf-8",
        )

    if args.markdown_out is not None:
        markdown = render_markdown_review(
            report,
            articles=articles,
            plan_query=plan_query,
            recap_summary=recap_summary,
            augur=augur,
        )
        args.markdown_out.parent.mkdir(parents=True, exist_ok=True)
        args.markdown_out.write_text(markdown, encoding="utf-8")

    verdict_str = "PASS" if report.passed else "FAIL"
    sys.stdout.write(f"Comparison verdict: {verdict_str} ({len(report.gates)} gates)\n")
    return 0 if report.passed else 1


if __name__ == "__main__":
    raise SystemExit(main())
