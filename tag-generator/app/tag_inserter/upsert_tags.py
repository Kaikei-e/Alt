"""Type definitions used by tag insertion ports."""

from typing import NotRequired, TypedDict


class DatabaseError(Exception):
    """Custom exception for database-related errors."""

    pass


class BatchResult(TypedDict):
    success: bool
    processed_articles: int
    failed_articles: int
    errors: list[str]
    message: str | None
    skipped_articles: NotRequired[int]
    skipped_reasons: NotRequired[dict[str, int]]
