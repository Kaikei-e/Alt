"""Offline unit tests for scripts/compare_backend_runs.py (ADR-001067 §3 gates)."""

from __future__ import annotations

import json
from dataclasses import dataclass
from pathlib import Path
from typing import Any

import pytest

from scripts.compare_backend_runs import (
    ComparisonReport,
    GateVerdict,
    evaluate_runs,
    main,
    render_markdown_review,
)


def _articles_run(
    *,
    backend: str,
    ttft_median_s: float = 0.50,
    wall_median_s: float = 4.00,
    decode_tok_s_median: float = 80.0,
    errors: int = 0,
) -> dict[str, Any]:
    return {
        "timestamp": "2026-04-15T00:00:00+00:00",
        "config": {"backend": backend, "model": "gemma4-e4b-12k"},
        "results": [
            {
                "article_id": "art-1",
                "bucket": "medium",
                "chars": 4500,
                "ttft_s": ttft_median_s,
                "wall_s": wall_median_s,
                "decode_tok_per_sec": decode_tok_s_median,
                "output_chars": 320,
                "error": None if errors == 0 else "RuntimeError: failed",
            }
        ],
        "summary": {
            "overall": {
                "count": 1,
                "errors": errors,
                "ttft_median_s": ttft_median_s,
                "ttft_p95_s": ttft_median_s,
                "wall_median_s": wall_median_s,
                "wall_p95_s": wall_median_s,
                "prefill_tok_s_median": 600.0,
                "prefill_tok_s_p95": 600.0,
                "decode_tok_s_median": decode_tok_s_median,
                "decode_tok_s_p95": decode_tok_s_median,
            },
            "measured_wall_s": wall_median_s,
        },
    }


@dataclass(frozen=True)
class _ChatRunParams:
    wall_median_s: float = 2.00
    decode_tok_s_median: float = 100.0
    schema_pass_rate: float = 1.0
    errors: int = 0
    raw_content: str = '{"ok": true}'


def _chat_run(
    backend: str,
    workload: str,
    params: _ChatRunParams | None = None,
) -> dict[str, Any]:
    p = params or _ChatRunParams()
    return {
        "timestamp": "2026-04-15T00:00:00+00:00",
        "config": {
            "backend": backend,
            "workload": workload,
            "model": "gemma4-e4b-12k",
        },
        "results": [
            {
                "id": f"{workload}-case-1",
                "wall_s": p.wall_median_s,
                "prompt_eval_count": 300,
                "prefill_tok_per_sec": 750.0,
                "eval_count": 100,
                "decode_tok_per_sec": p.decode_tok_s_median,
                "thinking_chars": 42,
                "raw_content": p.raw_content,
                "parsed_json": {"ok": True},
                "schema_valid": p.schema_pass_rate > 0.0,
                "error": None if p.errors == 0 else "RuntimeError: chat error",
            }
        ],
        "summary": {
            "overall": {
                "count": 1,
                "errors": p.errors,
                "schema_pass_rate": p.schema_pass_rate,
                "wall_median_s": p.wall_median_s,
                "wall_p95_s": p.wall_median_s,
                "prefill_tok_s_median": 750.0,
                "prefill_tok_s_p95": 750.0,
                "decode_tok_s_median": p.decode_tok_s_median,
                "decode_tok_s_p95": p.decode_tok_s_median,
            },
            "measured_wall_s": p.wall_median_s,
        },
    }


def _augur_report(
    *,
    profile: str,
    case_count: int = 20,
    pass_count: int = 18,
) -> dict[str, Any]:
    fail_count = case_count - pass_count
    verdicts = [
        {
            "case_id": f"augur-{idx + 1}",
            "category": "recall-miss",
            "passed": idx < pass_count,
            "failures": [] if idx < pass_count else ["missing citation"],
        }
        for idx in range(case_count)
    ]
    return {
        "timestamp": "2026-04-15T00:00:00Z",
        "profile": {"name": profile},
        "case_count": case_count,
        "pass_count": pass_count,
        "fail_count": fail_count,
        "verdicts": verdicts,
        "metrics": {"mean_faithfulness": 0.9},
        "stages": {"generation": {"case_count": case_count, "fallback_rate": 0.0}},
    }


def _find_gate(report: ComparisonReport, workload: str, metric: str) -> GateVerdict:
    matches = [g for g in report.gates if g.workload == workload and g.metric == metric]
    assert len(matches) == 1, (
        f"expected 1 gate for ({workload!r}, {metric!r}), got {matches}"
    )
    return matches[0]


