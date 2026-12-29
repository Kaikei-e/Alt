"""Tests for SummaryEvaluator."""

import json
import re
from typing import Any
from unittest.mock import AsyncMock, MagicMock
from uuid import UUID, uuid4

import httpx
import pytest

from recap_evaluator.config import AlertThresholds, EvaluatorWeights, Settings
from recap_evaluator.domain.models import AlertLevel, SummaryMetrics
from recap_evaluator.evaluator.summary_evaluator import SummaryEvaluator
from recap_evaluator.gateway.ollama_gateway import OllamaGateway
from recap_evaluator.gateway.postgres_gateway import PostgresGateway
from tests.fixtures.job_data import SAMPLE_ARTICLE, SAMPLE_OUTPUT

ARTICLE_TOTAL_CHARS = 3000
LEFT_LIMIT = 500
BODY_MARKER = "KEY_FACT_AFTER_500_CHARS"

# Every weighted axis reported a result. Spelled out here rather than imported
# from the evaluator so a renamed axis fails these tests instead of following
# the implementation silently.
ALL_AXES = frozenset({"geval", "faithfulness", "rouge"})

# (geval, faithfulness, rouge_l), failed axes, score recorded while bert-score was still called.
RECORDED_SCORES = [
    ((4.075, 0.75, 0.38), (), 0.533),
    ((5.0, 1.0, 1.0), (), 0.75),
    ((1.0, 0.0, 0.0), (), 0.0),
    ((2.0, 0.123456, 0.98765), (), 0.22962900000000003),
    ((4.9, 0.333, 0.071), (), 0.48035000000000005),
    ((4.075, 0.75, 0.38), ("geval",), 0.2255),
    ((4.075, 0.75, 0.38), ("geval_zero",), 0.2255),
    ((4.075, 0.75, 0.38), ("faithfulness",), 0.34550000000000003),
    ((4.075, 0.75, 0.38), ("rouge",), 0.49500000000000005),
    ((4.075, 0.75, 0.38), ("geval", "faithfulness"), 0.038000000000000006),
    ((4.075, 0.75, 0.38), ("geval", "rouge"), 0.1875),
    ((4.075, 0.75, 0.38), ("faithfulness", "rouge"), 0.30750000000000005),
    ((4.075, 0.75, 0.38), ("geval", "faithfulness", "rouge"), 0.0),
]


@pytest.fixture
def mock_rouge() -> MagicMock:
    rouge = MagicMock()
    rouge.compute_batch.return_value = {
        "rouge_1_f1": 0.45,
        "rouge_2_f1": 0.22,
        "rouge_l_f1": 0.38,
        "num_samples": 1,
    }
    return rouge


@pytest.fixture
def mock_faithfulness_evaluator() -> MagicMock:
    fe = MagicMock()
    result = MagicMock()
    result.faithfulness_score = 0.75
    result.hallucination_score = 0.25
    fe.detect_batch.return_value = [result]
    return fe


@pytest.fixture
def summary_evaluator(  # noqa: PLR0913, PLR0917 — pytest fixture dependency injection
    mock_db: AsyncMock,
    mock_ollama: AsyncMock,
    mock_settings: Settings,
    alert_thresholds: AlertThresholds,
    evaluator_weights: EvaluatorWeights,
    mock_rouge: MagicMock,
    mock_faithfulness_evaluator: MagicMock,
) -> SummaryEvaluator:
    return SummaryEvaluator(
        ollama=mock_ollama,
        db=mock_db,
        settings=mock_settings,
        thresholds=alert_thresholds,
        weights=evaluator_weights,
        rouge=mock_rouge,
        faithfulness=mock_faithfulness_evaluator,
    )


