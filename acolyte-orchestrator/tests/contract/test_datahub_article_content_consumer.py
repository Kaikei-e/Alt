"""Consumer contract test for acolyte-orchestrator -> alt-data-hub.

Pins the GetArticleContentByID request and response the Hydrator relies on to
read an article's full body. The generated Connect client speaks the JSON wire
format (proto_json=True), so the pact is a plain JSON POST.

Run with:
    cd acolyte-orchestrator && uv run pytest tests/contract/ -v --no-cov
"""

from __future__ import annotations

import json
from pathlib import Path
from typing import TYPE_CHECKING
from uuid import UUID

import pytest
from pact import Pact, match
from pyqwest import Client

from acolyte.gateway.datahub_article_content_gw import DataHubArticleContentGateway
from acolyte.gen.proto.services.datahub.v1.datahub_connect import DataHubServiceClient

if TYPE_CHECKING:
    from collections.abc import Iterator

PACT_DIR = Path(__file__).resolve().parent.parent.parent.parent / "pacts"

ARTICLE_ID = "6f1a2f7e-1f1e-4c2a-9a3e-5b6c7d8e9f01"
USER_ID = UUID("11111111-2222-3333-4444-555555555555")
PATH = "/services.datahub.v1.DataHubService/GetArticleContentByID"
UUID_REGEX = r"^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$"


class _StaticClientFactory:
    def __init__(self, base_url: str) -> None:
        # The production client gzips request bodies; the Pact mock cannot read
        # a compressed body, so the request is sent uncompressed here. The JSON
        # document is identical either way.
        self._client = DataHubServiceClient(base_url, proto_json=True, send_compression=None, http_client=Client())

    def get(self) -> DataHubServiceClient:
        return self._client


@pytest.fixture(scope="module")
def pact_server() -> Iterator[str]:
    pact = Pact("acolyte-orchestrator", "alt-data-hub")
    (
        pact.upon_receiving("a GetArticleContentByID request from acolyte-orchestrator")
        .given("alt-data-hub has the article for the user")
        .with_request("POST", PATH)
        .with_header("Content-Type", "application/json")
        .with_body(json.dumps({"articleId": ARTICLE_ID, "userId": str(USER_ID)}), "application/json")
        .will_respond_with(200)
        .with_body(
            {
                "article": {
                    "id": match.regex(ARTICLE_ID, regex=UUID_REGEX),
                    "title": match.string("Example"),
                    "content": match.string("<p>body text</p>"),
                    "url": match.string("https://example.com/post"),
                }
            },
            "application/json",
        )
    )
    with pact.serve() as srv:
        yield str(srv.url)
    pact.write_file(str(PACT_DIR), overwrite=True)


@pytest.mark.asyncio
async def test_get_article_content_by_id(pact_server: str) -> None:
    gateway = DataHubArticleContentGateway(_StaticClientFactory(pact_server))  # type: ignore[bad-argument-type]

    content = await gateway.fetch_content(ARTICLE_ID, USER_ID)

    assert content.article_id == ARTICLE_ID
    assert content.title
    assert content.body
    assert content.url == "https://example.com/post"
