"""Offline unit tests for scripts/benchmark_chat_workloads.py (no network, no GPU)."""

from __future__ import annotations

import json
from dataclasses import dataclass
from datetime import UTC, datetime, tzinfo
from pathlib import Path
from typing import Any
from uuid import UUID

import pytest

from news_creator.config.config import NewsCreatorConfig
from news_creator.domain.models import (
    ConversationMessage,
    PlanQueryRequest,
    RecapClusterInput,
    RecapSummary,
    RecapSummaryOptions,
    RecapSummaryRequest,
    RepresentativeSentence,
)
from news_creator.usecase import plan_query_usecase as plan_query_mod
from news_creator.usecase.plan_query_usecase import PlanQueryUsecase
from news_creator.usecase.recap_summary_usecase import (
    GEMMA_RECAP_SYSTEM_PROMPT,
    RecapSummaryUsecase,
)
from scripts.benchmark_chat_workloads import (
    ChatAggregateStats,
    ChatItemRecord,
    PlanQueryCase,
    RecapSummaryCase,
    build_plan_query_payload,
    build_recap_summary_payload,
    compute_chat_stats,
    load_plan_query_cases,
    load_recap_summary_cases,
    run_chat_benchmark,
    validate_plan_query_output,
    validate_recap_summary_output,
)

FIXED_DATE = "2026-04-15"
FIXED_UTC_DT = datetime(2026, 4, 15, 12, 0, 0, tzinfo=UTC)
NS_PER_SECOND = 1_000_000_000

VALID_PLAN_QUERY_JSON = json.dumps(
    {
        "reasoning": "User asks about recent EV trends; temporal intent applies.",
        "resolved_query": "最近のEV市場の動向",
        "search_queries": ["EV市場 動向", "electric vehicle market trends"],
        "intent": "temporal",
        "retrieval_policy": "global_only",
        "answer_format": "summary",
        "should_clarify": False,
        "topic_entities": ["EV"],
    },
    ensure_ascii=False,
)

VALID_RECAP_SUMMARY_JSON = json.dumps(
    {
        "title": "AIと半導体市場の最新動向",
        "bullets": [
            "主要クラウド事業者が次世代推論アクセラレータの導入計画を公表した [1]。",
            "半導体サプライチェーンでは先端パッケージ工程の増産投資が加速している [2]。",
        ],
        "language": "ja",
        "references": [
            {
                "id": 1,
                "url": "https://example.com/articles/1",
                "domain": "example.com",
                "article_id": "11111111-1111-4111-8111-111111111111",
            },
            {
                "id": 2,
                "url": "https://example.com/articles/2",
                "domain": "example.com",
                "article_id": "22222222-2222-4222-8222-222222222222",
            },
        ],
    },
    ensure_ascii=False,
)


class _FixedDatetime(datetime):
    """Deterministic datetime replacement for verifying PlanQueryUsecase._build_prompt."""

    @classmethod
    def now(cls, tz: tzinfo | None = None) -> datetime:
        if tz is None:
            return FIXED_UTC_DT.replace(tzinfo=None)
        return FIXED_UTC_DT.astimezone(tz)


class FakeChatDriver:
    """In-memory stand-in for OllamaStreamDriver / LlamaCppStreamDriver."""

    def __init__(self, responses: list[dict[str, Any] | Exception]) -> None:
        self._responses = list(responses)
        self.initialized = False
        self.cleaned_up = False
        self.captured_payloads: list[dict[str, Any]] = []

    async def initialize(self) -> None:
        self.initialized = True

    async def cleanup(self) -> None:
        self.cleaned_up = True

    async def chat_generate(self, payload: dict[str, Any]) -> dict[str, Any]:
        self.captured_payloads.append(payload)
        outcome = self._responses.pop(0)
        if isinstance(outcome, Exception):
            raise outcome
        return outcome


@dataclass(frozen=True)
class _ChatTimings:
    prompt_eval_count: int = 400
    prompt_eval_duration: int = 500_000_000
    eval_count: int = 120
    eval_duration: int = 1_500_000_000


def _canned_chat_response(
    *,
    content: str,
    thinking: str | None = None,
    timings: _ChatTimings | None = None,
) -> dict[str, Any]:
    t = timings or _ChatTimings()
    message: dict[str, Any] = {"role": "assistant", "content": content}
    if thinking is not None:
        message["thinking"] = thinking
    return {
        "model": "gemma4-e4b-12k",
        "message": message,
        "done": True,
        "done_reason": "stop",
        "prompt_eval_count": t.prompt_eval_count,
        "prompt_eval_duration": t.prompt_eval_duration,
        "eval_count": t.eval_count,
        "eval_duration": t.eval_duration,
        "total_duration": t.prompt_eval_duration + t.eval_duration,
    }


