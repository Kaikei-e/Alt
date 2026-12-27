"""Vectorizer that limits KeyBERT to terms chosen beforehand."""

from collections.abc import Sequence


def make_candidate_vectorizer(candidates: Sequence[str]) -> object:
    """Return a CountVectorizer whose vocabulary is exactly ``candidates``.

    KeyBERT's own ``candidates`` argument goes through a tokenizer that cannot
    match terms such as "next.js" or "c++", so they would never be scored.
    """
    from sklearn.feature_extraction.text import (  # noqa: PLC0415 - optional ml dependency loaded lazily
        CountVectorizer,
    )

    return CountVectorizer(analyzer=lambda _text: list(candidates), lowercase=False)