def test_all_gates_pass_when_candidate_matches_or_improves_baseline() -> None:
    report = evaluate_runs(
        articles=(
            _articles_run(
                backend="ollama",
                ttft_median_s=0.50,
                wall_median_s=4.00,
                decode_tok_s_median=80.0,
            ),
            _articles_run(
                backend="llamacpp",
                ttft_median_s=0.42,
                wall_median_s=3.50,
                decode_tok_s_median=92.0,
            ),
        ),
        plan_query=(
            _chat_run(
                "ollama",
                "plan-query",
                _ChatRunParams(
                    wall_median_s=2.00,
                    decode_tok_s_median=100.0,
                    schema_pass_rate=1.0,
                ),
            ),
            _chat_run(
                "llamacpp",
                "plan-query",
                _ChatRunParams(
                    wall_median_s=1.80,
                    decode_tok_s_median=115.0,
                    schema_pass_rate=1.0,
                ),
            ),
        ),
        recap_summary=(
            _chat_run(
                "ollama",
                "recap-summary",
                _ChatRunParams(
                    wall_median_s=6.00,
                    decode_tok_s_median=90.0,
                    schema_pass_rate=0.9,
                ),
            ),
            _chat_run(
                "llamacpp",
                "recap-summary",
                _ChatRunParams(
                    wall_median_s=5.70,
                    decode_tok_s_median=95.0,
                    schema_pass_rate=0.9,
                ),
            ),
        ),
        augur=(
            _augur_report(profile="ollama", case_count=20, pass_count=17),
            _augur_report(profile="llamacpp", case_count=20, pass_count=18),
        ),
    )

    assert report.passed is True
    assert all(gate.passed for gate in report.gates)
    assert _find_gate(report, "articles", "ttft_median_s").passed is True
    # Non-streaming chat workloads omit TTFT, so no TTFT gate is emitted for them.
    chat_ttft_gates = [
        g
        for g in report.gates
        if g.workload in {"plan-query", "recap-summary"} and g.metric == "ttft_median_s"
    ]
    assert chat_ttft_gates == []


@pytest.mark.parametrize(
    ("candidate_ttft", "expected_pass"),
    [
        (0.80, True),  # improvement (-20%)
        (1.00, True),  # equal
        (1.05, True),  # exactly +5% boundary passes
        (1.051, False),  # just over +5% fails
    ],
)
def test_ttft_gate_boundary(candidate_ttft: float, expected_pass: bool) -> None:
    report = evaluate_runs(
        articles=(
            _articles_run(backend="ollama", ttft_median_s=1.00),
            _articles_run(backend="llamacpp", ttft_median_s=candidate_ttft),
        ),
    )
    gate = _find_gate(report, "articles", "ttft_median_s")
    assert gate.passed is expected_pass
    assert report.passed is expected_pass


@pytest.mark.parametrize(
    ("candidate_wall", "expected_pass"),
    [
        (1.70, True),  # improvement (-15%)
        (2.00, True),  # equal
        (2.10, True),  # exactly +5% boundary passes
        (2.101, False),  # just over +5% fails
    ],
)
def test_wall_time_gate_boundary(candidate_wall: float, expected_pass: bool) -> None:
    report = evaluate_runs(
        plan_query=(
            _chat_run("ollama", "plan-query", _ChatRunParams(wall_median_s=2.00)),
            _chat_run(
                "llamacpp", "plan-query", _ChatRunParams(wall_median_s=candidate_wall)
            ),
        ),
    )
    gate = _find_gate(report, "plan-query", "wall_median_s")
    assert gate.passed is expected_pass
    assert report.passed is expected_pass


@pytest.mark.parametrize(
    ("candidate_decode", "expected_pass"),
    [
        (120.0, True),  # improvement (+20%)
        (100.0, True),  # equal
        (95.0, True),  # exactly -5% boundary passes
        (94.9, False),  # just worse than -5% fails
    ],
)
def test_decode_tok_s_gate_boundary(
    candidate_decode: float, expected_pass: bool
) -> None:
    report = evaluate_runs(
        recap_summary=(
            _chat_run(
                "ollama",
                "recap-summary",
                _ChatRunParams(decode_tok_s_median=100.0),
            ),
            _chat_run(
                "llamacpp",
                "recap-summary",
                _ChatRunParams(decode_tok_s_median=candidate_decode),
            ),
        ),
    )
    gate = _find_gate(report, "recap-summary", "decode_tok_s_median")
    assert gate.passed is expected_pass
    assert report.passed is expected_pass


@pytest.mark.parametrize(
    ("ollama_errors", "llamacpp_errors", "expected_pass"),
    [
        (0, 0, True),
        (0, 1, False),
        (1, 0, False),
    ],
)
def test_zero_errors_gate_fails_on_any_error(
    ollama_errors: int,
    llamacpp_errors: int,
    expected_pass: bool,
) -> None:
    report = evaluate_runs(
        plan_query=(
            _chat_run("ollama", "plan-query", _ChatRunParams(errors=ollama_errors)),
            _chat_run("llamacpp", "plan-query", _ChatRunParams(errors=llamacpp_errors)),
        ),
    )
    gate = _find_gate(report, "plan-query", "errors")
    assert gate.passed is expected_pass
    assert report.passed is expected_pass