@pytest.fixture
def real_config(dummy_redis_password_file: Path) -> NewsCreatorConfig:
    """Real NewsCreatorConfig using the conftest placeholder Redis secret."""
    assert dummy_redis_password_file.is_file()
    return NewsCreatorConfig()


def _sample_recap_request(*, window_days: int = 3) -> RecapSummaryRequest:
    return RecapSummaryRequest(
        job_id=UUID("00000000-0000-4000-8000-000000000101"),
        genre="ai_data",
        clusters=[
            RecapClusterInput(
                cluster_id=0,
                representative_sentences=[
                    RepresentativeSentence(
                        text="主要クラウド事業者が新型推論アクセラレータの展開を発表した。",
                        published_at="2026-04-14T09:00:00Z",
                        source_url="https://example.com/articles/1",
                        article_id="11111111-1111-4111-8111-111111111111",
                        is_centroid=True,
                    ),
                    RepresentativeSentence(
                        text="推論レイテンシを従来比で30%削減できるとしている。",
                        published_at="2026-04-14T11:30:00Z",
                        source_url="https://example.com/articles/2",
                        article_id="22222222-2222-4222-8222-222222222222",
                        is_centroid=False,
                    ),
                ],
                top_terms=["AI", "推論", "アクセラレータ"],
            )
        ],
        options=RecapSummaryOptions(max_bullets=5, temperature=0.0),
        window_days=window_days,
    )


def test_plan_query_prompt_and_payload_match_production(
    real_config: NewsCreatorConfig,
    monkeypatch: pytest.MonkeyPatch,
) -> None:
    case = PlanQueryCase(
        id="case-article-followup",
        query="この記事の背景をもう少し詳しく教えて",
        conversation_history=[
            {"role": "user", "content": "AIチップの最新動向は？"},
            {"role": "assistant", "content": "新型GPUの出荷が始まりました。"},
        ],
        article_id="00000000-0000-4000-8000-000000000015",
        article_title="AI Chip Supply Update",
    )

    monkeypatch.setattr(plan_query_mod, "datetime", _FixedDatetime)
    prod_usecase = PlanQueryUsecase(real_config, None)  # type: ignore[arg-type]
    expected_prompt = prod_usecase._build_prompt(
        PlanQueryRequest(
            query=case.query,
            conversation_history=[
                ConversationMessage(role=m["role"], content=m["content"])
                for m in (case.conversation_history or [])
            ],
            article_id=case.article_id,
            article_title=case.article_title,
        )
    )

    payload = build_plan_query_payload(case, real_config, fixed_date=FIXED_DATE)

    assert payload["model"] == prod_usecase.PLANNING_MODEL
    assert payload["stream"] is False
    assert "format" not in payload
    assert "think" not in payload
    assert payload["options"] == {"temperature": 0, "num_predict": 2048}
    assert payload["messages"] == [{"role": "user", "content": expected_prompt}]


def test_plan_query_fixed_date_injection_overrides_wall_clock(
    real_config: NewsCreatorConfig,
) -> None:
    case = PlanQueryCase(id="date-check", query="最近のEV市場の動向は？")

    first_date = "2026-01-10"
    second_date = "2026-12-25"
    payload_first = build_plan_query_payload(case, real_config, fixed_date=first_date)
    payload_second = build_plan_query_payload(case, real_config, fixed_date=second_date)

    first_prompt = payload_first["messages"][0]["content"]
    second_prompt = payload_second["messages"][0]["content"]
    assert f"Current Date: {first_date}" in first_prompt
    assert f"Current Date: {second_date}" in second_prompt
    assert first_prompt != second_prompt


