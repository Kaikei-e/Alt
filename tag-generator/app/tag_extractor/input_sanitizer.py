"""Input sanitization utilities for tag extraction."""

import html
import re
import unicodedata
from urllib.parse import urlparse

import nh3
import structlog
from lxml.html import fromstring
from pydantic import BaseModel, Field, field_validator
from readability import Document

_CODE_TAG_PATTERN = re.compile(
    r"<(/?)(pre|code)\b[^>]*>",
    re.IGNORECASE,
)

WHITESPACE_PATTERN = re.compile(r"\s+")
INLINE_URL_PATTERN = re.compile(
    r"(?:https?://|(?<![A-Za-z0-9])www\.)[\x21\x23-\x26\x28-\x3b\x3d\x3f-\x7e]+",
    re.IGNORECASE,
)
# Where dropping the tags would join words: before a line break, or between two elements.
_ELEMENT_GAP_PATTERN = re.compile(r"(?=<br\b)|(?<=>)(?=<[a-z])", re.IGNORECASE)
DANGEROUS_ELEMENT_PATTERN = re.compile(
    r"<(script|style|iframe|object)\b[^>]*>.*?(?:</\1\s*>|$)",
    re.IGNORECASE | re.DOTALL,
)
# embed is an HTML void element with no closing tag.
VOID_DANGEROUS_TAG_PATTERN = re.compile(r"<embed\b[^>]*>", re.IGNORECASE)


def _strip_closed_code_blocks(html_text: str) -> str:
    """Remove only matched <pre>/<code> pairs so unclosed tags preserve later prose."""
    stack: list[tuple[str, int]] = []
    open_counts = {"pre": 0, "code": 0}
    spans: list[tuple[int, int]] = []

    for match in _CODE_TAG_PATTERN.finditer(html_text):
        tag = match.group(2).lower()
        if not match.group(1):
            stack.append((tag, match.start()))
            open_counts[tag] += 1
            continue
        if not open_counts[tag]:
            continue

        while True:
            opened, start = stack.pop()
            open_counts[opened] -= 1
            if opened == tag:
                spans.append((start, match.end()))
                break

    if not spans:
        return html_text

    spans.sort()
    merged: list[tuple[int, int]] = []
    for start, end in spans:
        if merged and start <= merged[-1][1]:
            merged[-1] = (merged[-1][0], max(merged[-1][1], end))
        else:
            merged.append((start, end))

    parts: list[str] = []
    cursor = 0
    for start, end in merged:
        parts.append(html_text[cursor:start])
        parts.append(" ")
        cursor = end
    parts.append(html_text[cursor:])
    return "".join(parts)


URL_PATTERN = re.compile(
    r"^https?://"
    r"(?:(?:[A-Z0-9](?:[A-Z0-9-]{0,61}[A-Z0-9])?\.)+[A-Z]{2,6}\.?|"
    r"localhost|"
    r"\d{1,3}\.\d{1,3}\.\d{1,3}\.\d{1,3})"
    r"(?::\d+)?"
    r"(?:/?|[/?]\S+)$",
    re.IGNORECASE,
)

logger = structlog.get_logger(__name__)

_MAX_TITLE_LENGTH = 1000
_MAX_CONTENT_LENGTH = 100_000
_MAX_URL_LENGTH = 2048
_MIN_PRINTABLE_ORD = 32
_MIN_HTML_TAG_COUNT = 3
_MIN_READABILITY_TEXT_LENGTH = 20
_EXCESSIVE_UPPERCASE_RATIO = 0.7


class _InputValidationError(ValueError):
    @classmethod
    def title_too_short(cls) -> _InputValidationError:
        return cls("Title too short")

    @classmethod
    def title_too_long(cls) -> _InputValidationError:
        return cls("Title too long")

    @classmethod
    def content_too_short(cls) -> _InputValidationError:
        return cls("Content too short")

    @classmethod
    def content_too_long(cls) -> _InputValidationError:
        return cls("Content too long")

    @classmethod
    def control_chars(cls) -> _InputValidationError:
        return cls("Contains control characters")

    @classmethod
    def url_too_long(cls) -> _InputValidationError:
        return cls("URL too long")

    @classmethod
    def invalid_url(cls) -> _InputValidationError:
        return cls("Invalid URL format")