class TestSummaryEvaluator:
    async def test_evaluate_batch_returns_metrics(
        self, summary_evaluator: SummaryEvaluator, mock_db: AsyncMock
    ) -> None:
        mock_db.fetch_outputs.return_value = [SAMPLE_OUTPUT]
        mock_db.fetch_genre_evidence_articles.return_value = [SAMPLE_ARTICLE]

        result = await summary_evaluator.evaluate_batch([uuid4()])

        assert isinstance(result, SummaryMetrics)
        assert result.sample_count > 0

    async def test_evaluate_batch_empty_outputs(
        self, summary_evaluator: SummaryEvaluator, mock_db: AsyncMock
    ) -> None:
        mock_db.fetch_outputs.return_value = []

        result = await summary_evaluator.evaluate_batch([uuid4()])

        assert result.sample_count == 0

    def test_calculate_composite_score(self, summary_evaluator: SummaryEvaluator) -> None:
        """Composite score is a weighted average (default EvaluatorWeights:
        geval=0.40, faithfulness=0.25, rouge_l=0.10, and 0.25 that no axis earns).

        Expected = 0.40*((4.0-1)/4) + 0.25*0.8 + 0.10*0.4
                 = 0.40*0.75 + 0.2 + 0.04 = 0.54

        A bounds-only check (0 < score < 1) would pass even if a weight were
        silently swapped or the geval normalization dropped, so pin the
        exact value instead.
        """
        metrics = SummaryMetrics(
            geval_overall=4.0,  # Normalized: (4-1)/4 = 0.75
            faithfulness_score=0.8,
            rouge_l_f1=0.4,
        )

        score = summary_evaluator._calculate_composite_score(metrics, ALL_AXES)

        assert score == pytest.approx(0.54, abs=0.001)

    def test_determine_alert_level_ok(self, summary_evaluator: SummaryEvaluator) -> None:
        metrics = SummaryMetrics(
            coherence=4.5,
            consistency=4.0,
            fluency=4.5,
            relevance=4.0,
            hallucination_rate=0.1,
            overall_quality_score=0.7,
        )

        level = summary_evaluator._determine_alert_level(metrics, ALL_AXES)

        assert level == AlertLevel.OK

    def test_determine_alert_level_critical_on_high_hallucination(
        self, summary_evaluator: SummaryEvaluator
    ) -> None:
        metrics = SummaryMetrics(
            coherence=2.5,
            consistency=2.5,
            fluency=4.0,
            relevance=2.5,
            hallucination_rate=0.6,
            overall_quality_score=0.25,
            sample_count=5,
            success_count=5,
        )

        level = summary_evaluator._determine_alert_level(metrics, ALL_AXES)

        assert level == AlertLevel.CRITICAL

    def test_determine_alert_level_critical_when_judge_measured_nothing(
        self, summary_evaluator: SummaryEvaluator
    ) -> None:
        """An unreachable judge leaves every G-Eval axis at 0.0. Those zeros
        mean "not measured", not "measured as perfect", so a sampled batch
        with no successful judgement is itself a critical condition.
        """
        metrics = SummaryMetrics(sample_count=10, success_count=0)

        level = summary_evaluator._determine_alert_level(metrics, frozenset())

        assert level == AlertLevel.CRITICAL

    @pytest.mark.parametrize(("measured", "failed_axes", "expected"), RECORDED_SCORES)
    async def test_overall_score_is_unchanged_by_the_bertscore_removal(
        self,
        summary_evaluator: SummaryEvaluator,
        measured: tuple[float, float, float],
        failed_axes: tuple[str, ...],
        expected: float,
    ) -> None:
        geval, rouge, nli = (
            summary_evaluator._ollama.evaluate_batch,
            summary_evaluator._rouge.compute_batch,
            summary_evaluator._faithfulness.detect_batch,
        )
        geval.return_value.avg_overall, faithfulness, rouge_l = measured
        nli.return_value[0].faithfulness_score = faithfulness
        rouge.return_value["rouge_l_f1"] = rouge_l
        for axis, evaluator in (("geval", geval), ("rouge", rouge), ("faithfulness", nli)):
            if axis in failed_axes:
                evaluator.side_effect = RuntimeError(f"{axis} down")
        if "geval_zero" in failed_axes:
            geval.return_value.success_count = 0

        result = await summary_evaluator.evaluate_batch([uuid4()])

        assert result.overall_quality_score == expected

    async def test_evaluate_batch_is_ok_when_every_axis_reports(
        self, summary_evaluator: SummaryEvaluator, mock_db: AsyncMock
    ) -> None:
        mock_db.fetch_outputs.return_value = [SAMPLE_OUTPUT]
        mock_db.fetch_genre_evidence_articles.return_value = [SAMPLE_ARTICLE]

        result = await summary_evaluator.evaluate_batch([uuid4()])

        assert result.alert_level == AlertLevel.OK

    async def test_evaluate_batch_does_not_inflate_score_when_an_axis_dies(
        self,
        summary_evaluator: SummaryEvaluator,
        mock_db: AsyncMock,
        mock_faithfulness_evaluator: MagicMock,
    ) -> None:
        """A dead 25 % axis must not make the composite read *better*.

        Re-normalizing over the surviving axes turns an outage into a score
        of 0.691 — higher than the 0.533 a fully measured healthy batch
        scores. The missing weight stays in the denominator instead, and the
        incomplete run warns rather than passing silently.
        """
        mock_db.fetch_outputs.return_value = [SAMPLE_OUTPUT]
        mock_db.fetch_genre_evidence_articles.return_value = [SAMPLE_ARTICLE]
        mock_faithfulness_evaluator.detect_batch.side_effect = RuntimeError("NLI down")

        result = await summary_evaluator.evaluate_batch([uuid4()])

        # 0.40*((4.075-1)/4) + 0.10*0.38, faithfulness contributing 0
        assert result.overall_quality_score == pytest.approx(0.3455, abs=0.001)
        assert result.alert_level == AlertLevel.WARN

    async def test_evaluate_batch_criticals_when_two_axes_are_unmeasured(
        self,
        summary_evaluator: SummaryEvaluator,
        mock_db: AsyncMock,
        mock_rouge: MagicMock,
        mock_faithfulness_evaluator: MagicMock,
    ) -> None:
        """Meta-test: losing two of the three weighted axes must trip CRITICAL.

        Under the survivors-only normalization the same batch would score
        0.769 — above the healthy 0.533 — and report OK.
        """
        mock_db.fetch_outputs.return_value = [SAMPLE_OUTPUT]
        mock_db.fetch_genre_evidence_articles.return_value = [SAMPLE_ARTICLE]
        mock_rouge.compute_batch.side_effect = RuntimeError("ROUGE down")
        mock_faithfulness_evaluator.detect_batch.side_effect = RuntimeError("NLI down")

        result = await summary_evaluator.evaluate_batch([uuid4()])

        assert result.overall_quality_score == pytest.approx(0.3075, abs=0.001)
        assert result.alert_level == AlertLevel.CRITICAL

    def test_calculate_composite_score_keeps_missing_weight_in_denominator(
        self, summary_evaluator: SummaryEvaluator
    ) -> None:
        """An unmeasured axis contributes nothing and is still paid for.

        Same metrics as test_calculate_composite_score minus the G-Eval axis:
        0.25*0.8 + 0.10*0.4 = 0.24, not 0.24/0.35 = 0.686.
        """
        metrics = SummaryMetrics(
            geval_overall=4.0,
            faithfulness_score=0.8,
            rouge_l_f1=0.4,
        )

        score = summary_evaluator._calculate_composite_score(
            metrics, frozenset({"faithfulness", "rouge"})
        )

        assert score == pytest.approx(0.24, abs=0.001)

    async def test_evaluate_batch_alerts_when_geval_returns_all_zeros(
        self,
        summary_evaluator: SummaryEvaluator,
        mock_db: AsyncMock,
        mock_ollama: AsyncMock,
    ) -> None:
        batch_result = mock_ollama.evaluate_batch.return_value
        batch_result.success_count = 0
        batch_result.avg_coherence = 0.0
        batch_result.avg_consistency = 0.0
        batch_result.avg_fluency = 0.0
        batch_result.avg_relevance = 0.0
        batch_result.avg_overall = 0.0
        mock_db.fetch_outputs.return_value = [SAMPLE_OUTPUT]
        mock_db.fetch_genre_evidence_articles.return_value = [SAMPLE_ARTICLE]

        result = await summary_evaluator.evaluate_batch([uuid4()])

        assert result.success_count == 0
        assert result.alert_level == AlertLevel.CRITICAL


