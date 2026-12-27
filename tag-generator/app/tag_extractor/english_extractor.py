"""English keyword extraction using KeyBERT and NLTK tokenization."""

import re
from collections import Counter

import nltk
import structlog

from .config import KeyBERTLike, TagExtractionConfig
from .keybert_vectorizer import make_keybert_vectorizer
from .tag_validator import is_valid_english_tag

logger = structlog.get_logger(__name__)

_SHORT_WORD_LENGTH = 2
_MIN_PLURAL_BASE_LENGTH = 3
_MIN_NAME_OCCURRENCES = 2
_SEMANTIC_WEIGHT = 0.6
_FREQUENCY_WEIGHT = 0.4


class _KeyBERTNotInitializedError(RuntimeError):
    def __init__(self) -> None:
        super().__init__("KeyBERT not initialized")


# Canonical 318-word Glasgow IR stopword set (primary source:
# https://ir.dcs.gla.ac.uk/resources/linguistic_utils/stop_words; also distributed
# as scikit-learn's ENGLISH_STOP_WORDS under BSD-3-Clause:
# https://scikit-learn.org/stable/modules/feature_extraction.html#stop-words).
# Vendored directly because scikit-learn belongs to the optional `ml` group rather
# than core runtime dependencies.
ENGLISH_STOP_WORDS: frozenset[str] = frozenset(
    [
        "a",
        "about",
        "above",
        "across",
        "after",
        "afterwards",
        "again",
        "against",
        "all",
        "almost",
        "alone",
        "along",
        "already",
        "also",
        "although",
        "always",
        "am",
        "among",
        "amongst",
        "amoungst",
        "amount",
        "an",
        "and",
        "another",
        "any",
        "anyhow",
        "anyone",
        "anything",
        "anyway",
        "anywhere",
        "are",
        "around",
        "as",
        "at",
        "back",
        "be",
        "became",
        "because",
        "become",
        "becomes",
        "becoming",
        "been",
        "before",
        "beforehand",
        "behind",
        "being",
        "below",
        "beside",
        "besides",
        "between",
        "beyond",
        "bill",
        "both",
        "bottom",
        "but",
        "by",
        "call",
        "can",
        "cannot",
        "cant",
        "co",
        "con",
        "could",
        "couldnt",
        "cry",
        "de",
        "describe",
        "detail",
        "do",
        "done",
        "down",
        "due",
        "during",
        "each",
        "eg",
        "eight",
        "either",
        "eleven",
        "else",
        "elsewhere",
        "empty",
        "enough",
        "etc",
        "even",
        "ever",
        "every",
        "everyone",
        "everything",
        "everywhere",
        "except",
        "few",
        "fifteen",
        "fifty",
        "fill",
        "find",
        "fire",
        "first",
        "five",
        "for",
        "former",
        "formerly",
        "forty",
        "found",
        "four",
        "from",
        "front",
        "full",
        "further",
        "get",
        "give",
        "go",
        "had",
        "has",
        "hasnt",
        "have",
        "he",
        "hence",
        "her",
        "here",
        "hereafter",
        "hereby",
        "herein",
        "hereupon",
        "hers",
        "herself",
        "him",
        "himself",
        "his",
        "how",
        "however",
        "hundred",
        "i",
        "ie",
        "if",
        "in",
        "inc",
        "indeed",
        "interest",
        "into",
        "is",
        "it",
        "its",
        "itself",
        "keep",
        "last",
        "latter",
        "latterly",
        "least",
        "less",
        "ltd",
        "made",
        "many",
        "may",
        "me",
        "meanwhile",
        "might",
        "mill",
        "mine",
        "more",
        "moreover",
        "most",
        "mostly",
        "move",
        "much",
        "must",
        "my",
        "myself",
        "name",
        "namely",
        "neither",
        "never",
        "nevertheless",
        "next",
        "nine",
        "no",
        "nobody",
        "none",
        "noone",
        "nor",
        "not",
        "nothing",
        "now",
        "nowhere",
        "of",
        "off",
        "often",
        "on",
        "once",
        "one",
        "only",
        "onto",
        "or",
        "other",
        "others",
        "otherwise",
        "our",
        "ours",
        "ourselves",
        "out",
        "over",
        "own",
        "part",
        "per",
        "perhaps",
        "please",
        "put",
        "rather",
        "re",
        "same",
        "see",
        "seem",
        "seemed",
        "seeming",
        "seems",
        "serious",
        "several",
        "she",
        "should",
        "show",
        "side",
        "since",
        "sincere",
        "six",
        "sixty",
        "so",
        "some",
        "somehow",
        "someone",
        "something",
        "sometime",
        "sometimes",
        "somewhere",
        "still",
        "such",
        "system",
        "take",
        "ten",
        "than",
        "that",
        "the",
        "their",
        "them",
        "themselves",
        "then",
        "thence",
        "there",
        "thereafter",
        "thereby",
        "therefore",
        "therein",
        "thereupon",
        "these",
        "they",
        "thick",
        "thin",
        "third",
        "this",
        "those",
        "though",
        "three",
        "through",
        "throughout",
        "thru",
        "thus",
        "to",
        "together",
        "too",
        "top",
        "toward",
        "towards",
        "twelve",
        "twenty",
        "two",
        "un",
        "under",
        "until",
        "up",
        "upon",
        "us",
        "very",
        "via",
        "was",
        "we",
        "well",
        "were",
        "what",
        "whatever",
        "when",
        "whence",
        "whenever",
        "where",
        "whereafter",
        "whereas",
        "whereby",
        "wherein",
        "whereupon",
        "wherever",
        "whether",
        "which",
        "while",
        "whither",
        "who",
        "whoever",
        "whole",
        "whom",
        "whose",
        "why",
        "will",
        "with",
        "within",
        "without",
        "would",
        "yet",
        "you",
        "your",
        "yours",
        "yourself",
        "yourselves",
    ]
)

