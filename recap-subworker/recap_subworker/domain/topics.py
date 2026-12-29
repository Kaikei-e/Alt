"""Topic extraction helpers using c-TF-IDF."""

from __future__ import annotations

import re
from functools import lru_cache
from typing import TYPE_CHECKING

import numpy as np
import structlog
from sklearn.feature_extraction.text import TfidfVectorizer
from sudachipy import dictionary, tokenizer

from .stopwords import get_stopwords

if TYPE_CHECKING:
    from spacy.language import Language

logger = structlog.get_logger(__name__)

try:
    import spacy

    SPACY_AVAILABLE = True
except ImportError, Exception:  # noqa: BLE001 - spacy 3.x uses pydantic.v1 which fails on Python 3.14+
    # spacy 3.x uses pydantic.v1 internally, which is incompatible with Python 3.14+
    # (PEP 649 deferred annotations). Catch broadly until spacy migrates to pydantic v2.
    SPACY_AVAILABLE = False
    spacy = None

_TOKEN_SPLIT_RE = re.compile(r"[^\w']+")
_JAPANESE = "\u3040-\u30ff\u3400-\u9fff\u3005"
_JAPANESE_RE = re.compile(f"[{_JAPANESE}]")
# Runs of Japanese text, or runs of any other word characters.
_WORD_RUN_RE = re.compile(rf"[{_JAPANESE}]+|[^\W{_JAPANESE}]+")
_TOPICAL_COMMON_NOUNS = {"一般", "サ変可能", "形状詞可能"}
_ALLOWED_SHORT_TOKENS = {"ai", "vr", "uk", "us", "eu", "ux"}
_SHORT_TOKEN_MAX_LEN = 2
# Pattern to detect alphanumeric mixed strings (digits and letters together)
_ALPHANUMERIC_MIXED_PATTERN = re.compile(r"\d.*[a-zA-Z]|[a-zA-Z].*\d")


def _tokenize_feature(term: str) -> list[str]:
    return [part for part in _TOKEN_SPLIT_RE.split(term.lower()) if part]


@lru_cache(maxsize=1)
def _get_sudachi_dictionary() -> dictionary.Dictionary:
    return dictionary.Dictionary()


def _is_topical_noun(part_of_speech: tuple[str, ...]) -> bool:
    kind, subkind, usage = part_of_speech[:3]
    return kind == "名詞" and (
        subkind == "固有名詞" or (subkind == "普通名詞" and usage in _TOPICAL_COMMON_NOUNS)
    )


def _tokenize(text: str) -> list[str]:
    """Return the Japanese nouns and the purely alphabetic English words of a text."""
    sudachi = _get_sudachi_dictionary().create()
    tokens: list[str] = []
    for run in _WORD_RUN_RE.findall(text):
        if _JAPANESE_RE.match(run):
            tokens.extend(
                morpheme.surface()
                for morpheme in sudachi.tokenize(run, tokenizer.Tokenizer.SplitMode.C)
                if _is_topical_noun(morpheme.part_of_speech())
            )
        elif run.isascii() and run.isalpha():
            tokens.append(run)
    return tokens


@lru_cache(maxsize=1)
def _get_spacy_nlp() -> Language | None:
    """Lazy load spaCy model for token validation."""
    if not SPACY_AVAILABLE or spacy is None:
        return None
    try:
        # Try to load the English model
        return spacy.load("en_core_web_sm", disable=["parser", "ner"])
    except OSError:
        # Model not installed, return None (will use fallback)
        return None


def _has_alphanumeric_mixed(text: str) -> bool:
    """Check if text contains digits and letters mixed together."""
    return bool(_ALPHANUMERIC_MIXED_PATTERN.search(text))


def _is_simple_alpha_phrase(text: str) -> bool:
    """Return True if text comprises only alphabetic tokens plus spaces/hyphens."""

    if not text:
        return False
    collapsed = text.replace(" ", "").replace("-", "")
    if not collapsed or not collapsed.isalpha():
        return False
    return all(not (part and not part.isalpha()) for part in re.split(r"[\s-]+", text))


