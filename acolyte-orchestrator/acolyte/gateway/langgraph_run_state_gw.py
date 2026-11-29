"""Reads a run's final pipeline state from its LangGraph checkpoint thread."""

from __future__ import annotations

from typing import TYPE_CHECKING
from uuid import UUID

from acolyte.port.run_state import CheckpointingDisabledError

if TYPE_CHECKING:
    from langgraph.graph.state import CompiledStateGraph


class LangGraphRunStateGateway:
    """The compiled graph is set at startup because the checkpointer opens with the app lifespan."""

    def __init__(self, *, checkpointing_enabled: bool) -> None:
        self._checkpointing_enabled = checkpointing_enabled
        self._graph: CompiledStateGraph | None = None

    def set_graph(self, graph: CompiledStateGraph) -> None:
        self._graph = graph

    async def load_run_state(self, run_id: UUID) -> dict | None:
        if not self._checkpointing_enabled:
            msg = "checkpointing is disabled, so no run state is kept"
            raise CheckpointingDisabledError(msg)
        if self._graph is None:
            msg = "run state requested before the checkpointed graph was compiled"
            raise RuntimeError(msg)
        snapshot = await self._graph.aget_state({"configurable": {"thread_id": f"acolyte-run:{run_id}"}})
        return dict(snapshot.values) if snapshot.values else None
