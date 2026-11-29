"""Article content port — full article text for the evidence pipeline."""

from __future__ import annotations

from dataclasses import dataclass
from typing import TYPE_CHECKING, Protocol

if TYPE_CHECKING:
    from uuid import UUID


class ArticleContentError(Exception):
    """An article's content could not be read for the acting user."""

    def __init__(self, article_id: str, detail: Exception | str) -> None:
        self.article_id = article_id
        super().__init__(f"article content unavailable for {article_id}: {detail}")


@dataclass(frozen=True)
class ArticleContent:
    """Raw article content; ``body`` is HTML as stored."""

    article_id: str
    title: str
    body: str
    url: str


class ArticleContentPort(Protocol):
    async def fetch_content(self, article_id: str, user_id: UUID) -> ArticleContent: ...
