"""DataHubArticleContentGateway maps GetArticleContentByID onto ArticleContentPort."""

from __future__ import annotations

from uuid import UUID

import pytest
from connectrpc.code import Code
from connectrpc.errors import ConnectError

from acolyte.gateway.datahub_article_content_gw import DataHubArticleContentGateway
from acolyte.gen.proto.services.datahub.v1 import datahub_pb2
from acolyte.port.article_content import ArticleContentError

USER = UUID("11111111-2222-3333-4444-555555555555")


class _FakeClient:
    def __init__(
        self, *, response: datahub_pb2.GetArticleContentByIDResponse | None = None, error: Exception | None = None
    ) -> None:
        self.requests: list[datahub_pb2.GetArticleContentByIDRequest] = []
        self._response = response
        self._error = error

    async def get_article_content_by_i_d(
        self, request: datahub_pb2.GetArticleContentByIDRequest, **_: object
    ) -> datahub_pb2.GetArticleContentByIDResponse:
        self.requests.append(request)
        if self._error is not None:
            raise self._error
        assert self._response is not None
        return self._response


class _FakeFactory:
    def __init__(self, client: _FakeClient) -> None:
        self._client = client

    def get(self) -> _FakeClient:
        return self._client


def _gateway(client: _FakeClient) -> DataHubArticleContentGateway:
    return DataHubArticleContentGateway(_FakeFactory(client))  # type: ignore[arg-type]


@pytest.mark.asyncio
async def test_maps_request_and_response() -> None:
    response = datahub_pb2.GetArticleContentByIDResponse(
        article=datahub_pb2.ArticleContent(
            id="a-1", title="Example", content="<p>Body</p>", url="https://example.com/a"
        )
    )
    client = _FakeClient(response=response)

    content = await _gateway(client).fetch_content("a-1", USER)

    (request,) = client.requests
    assert request.article_id == "a-1"
    assert request.user_id == str(USER)
    assert (content.article_id, content.title, content.body, content.url) == (
        "a-1",
        "Example",
        "<p>Body</p>",
        "https://example.com/a",
    )


@pytest.mark.asyncio
async def test_unset_article_is_an_error() -> None:
    client = _FakeClient(response=datahub_pb2.GetArticleContentByIDResponse())

    with pytest.raises(ArticleContentError, match="a-1"):
        await _gateway(client).fetch_content("a-1", USER)


@pytest.mark.asyncio
async def test_upstream_error_is_wrapped() -> None:
    client = _FakeClient(error=ConnectError(Code.PERMISSION_DENIED, "peer not allowed"))

    with pytest.raises(ArticleContentError, match="a-1"):
        await _gateway(client).fetch_content("a-1", USER)
