"""Retry instruction: every rejected paragraph's next prompt says what to do differently."""

from __future__ import annotations

from acolyte.domain.retry_feedback import retry_instruction


def test_self_reference_asks_for_facts_from_the_quotes() -> None:
    text = retry_instruction("self_reference: 執筆は不可能")
    assert "執筆できない" in text
    assert "self_reference" not in text


def test_format_violation_names_the_detected_problem() -> None:
    text = retry_instruction("citation_format_violation: unknown_citation_id: S9")
    assert "出典" in text
    assert "S9" not in text
    assert "citation_format_violation" not in text


def test_empty_output_has_its_own_instruction() -> None:
    assert "空" in retry_instruction("empty_response")


def test_a_missing_citation_marker_asks_for_the_marker_format() -> None:
    text = retry_instruction("missing_citation_marker")
    assert "[S1]" in text
    assert "出典の印がなかった" in text
    assert "missing_citation_marker" not in text