_ENGLISH_TOKEN_PATTERN = re.compile(r"[A-Za-z0-9]+(?:[+#._/-][A-Za-z0-9+#]+)*|[A-Za-z][A-Za-z0-9]*(?:\+\+|#)")


_NAME_WORD = r"[A-Z][A-Za-z0-9+#-]*(?:\.[A-Za-z0-9]+)*"
# Two or three capitalised words inside a sentence; at its start a capital proves nothing.
_PROPER_NAME_PATTERN = re.compile(rf"(?<=[a-z,;:]\s)({_NAME_WORD}(?:\s{_NAME_WORD}){{1,2}})(?![A-Za-z0-9])")


def _is_duplicate_english_keyword(candidate: str, existing: str) -> bool:
    """Check sub-phrase or plural duplication without merging distinct prefix or gerund entities."""
    if candidate == existing:
        return True
    shorter, longer = (candidate, existing) if len(candidate) <= len(existing) else (existing, candidate)
    if " " in shorter:
        shorter_words = shorter.split()
        longer_words = longer.split()
        width = len(shorter_words)
        if any(longer_words[i : i + width] == shorter_words for i in range(len(longer_words) - width + 1)):
            return True
    if len(shorter) >= _MIN_PLURAL_BASE_LENGTH:
        if longer == f"{shorter}s":
            return True
        if shorter.endswith(("s", "x", "z", "ch", "sh")) and longer == f"{shorter}es":
            return True
    return False


def _count_proper_names(text: str, stopwords: set[str]) -> Counter[str]:
    names: Counter[str] = Counter()
    for match in dict.fromkeys(_PROPER_NAME_PATTERN.findall(text)):
        name = " ".join(match.split()).lower()
        count = len(re.findall(rf"(?<![A-Za-z0-9]){re.escape(name)}(?![A-Za-z0-9])", text, re.IGNORECASE))
        if count >= _MIN_NAME_OCCURRENCES and is_valid_english_tag(name, stopwords=stopwords, min_length=3):
            names[name] = count
    return names


def _build_english_candidates(text: str, en_stopwords: set[str], config: TagExtractionConfig) -> Counter[str]:
    """Count the most frequent words and proper names, dropping words seen only inside a name."""
    names = _count_proper_names(text, set(ENGLISH_STOP_WORDS) | {w.lower() for w in en_stopwords})
    inside_names: Counter[str] = Counter()
    for name, count in names.items():
        for word in name.split():
            inside_names[word] += count
    words = Counter(tokenize_english(text, en_stopwords, config))
    standalone = Counter({word: count for word, count in words.items() if count > inside_names[word]})
    return Counter(dict((standalone + names).most_common(config.top_keywords * 3)))