def test_load_plan_query_cases_maps_golden_cases_shape(tmp_path: Path) -> None:
    golden_file = tmp_path / "golden_cases.json"
    golden_file.write_text(
        json.dumps(
            [
                {
                    "id": "recall-miss-vendor",
                    "query": "エグザンプル社について直近でわかっていることは？",
                    "category": "recall-miss",
                    "expected": {"retrieval_scope": "global"},
                },
                {
                    "id": "article-scoped-case",
                    "query": "この記事の要点を3点にまとめて",
                    "category": "article-scoped",
                    "article_scope": {
                        "article_id": "00000000-0000-4000-8000-000000000015",
                        "title": "Court hearing scheduled",
                    },
                    "conversation_history": [
                        {"role": "user", "content": "前の質問"},
                        {"role": "assistant", "content": "前の回答"},
                    ],
                    "expected": {"retrieval_scope": "article_only"},
                },
                {
                    "id": "direct-shape-case",
                    "query": "直接形式のクエリ",
                    "article_id": "00000000-0000-4000-8000-000000000099",
                    "article_title": "Direct Title",
                },
            ],
            ensure_ascii=False,
        ),
        encoding="utf-8",
    )

    cases = load_plan_query_cases(golden_file)
    expected_count = 3
    assert len(cases) == expected_count

    assert cases[0].id == "recall-miss-vendor"
    assert cases[0].query == "エグザンプル社について直近でわかっていることは？"
    assert cases[0].conversation_history is None
    assert cases[0].article_id is None
    assert cases[0].article_title is None

    assert cases[1].id == "article-scoped-case"
    assert cases[1].article_id == "00000000-0000-4000-8000-000000000015"
    assert cases[1].article_title == "Court hearing scheduled"
    assert cases[1].conversation_history == [
        {"role": "user", "content": "前の質問"},
        {"role": "assistant", "content": "前の回答"},
    ]

    assert cases[2].article_id == "00000000-0000-4000-8000-000000000099"
    assert cases[2].article_title == "Direct Title"


@pytest.mark.parametrize("window_days", [3, 7])
def test_recap_summary_messages_and_payload_match_production(
    real_config: NewsCreatorConfig,
    window_days: int,
) -> None:
    req = _sample_recap_request(window_days=window_days)
    case = RecapSummaryCase(id=f"{req.job_id}:{req.genre}", request=req)

    prod_usecase = RecapSummaryUsecase(real_config, None)  # type: ignore[arg-type]
    max_bullets = prod_usecase._resolve_max_bullets(req)
    expected_messages = prod_usecase._build_chat_messages(req, max_bullets)
    base_temp = prod_usecase._resolve_generation_temperature(req)
    expected_temp, expected_repeat_penalty = prod_usecase._compute_attempt_sampling(
        base_temp, 0, is_3days=prod_usecase._is_3days_request(req)
    )

    payload = build_recap_summary_payload(case, real_config)

    assert payload["model"] == real_config.model_name
    assert payload.get("stream", False) is False
    assert "think" not in payload
    assert payload["format"] == RecapSummary.model_json_schema()
    assert payload["messages"] == expected_messages
    assert payload["messages"][0] == {
        "role": "system",
        "content": GEMMA_RECAP_SYSTEM_PROMPT,
    }
    assert payload["options"] == {
        "temperature": float(expected_temp),
        "repeat_penalty": float(expected_repeat_penalty),
        "num_predict": real_config.recap_summary_num_predict,
    }


def test_load_recap_summary_cases_parses_request_json(tmp_path: Path) -> None:
    req = _sample_recap_request(window_days=3)
    recap_file = tmp_path / "recap_cases.json"
    explicit_item = req.model_dump(mode="json")
    explicit_item["id"] = "custom-recap-1"
    implicit_item = req.model_dump(mode="json")
    recap_file.write_text(
        json.dumps([explicit_item, implicit_item], ensure_ascii=False),
        encoding="utf-8",
    )

    cases = load_recap_summary_cases(recap_file)
    expected_count = 2
    assert len(cases) == expected_count
    assert cases[0].id == "custom-recap-1"
    assert cases[0].request == req
    assert cases[1].id == f"{req.job_id}:{req.genre}"
    assert cases[1].request == req


def test_validate_plan_query_output_true_and_false_cases() -> None:
    fenced = f"Here is the plan:\n```json\n{VALID_PLAN_QUERY_JSON}\n```"
    parsed_ok, valid_ok = validate_plan_query_output(fenced)
    assert valid_ok is True
    assert parsed_ok is not None
    assert parsed_ok["intent"] == "temporal"

    missing_fields = json.dumps({"reasoning": "incomplete"})
    parsed_bad, valid_bad = validate_plan_query_output(missing_fields)
    assert valid_bad is False
    assert parsed_bad is None or isinstance(parsed_bad, dict)

    parsed_garbage, valid_garbage = validate_plan_query_output("not json at all")
    assert valid_garbage is False
    assert parsed_garbage is None