def _make_judge_settings() -> Settings:
    return Settings(
        recap_db_dsn="postgres://test:test@localhost:5432/test",
        ollama_url="http://ollama.test:11434",
        ollama_model="test-model",
        ollama_timeout=10,
        ollama_concurrency=2,
        recap_worker_url="http://recap-worker.test:8081",
        evaluation_window_days=7,
        geval_sample_size=5,
        enable_scheduler=False,
        evaluation_thread_pool_size=2,
        cors_allowed_origins=["http://localhost:3000"],
        log_level="DEBUG",
        log_format="console",
    )


def _make_markup_heavy_article() -> str:
    head = (
        '<div class="article-shell" data-module="reader" data-version="2026">'
        '<nav aria-label="breadcrumb"><ul class="crumbs">'
        '<li><a href="https://example.com/home"></a></li>'
        '<li><a href="https://example.com/news"></a></li>'
        '<li><a href="https://example.com/tech"></a></li>'
        "</ul></nav>"
        '<header class="hero" data-track="top-banner" data-slot="primary-header">'
        '<figure class="lead-media"><img src="https://cdn.example.com/cover-image-wide.jpg" alt="" />'
        "</figure></header>"
        '<section class="body-copy" id="main-content"><article data-id="999999">'
    )
    assert len(head) >= LEFT_LIMIT
    filler_needed = (
        ARTICLE_TOTAL_CHARS - len(head) - len(BODY_MARKER) - len("</article></section></div>")
    )
    html = f"{head}{BODY_MARKER}" + ("あ" * filler_needed) + "</article></section></div>"
    assert len(html) == ARTICLE_TOTAL_CHARS
    return html


