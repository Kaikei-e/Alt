"""Shared quote candidate policy for tests."""

from acolyte.domain.quote_candidate import QuoteCandidatePolicy

TEST_QUOTE_POLICY = QuoteCandidatePolicy(
    max_chars=300, max_symbol_ratio=0.2, preamble_max_chars=40, min_chars=8, fallback_min_chars=20
)