@pytest.mark.parametrize(
    ("ollama_rate", "llamacpp_rate", "expected_pass"),
    [
        (1.0, 1.0, True),
        (0.8, 0.8, True),
        (1.0, 0.9, False),
        (0.9, 1.0, False),
    ],
)
def test_schema_pass_rate_gate_requires_equality(
    ollama_rate: float,
    llamacpp_rate: float,
    expected_pass: bool,
) -> None:
    report = evaluate_runs(
        recap_summary=(
            _chat_run(
                "ollama",
                "recap-summary",
                _ChatRunParams(schema_pass_rate=ollama_rate),
            ),
            _chat_run(
                "llamacpp",
                "recap-summary",
                _ChatRunParams(schema_pass_rate=llamacpp_rate),
            ),
        ),
    )
    gate = _find_gate(report, "recap-summary", "schema_pass_rate")
    assert gate.passed is expected_pass
    assert report.passed is expected_pass


@pytest.mark.parametrize(
    ("ollama_pass", "llamacpp_pass", "expected_pass"),
    [
        (18, 18, True),  # equal passes
        (18, 19, True),  # higher passes
        (18, 17, False),  # lower fails
    ],
)
def test_augur_pass_rate_gate_requires_candidate_gte_baseline(
    ollama_pass: int,
    llamacpp_pass: int,
    expected_pass: bool,
) -> None:
    report = evaluate_runs(
        augur=(
            _augur_report(profile="ollama", case_count=20, pass_count=ollama_pass),
            _augur_report(profile="llamacpp", case_count=20, pass_count=llamacpp_pass),
        ),
    )
    gate = _find_gate(report, "augur", "augur_pass_rate")
    assert gate.passed is expected_pass
    assert report.passed is expected_pass


def test_machine_readable_verdict_and_markdown_side_by_side_review() -> None:
    pq_ollama = _chat_run(
        "ollama",
        "plan-query",
        _ChatRunParams(raw_content='{"resolved_query": "ollama-output-pq"}'),
    )
    pq_llama = _chat_run(
        "llamacpp",
        "plan-query",
        _ChatRunParams(raw_content='{"resolved_query": "llamacpp-output-pq"}'),
    )
    recap_ollama = _chat_run(
        "ollama",
        "recap-summary",
        _ChatRunParams(raw_content='{"title": "Ollama要約タイトル"}'),
    )
    recap_llama = _chat_run(
        "llamacpp",
        "recap-summary",
        _ChatRunParams(raw_content='{"title": "LlamaCpp要約タイトル"}'),
    )
    augur_ollama = _augur_report(profile="ollama", case_count=2, pass_count=2)
    augur_llama = _augur_report(profile="llamacpp", case_count=2, pass_count=2)

    report = evaluate_runs(
        plan_query=(pq_ollama, pq_llama),
        recap_summary=(recap_ollama, recap_llama),
        augur=(augur_ollama, augur_llama),
    )

    serialized = json.loads(json.dumps(report.to_dict(), ensure_ascii=False))
    assert serialized["passed"] is True
    assert isinstance(serialized["gates"], list)
    assert len(serialized["gates"]) == len(report.gates)
    assert all(
        "workload" in g and "metric" in g and "passed" in g for g in serialized["gates"]
    )

    markdown = render_markdown_review(
        report,
        plan_query=(pq_ollama, pq_llama),
        recap_summary=(recap_ollama, recap_llama),
        augur=(augur_ollama, augur_llama),
    )
    assert "plan-query-case-1" in markdown
    assert "ollama-output-pq" in markdown
    assert "llamacpp-output-pq" in markdown
    assert "recap-summary-case-1" in markdown
    assert "Ollama要約タイトル" in markdown
    assert "LlamaCpp要約タイトル" in markdown
    assert "augur-1" in markdown


def test_cli_main_writes_verdict_json_and_markdown(tmp_path: Path) -> None:
    pq_ollama_path = tmp_path / "pq_ollama.json"
    pq_llama_path = tmp_path / "pq_llama.json"
    augur_ollama_path = tmp_path / "augur_ollama.json"
    augur_llama_path = tmp_path / "augur_llama.json"
    verdict_out = tmp_path / "verdict.json"
    markdown_out = tmp_path / "review.md"

    pq_ollama_path.write_text(
        json.dumps(_chat_run("ollama", "plan-query")),
        encoding="utf-8",
    )
    pq_llama_path.write_text(
        json.dumps(_chat_run("llamacpp", "plan-query")),
        encoding="utf-8",
    )
    augur_ollama_path.write_text(
        json.dumps(_augur_report(profile="ollama", case_count=10, pass_count=9)),
        encoding="utf-8",
    )
    augur_llama_path.write_text(
        json.dumps(_augur_report(profile="llamacpp", case_count=10, pass_count=9)),
        encoding="utf-8",
    )

    exit_code = main(
        [
            "--plan-query-ollama",
            str(pq_ollama_path),
            "--plan-query-llamacpp",
            str(pq_llama_path),
            "--augur-ollama",
            str(augur_ollama_path),
            "--augur-llamacpp",
            str(augur_llama_path),
            "--verdict-out",
            str(verdict_out),
            "--markdown-out",
            str(markdown_out),
        ]
    )

    assert exit_code == 0
    verdict_data = json.loads(verdict_out.read_text(encoding="utf-8"))
    assert verdict_data["passed"] is True
    assert markdown_out.is_file()
    assert "plan-query-case-1" in markdown_out.read_text(encoding="utf-8")