def _make_lead_paragraph_article() -> str:
    lead = (
        "<p><strong>速報:</strong> 政府は2026年12月、新たなAI基盤研究投資プログラムを発表しました。"
        "このプログラムでは大学およびスタートアップ向けに計算資源を拡充し、"
        "国内外の共同研究プロジェクトを支援します。</p>"
    )
    body = f"<p>{BODY_MARKER}: 第2段落以降に具体的な予算額やスケジュールが記載されています。"
    tail = "</p>"
    filler_needed = ARTICLE_TOTAL_CHARS - len(lead) - len(body) - len(tail)
    html = lead + body + ("い" * filler_needed) + tail
    assert len(html) == ARTICLE_TOTAL_CHARS
    return html


def _make_fake_pool_honoring_sql_left(full_row: dict[str, Any]) -> tuple[MagicMock, list[str]]:
    queries: list[str] = []
    pool = MagicMock()
    conn = AsyncMock()

    async def fake_fetch(query: str, *args: object) -> list[dict[str, Any]]:
        del args
        queries.append(query)
        match = re.search(r"LEFT\(fulltext_html,\s*(\d+)\)", query)
        row = dict(full_row)
        if match:
            limit = int(match.group(1))
            row["fulltext_html"] = row["fulltext_html"][:limit]
        return [row]

    conn.fetch.side_effect = fake_fetch
    cm = AsyncMock()
    cm.__aenter__.return_value = conn
    cm.__aexit__.return_value = False
    pool.acquire.return_value = cm
    return pool, queries


async def _capture_judge_prompt(
    article_html: str, title: str = "Test Article"
) -> tuple[str, list[str], int]:
    job_id = uuid4()
    full_row = {
        "article_id": "art-1",
        "title": title,
        "fulltext_html": article_html,
        "published_at": None,
        "source_url": "https://example.com/a1",
        "lang_hint": "ja",
    }
    pool, queries = _make_fake_pool_honoring_sql_left(full_row)
    pg_gw = PostgresGateway(pool)

    db = AsyncMock()
    db.fetch_outputs.return_value = [
        {"genre": "tech", "summary_ja": "要約テキストです。", "body_json": {}}
    ]
    db.fetch_genre_evidence_articles.side_effect = pg_gw.fetch_genre_evidence_articles

    captured_prompts: list[str] = []

    def ollama_handler(request: httpx.Request) -> httpx.Response:
        payload = json.loads(request.content.decode("utf-8"))
        prompt_text = payload["prompt"]
        if "元記事:\n" in prompt_text:
            captured_prompts.append(prompt_text)
            return httpx.Response(
                200,
                json={
                    "response": json.dumps(
                        {
                            "coherence": 4,
                            "consistency": 4,
                            "fluency": 4,
                            "relevance": 4,
                            "reasoning": "ok",
                        }
                    )
                },
            )
        return httpx.Response(200, json={"response": json.dumps({"score": 4})})

    settings = _make_judge_settings()
    rouge = MagicMock()
    rouge.compute_batch.return_value = {"rouge_1_f1": 0.5, "rouge_2_f1": 0.5, "rouge_l_f1": 0.5}
    faithfulness = MagicMock()
    f_res = MagicMock()
    f_res.faithfulness_score = 0.8
    f_res.hallucination_score = 0.2
    faithfulness.detect_batch.return_value = [f_res]

    async with httpx.AsyncClient(transport=httpx.MockTransport(ollama_handler)) as client:
        ollama = OllamaGateway(client=client, settings=settings)
        evaluator = SummaryEvaluator(
            ollama=ollama,
            db=db,
            settings=settings,
            thresholds=AlertThresholds(),
            weights=EvaluatorWeights(),
            rouge=rouge,
            faithfulness=faithfulness,
        )
        await evaluator.evaluate_batch([job_id])
        evaluator.shutdown()

    prompt = captured_prompts[0]
    article_section = prompt.split("元記事:\n", 1)[1].split("\n\n要約:", 1)[0]
    body_after_title = article_section.split(f"Title: {title}\n", 1)[1]
    return body_after_title, queries, len(article_html)


