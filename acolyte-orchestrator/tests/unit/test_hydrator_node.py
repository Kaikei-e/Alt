"""Unit tests for the hydrator node: full article text from alt-data-hub."""

from __future__ import annotations

import asyncio
from uuid import UUID, uuid4

import pytest
from structlog.testing import capture_logs

from acolyte.domain.source_map import SourceMap
from acolyte.port.article_content import ArticleContent
from acolyte.usecase.graph.nodes.hydrator_node import HydratorNode
from tests.fake_article_content import FakeArticleContent

MAX_BODY_CHARS = 100
USER_ID = uuid4()
MAX_CONCURRENCY = 3


def _node(content: FakeArticleContent, *, max_body_chars: int = MAX_BODY_CHARS) -> HydratorNode:
    return HydratorNode(content, max_body_chars=max_body_chars, concurrency=2)


def _article(article_id: str) -> dict:
    return {"type": "article", "id": article_id, "title": article_id, "score": 0.9}


@pytest.mark.asyncio
async def test_fetches_bodies_for_the_acting_user_and_strips_html() -> None:
    content = FakeArticleContent({"art-1": "<p>Body one.</p>", "art-2": "<div>Body two.</div>"})

    result = await _node(content)(
        {"user_id": USER_ID, "curated_by_section": {"s": [_article("art-1"), _article("art-2")]}}
    )

    assert result["hydrated_evidence"] == {"art-1": "Body one.", "art-2": "Body two."}
    assert {uid for _, uid in content.calls} == {USER_ID}


@pytest.mark.asyncio
async def test_body_is_capped_after_html_is_stripped() -> None:
    content = FakeArticleContent({"art-1": "<p>" + "a" * 1000 + "</p>"})

    result = await _node(content)({"user_id": USER_ID, "curated_by_section": {"s": [_article("art-1")]}})

    assert len(result["hydrated_evidence"]["art-1"]) == MAX_BODY_CHARS


@pytest.mark.asyncio
async def test_same_article_in_two_sections_is_fetched_once() -> None:
    content = FakeArticleContent({"art-1": "Body."})

    await _node(content)(
        {"user_id": USER_ID, "curated_by_section": {"a": [_article("art-1")], "b": [_article("art-1")]}}
    )

    assert [aid for aid, _ in content.calls] == ["art-1"]


@pytest.mark.asyncio
async def test_recaps_are_not_fetched() -> None:
    content = FakeArticleContent({"art-1": "Body."})

    result = await _node(content)(
        {
            "user_id": USER_ID,
            "curated_by_section": {"s": [_article("art-1"), {"type": "recap", "id": "recap-1", "title": "R"}]},
        }
    )

    assert list(result["hydrated_evidence"]) == ["art-1"]


@pytest.mark.asyncio
async def test_article_links_are_recorded_under_the_short_ids_already_given() -> None:
    sources = SourceMap()
    for article_id in ("art-1", "art-2", "art-3"):
        sources.register(article_id, f"Title {article_id}", published_at="2026-11-03T00:00:00Z")
    content = FakeArticleContent(
        {"art-1": "Body.", "art-3": "Body."},
        failing={"art-2"},
        urls={"art-1": "https://example.com/1", "art-3": "https://example.com/3"},
    )
    evidence = [_article("art-3"), _article("art-2"), _article("art-1")]

    result = await _node(content)(
        {"user_id": USER_ID, "curated_by_section": {"s": evidence}, "source_map": sources.to_dict()}
    )

    entries = SourceMap.from_dict(result["source_map"]).all_entries()
    assert [(e.short_id, e.source_id, e.url) for e in entries] == [
        ("S1", "art-1", "https://example.com/1"),
        ("S2", "art-2", ""),
        ("S3", "art-3", "https://example.com/3"),
    ]
    assert {(e.title, e.published_at) for e in entries if e.source_id == "art-1"} == {
        ("Title art-1", "2026-11-03T00:00:00Z")
    }