class SanitizationConfig(BaseModel):
    """Configuration for input sanitization."""

    max_title_length: int = 1000
    max_content_length: int = 100000
    min_title_length: int = 1
    min_content_length: int = 1
    allow_html: bool = False
    strip_urls: bool = True
    max_url_length: int = 2048


class SanitizationError(Exception):
    """Custom exception for sanitization errors."""

    pass


class ArticleInput(BaseModel):
    """Pydantic model for article input validation."""

    title: str = Field(..., min_length=1, max_length=1000)
    content: str = Field(..., min_length=1, max_length=100000)
    url: str | None = Field(default=None, max_length=2048)

    @field_validator("title", mode="before")
    @classmethod
    def validate_title(cls, v: object) -> str:
        """Validate title content."""
        if not isinstance(v, str) or len(v.strip()) == 0:
            raise _InputValidationError.title_too_short()
        if len(v) > _MAX_TITLE_LENGTH:
            raise _InputValidationError.title_too_long()
        # Check for control characters
        if any(ord(c) < _MIN_PRINTABLE_ORD and c not in "\t\n\r" for c in v):
            raise _InputValidationError.control_chars()
        return v

    @field_validator("content", mode="before")
    @classmethod
    def validate_content(cls, v: object) -> str:
        """Validate content."""
        if not isinstance(v, str) or len(v.strip()) == 0:
            raise _InputValidationError.content_too_short()
        if len(v) > _MAX_CONTENT_LENGTH:
            raise _InputValidationError.content_too_long()
        # Check for control characters
        if any(ord(c) < _MIN_PRINTABLE_ORD and c not in "\t\n\r" for c in v):
            raise _InputValidationError.control_chars()
        return v

    @field_validator("url", mode="before")
    @classmethod
    def validate_url(cls, v: object) -> str | None:
        """Validate URL format."""
        if v is None:
            return None
        if not isinstance(v, str):
            raise _InputValidationError.invalid_url()
        try:
            parsed = urlparse(v)
        except ValueError as e:
            raise _InputValidationError.invalid_url() from e
        if not parsed.scheme or not parsed.netloc:
            raise _InputValidationError.invalid_url()
        return v

    @staticmethod
    def _is_valid_url(url: str) -> bool:
        """Check if URL is valid."""
        return bool(URL_PATTERN.fullmatch(url))


class SanitizedArticleInput(BaseModel):
    """Sanitized and validated article input."""

    title: str
    content: str
    url: str | None = None
    original_length: int
    sanitized_length: int
    normalized: bool = False


class SanitizationResult(BaseModel):
    """Result of input sanitization."""

    is_valid: bool
    sanitized_input: SanitizedArticleInput | None
    violations: list[str]
    warnings: list[str] = []


