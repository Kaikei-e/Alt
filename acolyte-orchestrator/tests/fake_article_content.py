"""In-memory ArticleContentPort for tests."""

from __future__ import annotations

from typing import TYPE_CHECKING

from acolyte.port.article_content import ArticleContent, ArticleContentError

if TYPE_CHECKING:
    from uuid import UUID


class FakeArticleContent:
    """Serves bodies from a dict; ids in ``failing`` raise like a failed upstream call."""

    def __init__(
        self,
        bodies: dict[str, str] | None = None,
        *,
        failing: set[str] | None = None,
        urls: dict[str, str] | None = None,
    ) -> None:
        self.bodies = dict(bodies or {})
        self.urls = dict(urls or {})
        self.failing = set(failing or ())
        self.calls: list[tuple[str, UUID]] = []

    async def fetch_content(self, article_id: str, user_id: UUID) -> ArticleContent:
        self.calls.append((article_id, user_id))
        if article_id in self.failing or article_id not in self.bodies:
            raise ArticleContentError(article_id, "not available")
        return ArticleContent(
            article_id=article_id,
            title=f"title-{article_id}",
            body=self.bodies[article_id],
            url=self.urls.get(article_id, ""),
        )
