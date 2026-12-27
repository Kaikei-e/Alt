"""Branch coverage tests for RecapSummaryUsecase single-shot and payload sanitization."""

from __future__ import annotations

import json
import logging
from unittest.mock import AsyncMock, Mock
from uuid import uuid4

import pytest

from news_creator.domain.models import (
    LLMGenerateResponse,
    RecapClusterInput,
    RecapSummaryOptions,
    RecapSummaryRequest,
    RepresentativeSentence,
)
from news_creator.usecase.recap_summary_usecase import RecapSummaryUsecase

MAX_REPETITION_RETRIES = 2
MIN_AVG_BULLET_LENGTH = 50


def _make_config() -> Mock:
    cfg = Mock()
    cfg.model_name = "gemma4-e4b-12k"
    cfg.summary_num_predict = 400
    cfg.recap_summary_num_predict = 400
    cfg.recap_min_avg_bullet_length = 0
    cfg.llm_temperature = 0.25
    cfg.max_repetition_retries = MAX_REPETITION_RETRIES
    cfg.llm_repeat_penalty = 1.0
    cfg.repetition_threshold = 0.3
    cfg.hierarchical_threshold_chars = 100_000
    cfg.hierarchical_threshold_clusters = 50
    cfg.hierarchical_chunk_max_chars = 20_000
    cfg.recap_summary_repair_attempts = 1
    cfg.recap_ja_ratio_threshold = 0.6
    return cfg


def _make_request(*, window_days: int | None = 7) -> RecapSummaryRequest:
    return RecapSummaryRequest(
        job_id=uuid4(),
        genre="ai",
        window_days=window_days,
        clusters=[
            RecapClusterInput(
                cluster_id=0,
                representative_sentences=[
                    RepresentativeSentence(text="AI技術に関する重要な発表があった。")
                ],
                top_terms=["AI"],
            )
        ],
        options=RecapSummaryOptions(max_bullets=3, temperature=0.2),
    )


def test_sanitize_summary_payload_edge_cases() -> None:
    usecase = RecapSummaryUsecase(config=_make_config(), llm_provider=AsyncMock())

    nested = usecase._sanitize_summary_payload(
        {
            "summary": {
                "title": "```json",
                "bullets": ["最初の要点です。ここで区切るテキストです。"],
                "language": "",
                "references": [
                    "not-a-dict",
                    {"id": 0, "url": "https://a.example/1"},
                    {
                        "id": 1,
                        "url": "https://a.example/post",
                        "domain": "",
                        "source_url": "https://src.example/p",
                    },
                    {"id": 2, "url": "", "domain": ""},
                    {"id": 3, "url": "bare.domain", "domain": "bare.domain"},
                    {"id": 4, "url": "javascript:alert(1)", "domain": "bad"},
                ],
                "source_url": "https://top.example/article",
            }
        },
        max_bullets=3,
        strict_contract=False,
    )
    assert nested["title"] == "最初の要点です。ここで区切るテキストです。"
    assert nested["language"] == "ja"
    assert nested["source_url"] == "https://top.example/article"
    assert len(nested["references"]) == 1
    assert nested["references"][0]["domain"] == "a.example"
    assert nested["references"][0]["source_url"] == "https://src.example/p"

    empty_non_strict = usecase._sanitize_summary_payload(
        {"title": "", "bullets": [], "references": "not-a-list"},
        max_bullets=3,
        strict_contract=False,
    )
    assert empty_non_strict["title"] == "主要トピックのまとめ"
    assert empty_non_strict["bullets"] == ["主要トピックのまとめ"]
    assert "references" not in empty_non_strict

    non_list_bullets = usecase._sanitize_summary_payload(
        {"title": "見出し", "bullets": "not-a-list"},
        max_bullets=3,
        strict_contract=False,
    )
    assert non_list_bullets["bullets"] == ["見出し"]

    empty_strict = usecase._sanitize_summary_payload(
        {"title": None, "bullets": [], "language": None},
        max_bullets=3,
        strict_contract=True,
    )
    assert empty_strict["title"] == ""
    assert empty_strict["bullets"] == []
    assert empty_strict["language"] == ""


@pytest.mark.asyncio
async def test_single_shot_retries_repetition_and_short_bullets_then_falls_back() -> (
    None
):
    cfg = _make_config()
    cfg.recap_min_avg_bullet_length = MIN_AVG_BULLET_LENGTH
    llm_provider = AsyncMock()
    repeated_raw = LLMGenerateResponse(
        response="foo foo foo bar bar bar",
        model="gemma4",
    )
    short_bullets = LLMGenerateResponse(
        response=json.dumps(
            {
                "title": "AI動向",
                "bullets": ["短い [1]"],
                "language": "ja",
                "references": [
                    {"id": 1, "url": "https://ex.com/1", "domain": "ex.com"}
                ],
            },
            ensure_ascii=False,
        ),
        model="gemma4",
    )
    invalid_json = LLMGenerateResponse(
        response="not valid json at all",
        model="gemma4",
    )
    llm_provider.generate = AsyncMock(
        side_effect=[repeated_raw, short_bullets, invalid_json]
    )

    usecase = RecapSummaryUsecase(config=cfg, llm_provider=llm_provider)
    resp = await usecase._generate_single_shot_summary(
        _make_request(window_days=7), max_bullets=3, temperature_override=None
    )

    assert resp.metadata.model == "cluster-fallback"
    assert llm_provider.generate.await_count == MAX_REPETITION_RETRIES + 1


