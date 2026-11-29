"""Consumer contract tests for acolyte-orchestrator → news-creator.

Verifies that acolyte-orchestrator's expectations of the news-creator
LLM generation API are documented as Pact contracts.

Run with:
    cd acolyte-orchestrator && uv run pytest tests/contract/ -v --no-cov
"""

from __future__ import annotations

import asyncio
import json
from http import HTTPStatus
from pathlib import Path
from typing import TYPE_CHECKING

import httpx
import pytest
from pact import Pact, match

from acolyte.gateway.news_creator_rerank_gw import NewsCreatorRerankGateway

if TYPE_CHECKING:
    from collections.abc import Iterator

PACT_DIR = Path(__file__).resolve().parent.parent.parent.parent / "pacts"

# Content must be >=100 chars to pass news-creator's SummarizeRequest guard
# (see news-creator/app/news_creator/handler/summarize_handler.py:68-74).
_REPORT_PROMPT = (
    "Generate an executive summary for the weekly technology briefing. "
    "Cover AI research breakthroughs, notable infrastructure incidents, and security advisories. "
    "Highlight trends readers should watch next quarter."
)
_SECTION_PROMPT = (
    "Write a market-trends section analysing venture funding flows, the latest GPU supply "
    "dynamics, and what that means for inference costs for small operators over the next six months."
)


_RERANK_REQUEST = {
    "query": "Example Corp",
    "candidates": [
        "Example Corp opens a plant\nExample Corp announced a new plant in 2026.",
        "Weather outlook for the weekend",
    ],
}


def _news_creator_response(summary: str) -> dict:
    """Mirror news-creator's SummarizeResponse shape using type matchers.

    Keep this in sync with news-creator/app/news_creator/domain/models.py::SummarizeResponse.
    Matchers assert the shape without pinning the provider's canned values so
    the provider can freely return different strings/integers in its test fixtures.
    """
    return {
        "success": match.boolean(True),
        "article_id": match.string("acolyte-gen"),
        "summary": match.string(summary),
        "model": match.string("gemma4-e4b-12k"),
        "prompt_tokens": match.integer(120),
        "completion_tokens": match.integer(200),
        "total_duration_ms": match.decimal(1234.5),
    }


def _generation_request(prompt: str) -> dict:
    return {"content": prompt, "article_id": "acolyte-gen", "priority": "low", "stream": False}


@pytest.fixture(scope="module")
def pact_server() -> Iterator[str]:
    """Module-scoped Pact mock server holding every news-creator interaction, written once."""
    pact = Pact("acolyte-orchestrator", "news-creator")
    (
        pact.upon_receiving("a text generation request for report writing")
        .given("news-creator is ready with a loaded model")
        .with_request("POST", "/api/v1/summarize")
        .with_body(json.dumps(_generation_request(_REPORT_PROMPT)), "application/json")
        .will_respond_with(200)
        .with_body(
            _news_creator_response("This week saw significant developments in AI..."),
            "application/json",
        )
    )
    (
        pact.upon_receiving("a non-streaming generation request")
        .given("news-creator is ready")
        .with_request("POST", "/api/v1/summarize")
        .with_body(json.dumps(_generation_request(_SECTION_PROMPT)), "application/json")
        .will_respond_with(200)
        .with_body(
            _news_creator_response("Market trends indicate..."),
            "application/json",
        )
    )
    (
        pact.upon_receiving("a request to score report candidates against a subject")
        .given("the rerank model is loaded")
        .with_request("POST", "/v1/rerank")
        .with_body(json.dumps(_RERANK_REQUEST), "application/json")
        .will_respond_with(200)
        .with_body(
            {
                "results": [
                    {"index": match.integer(0), "score": match.decimal(0.93)},
                    {"index": match.integer(1), "score": match.decimal(0.02)},
                ],
            },
            "application/json",
        )
    )

    with pact.serve() as srv:
        yield str(srv.url).rstrip("/")
        # Written before the server verifies that every interaction was requested, so a
        # partial selection still leaves the full set on disk (and then fails the session).
        pact.write_file(str(PACT_DIR), overwrite=True)


def test_generate_text(pact_server: str) -> None:
    """Verify contract for POST /api/v1/summarize (text generation)."""
    resp = httpx.post(f"{pact_server}/api/v1/summarize", json=_generation_request(_REPORT_PROMPT))

    assert resp.status_code == HTTPStatus.OK
    data = resp.json()
    assert isinstance(data["summary"], str)
    assert data["summary"]
    assert isinstance(data["model"], str)
    assert isinstance(data["completion_tokens"], int)


def test_generate_text_with_streaming_disabled(pact_server: str) -> None:
    """Verify contract for non-streaming summarization."""
    resp = httpx.post(f"{pact_server}/api/v1/summarize", json=_generation_request(_SECTION_PROMPT))

    assert resp.status_code == HTTPStatus.OK
    data = resp.json()
    assert isinstance(data["summary"], str)
    assert data["summary"]
    assert data["success"] is True


def test_rerank_candidates_through_the_gateway(pact_server: str) -> None:
    """Verify contract for POST /v1/rerank as NewsCreatorRerankGateway sends and reads it."""
    gateway = NewsCreatorRerankGateway(
        httpx.AsyncClient(),
        url=pact_server,
        batch_size=len(_RERANK_REQUEST["candidates"]),
        timeout_s=10.0,
        max_concurrency=1,
    )

    scores = asyncio.run(gateway.score(_RERANK_REQUEST["query"], _RERANK_REQUEST["candidates"]))

    assert scores == [pytest.approx(0.93), pytest.approx(0.02)]