def _passes_spacy_check(term: str) -> bool:
    """Return False if spaCy flags mixed alphanumeric or numeric sub-tokens."""
    nlp = _get_spacy_nlp()
    if nlp is None:
        return True
    try:
        doc = nlp(term)
        if doc:
            # Reject if any token mixes digits and letters.
            if any(tok.is_alnum and not tok.is_alpha and not tok.is_digit for tok in doc):
                return False
            # Reject if spaCy identifies numeric components inside phrases.
            if any(tok.text.isdigit() or _has_alphanumeric_mixed(tok.text) for tok in doc):
                return False
    except (RuntimeError, ValueError, TypeError) as exc:
        # If spaCy fails, fall back to regex validation only.
        logger.debug(
            "spacy_validation_failed",
            error=str(exc),
            error_type=type(exc).__name__,
        )
    return True


def _is_informative(term: str, stopwords: set[str]) -> bool:
    """Check if a term is informative and should be included.

    This function performs multi-stage validation:
    1. Basic checks (empty, digits only)
    2. Alphanumeric mixed detection (regex)
    3. spaCy validation (if available)
    4. Stopword and length checks
    """
    stripped = term.strip()
    if not stripped or stripped.isdigit() or _has_alphanumeric_mixed(stripped):
        return False

    if _JAPANESE_RE.search(stripped):
        return " " not in stripped and len(stripped) > 1 and stripped not in stopwords

    # Stage 3: spaCy validation (high-precision check) - only when necessary
    if not _is_simple_alpha_phrase(stripped) and not _passes_spacy_check(stripped):
        return False

    # Stage 4: Token-based validation
    tokens = _tokenize_feature(stripped)
    if not tokens or all(token in stopwords for token in tokens):
        return False
    return not all(
        len(token) <= _SHORT_TOKEN_MAX_LEN and token not in _ALLOWED_SHORT_TOKENS
        for token in tokens
    )


def extract_topics(
    corpus_by_cluster: list[str],
    top_n: int = 5,
    *,
    bm25_weighting: bool = False,
) -> list[list[str]]:
    """Return top terms per cluster using c-TF-IDF.

    Uses hybrid NLP filtering approach:
    1. Sudachi nouns for Japanese text, alphabetic tokens only for the rest
    2. spaCy validation for high-precision alphanumeric detection
    3. Regex fallback for comprehensive coverage
    """

    if not corpus_by_cluster:
        return []
    stopword_set = get_stopwords()

    vectorizer = TfidfVectorizer(
        ngram_range=(1, 2),
        min_df=1,
        max_df=1.0 if len(corpus_by_cluster) == 1 else 0.95,
        lowercase=True,
        stop_words=sorted(stopword_set),
        tokenizer=_tokenize,
    )
    matrix = vectorizer.fit_transform(corpus_by_cluster)
    dense = matrix.toarray()
    if bm25_weighting:
        k1, b = 1.5, 0.75
        doc_lengths = dense.sum(axis=1, keepdims=True)
        avgdl = float(doc_lengths.mean() or 1.0)
        denom = dense + k1 * (1 - b + b * doc_lengths / avgdl)
        dense = dense * ((k1 + 1) / np.where(denom == 0, 1, denom))
    features = np.array(vectorizer.get_feature_names_out())
    topics: list[list[str]] = []
    for row in dense:
        if not np.any(row):
            topics.append([])
            continue
        sorted_indices = np.argsort(-row)
        terms: list[str] = []
        for idx in sorted_indices:
            if row[idx] <= 0:
                continue
            candidate = features[idx]
            if not _is_informative(candidate, stopword_set):
                continue
            terms.append(candidate)
            if len(terms) == top_n:
                break
        topics.append(terms)
    return topics