_BULLETS = [
    f"企業{i}は12月{i + 3}日に新製品を発表し、売上高が前年比{i + 11}%増えると説明した。"
    for i in range(3)
]


def _recap_json(bullets: list[str], *, indent: int | None) -> str:
    return json.dumps(
        {
            "title": "主要企業の動向",
            "bullets": bullets,
            "language": "ja",
            "references": [
                {
                    "id": i + 1,
                    "url": f"https://news.example.com/articles/{i}",
                    "domain": "news.example.com",
                    "article_id": None,
                }
                for i in range(3)
            ],
        },
        ensure_ascii=False,
        indent=indent,
    )


def _cited(bullets: list[str]) -> list[str]:
    return [f"{bullet} [{i + 1}]" for i, bullet in enumerate(bullets)]


def _unclosed(tail: str, *, indent: int | None = 2) -> str:
    """Return a recap cut inside its second bullet, then ``tail`` up to the token limit."""
    recap = _recap_json(_cited(_BULLETS), indent=indent)
    return recap[: recap.index(_BULLETS[1])] + tail


def _chat_provider(*contents: str) -> AsyncMock:
    llm_provider = AsyncMock()
    llm_provider.chat_generate.side_effect = [
        {"message": {"content": content}, "model": "gemma4"} for content in contents
    ]
    return llm_provider


@pytest.mark.asyncio
@pytest.mark.parametrize(
    ("bullets", "indent"),
    [
        pytest.param(_cited(_BULLETS), None, id="compact"),
        pytest.param(_cited(_BULLETS), 2, id="indent-2"),
        pytest.param(_cited(_BULLETS), 4, id="indent-4"),
        pytest.param(_cited(_BULLETS), 8, id="indent-8"),
        pytest.param(
            [f"{_BULLETS[0]} " + ", ".join(f"[{i}]" for i in range(1, 16))],
            2,
            id="fifteen-citations-in-a-row",
        ),
    ],
)
async def test_valid_recap_json_is_generated_once(
    bullets: list[str], indent: int | None
) -> None:
    llm_provider = _chat_provider(
        *[_recap_json(bullets, indent=indent)] * (MAX_REPETITION_RETRIES + 1)
    )
    usecase = RecapSummaryUsecase(config=_make_config(), llm_provider=llm_provider)

    response = await usecase.generate_summary(_make_request())

    assert llm_provider.chat_generate.await_count == 1
    assert response.metadata.is_degraded is False
    assert response.summary.bullets == bullets


@pytest.mark.asyncio
@pytest.mark.parametrize(
    "repeating",
    [
        pytest.param(
            _recap_json(["企業は" + "あ" * 300, *_BULLETS[1:]], indent=2),
            id="character",
        ),
        pytest.param(
            _recap_json(["企業は " + "売上 " * 60, *_BULLETS[1:]], indent=2), id="word"
        ),
        pytest.param(
            _recap_json([_BULLETS[0] * 5, *_BULLETS[1:]], indent=2), id="sentence"
        ),
        pytest.param(_recap_json([_BULLETS[0]] * 3, indent=2), id="bullet"),
        pytest.param(
            _recap_json(_cited([_BULLETS[0]] * 3), indent=2),
            id="bullet-with-advancing-citation",
        ),
        pytest.param(_unclosed("売上高が" * 500), id="unclosed-phrase"),
        pytest.param(_unclosed(_BULLETS[1] * 40), id="unclosed-sentence"),
        pytest.param(
            _unclosed(f'{_BULLETS[1]}",\n    "' * 40), id="unclosed-bullet-list"
        ),
        pytest.param(
            _unclosed(_BULLETS[1] + '",' + "\n    " * 800), id="indentation-fill"
        ),
        pytest.param(
            _unclosed(_BULLETS[1] + '",' + " " * 3000, indent=None), id="space-fill"
        ),
        pytest.param(
            _unclosed(_BULLETS[1] + '",' + "\n" * 3000, indent=None),
            id="newline-fill",
        ),
    ],
)
async def test_repeating_recap_output_is_generated_again(repeating: str) -> None:
    outputs = [repeating, _recap_json(_cited(_BULLETS), indent=None)]
    llm_provider = _chat_provider(*outputs)
    usecase = RecapSummaryUsecase(config=_make_config(), llm_provider=llm_provider)

    response = await usecase.generate_summary(_make_request())

    assert llm_provider.chat_generate.await_count == len(outputs)
    assert response.summary.bullets == _cited(_BULLETS)


@pytest.mark.parametrize(
    ("sentences", "expected"),
    [
        pytest.param(
            [f"{''.join(_BULLETS)}通番は{i}である。" for i in range(1000)],
            {False},
            id="distinct-sentences",
        ),
        pytest.param([_BULLETS[0]] * 3000, {True}, id="same-sentence"),
    ],
)
def test_oversized_prompt_log_reports_repetition_of_content_only(
    sentences: list[str], expected: set[bool], caplog: pytest.LogCaptureFixture
) -> None:
    request = _make_request().model_copy(
        update={"genre_highlights": [RepresentativeSentence(text=s) for s in sentences]}
    )
    usecase = RecapSummaryUsecase(config=_make_config(), llm_provider=AsyncMock())

    with caplog.at_level(logging.ERROR):
        usecase._build_prompt(request, max_bullets=3)

    reported = {
        record.__dict__["has_repetition"]
        for record in caplog.records
        if "has_repetition" in record.__dict__
    }
    assert reported == expected