class TestSummaryEvaluatorArticleText:
    async def test_short_plain_text_reaches_judge_intact(self) -> None:
        plain = "短いプレーンテキストの記事です。全内容がジャッジに渡ります。"
        body, _, total_len = await _capture_judge_prompt(plain)
        assert total_len < LEFT_LIMIT
        assert body == plain

    async def test_markup_only_first_500_chars_does_not_hide_body(self) -> None:
        html = _make_markup_heavy_article()
        body, _, _ = await _capture_judge_prompt(html)
        assert "<" not in body
        assert "&lt;" not in body
        assert BODY_MARKER in body

    async def test_lead_paragraph_3000_char_article_strips_tags_and_keeps_body(self) -> None:
        html = _make_lead_paragraph_article()
        body, _, _ = await _capture_judge_prompt(html)
        assert "<" not in body
        assert "&lt;" not in body
        assert BODY_MARKER in body
        assert len(body) > LEFT_LIMIT


MAX_SOURCE_CHARS = 4000
EXPECTED_GENRE_OUTPUT_COUNT = 2


def _make_evidence_article(article_id: str, title: str, body: str) -> dict[str, Any]:
    return {
        "article_id": article_id,
        "title": title,
        "fulltext_html": f"<p>{body}</p>",
    }


def _make_long_body(marker: str, total_chars: int = 5340, marker_offset: int = 20) -> str:
    prefix = "あ" * marker_offset
    suffix_len = total_chars - len(prefix) - len(marker)
    assert suffix_len > 0
    return f"{prefix}{marker}" + ("い" * suffix_len)


async def _run_evaluator_with_evidence(
    outputs: list[dict[str, Any]],
    evidence_by_genre: dict[str, list[dict[str, Any]]],
    sample_per_job: int = 5,
) -> tuple[SummaryMetrics, list[str], list[str], list[list[str]], AsyncMock]:
    job_id = uuid4()
    db = AsyncMock()
    db.fetch_outputs.return_value = outputs

    async def fake_fetch_genre_evidence(
        _job_id: UUID, genre: str, limit: int = 5
    ) -> list[dict[str, Any]]:
        return evidence_by_genre.get(genre, [])[:limit]

    db.fetch_genre_evidence_articles.side_effect = fake_fetch_genre_evidence

    captured_prompts: list[str] = []

    def ollama_handler(request: httpx.Request) -> httpx.Response:
        payload = json.loads(request.content.decode("utf-8"))
        prompt_text = payload["prompt"]
        if "元記事:\n" in prompt_text:
            captured_prompts.append(prompt_text)
            return httpx.Response(
                200,
                json={
                    "response": json.dumps(
                        {
                            "coherence": 4,
                            "consistency": 4,
                            "fluency": 4,
                            "relevance": 4,
                            "reasoning": "ok",
                        }
                    )
                },
            )
        return httpx.Response(200, json={"response": json.dumps({"score": 4})})

    rouge = MagicMock()
    rouge.compute_batch.return_value = {
        "rouge_1_f1": 0.6,
        "rouge_2_f1": 0.5,
        "rouge_l_f1": 0.6,
    }
    faithfulness = MagicMock()
    f_res = MagicMock()
    f_res.faithfulness_score = 0.9
    f_res.hallucination_score = 0.1
    faithfulness.detect_batch.side_effect = lambda summaries, _src: [f_res for _ in summaries]

    settings = _make_judge_settings()
    async with httpx.AsyncClient(transport=httpx.MockTransport(ollama_handler)) as client:
        ollama = OllamaGateway(client=client, settings=settings)
        evaluator = SummaryEvaluator(
            ollama=ollama,
            db=db,
            settings=settings,
            thresholds=AlertThresholds(),
            weights=EvaluatorWeights(),
            rouge=rouge,
            faithfulness=faithfulness,
        )
        metrics = await evaluator.evaluate_batch([job_id], sample_per_job=sample_per_job)
        evaluator.shutdown()

    rouge_sources: list[str] = (
        list(rouge.compute_batch.call_args.args[1]) if rouge.compute_batch.called else []
    )
    faith_sources: list[list[str]] = (
        list(faithfulness.detect_batch.call_args.args[1])
        if faithfulness.detect_batch.called
        else []
    )
    return metrics, captured_prompts, rouge_sources, faith_sources, db


def _extract_article_section(prompt: str) -> str:
    return prompt.split("元記事:\n", 1)[1].split("\n\n要約:", 1)[0]