def extract_keywords_english(
    text: str,
    keybert: KeyBERTLike | None,
    config: TagExtractionConfig,
    en_stopwords: set[str],
) -> tuple[list[str], dict[str, float]]:
    """Extract keywords specifically for English text using KeyBERT.

    KeyBERT only ranks candidates picked here: left to form its own n-grams it
    returns overlapping lowercase phrases and hardly any single word.

    Args:
        text: Input English text
        keybert: KeyBERT instance
        config: Tag extraction configuration
        en_stopwords: English stopword set

    Returns:
        Tuple of (tag_list, tag_confidences_dict)
    """
    if keybert is None:
        raise _KeyBERTNotInitializedError

    candidates = _build_english_candidates(text, en_stopwords, config)
    if not candidates:
        return [], {}

    max_freq = max(candidates.values())
    scored = [
        (term, _SEMANTIC_WEIGHT * similarity + _FREQUENCY_WEIGHT * candidates[term] / max_freq)
        for term, similarity in keybert.extract_keywords(
            text, top_n=len(candidates), vectorizer=make_keybert_vectorizer(lambda _text: list(candidates))
        )
        if term in candidates and similarity >= config.min_score_threshold
    ]

    tag_confidences: dict[str, float] = {}
    for term, score in sorted(scored, key=lambda item: item[1], reverse=True):
        if any(_is_duplicate_english_keyword(term, kept) for kept in tag_confidences):
            continue
        tag_confidences[term] = round(score, 3)
        if len(tag_confidences) >= config.top_keywords:
            break

    return list(tag_confidences), tag_confidences


def tokenize_english(
    text: str,
    en_stopwords: set[str],
    config: TagExtractionConfig,
) -> list[str]:
    """Tokenize English text using NLTK.

    Args:
        text: Input English text
        en_stopwords: Set of English stopwords
        config: Tag extraction configuration

    Returns:
        List of filtered and normalized tokens
    """
    active_stopwords = set(ENGLISH_STOP_WORDS) | {w.lower() for w in en_stopwords}
    raw_tokens = nltk.word_tokenize(text)
    merged_tokens: list[str] = []
    idx = 0
    while idx < len(raw_tokens):
        tok = raw_tokens[idx]
        if idx + 1 < len(raw_tokens) and re.fullmatch(r"[A-Za-z]", tok) and raw_tokens[idx + 1] in ("++", "#"):
            merged_tokens.append(f"{tok}{raw_tokens[idx + 1]}")
            idx += 2
        else:
            merged_tokens.append(tok)
            idx += 1

    result = []
    min_length = max(2, config.min_token_length)

    for token in merged_tokens:
        if not _ENGLISH_TOKEN_PATTERN.fullmatch(token):
            continue
        is_short_tech_token = len(token) == _SHORT_WORD_LENGTH and (
            token.isupper() or any(ch.isdigit() or ch in "+#" for ch in token)
        )
        if len(token) > min_length or (is_short_tech_token and config.min_token_length <= _SHORT_WORD_LENGTH):
            normalized = _normalize_text_english(token)
            effective_min = _SHORT_WORD_LENGTH if is_short_tech_token else min_length
            if is_valid_english_tag(normalized, stopwords=active_stopwords, min_length=effective_min):
                result.append(normalized)

    return result


def get_candidate_tokens(
    text: str,
    en_stopwords: set[str],
    config: TagExtractionConfig,
) -> list[str]:
    """Get candidate tokens for fallback extraction (primarily English text).

    This helper exists mainly for clarity and testability and currently
    delegates to the English tokenizer.

    Args:
        text: Input English text
        en_stopwords: Set of English stopwords
        config: Tag extraction configuration

    Returns:
        List of candidate tokens
    """
    return tokenize_english(text, en_stopwords, config)


def fallback_english(
    text: str,
    en_stopwords: set[str],
    config: TagExtractionConfig,
) -> list[str]:
    """Fallback extraction for English text using tokenization and frequency.

    Args:
        text: Input English text
        en_stopwords: Set of English stopwords
        config: Tag extraction configuration

    Returns:
        List of extracted keywords
    """
    tokens = get_candidate_tokens(text, en_stopwords, config)
    if tokens:
        token_freq = Counter(tokens)
        return [term for term, _ in token_freq.most_common(config.top_keywords)]
    return []


def _normalize_text_english(text: str) -> str:
    """Normalize English text to lowercase."""
    return text.lower()
