"""Report generation always has an article-content source wired in."""

from __future__ import annotations

from unittest.mock import AsyncMock

import pytest

import main as main_module
from acolyte.gateway.datahub_article_content_gw import DataHubArticleContentGateway


def test_article_content_is_wired_regardless_of_the_notification_switch() -> None:
    assert isinstance(main_module._article_content_gw, DataHubArticleContentGateway)
    assert main_module._article_content_gw._client_factory is main_module._datahub_client_factory


def test_the_graph_is_built_with_the_article_content_source() -> None:
    graph = main_module._compile_graph()

    assert "hydrator" in graph.get_graph().nodes


@pytest.mark.asyncio
async def test_the_client_certificate_is_read_only_after_enrollment(monkeypatch: pytest.MonkeyPatch) -> None:
    order: list[str] = []

    async def fake_enrollment(_service: str) -> None:
        order.append("enrollment")

    monkeypatch.setattr(main_module, "start_enrollment", fake_enrollment)
    monkeypatch.setattr(main_module._datahub_client_factory, "open", lambda: order.append("open"))
    monkeypatch.setattr(main_module.settings, "checkpoint_enabled", False)
    monkeypatch.setattr(main_module._pool, "open", AsyncMock())
    monkeypatch.setattr(main_module._pool, "close", AsyncMock())
    monkeypatch.setattr(main_module._http_client, "aclose", AsyncMock())
    monkeypatch.setattr(main_module._job_queue, "list_running_runs", AsyncMock(return_value=[]))
    monkeypatch.setattr(main_module._report_repo, "backfill_owners", AsyncMock(return_value=0))

    app = main_module.create_app()
    async with app.router.lifespan_context(app):
        pass

    assert order == ["enrollment", "open"]


@pytest.mark.asyncio
async def test_unreadable_certificate_fails_startup(monkeypatch: pytest.MonkeyPatch) -> None:
    def unreadable() -> None:
        raise FileNotFoundError

    monkeypatch.setattr(main_module, "start_enrollment", AsyncMock(return_value=None))
    monkeypatch.setattr(main_module._datahub_client_factory, "open", unreadable)
    monkeypatch.setattr(main_module.settings, "checkpoint_enabled", False)
    monkeypatch.setattr(main_module._pool, "open", AsyncMock())
    monkeypatch.setattr(main_module._pool, "close", AsyncMock())
    monkeypatch.setattr(main_module._http_client, "aclose", AsyncMock())
    monkeypatch.setattr(main_module._job_queue, "list_running_runs", AsyncMock(return_value=[]))
    monkeypatch.setattr(main_module._report_repo, "backfill_owners", AsyncMock(return_value=0))

    app = main_module.create_app()
    with pytest.raises(FileNotFoundError):
        async with app.router.lifespan_context(app):
            pass
