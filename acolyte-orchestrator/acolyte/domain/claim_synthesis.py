"""Deterministic synthesis of conclusion claims and executive-summary input."""

from __future__ import annotations

from typing import Literal

# A conclusion claim integrates two to three accepted analysis claims.
_GROUP_MIN_SIZE = 2
_GROUP_MAX_SIZE = 3


def _dedupe(items: list[str]) -> list[str]:
    return list(dict.fromkeys(items))


def _sentence(text: str) -> str:
    return text if text.endswith("。") else f"{text}。"


def derive_source_claim_ids(claim: dict, analysis_claims: list[dict]) -> list[str]:
    """Analysis claims a planned conclusion claim integrates.

    Declared ids win when at least two are valid; otherwise every analysis claim
    that cites any of the conclusion claim's evidence ids is used. Several
    analysis claims may cite one source (with different facts), so a source can
    point to more than one claim.
    """
    known = [c.get("claim_id", "") for c in analysis_claims]
    declared = [cid for cid in _dedupe(list(claim.get("source_claim_ids", []))) if cid in known]
    if len(declared) >= _GROUP_MIN_SIZE:
        return declared
    evidence = set(claim.get("evidence_ids", []))
    owners = [c.get("claim_id", "") for c in analysis_claims if evidence & set(c.get("evidence_ids", []))]
    return owners if len(owners) > len(declared) else declared


def _merge(
    sources: list[dict],
    *,
    claim_id: str,
    text: str,
    origin: Literal["planned", "grouped"] = "grouped",
) -> dict:
    return {
        "claim_id": claim_id,
        "claim": text,
        "claim_type": "synthesis",
        "evidence_ids": _dedupe([e for c in sources for e in c.get("evidence_ids", [])]),
        "supporting_quotes": [q for c in sources for q in c.get("supporting_quotes", [])],
        "quote_source_ids": [s for c in sources for s in c.get("quote_source_ids", [])],
        "numeric_facts": _dedupe([n for c in sources for n in c.get("numeric_facts", [])]),
        "novelty_against": [],
        "must_cite": True,
        "source_claim_ids": [c.get("claim_id", "") for c in sources],
        "claim_origin": origin,
    }


def synthesis_claim_id(section_key: str, source_claim_ids: list[str]) -> str:
    """Claim id fixed by the set of analysis claims it integrates."""
    return f"{section_key}-{'+'.join(sorted(source_claim_ids))}"


def _group_sizes(count: int, max_claims: int) -> list[int]:
    groups = min(-(-count // _GROUP_MAX_SIZE), max_claims)
    usable = min(count, groups * _GROUP_MAX_SIZE)
    base, extra = divmod(usable, groups)
    return [base + (1 if i < extra else 0) for i in range(groups)]


def group_analysis_claims(accepted: list[dict], *, section_key: str, max_claims: int) -> list[dict]:
    """Group accepted analysis claims two or three at a time, each used once.

    A single accepted claim is the degenerate case: it yields one claim built
    from that claim alone. More claims than ``max_claims`` groups of three can
    hold are left out of the conclusion.
    """
    if not accepted or max_claims < 1:
        return []
    result: list[dict] = []
    cursor = 0
    for size in _group_sizes(len(accepted), max_claims):
        sources = accepted[cursor : cursor + size]
        cursor += size
        text = "".join(_sentence(c.get("claim", "")) for c in sources)
        result.append(
            _merge(
                sources,
                claim_id=synthesis_claim_id(section_key, [c.get("claim_id", "") for c in sources]),
                text=text,
            )
        )
    return result


def build_synthesis_claims(
    planned: list[dict],
    accepted_analysis: list[dict],
    *,
    section_key: str,
    max_claims: int,
) -> list[dict]:
    """Conclusion claims that each integrate at least two accepted analysis claims.

    Planned claims are kept while two or more of their source claims are still
    accepted and unused; with none left, accepted claims are grouped instead.
    """
    by_id = {c.get("claim_id", ""): c for c in accepted_analysis}
    used: set[str] = set()
    result: list[dict] = []
    for claim in planned:
        if len(result) >= max_claims:
            break
        ids = [cid for cid in _dedupe(list(claim.get("source_claim_ids", []))) if cid in by_id and cid not in used]
        if len(ids) < _GROUP_MIN_SIZE:
            continue
        used.update(ids)
        result.append(
            _merge(
                [by_id[cid] for cid in ids],
                claim_id=synthesis_claim_id(section_key, ids),
                text=claim.get("claim", ""),
                origin=claim.get("claim_origin", "planned"),
            )
        )
    if result:
        return result
    return group_analysis_claims(accepted_analysis, section_key=section_key, max_claims=max_claims)


def select_summary_claims(claims_by_section: list[list[dict]], *, limit: int) -> list[dict]:
    """Pick up to ``limit`` claims, numeric ones first, one section at a time in turn."""
    queues = [
        [c for c in claims if c.get("numeric_facts")] + [c for c in claims if not c.get("numeric_facts")]
        for claims in claims_by_section
    ]
    picked: list[dict] = []
    while len(picked) < limit and any(queues):
        for queue in queues:
            if queue and len(picked) < limit:
                picked.append(queue.pop(0))
    return picked


def summary_claim(claims: list[dict], *, claim_id: str) -> dict:
    """One synthesis claim carrying the evidence of all executive-summary input claims."""
    return _merge(claims, claim_id=claim_id, text="".join(_sentence(c.get("claim", "")) for c in claims))
