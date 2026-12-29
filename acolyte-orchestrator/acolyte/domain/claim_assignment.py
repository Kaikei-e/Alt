"""Exclusive fact ownership for planned claims.

An analysis claim is a bundle of facts about one point. Each fact belongs to
exactly one claim, so two paragraphs never restate the same quote, while one
article may still support several claims with different facts.
"""

from __future__ import annotations

from acolyte.domain.claim_fidelity import claim_or_quotes


def _fact_quote(fact: dict) -> str:
    return str(fact.get("quote", fact.get("verbatim_quote", ""))).strip()


def resolve_quote_facts(
    quotes: list[str],
    facts: list[dict],
    evidence_ids: list[str],
    *,
    skip: set[int] | None = None,
) -> list[int | None]:
    """Return, per quote, the index of the fact it was lifted from (``None`` when unknown).

    Facts outside ``evidence_ids`` are ignored when any are named. Facts listed
    in ``skip`` are only used when no other fact carries the quote.
    """
    allowed = set(evidence_ids)
    taken = skip or set()
    candidates = [
        (i, _fact_quote(f))
        for i, f in enumerate(facts)
        if (not allowed or f.get("source_id") in allowed) and _fact_quote(f)
    ]
    resolved: list[int | None] = []
    for quote in quotes:
        text = quote.strip()
        matches = [i for i, fq in candidates if text and fq == text]
        if not matches:
            matches = [i for i, fq in candidates if text and (text in fq or fq in text)]
        free = [i for i in matches if i not in taken]
        resolved.append((free or matches or [None])[0])
    return resolved


def _bigrams(text: str) -> set[str]:
    chars = "".join(text.split()).lower()
    return {chars[i : i + 2] for i in range(len(chars) - 1)}


def _overlap(fact: dict, reference: str) -> float:
    """Share of the fact's character bigrams that also occur in ``reference``."""
    fact_grams = _bigrams(f"{fact.get('claim', '')}{_fact_quote(fact)}")
    return len(fact_grams & _bigrams(reference)) / len(fact_grams) if fact_grams else 0.0


def _claim_fact_queues(
    claim: dict,
    facts: list[dict],
    owned: set[int],
    min_overlap: float,
) -> dict[str, list[int]]:
    """Unowned facts the claim names, queued per source in the order it named them.

    A quote that resolves to an owned fact gives its source nothing. Only a
    source without a resolved quote may be filled in, with the unowned fact that
    best matches the claim text, and only when the match reaches ``min_overlap``.
    """
    known_sources = {str(f.get("source_id", "")) for f in facts}
    named = [e for e in dict.fromkeys(claim.get("evidence_ids", [])) if e in known_sources]
    quotes = list(claim.get("supporting_quotes", []))
    resolved = resolve_quote_facts(quotes, facts, named, skip=owned)

    queues: dict[str, list[int]] = {e: [] for e in named}
    covered: set[str] = set()
    for index in resolved:
        if index is None:
            continue
        source = str(facts[index].get("source_id", ""))
        covered.add(source)
        queue = queues.setdefault(source, [])
        if index not in owned and index not in queue:
            queue.append(index)

    unresolved = [q for q, index in zip(quotes, resolved, strict=True) if index is None]
    reference = " ".join([str(claim.get("claim", "")), *unresolved])
    for source in named:
        if source in covered:
            continue
        candidates = [
            (_overlap(f, reference), i) for i, f in enumerate(facts) if f.get("source_id") == source and i not in owned
        ]
        best = max(candidates, default=(0.0, -1))
        if best[1] >= 0 and best[0] >= min_overlap:
            queues[source].append(best[1])
    return {source: queue for source, queue in queues.items() if queue}


def assign_claim_evidence(claims: list[dict], facts: list[dict], *, max_quotes: int, min_overlap: float) -> list[dict]:
    """Give every fact to the earliest claim that names it, at most ``max_quotes`` per claim.

    A claim keeps up to ``max_quotes`` facts, spread across its sources; facts it
    names but does not keep stay available to later claims. Evidence ids, quote
    source ids and numeric facts are rebuilt from the kept facts, and so is the
    claim text when its names or numbers differ from the kept quotes. A claim that
    named evidence or quotes but keeps no fact is dropped; one that named neither
    is left as is.
    """
    owned: set[int] = set()
    result: list[dict] = []
    for claim in claims:
        named_anything = bool(claim.get("evidence_ids") or claim.get("supporting_quotes"))
        queues = _claim_fact_queues(claim, facts, owned, min_overlap)
        kept: list[int] = []
        while len(kept) < max_quotes and any(queues.values()):
            for queue in queues.values():
                if queue and len(kept) < max_quotes:
                    kept.append(queue.pop(0))
        if not kept:
            if not named_anything:
                result.append({**claim, "quote_source_ids": []})
            continue
        owned.update(kept)
        sources = [str(facts[i].get("source_id", "")) for i in kept]
        with_quote = [(i, s) for i, s in zip(kept, sources, strict=True) if _fact_quote(facts[i])]
        kept_text = " ".join(_fact_quote(facts[i]) for i in kept)
        kept_quotes = [_fact_quote(facts[i]) for i, _ in with_quote]
        result.append(
            {
                **claim,
                "claim": claim_or_quotes(str(claim.get("claim", "")), kept_quotes),
                "evidence_ids": list(dict.fromkeys(sources)),
                "supporting_quotes": kept_quotes,
                "quote_source_ids": [s for _, s in with_quote],
                "numeric_facts": [n for n in claim.get("numeric_facts", []) if n in kept_text],
            }
        )
    return result