def test_validate_recap_summary_output_true_and_false_cases() -> None:
    parsed_ok, valid_ok = validate_recap_summary_output(VALID_RECAP_SUMMARY_JSON)
    assert valid_ok is True
    assert parsed_ok is not None
    assert parsed_ok["language"] == "ja"

    wrong_language = json.dumps(
        {
            "title": "English Title",
            "bullets": ["Point 1"],
            "language": "en",
        }
    )
    _, valid_wrong_lang = validate_recap_summary_output(wrong_language)
    assert valid_wrong_lang is False

    empty_bullets = json.dumps(
        {
            "title": "空の箇条書き",
            "bullets": [],
            "language": "ja",
        }
    )
    _, valid_empty_bullets = validate_recap_summary_output(empty_bullets)
    assert valid_empty_bullets is False

    parsed_garbage, valid_garbage = validate_recap_summary_output("{broken")
    assert valid_garbage is False
    assert parsed_garbage is None


@pytest.mark.asyncio
async def test_run_chat_benchmark_extracts_metrics_and_thinking(
    real_config: NewsCreatorConfig,
) -> None:
    thinking_text = "Step 1: inspect user query.\nStep 2: choose temporal intent."
    prompt_tokens = 400
    prompt_dur_ns = 500_000_000
    eval_tokens = 120
    eval_dur_ns = 1_500_000_000

    driver = FakeChatDriver(
        [
            _canned_chat_response(
                content=VALID_PLAN_QUERY_JSON,
                thinking=thinking_text,
                timings=_ChatTimings(
                    prompt_eval_count=prompt_tokens,
                    prompt_eval_duration=prompt_dur_ns,
                    eval_count=eval_tokens,
                    eval_duration=eval_dur_ns,
                ),
            )
        ]
    )
    cases = [PlanQueryCase(id="item-1", query="最近のEV市場の動向は？")]

    records, stats = await run_chat_benchmark(
        workload="plan-query",
        cases=cases,
        config=real_config,
        driver=driver,
        fixed_date=FIXED_DATE,
    )

    assert driver.initialized is True
    assert driver.cleaned_up is True
    assert len(driver.captured_payloads) == 1
    assert len(records) == 1

    rec = records[0]
    expected_prefill = prompt_tokens / (prompt_dur_ns / NS_PER_SECOND)
    expected_decode = eval_tokens / (eval_dur_ns / NS_PER_SECOND)
    assert rec.id == "item-1"
    assert rec.wall_s >= 0.0
    assert rec.prompt_eval_count == prompt_tokens
    assert rec.prefill_tok_per_sec == pytest.approx(expected_prefill)
    assert rec.eval_count == eval_tokens
    assert rec.decode_tok_per_sec == pytest.approx(expected_decode)
    assert rec.thinking_chars == len(thinking_text)
    assert rec.raw_content == VALID_PLAN_QUERY_JSON
    assert rec.parsed_json is not None
    assert rec.parsed_json["intent"] == "temporal"
    assert rec.schema_valid is True
    assert rec.error is None

    assert stats.count == 1
    assert stats.errors == 0
    assert stats.schema_pass_rate == pytest.approx(1.0)
    assert stats.prefill_tok_s_median == pytest.approx(expected_prefill)
    assert stats.decode_tok_s_median == pytest.approx(expected_decode)


@pytest.mark.asyncio
async def test_run_chat_benchmark_recap_workload_with_schema_failure(
    real_config: NewsCreatorConfig,
) -> None:
    req = _sample_recap_request(window_days=3)
    cases = [
        RecapSummaryCase(id="recap-valid", request=req),
        RecapSummaryCase(id="recap-invalid", request=req),
    ]
    driver = FakeChatDriver(
        [
            _canned_chat_response(
                content=VALID_RECAP_SUMMARY_JSON,
                thinking="thinking for valid recap",
            ),
            _canned_chat_response(
                content='{"title": "bad", "bullets": [], "language": "en"}',
                thinking="",
            ),
        ]
    )

    records, stats = await run_chat_benchmark(
        workload="recap-summary",
        cases=cases,
        config=real_config,
        driver=driver,
    )

    expected_count = 2
    expected_pass_rate = 0.5
    assert len(records) == expected_count
    assert records[0].schema_valid is True
    assert records[0].thinking_chars == len("thinking for valid recap")
    assert records[1].schema_valid is False
    assert records[1].thinking_chars == 0
    assert records[1].error is None

    assert stats.count == expected_count
    assert stats.errors == 0
    assert stats.schema_pass_rate == pytest.approx(expected_pass_rate)