@pytest.mark.asyncio
async def test_failed_article_is_removed_from_evidence_and_logged() -> None:
    content = FakeArticleContent({"art-1": "Body."}, failing={"art-2"})
    state = {
        "user_id": USER_ID,
        "curated_by_section": {"s": [_article("art-1"), _article("art-2")]},
        "curated": [_article("art-1"), _article("art-2")],
    }

    with capture_logs() as logs:
        result = await _node(content)(state)

    assert list(result["hydrated_evidence"]) == ["art-1"]
    assert [i["id"] for i in result["curated_by_section"]["s"]] == ["art-1"]
    assert [i["id"] for i in result["curated"]] == ["art-1"]
    failed = [e for e in logs if e["event"] == "article_hydrate_failed"]
    assert [e["article_id"] for e in failed] == ["art-2"]
    assert failed[0]["log_level"] == "warning"


@pytest.mark.asyncio
async def test_article_with_empty_text_is_removed_and_logged() -> None:
    content = FakeArticleContent({"art-1": "Body.", "art-2": "<p>  </p>"})

    with capture_logs() as logs:
        result = await _node(content)(
            {"user_id": USER_ID, "curated_by_section": {"s": [_article("art-1"), _article("art-2")]}}
        )

    assert list(result["hydrated_evidence"]) == ["art-1"]
    (failed,) = [e for e in logs if e["event"] == "article_hydrate_failed"]
    assert failed["article_id"] == "art-2"
    assert failed["raw_chars"] == len("<p>  </p>")
    assert "empty" in failed["reason"]


@pytest.mark.asyncio
async def test_when_every_fetch_fails_the_evidence_is_left_for_the_guard() -> None:
    content = FakeArticleContent(failing={"art-1", "art-2"})
    state = {"user_id": USER_ID, "curated_by_section": {"s": [_article("art-1"), _article("art-2")]}}

    result = await _node(content)(state)

    assert result == {"hydrated_evidence": {}}


@pytest.mark.asyncio
async def test_no_articles_means_no_fetch_and_no_user_requirement() -> None:
    content = FakeArticleContent()

    result = await _node(content)({"curated_by_section": {}})

    assert result == {"hydrated_evidence": {}}
    assert content.calls == []


@pytest.mark.asyncio
async def test_missing_user_id_is_an_error_not_a_skip() -> None:
    content = FakeArticleContent({"art-1": "Body."})

    with pytest.raises(TypeError, match="user_id"):
        await _node(content)({"curated_by_section": {"s": [_article("art-1")]}})


@pytest.mark.asyncio
async def test_falls_back_to_flat_curated_list() -> None:
    content = FakeArticleContent({"art-1": "Body."})

    result = await _node(content)({"user_id": USER_ID, "curated": [_article("art-1")]})

    assert result["hydrated_evidence"] == {"art-1": "Body."}


@pytest.mark.asyncio
async def test_body_over_the_cap_is_cut_at_a_sentence_and_the_cut_is_logged() -> None:
    body = "<p>" + "First sentence here. " + "Second sentence here. " + "Third sentence goes on and on." + "</p>"
    content = FakeArticleContent({"art-1": body})

    with capture_logs() as logs:
        result = await _node(content, max_body_chars=50)(
            {"user_id": USER_ID, "curated_by_section": {"s": [_article("art-1")]}}
        )

    assert result["hydrated_evidence"]["art-1"] == "First sentence here. Second sentence here."
    (cut,) = [e for e in logs if e["event"] == "article_body_truncated"]
    assert cut["article_id"] == "art-1"
    assert cut["kept_chars"] == len("First sentence here. Second sentence here.")
    assert cut["original_chars"] > cut["kept_chars"]


class _SlowContent(FakeArticleContent):
    def __init__(self, bodies: dict[str, str]) -> None:
        super().__init__(bodies)
        self.in_flight = 0
        self.max_in_flight = 0

    async def fetch_content(self, article_id: str, user_id: UUID) -> ArticleContent:
        self.in_flight += 1
        self.max_in_flight = max(self.max_in_flight, self.in_flight)
        try:
            await asyncio.sleep(0.01)
            return await super().fetch_content(article_id, user_id)
        finally:
            self.in_flight -= 1


@pytest.mark.asyncio
async def test_fetch_concurrency_is_bounded() -> None:
    ids = [f"art-{i}" for i in range(8)]
    content = _SlowContent(dict.fromkeys(ids, "Body."))
    node = HydratorNode(content, max_body_chars=MAX_BODY_CHARS, concurrency=MAX_CONCURRENCY)

    result = await node({"user_id": USER_ID, "curated_by_section": {"s": [_article(i) for i in ids]}})

    assert len(result["hydrated_evidence"]) == len(ids)
    assert content.max_in_flight == MAX_CONCURRENCY
