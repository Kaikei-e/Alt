"""HTML cleaning utilities for article content using nh3."""

from __future__ import annotations

import logging
import re
from collections.abc import Iterator

import nh3

from news_creator.domain.prompt_boundary import (
    sanitize_untrusted_content,
    wrap_untrusted_content,
)

logger = logging.getLogger(__name__)

_PROMPT_CONTROL_TOKEN_RE = re.compile(
    r"<\|(?:im_start|im_end|system|user|assistant|endoftext)\|>"
    r"|</?think>"
    r"|</?\s*article_content\s*>",
    re.IGNORECASE,
)


def sanitize_for_prompt(text: str) -> str:
    """Sanitize untrusted text before interpolating it into an LLM prompt."""
    if not text:
        return ""
    cleaned = sanitize_untrusted_content(text)
    return _PROMPT_CONTROL_TOKEN_RE.sub("", cleaned)


__all__ = [
    "clean_html_content",
    "sanitize_for_prompt",
    "wrap_untrusted_content",
]


_HTML_RATIO_THRESHOLD = 0.3
_HTML_TAG_COUNT_THRESHOLD = 50


def _iter_tag_spans(content: str) -> Iterator[tuple[int, int]]:
    """Yield ``(start, end)`` spans matching ``<[^>]+>`` in a single linear pass."""
    pos = 0
    length = len(content)
    while pos < length:
        start = content.find("<", pos)
        if start == -1:
            break
        gt = content.find(">", start + 1)
        if gt == -1:
            break
        if gt == start + 1:
            # Empty "<>" has no inner characters for [^>]+; skip past ">".
            pos = gt + 1
            continue
        yield start, gt + 1
        pos = gt + 1


def _strip_html_tags(content: str) -> str:
    """Replace each ``<[^>]+>`` span with a single space in linear time."""
    if "<" not in content:
        return content
    parts: list[str] = []
    last = 0
    for start, end in _iter_tag_spans(content):
        parts.append(content[last:start])
        parts.append(" ")
        last = end
    if last == 0:
        return content
    parts.append(content[last:])
    return "".join(parts)


def clean_html_content(content: str, article_id: str = "") -> tuple[str, bool]:
    """
    Remove HTML tags and extract text content from HTML using nh3.

    Args:
        content: Content that may contain HTML
        article_id: Article ID for logging (optional)

    Returns:
        Tuple of (cleaned_text, was_html)
        - cleaned_text: Text content with HTML removed
        - was_html: True if HTML was detected and removed
    """
    if not content:
        return "", False

    # Markup starts with a tag. The tags in any other text are code samples of the article.
    if not content.lstrip().startswith("<"):
        return content, False

    original_length = len(content)

    # Check if content appears to be HTML
    # Look for HTML doctype, html tags, or high ratio of HTML tags
    html_indicators = [
        content.strip().startswith("<!doctype"),
        content.strip().startswith("<!DOCTYPE"),
        content.strip().startswith("<html"),
        content.strip().startswith("<HTML"),
    ]

    # Count HTML tags
    html_tag_count = 0
    html_tag_chars = 0
    for start, end in _iter_tag_spans(content):
        html_tag_count += 1
        html_tag_chars += end - start
    html_ratio = (html_tag_chars / len(content)) if content else 0.0

    is_html = any(html_indicators) or (
        html_ratio > _HTML_RATIO_THRESHOLD
        and html_tag_count > _HTML_TAG_COUNT_THRESHOLD
    )

    if not is_html:
        # Not HTML, return as-is
        return content, False

    # Log HTML detection
    logger.warning(
        "HTML content detected, cleaning with nh3",
        extra={
            "article_id": article_id,
            "original_length": original_length,
            "html_tag_count": html_tag_count,
            "html_ratio": round(html_ratio * 100, 2),
        },
    )

    try:
        # Use nh3 to strip all HTML tags and get text content
        # nh3.clean with tags=set() removes all tags (and script/style content)
        cleaned = nh3.clean(content, tags=set())

        # Remove HTML entities that might remain
        cleaned = nh3.clean(cleaned, tags=set())

        # Remove excessive whitespace
        cleaned = re.sub(r"\s+", " ", cleaned)

        # Remove leading/trailing whitespace
        cleaned = cleaned.strip()

        # Remove common HTML artifacts that might remain
        # Remove CSS-like patterns (property:value)
        cleaned = re.sub(r"\b[a-zA-Z-]+:\s*[^;]+;?", " ", cleaned)

        # Remove URL-like patterns that are likely CSS/JS references
        cleaned = re.sub(r"https?://[^\s]+", " ", cleaned)

        # Remove repeated punctuation or special characters
        cleaned = re.sub(
            r"[^\w\s\u3040-\u309F\u30A0-\u30FF\u4E00-\u9FAF]{3,}", " ", cleaned
        )

        # Final whitespace cleanup
        cleaned = re.sub(r"\s+", " ", cleaned).strip()

        cleaned_length = len(cleaned)
        reduction_ratio = (
            (1 - (cleaned_length / original_length)) * 100 if original_length > 0 else 0
        )

        logger.info(
            "HTML content cleaned with nh3",
            extra={
                "article_id": article_id,
                "original_length": original_length,
                "cleaned_length": cleaned_length,
                "reduction_ratio": round(reduction_ratio, 2),
            },
        )

        # If cleaned content is too short (less than 10% of original), it might be mostly HTML
        if cleaned_length < original_length * 0.1:
            logger.warning(
                "Cleaned content is very short, may indicate mostly HTML",
                extra={
                    "article_id": article_id,
                    "original_length": original_length,
                    "cleaned_length": cleaned_length,
                    "cleaned_preview": cleaned[:200],
                },
            )

    except (ValueError, TypeError, RuntimeError) as e:
        logger.exception(
            "Failed to clean HTML with nh3, falling back to regex",
            extra={
                "article_id": article_id,
                "error": str(e),
            },
        )
        # Fallback to regex-based cleaning
        cleaned = _strip_html_tags(content)
        cleaned = re.sub(r"&[a-zA-Z0-9#]+;", " ", cleaned)
        cleaned = re.sub(r"\s+", " ", cleaned).strip()
        return cleaned, True
    else:
        return cleaned, True
