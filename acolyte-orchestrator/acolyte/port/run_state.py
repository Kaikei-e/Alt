"""Run state port — a finished run's final pipeline state."""

from __future__ import annotations

from typing import Protocol
from uuid import UUID


class CheckpointingDisabledError(RuntimeError):
    """Raised when no run state is kept at all because checkpointing is switched off."""


class RunStatePort(Protocol):
    async def load_run_state(self, run_id: UUID) -> dict | None:
        """Final state of the run's pipeline, or ``None`` when none was kept for that run.

        Raises ``CheckpointingDisabledError`` when the deployment keeps no run state.
        """
        ...