class TestSummaryEvaluatorEvidenceSelection:
    async def test_output_is_judged_on_its_own_genre_articles_only(self) -> None:
        outputs = [
            {"genre": "ai", "summary_ja": "AI分野の要約です。", "body_json": {}},
            {"genre": "space", "summary_ja": "宇宙分野の要約です。", "body_json": {}},
        ]
        evidence_by_genre = {
            "ai": [
                _make_evidence_article("ai-1", "AI記事", "AI_EVIDENCE_MARKER 日本語のAI記事本文。")
            ],
            "space": [
                _make_evidence_article(
                    "sp-1", "宇宙記事", "SPACE_EVIDENCE_MARKER 日本語の宇宙記事本文。"
                )
            ],
        }
        metrics, prompts, rouge_sources, faith_sources, _ = await _run_evaluator_with_evidence(
            outputs=outputs,
            evidence_by_genre=evidence_by_genre,
        )

        assert metrics.sample_count == EXPECTED_GENRE_OUTPUT_COUNT
        assert len(prompts) == EXPECTED_GENRE_OUTPUT_COUNT

        by_summary: dict[str, str] = {}
        for prompt in prompts:
            summary_part = prompt.split("\n\n要約:\n", 1)[1].split("\n\nJSON評価結果:", 1)[0]
            by_summary[summary_part] = _extract_article_section(prompt)

        ai_section = by_summary["AI分野の要約です。"]
        space_section = by_summary["宇宙分野の要約です。"]
        assert "AI_EVIDENCE_MARKER" in ai_section
        assert "SPACE_EVIDENCE_MARKER" not in ai_section
        assert "UNRELATED_JOB_MARKER" not in ai_section
        assert "SPACE_EVIDENCE_MARKER" in space_section
        assert "AI_EVIDENCE_MARKER" not in space_section
        assert "UNRELATED_JOB_MARKER" not in space_section

        assert len(rouge_sources) == EXPECTED_GENRE_OUTPUT_COUNT
        assert any(
            "AI_EVIDENCE_MARKER" in s and "SPACE_EVIDENCE_MARKER" not in s for s in rouge_sources
        )
        assert any(
            "SPACE_EVIDENCE_MARKER" in s and "AI_EVIDENCE_MARKER" not in s for s in rouge_sources
        )
        assert len(faith_sources) == EXPECTED_GENRE_OUTPUT_COUNT
        faith_joined = [" ".join(sents) for sents in faith_sources]
        assert any(
            "AI_EVIDENCE_MARKER" in s and "SPACE_EVIDENCE_MARKER" not in s for s in faith_joined
        )
        assert any(
            "SPACE_EVIDENCE_MARKER" in s and "AI_EVIDENCE_MARKER" not in s for s in faith_joined
        )

    async def test_five_long_articles_each_reach_the_judge(self) -> None:
        markers = [f"LONG_ART_MARKER_{i}" for i in range(5)]
        articles = [
            _make_evidence_article(f"a-{i}", f"記事{i}", _make_long_body(markers[i], 5340))
            for i in range(5)
        ]
        outputs = [{"genre": "tech", "summary_ja": "5記事の要約。", "body_json": {}}]

        metrics, prompts, rouge_sources, faith_sources, _ = await _run_evaluator_with_evidence(
            outputs=outputs,
            evidence_by_genre={"tech": articles},
        )

        assert metrics.sample_count == 1
        assert len(prompts) == 1
        article_section = _extract_article_section(prompts[0])
        assert len(article_section) <= MAX_SOURCE_CHARS
        for marker in markers:
            assert marker in article_section
            assert marker in rouge_sources[0]
            assert marker in " ".join(faith_sources[0])

    async def test_short_article_leaves_its_share_to_longer_articles(self) -> None:
        short_body = "短い記事です。"
        # Block 0 leaves unused share from the 4000-char budget to the four long articles.
        bonus_markers = [f"SHARE_BONUS_{i}" for i in range(1, 5)]
        articles = [
            _make_evidence_article("short-0", "S0", short_body),
            *[
                _make_evidence_article(
                    f"long-{i}",
                    f"L{i}",
                    _make_long_body(bonus_markers[i - 1], total_chars=5000, marker_offset=840),
                )
                for i in range(1, 5)
            ],
        ]
        outputs = [{"genre": "tech", "summary_ja": "長短混在の要約。", "body_json": {}}]

        _, prompts, rouge_sources, _, _ = await _run_evaluator_with_evidence(
            outputs=outputs,
            evidence_by_genre={"tech": articles},
        )

        article_section = _extract_article_section(prompts[0])
        assert len(article_section) <= MAX_SOURCE_CHARS
        assert short_body in article_section
        for marker in bonus_markers:
            assert marker in article_section
            assert marker in rouge_sources[0]

    async def test_output_without_evidence_is_skipped_and_never_ok(self) -> None:
        outputs = [{"genre": "missing", "summary_ja": "証拠のない要約。", "body_json": {}}]
        metrics, prompts, rouge_sources, faith_sources, _ = await _run_evaluator_with_evidence(
            outputs=outputs,
            evidence_by_genre={},
        )

        assert prompts == []
        assert rouge_sources == []
        assert faith_sources == []
        assert metrics.sample_count == 0
        assert metrics.unmeasured_output_count == 1
        assert metrics.alert_level != AlertLevel.OK

    async def test_mixed_outputs_exclude_missing_evidence_and_record_count(self) -> None:
        outputs = [
            {"genre": "ai", "summary_ja": "AIの要約。", "body_json": {}},
            {"genre": "missing", "summary_ja": "証拠なしの要約。", "body_json": {}},
        ]
        evidence_by_genre = {
            "ai": [_make_evidence_article("ai-1", "AI記事", "AI_ONLY_MARKER 本文。")],
        }

        metrics, prompts, rouge_sources, faith_sources, _ = await _run_evaluator_with_evidence(
            outputs=outputs,
            evidence_by_genre=evidence_by_genre,
        )

        assert metrics.sample_count == 1
        assert metrics.unmeasured_output_count == 1
        assert metrics.alert_level != AlertLevel.OK
        assert len(prompts) == 1
        assert "AI_ONLY_MARKER" in _extract_article_section(prompts[0])
        assert "WRONG_MARKER" not in _extract_article_section(prompts[0])
        assert len(rouge_sources) == 1
        assert len(faith_sources) == 1

    async def test_faithfulness_skips_summaries_with_a_source_in_another_language(self) -> None:
        japanese = _make_evidence_article("a-1", "図書館の記事", "図書館は開館時間を延ばす。")
        english = _make_evidence_article("a-2", "Library", "The library extends its hours.")
        outputs = [
            {"genre": genre, "summary_ja": "図書館が開館時間を延ばす。", "body_json": {}}
            for genre in ("japanese", "mixed", "english")
        ]

        metrics, prompts, rouge_sources, faith_sources, _ = await _run_evaluator_with_evidence(
            outputs=outputs,
            evidence_by_genre={
                "japanese": [japanese],
                "mixed": [japanese, english],
                "english": [english],
            },
        )

        assert faith_sources == [["Title: 図書館の記事\n図書館は開館時間を延ばす。"]]
        assert metrics.faithfulness_score == pytest.approx(0.9)
        assert metrics.faithfulness_excluded_count == len(["mixed", "english"])
        assert metrics.to_dict()["faithfulness_excluded_count"] == len(["mixed", "english"])
        assert len(prompts) == len(rouge_sources) == metrics.sample_count == len(outputs)

    async def test_faithfulness_is_unmeasured_when_every_summary_is_skipped(self) -> None:
        metrics, _, _, faith_sources, _ = await _run_evaluator_with_evidence(
            outputs=[{"genre": "ai", "summary_ja": "図書館が時間を延ばす。", "body_json": {}}],
            evidence_by_genre={
                "ai": [_make_evidence_article("a-1", "Library", "The library extends its hours.")]
            },
        )

        assert faith_sources == []
        assert metrics.faithfulness_excluded_count == 1
        assert metrics.alert_level != AlertLevel.OK

    async def test_no_outputs_at_all_is_warn_not_ok(self) -> None:
        metrics, prompts, rouge_sources, faith_sources, _ = await _run_evaluator_with_evidence(
            outputs=[],
            evidence_by_genre={},
        )

        assert prompts == []
        assert rouge_sources == []
        assert faith_sources == []
        assert metrics.sample_count == 0
        assert metrics.alert_level == AlertLevel.WARN

    async def test_all_empty_summaries_are_warn_not_ok(self) -> None:
        outputs = [
            {"genre": "ai", "summary_ja": "", "body_json": {}},
            {"genre": "tech", "summary_ja": "", "body_json": {}},
        ]
        evidence_by_genre = {
            "ai": [_make_evidence_article("ai-1", "AI記事", "AI 本文。")],
            "tech": [_make_evidence_article("t-1", "Tech記事", "Tech 本文。")],
        }

        metrics, prompts, rouge_sources, faith_sources, _ = await _run_evaluator_with_evidence(
            outputs=outputs,
            evidence_by_genre=evidence_by_genre,
        )

        assert prompts == []
        assert rouge_sources == []
        assert faith_sources == []
        assert metrics.sample_count == 0
        assert metrics.alert_level == AlertLevel.WARN

    async def test_empty_sibling_does_not_block_ok_when_another_summary_is_measured(self) -> None:
        outputs = [
            {"genre": "empty", "summary_ja": "", "body_json": {}},
            {"genre": "ai", "summary_ja": "AIの要約。", "body_json": {}},
        ]
        evidence_by_genre = {
            "ai": [_make_evidence_article("ai-1", "AI記事", "AI 本文。")],
        }

        metrics, prompts, rouge_sources, faith_sources, _ = await _run_evaluator_with_evidence(
            outputs=outputs,
            evidence_by_genre=evidence_by_genre,
        )

        assert metrics.sample_count == 1
        assert len(prompts) == 1
        assert len(rouge_sources) == 1
        assert len(faith_sources) == 1
        assert metrics.alert_level == AlertLevel.OK

    async def test_blank_evidence_rows_are_treated_as_missing_evidence(self) -> None:
        outputs = [{"genre": "blank", "summary_ja": "空根拠の要約。", "body_json": {}}]
        evidence_by_genre = {
            "blank": [
                {"article_id": "b-1", "title": "", "fulltext_html": "<p>   </p>"},
                {
                    "article_id": "b-2",
                    "title": "   ",
                    "fulltext_html": "<script>alert(1)</script><div><br/></div>",
                },
                {"article_id": "b-3", "title": None, "fulltext_html": ""},
            ]
        }

        metrics, prompts, rouge_sources, faith_sources, _ = await _run_evaluator_with_evidence(
            outputs=outputs,
            evidence_by_genre=evidence_by_genre,
        )

        assert prompts == []
        assert rouge_sources == []
        assert faith_sources == []
        assert metrics.sample_count == 0
        assert metrics.unmeasured_output_count == 1
        assert metrics.alert_level != AlertLevel.OK

    async def test_blank_evidence_rows_are_skipped_without_dropping_usable_articles(self) -> None:
        outputs = [{"genre": "mixed", "summary_ja": "混在根拠の要約。", "body_json": {}}]
        evidence_by_genre = {
            "mixed": [
                {"article_id": "b-1", "title": "", "fulltext_html": "<p> </p>"},
                {"article_id": "u-1", "title": "Title Only の見出し", "fulltext_html": ""},
                {
                    "article_id": "u-2",
                    "title": "",
                    "fulltext_html": "<p>BODY_ONLY_MARKER の本文</p>",
                },
            ]
        }

        metrics, prompts, rouge_sources, faith_sources, _ = await _run_evaluator_with_evidence(
            outputs=outputs,
            evidence_by_genre=evidence_by_genre,
        )

        assert metrics.sample_count == 1
        assert metrics.unmeasured_output_count == 0
        article_section = _extract_article_section(prompts[0])
        assert "Title Only" in article_section
        assert "BODY_ONLY_MARKER" in article_section
        assert article_section.count("Title:") == EXPECTED_GENRE_OUTPUT_COUNT
        assert len(rouge_sources) == 1
        assert len(faith_sources) == 1


