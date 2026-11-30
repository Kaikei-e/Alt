"""Relevance gate and time window knobs are validated at startup."""

from __future__ import annotations

import pytest
from pydantic import ValidationError

from acolyte.config.settings import Settings

MAX_FLOOR = 0.2
MIN_EVIDENCE = 3
EVIDENCE_CAP = 10
ENDPOINT_BATCH_LIMIT = 16
ENDPOINT_QUERY_LIMIT = 4096
DEFAULT_BATCH = 8
DEFAULT_CANDIDATE_CHARS = 300
DEFAULT_MAX_CANDIDATES = 60
JST_OFFSET = 9
DEFAULT_MIN_HOURS = 24
DEFAULT_MONTH_MIN_DAYS = 7
DEFAULT_YEAR_MIN_DAYS = 30


def test_defaults_are_conservative() -> None:
    s = Settings()
    assert 0 <= s.rerank_score_floor < MAX_FLOOR
    assert s.min_relevant_evidence >= MIN_EVIDENCE
    assert s.curator_max_evidence == EVIDENCE_CAP
    assert s.rerank_batch_size <= ENDPOINT_BATCH_LIMIT
    assert s.rerank_query_max_chars <= ENDPOINT_QUERY_LIMIT
    assert s.recent_window_days > 0
    assert s.rerank_batch_size == DEFAULT_BATCH
    assert s.rerank_candidate_max_chars == DEFAULT_CANDIDATE_CHARS
    assert s.rerank_max_concurrency == 1
    assert s.rerank_max_candidates == DEFAULT_MAX_CANDIDATES
    assert s.rerank_url == "https://news-creator:9443"
    assert s.time_window_utc_offset_hours == JST_OFFSET
    assert s.time_window_min_hours == DEFAULT_MIN_HOURS
    assert s.time_window_month_min_days == DEFAULT_MONTH_MIN_DAYS
    assert s.time_window_year_min_days == DEFAULT_YEAR_MIN_DAYS


@pytest.mark.parametrize(
    ("name", "value"),
    [
        ("rerank_score_floor", -0.1),
        ("rerank_score_floor", 1.1),
        ("min_relevant_evidence", 0),
        ("curator_max_evidence", 0),
        ("rerank_batch_size", 0),
        ("rerank_batch_size", 17),
        ("rerank_candidate_max_chars", 0),
        ("rerank_max_concurrency", 0),
        ("rerank_max_candidates", 0),
        ("time_window_utc_offset_hours", 15),
        ("time_window_utc_offset_hours", -13),
        ("rerank_timeout_s", 0),
        ("rerank_query_max_chars", 4097),
        ("recent_window_days", 0),
        ("time_window_min_hours", 0),
        ("time_window_month_min_days", 0),
        ("time_window_year_min_days", 0),
    ],
)
def test_out_of_range_values_fail_at_startup(name: str, value: float) -> None:
    with pytest.raises(ValidationError):
        Settings.model_validate({name: value})


@pytest.mark.parametrize("value", ["news-creator:9443", "ftp://news-creator", "", "//news-creator"])
def test_rerank_url_needs_an_http_scheme(value: str) -> None:
    with pytest.raises(ValidationError):
        Settings.model_validate({"rerank_url": value})


def test_rerank_url_loses_a_trailing_slash() -> None:
    assert Settings.model_validate({"rerank_url": "https://news-creator.test:9443/"}).rerank_url == (
        "https://news-creator.test:9443"
    )


@pytest.mark.parametrize("offset", [-12, 0, 14])
def test_utc_offset_bounds_are_accepted(offset: int) -> None:
    assert Settings.model_validate({"time_window_utc_offset_hours": offset}).time_window_utc_offset_hours == offset
