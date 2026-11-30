"""Clock and window settings every GathererNode in a test is built with."""

from __future__ import annotations

from datetime import UTC, datetime
from typing import TYPE_CHECKING, TypedDict

from acolyte.domain.time_window import WindowRules

if TYPE_CHECKING:
    from collections.abc import Callable

FIXED_NOW = datetime(2026, 11, 30, 9, 30, tzinfo=UTC)
MIN_HOURS = 24


class GathererDeps(TypedDict):
    clock: Callable[[], datetime]
    window_rules: WindowRules


GATHERER_DEPS: GathererDeps = {
    "clock": lambda: FIXED_NOW,
    "window_rules": WindowRules(
        recent_days=30, utc_offset_hours=0, min_hours=MIN_HOURS, month_min_days=7, year_min_days=30
    ),
}
