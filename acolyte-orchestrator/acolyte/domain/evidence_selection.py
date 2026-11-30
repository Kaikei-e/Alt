"""Fair evidence selection across the facets that retrieved it."""

from __future__ import annotations

from dataclasses import dataclass
from typing import TYPE_CHECKING

if TYPE_CHECKING:
    from collections.abc import Sequence

_NO_FACET = "no-facet:"


@dataclass(frozen=True)
class RankedCandidate:
    id: str
    score: float
    # Facets that retrieved this candidate; empty means it competes in a lane of its own.
    lanes: tuple[str, ...]


def select_across_facets(candidates: Sequence[RankedCandidate], *, limit: int) -> list[str]:
    """Pick up to ``limit`` candidate ids, one per facet per round, best score first within a facet.

    Lanes are ordered by first appearance in ``candidates``; equal scores keep input order.
    A candidate retrieved by several facets is taken once; a facet whose next item is already taken moves on to its following one in the same round.
    """
    lanes: dict[str, list[RankedCandidate]] = {}
    for candidate in candidates:
        for lane in candidate.lanes or (f"{_NO_FACET}{candidate.id}",):
            lanes.setdefault(lane, []).append(candidate)
    queues = [sorted(members, key=lambda member: -member.score) for members in lanes.values()]

    selected: list[str] = []
    seen: set[str] = set()
    cursors = [0] * len(queues)
    progressed = True
    while len(selected) < limit and progressed:
        progressed = False
        for lane, queue in enumerate(queues):
            while cursors[lane] < len(queue) and queue[cursors[lane]].id in seen:
                cursors[lane] += 1
            if cursors[lane] == len(queue):
                continue
            candidate = queue[cursors[lane]]
            seen.add(candidate.id)
            selected.append(candidate.id)
            progressed = True
            if len(selected) == limit:
                break
    return selected