@pytest.mark.asyncio
async def test_run_chat_benchmark_captures_error_without_aborting(
    real_config: NewsCreatorConfig,
) -> None:
    cases = [
        PlanQueryCase(id="ok-1", query="クエリ1"),
        PlanQueryCase(id="boom-2", query="クエリ2"),
        PlanQueryCase(id="ok-3", query="クエリ3"),
    ]
    driver = FakeChatDriver(
        [
            _canned_chat_response(content=VALID_PLAN_QUERY_JSON),
            RuntimeError("upstream HTTP 500"),
            _canned_chat_response(content=VALID_PLAN_QUERY_JSON),
        ]
    )

    records, stats = await run_chat_benchmark(
        workload="plan-query",
        cases=cases,
        config=real_config,
        driver=driver,
        fixed_date=FIXED_DATE,
    )

    expected_total = 3
    expected_errors = 1
    expected_pass_rate = 2 / 3
    assert driver.cleaned_up is True
    assert len(records) == expected_total
    assert records[0].error is None
    assert records[0].schema_valid is True
    assert records[1].id == "boom-2"
    assert records[1].error is not None
    assert "RuntimeError" in records[1].error
    assert "upstream HTTP 500" in records[1].error
    assert records[1].schema_valid is False
    assert records[1].parsed_json is None
    assert records[2].error is None
    assert records[2].schema_valid is True

    assert stats.count == expected_total
    assert stats.errors == expected_errors
    assert stats.schema_pass_rate == pytest.approx(expected_pass_rate)


def test_compute_chat_stats_p50_p95_and_error_exclusion() -> None:
    records = [
        ChatItemRecord(
            id="r1",
            wall_s=1.0,
            prompt_eval_count=100,
            prompt_eval_duration=200_000_000,
            prefill_tok_per_sec=500.0,
            eval_count=50,
            eval_duration=1_000_000_000,
            decode_tok_per_sec=50.0,
            thinking_chars=10,
            raw_content="{}",
            parsed_json={},
            schema_valid=True,
            error=None,
        ),
        ChatItemRecord(
            id="r2",
            wall_s=2.0,
            prompt_eval_count=200,
            prompt_eval_duration=200_000_000,
            prefill_tok_per_sec=1000.0,
            eval_count=100,
            eval_duration=1_000_000_000,
            decode_tok_per_sec=100.0,
            thinking_chars=20,
            raw_content="{}",
            parsed_json={},
            schema_valid=True,
            error=None,
        ),
        ChatItemRecord(
            id="r3",
            wall_s=5.0,
            prompt_eval_count=300,
            prompt_eval_duration=200_000_000,
            prefill_tok_per_sec=1500.0,
            eval_count=150,
            eval_duration=1_000_000_000,
            decode_tok_per_sec=150.0,
            thinking_chars=30,
            raw_content="{}",
            parsed_json=None,
            schema_valid=False,
            error=None,
        ),
        ChatItemRecord(
            id="r4-err",
            wall_s=99.0,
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
            error="TimeoutError: timed out",
        ),
    ]

    stats = compute_chat_stats(records)
    assert isinstance(stats, ChatAggregateStats)

    expected_count = 4
    expected_errors = 1
    expected_schema_rate = 0.5
    expected_wall_p50 = 2.0
    expected_wall_p95 = 4.7
    expected_prefill_p50 = 1000.0
    expected_prefill_p95 = 1450.0
    expected_decode_p50 = 100.0
    expected_decode_p95 = 145.0

    assert stats.count == expected_count
    assert stats.errors == expected_errors
    assert stats.schema_pass_rate == pytest.approx(expected_schema_rate)
    assert stats.wall_median_s == pytest.approx(expected_wall_p50)
    assert stats.wall_p95_s == pytest.approx(expected_wall_p95)
    assert stats.prefill_tok_s_median == pytest.approx(expected_prefill_p50)
    assert stats.prefill_tok_s_p95 == pytest.approx(expected_prefill_p95)
    assert stats.decode_tok_s_median == pytest.approx(expected_decode_p50)
    assert stats.decode_tok_s_p95 == pytest.approx(expected_decode_p95)
