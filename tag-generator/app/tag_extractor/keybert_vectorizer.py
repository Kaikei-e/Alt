"""Vectorizer that takes the terms KeyBERT scores from an analyzer."""

from collections.abc import Callable


def make_keybert_vectorizer(analyzer: Callable[[str], list[str]]) -> object:
    """Return a case-preserving CountVectorizer whose terms come from ``analyzer``.

    The default token pattern cannot split Japanese, and cannot match terms such
    as "next.js" or "c++", so those would never be scored.
    """
    from sklearn.feature_extraction.text import (  # noqa: PLC0415 - optional ml dependency loaded lazily
        CountVectorizer,
    )

    return CountVectorizer(analyzer=analyzer, lowercase=False)
