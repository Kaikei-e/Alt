"""In-memory RelevanceScorerPort for tests."""

from __future__ import annotations

from acolyte.port.relevance_scorer import RelevanceScoringError


class FakeRelevanceScorer:
    """Scores a candidate by the title on its first line; unknown titles get ``default``.

    ``by_query`` overrides the score of one (query, title) pair.
    """

    def __init__(
        self,
        by_title: dict[str, float] | None = None,
        *,
        default: float = 0.9,
        fail: bool = False,
        by_query: dict[tuple[str, str], float] | None = None,
    ) -> None:
        self.by_title = dict(by_title or {})
        self.by_query = dict(by_query or {})
        self.default = default
        self.fail = fail
        self.calls: list[tuple[str, list[str]]] = []

    async def score(self, query: str, candidates: list[str]) -> list[float]:
        self.calls.append((query, list(candidates)))
        if self.fail:
            raise RelevanceScoringError(RuntimeError("scorer unavailable"))
        titles = [candidate.split("\n", 1)[0] for candidate in candidates]
        return [self.by_query.get((query, title), self.by_title.get(title, self.default)) for title in titles]