class InputSanitizer:
    """Main input sanitization class."""

    def __init__(self, config: SanitizationConfig | None = None) -> None:
        self.config = config or SanitizationConfig()

        self.allowed_tags: tuple[str, ...] = (
            (
                "a",
                "blockquote",
                "br",
                "code",
                "em",
                "h1",
                "h2",
                "h3",
                "h4",
                "h5",
                "h6",
                "i",
                "li",
                "ol",
                "p",
                "pre",
                "strong",
                "u",
                "ul",
            )
            if self.config.allow_html
            else ()
        )

        self.allowed_attributes: dict[str, tuple[str, ...]] = {"a": ("href", "title")} if self.config.allow_html else {}

        allowed_protocols: tuple[str, ...] = (
            ("http", "https", "mailto") if self.config.allow_html else ("http", "https")
        )

        # Pre-compute immutable sanitizer configuration so each call can reuse it with
        # ``nh3.clean`` without repeatedly constructing sanitizer objects.
        self._nh3_tags: set[str] = set(self.allowed_tags)
        self._nh3_attributes: dict[str, set[str]] = {tag: set(attrs) for tag, attrs in self.allowed_attributes.items()}
        self._nh3_url_schemes: set[str] = set(allowed_protocols)
        # We do not preserve the inner text of stripped scripting and embedding tags.
        self._nh3_clean_content_tags: set[str] = set()

    def _validate_raw_inputs(self, title: str, content: str, url: str | None) -> str | None:
        checks: tuple[tuple[bool, str], ...] = (
            (not title or len(title.strip()) == 0 or len(title) < self.config.min_title_length, "Title too short"),
            (len(title) > self.config.max_title_length, "Title too long"),
            (
                not content or len(content.strip()) == 0 or len(content) < self.config.min_content_length,
                "Content too short",
            ),
            (len(content) > self.config.max_content_length, "Content too long"),
            (
                any(ord(c) < _MIN_PRINTABLE_ORD and c not in "\t\n\r" for c in title)
                or any(ord(c) < _MIN_PRINTABLE_ORD and c not in "\t\n\r" for c in content),
                "Contains control characters",
            ),
            (bool(url and len(url) > _MAX_URL_LENGTH), "URL too long"),
            (bool(url and not ArticleInput._is_valid_url(url)), "Invalid URL format"),
        )
        for failed, message in checks:
            if failed:
                return message
        return None

    def sanitize(self, title: str, content: str, url: str | None = None) -> SanitizationResult:
        """
        Sanitize input text and return sanitization result.

        Args:
            title: Article title
            content: Article content
            url: Optional article URL

        Returns:
            SanitizationResult with validation status and sanitized input
        """
        violations: list[str] = []
        warnings: list[str] = []

        # Store original lengths
        original_title_length = len(title)
        original_content_length = len(content)
        original_total_length = original_title_length + original_content_length

        try:
            validation_error = self._validate_raw_inputs(title, content, url)
            if validation_error is not None:
                violations.append(validation_error)
                return SanitizationResult(
                    is_valid=False,
                    sanitized_input=None,
                    violations=violations,
                    warnings=warnings,
                )

            # Step 1.5: Extract readable text from HTML content before sanitization
            # Skip when allow_html is True — caller wants tags preserved
            if not self.config.allow_html and self._looks_like_html(content):
                content = self._extract_readable_text(_ELEMENT_GAP_PATTERN.sub(" ", content))

            # Step 2: Sanitize content
            sanitized_title = self._sanitize_text(title)
            sanitized_content = self._sanitize_text(content)

            # Step 3: Normalize Unicode
            sanitized_title = self._normalize_unicode(sanitized_title)
            sanitized_content = self._normalize_unicode(sanitized_content)

            # Step 4: Additional security checks
            security_violations = self._perform_security_checks(sanitized_title, sanitized_content)
            violations.extend(security_violations)

            # Step 5: Final validation
            if violations:
                return SanitizationResult(
                    is_valid=False,
                    sanitized_input=None,
                    violations=violations,
                    warnings=warnings,
                )

            # Create sanitized result
            sanitized_input = SanitizedArticleInput(
                title=sanitized_title,
                content=sanitized_content,
                url=url,
                original_length=original_total_length,
                sanitized_length=len(sanitized_title) + len(sanitized_content),
                normalized=True,
            )

            return SanitizationResult(
                is_valid=True,
                sanitized_input=sanitized_input,
                violations=[],
                warnings=warnings,
            )

        except (ValueError, TypeError) as e:
            logger.exception("Sanitization failed", error=str(e))
            violations.append(f"Sanitization error: {e!s}")
            return SanitizationResult(
                is_valid=False,
                sanitized_input=None,
                violations=violations,
                warnings=warnings,
            )

    def _sanitize_text(self, text: str) -> str:
        """Sanitize text content; output is for tokenisation only and must not be rendered as HTML."""
        if not text:
            return ""

        # Drop high-risk embedded content before invoking ``nh3`` so payloads from
        # script-like tags never reach downstream consumers as plain text.
        text = DANGEROUS_ELEMENT_PATTERN.sub(" ", text)
        text = VOID_DANGEROUS_TAG_PATTERN.sub(" ", text)

        text = nh3.clean(
            text,
            tags=self._nh3_tags,
            attributes=self._nh3_attributes or None,
            url_schemes=self._nh3_url_schemes or None,
            clean_content_tags=self._nh3_clean_content_tags,
            strip_comments=True,
        )

        if not self.config.allow_html:
            # Decode entities once after nh3 cleaning so escaped angle brackets in plain
            # text (e.g. ``x&lt;y and z&gt;w``) are not parsed as markup and stripped,
            # while entities such as ``&nbsp;`` and ``&amp;`` become plain characters.
            text = html.unescape(text)

        if self.config.strip_urls:
            text = INLINE_URL_PATTERN.sub(" ", text)

        # Normalize excessive whitespace post-cleaning
        text = WHITESPACE_PATTERN.sub(" ", text).strip()

        # Remove control characters (except common whitespace)
        return "".join(char for char in text if ord(char) >= _MIN_PRINTABLE_ORD or char in "\t\n\r")

    def _normalize_unicode(self, text: str) -> str:
        """Normalize Unicode text."""
        # Use NFC normalization for consistent representation
        return unicodedata.normalize("NFC", text)

    def _perform_security_checks(self, title: str, content: str) -> list[str]:
        """Perform additional security checks."""
        violations = []

        # Check for suspicious patterns
        combined_text = f"{title} {content}"
        if self._contains_suspicious_patterns(combined_text):
            violations.append("Suspicious patterns detected")

        return violations

    def _contains_suspicious_patterns(self, text: str) -> bool:
        """Check for other suspicious patterns."""
        # Check for excessive repetition (potential DoS)
        if len(set(text.lower().split())) < len(text.split()) * 0.1:
            return True

        # Check for unusual character frequency
        return bool(self._has_unusual_character_frequency(text))

    def _is_cjk_text(self, text: str) -> bool:
        """
        Check if text contains significant CJK characters.

        Uses standard Unicode ranges for CJK detection:
        - CJK Unified Ideographs (U+4E00-U+9FFF)
        - Hiragana (U+3040-U+309F)
        - Katakana (U+30A0-U+30FF)
        - Korean Hangul (U+AC00-U+D7AF)
        - CJK Punctuation (U+3000-U+303F)
        """
        if not text:
            return False
        # Count CJK characters (Chinese, Japanese, Korean)
        cjk_count = sum(
            1
            for c in text
            if "\u4e00" <= c <= "\u9fff"  # CJK Unified Ideographs
            or "\u3040" <= c <= "\u309f"  # Hiragana
            or "\u30a0" <= c <= "\u30ff"  # Katakana
            or "\uac00" <= c <= "\ud7af"  # Korean Hangul
            or "\u3000" <= c <= "\u303f"  # CJK Punctuation
        )
        # If more than 10% of text is CJK, treat as CJK text
        return cjk_count > len(text) * 0.1

    @staticmethod
    def _looks_like_html(text: str) -> bool:
        """Check if text appears to contain significant HTML markup."""
        if "<" not in text or ">" not in text:
            return False
        # Count HTML-like tags; threshold avoids false positives on plain text with angle brackets
        tag_count = len(re.findall(r"<[a-zA-Z/][^>]*>", text))
        return tag_count >= _MIN_HTML_TAG_COUNT

    def _extract_readable_text(self, html: str) -> str:
        """Extract readable article text from HTML using readability-lxml.

        Strips code blocks, then uses readability to isolate main article content,
        and finally extracts plain text via lxml.
        """
        try:
            # Strip closed code blocks before readability to reduce noise
            cleaned = _strip_closed_code_blocks(html)

            doc = Document(cleaned)
            summary_html = doc.summary()

            # Extract plain text from the readability output
            tree = fromstring(summary_html)
            text = tree.text_content()

            # Normalize whitespace
            text = WHITESPACE_PATTERN.sub(" ", text).strip()

            if len(text) > _MIN_READABILITY_TEXT_LENGTH:
                return text

        except Exception as e:  # noqa: BLE001 - any parser failure falls back to the raw HTML
            logger.warning("readability extraction failed, falling back to raw content", error=str(e))

        return html

    def _has_unusual_character_frequency(self, text: str) -> bool:
        """Check for unusual character frequency patterns."""
        if not text:
            return False

        # Skip this check for CJK text (Japanese, Chinese, Korean)
        # CJK text naturally has many "special" characters (punctuation, particles)
        # that would trigger false positives in Latin-based sanitization rules
        if self._is_cjk_text(text):
            return False

        # Check for excessive special characters (Latin/ASCII text only)
        special_chars = sum(1 for c in text if not c.isalnum() and not c.isspace())
        if special_chars > len(text) * 0.3:  # More than 30% special characters
            return True

        # Check for excessive uppercase
        uppercase_chars = sum(1 for c in text if c.isupper())
        return uppercase_chars > len(text) * _EXCESSIVE_UPPERCASE_RATIO
