"""NewsCreatorRerankGateway: batching, ordering and strict response validation."""

from __future__ import annotations

import asyncio
import json

import httpx
import pytest

from acolyte.gateway.news_creator_rerank_gw import NewsCreatorRerankGateway
from acolyte.port.relevance_scorer import RelevanceScoringError

BATCH_SIZE = 8
CANDIDATES = 20
FAILING_BATCH = 2
PARALLEL_SLOTS = 2


def _gateway(
    transport: httpx.AsyncBaseTransport | None = None,
    *,
    batch_size: int = BATCH_SIZE,
    timeout_s: float = 60.0,
    max_concurrency: int = 1,
) -> NewsCreatorRerankGateway:
    return NewsCreatorRerankGateway(
        httpx.AsyncClient(transport=transport),
        url="https://news-creator.test:9443",
        batch_size=batch_size,
        timeout_s=timeout_s,
        max_concurrency=max_concurrency,
    )


def _echo_scores(request: httpx.Request) -> httpx.Response:
    body = json.loads(request.content)
    results = [{"index": i, "score": round(0.5 + i / 1000, 3)} for i in range(len(body["candidates"]))]
    results.reverse()  # the endpoint returns results sorted by score
    return httpx.Response(200, json={"results": results, "model": "m", "processing_time_ms": 1.0})


@pytest.mark.asyncio
async def test_scores_come_back_in_candidate_order() -> None:
    seen: list[httpx.Request] = []

    def handler(request: httpx.Request) -> httpx.Response:
        seen.append(request)
        return _echo_scores(request)

    scores = await _gateway(httpx.MockTransport(handler)).score("Example Corp", ["a", "b", "c"])

    assert scores == [0.5, 0.501, 0.502]
    assert str(seen[0].url) == "https://news-creator.test:9443/v1/rerank"
    assert json.loads(seen[0].content) == {"query": "Example Corp", "candidates": ["a", "b", "c"]}


@pytest.mark.asyncio
async def test_more_candidates_than_the_batch_size_are_sent_in_batches_and_merged_in_order() -> None:
    sizes: list[int] = []

    def handler(request: httpx.Request) -> httpx.Response:
        sizes.append(len(json.loads(request.content)["candidates"]))
        return _echo_scores(request)

    scores = await _gateway(httpx.MockTransport(handler)).score("q", [f"c{i}" for i in range(CANDIDATES)])

    assert sizes == [8, 8, 4]
    assert len(scores) == CANDIDATES
    assert scores[BATCH_SIZE] == pytest.approx(0.5)  # first candidate of the second batch restarts at index 0


@pytest.mark.asyncio
async def test_no_candidates_make_no_request() -> None:
    def handler(request: httpx.Request) -> httpx.Response:
        raise AssertionError(request)

    assert await _gateway(httpx.MockTransport(handler)).score("q", []) == []


@pytest.mark.asyncio
@pytest.mark.parametrize(
    "response",
    [
        httpx.Response(500, text="boom"),
        httpx.Response(401, text="unauthenticated peer"),
        httpx.Response(200, text="not json"),
        httpx.Response(200, json={"results": [{"index": 0, "score": 0.5}], "model": "m"}),
        httpx.Response(200, json={"results": [{"index": 0, "score": 0.5}, {"index": 0, "score": 0.4}], "model": "m"}),
        httpx.Response(200, json={"results": [{"index": 0, "score": 0.5}, {"index": 5, "score": 0.4}], "model": "m"}),
        httpx.Response(200, json={"results": [{"index": 0, "score": 1.5}, {"index": 1, "score": 0.4}], "model": "m"}),
        httpx.Response(200, json={"results": [{"index": 0}, {"index": 1, "score": 0.4}], "model": "m"}),
        httpx.Response(200, json={"model": "m"}),
    ],
)
async def test_an_unusable_response_is_an_error_never_a_default_score(response: httpx.Response) -> None:
    gateway = _gateway(httpx.MockTransport(lambda _request: response))
    with pytest.raises(RelevanceScoringError):
        await gateway.score("q", ["a", "b"])


@pytest.mark.asyncio
async def test_transport_failure_and_timeout_are_errors() -> None:
    def refuse(request: httpx.Request) -> httpx.Response:
        raise httpx.ConnectError("refused", request=request)

    def stall(request: httpx.Request) -> httpx.Response:
        raise httpx.ReadTimeout("slow", request=request)

    for handler in (refuse, stall):
        with pytest.raises(RelevanceScoringError):
            await _gateway(httpx.MockTransport(handler)).score("q", ["a"])


@pytest.mark.asyncio
async def test_the_configured_timeout_is_applied_per_request() -> None:
    timeouts: list[object] = []

    def handler(request: httpx.Request) -> httpx.Response:
        timeouts.append(request.extensions["timeout"])
        return _echo_scores(request)

    await _gateway(httpx.MockTransport(handler), timeout_s=12.5).score("q", ["a"])

    assert timeouts == [{"connect": 12.5, "read": 12.5, "write": 12.5, "pool": 12.5}]


@pytest.mark.asyncio
@pytest.mark.parametrize(
    "body", [{"results": None}, {"results": {"index": 0}}, {"results": "x"}, ["not", "an", "object"]]
)
async def test_a_response_of_the_wrong_shape_is_a_scoring_error_not_a_crash(body: object) -> None:
    gateway = _gateway(httpx.MockTransport(lambda _request: httpx.Response(200, json=body)))

    with pytest.raises(RelevanceScoringError):
        await gateway.score("q", ["a", "b"])


@pytest.mark.asyncio
async def test_a_timeout_message_names_the_exception_type() -> None:
    def stall(request: httpx.Request) -> httpx.Response:
        raise httpx.ReadTimeout("", request=request)

    with pytest.raises(RelevanceScoringError, match="ReadTimeout"):
        await _gateway(httpx.MockTransport(stall)).score("q", ["a"])


@pytest.mark.asyncio
async def test_a_failing_batch_stops_the_remaining_batches() -> None:
    sizes: list[int] = []

    def handler(request: httpx.Request) -> httpx.Response:
        sizes.append(len(json.loads(request.content)["candidates"]))
        return httpx.Response(500) if len(sizes) == FAILING_BATCH else _echo_scores(request)

    with pytest.raises(RelevanceScoringError):
        await _gateway(httpx.MockTransport(handler)).score("q", [f"c{i}" for i in range(CANDIDATES)])

    assert sizes == [BATCH_SIZE, BATCH_SIZE]


async def _peak_concurrency(max_concurrency: int, callers: int) -> int:
    in_flight = 0
    peak = 0

    async def handler(request: httpx.Request) -> httpx.Response:
        nonlocal in_flight, peak
        in_flight += 1
        peak = max(peak, in_flight)
        await asyncio.sleep(0.01)
        in_flight -= 1
        return _echo_scores(request)

    gateway = _gateway(httpx.MockTransport(handler), max_concurrency=max_concurrency)
    await asyncio.gather(*(gateway.score("q", ["a", "b"]) for _ in range(callers)))
    return peak


@pytest.mark.asyncio
async def test_one_request_at_a_time_across_overlapping_runs_by_default() -> None:
    assert await _peak_concurrency(1, callers=4) == 1


@pytest.mark.asyncio
async def test_the_concurrency_limit_is_configurable() -> None:
    assert await _peak_concurrency(PARALLEL_SLOTS, callers=4) == PARALLEL_SLOTS