class TestSummaryEvaluatorRedundancy:
    async def test_outputs_with_fewer_than_two_non_empty_bullets_are_excluded_from_average(
        self,
        summary_evaluator: SummaryEvaluator,
        mock_db: AsyncMock,
    ) -> None:
        mock_db.fetch_outputs.return_value = [
            {
                "genre": "ai",
                "summary_ja": "要約A",
                "body_json": {
                    "bullets": [
                        {"text": "同じ内容の箇条書きです。"},
                        {"text": "同じ内容の箇条書きです。"},
                    ]
                },
            },
            {
                "genre": "tech",
                "summary_ja": "要約B",
                "body_json": {"bullets": ["一件だけ", "   ", ""]},
            },
            {
                "genre": "sci",
                "summary_ja": "要約C",
                "body_json": {"bullets": [{"text": "一件だけ"}, {"text": "  "}]},
            },
            {
                "genre": "fin",
                "summary_ja": "要約D",
                "body_json": {"bullets": ["", "   "]},
            },
        ]
        mock_db.fetch_genre_evidence_articles.return_value = [SAMPLE_ARTICLE]

        def fake_compute(bullets: list[str], lang: str | None = None) -> float:
            del lang
            non_empty = [b for b in bullets if b and b.strip()]
            return 1.0 if len(non_empty) >= EXPECTED_GENRE_OUTPUT_COUNT else 0.0

        compute_mock = MagicMock(side_effect=fake_compute)
        summary_evaluator._redundancy.compute = compute_mock

        result = await summary_evaluator.evaluate_batch([uuid4()])

        assert compute_mock.call_count == 1
        assert result.redundancy_score == pytest.approx(1.0, abs=1e-6)
