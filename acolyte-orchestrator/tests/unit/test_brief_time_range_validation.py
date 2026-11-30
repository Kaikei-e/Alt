from __future__ import annotations

import pytest

from acolyte.domain.brief import ReportBrief


@pytest.mark.parametrize("value", ["P1M", "P1Y", "P2W", "PT36H"])
def test_supported_durations_are_accepted(value: str) -> None:
    assert ReportBrief.from_scope({"topic": "Example Corp", "time_range": value}, "custom").time_range == value


@pytest.mark.parametrize("value", ["soon", "7 days", "P", "P1.5D"])
def test_unparseable_time_range_is_rejected_at_construction(value: str) -> None:
    with pytest.raises(ValueError, match="time_range"):
        ReportBrief.from_scope({"topic": "Example Corp", "time_range": value}, "custom")
