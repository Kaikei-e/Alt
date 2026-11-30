"""Run-state gateway: reads a run's final graph state back from its checkpoint thread."""

from __future__ import annotations

from uuid import uuid4

import pytest
from langgraph.checkpoint.base import BaseCheckpointSaver
from langgraph.checkpoint.memory import InMemorySaver
from langgraph.graph import END, StateGraph
from langgraph.graph.state import CompiledStateGraph
from pydantic import BaseModel

from acolyte.gateway.langgraph_run_state_gw import LangGraphRunStateGateway
from acolyte.port.run_state import CheckpointingDisabledError


class _State(BaseModel):
    value: str = ""


class _Write:
    async def __call__(self, state: _State) -> _State:
        return _State(value="written")


def _graph(*, checkpointer: BaseCheckpointSaver | None) -> CompiledStateGraph:
    graph = StateGraph(_State)
    graph.add_node("write", _Write())
    graph.set_entry_point("write")
    graph.add_edge("write", END)
    return graph.compile(checkpointer=checkpointer)


@pytest.mark.asyncio
async def test_loads_the_state_of_the_run_thread() -> None:
    run_id = uuid4()
    graph = _graph(checkpointer=InMemorySaver())
    await graph.ainvoke({}, {"configurable": {"thread_id": f"acolyte-run:{run_id}"}})
    gateway = LangGraphRunStateGateway(checkpointing_enabled=True)
    gateway.set_graph(graph)

    assert await gateway.load_run_state(run_id) == {"value": "written"}


@pytest.mark.asyncio
async def test_unknown_run_has_no_state() -> None:
    gateway = LangGraphRunStateGateway(checkpointing_enabled=True)
    gateway.set_graph(_graph(checkpointer=InMemorySaver()))

    assert await gateway.load_run_state(uuid4()) is None


@pytest.mark.asyncio
async def test_disabled_checkpointing_is_its_own_error_not_a_missing_run() -> None:
    gateway = LangGraphRunStateGateway(checkpointing_enabled=False)
    gateway.set_graph(_graph(checkpointer=None))

    with pytest.raises(CheckpointingDisabledError, match="disabled"):
        await gateway.load_run_state(uuid4())


@pytest.mark.asyncio
async def test_gateway_without_a_compiled_graph_fails_loudly() -> None:
    with pytest.raises(RuntimeError, match="compiled"):
        await LangGraphRunStateGateway(checkpointing_enabled=True).load_run_state(uuid4())
