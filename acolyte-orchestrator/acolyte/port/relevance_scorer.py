"""Relevance scorer port — scores candidate texts against a query."""

from __future__ import annotations

from typing import Protocol


class RelevanceScoringError(Exception):
    """The scorer could not produce a usable score for every candidate."""

    def __init__(self, detail: Exception | str) -> None:
        shown = f"{type(detail).__name__}: {detail}" if isinstance(detail, Exception) else detail
        super().__init__(f"relevance scoring failed: {shown}")

    @classmethod
    def status(cls, code: int) -> RelevanceScoringError:
        return cls(f"status {code}")

    @classmethod
    def malformed(cls, item: object) -> RelevanceScoringError:
        return cls(f"malformed result {item!r}")

    @classmethod
    def bad_index(cls, index: object, candidates: int) -> RelevanceScoringError:
        return cls(f"unexpected result index {index!r} for {candidates} candidates")

    @classmethod
    def bad_score(cls, score: float) -> RelevanceScoringError:
        return cls(f"score {score!r} outside [0, 1]")

    @classmethod
    def stale_evidence(cls, count: int) -> RelevanceScoringError:
        return cls(
            f"{count} evidence items carry no search snippet (written by an older version); "
            "start a new run instead of resuming this one"
        )

    @classmethod
    def empty_query(cls) -> RelevanceScoringError:
        return cls("the request text gives no query to score candidates against")

    @classmethod
    def count_mismatch(cls, scored: int, candidates: int) -> RelevanceScoringError:
        return cls(f"scored {scored} of {candidates} candidates")


class RelevanceScorerPort(Protocol):
    async def score(self, query: str, candidates: list[str]) -> list[float]:
        """One score in [0, 1] per candidate, in candidate order. Raises RelevanceScoringError."""
        ...
