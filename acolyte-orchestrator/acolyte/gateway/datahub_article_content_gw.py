"""ArticleContentPort over alt-data-hub's GetArticleContentByID."""

from __future__ import annotations

from typing import TYPE_CHECKING

from connectrpc.errors import ConnectError

from acolyte.gen.proto.services.datahub.v1 import datahub_pb2
from acolyte.port.article_content import ArticleContent, ArticleContentError

if TYPE_CHECKING:
    from uuid import UUID

    from acolyte.driver.datahub_client import DataHubClientFactory


class DataHubArticleContentGateway:
    def __init__(self, client_factory: DataHubClientFactory) -> None:
        self._client_factory = client_factory

    async def fetch_content(self, article_id: str, user_id: UUID) -> ArticleContent:
        request = datahub_pb2.GetArticleContentByIDRequest(article_id=article_id, user_id=str(user_id))
        try:
            response = await self._client_factory.get().get_article_content_by_i_d(request)
        except ConnectError as exc:
            raise ArticleContentError(article_id, exc) from exc
        if not response.HasField("article"):
            raise ArticleContentError(article_id, "no article returned for this user")
        article = response.article
        return ArticleContent(article_id=article.id, title=article.title, body=article.content, url=article.url)
