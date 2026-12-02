"""Quality-gate wiring: failure code, guard order, per-run ledger reset, circuit breaker and settings."""

from __future__ import annotations

from typing import TYPE_CHECKING, cast
from uuid import uuid4

import pytest
from connectrpc.code import Code
from connectrpc.errors import ConnectError
from pydantic import ValidationError

from acolyte.config.settings import Settings
from acolyte.gen.proto.alt.acolyte.v1 import acolyte_pb2
from acolyte.handler.connect_service import AcolyteConnectService
from acolyte.usecase.graph.report_graph import (
    NO_EVIDENCE_FAILURE_CODE,
    QUALITY_GATE_FAILED_FAILURE_CODE,
    _finalize_guard,
    _reset_failure_state,
)
from acolyte.usecase.start_run_uc import _CIRCUIT_BREAKER_FAILURE_CODES
from tests.conftest import make_request_ctx
from tests.unit.test_rerun_section import RUN_ID, FakeRunState, make_run_state
from tests.unit.test_rerun_section_version_consistency import _LockingRepo, _SlowLLM

if TYPE_CHECKING:
    from acolyte.port.report_repository import ReportRepositoryPort

_CURATED: list[dict] = [{"id": "uuid-1", "type": "article"}]
_FACTS: list[dict] = [{"fact_id": "f1"}]


@pytest.mark.asyncio
async def test_guard_aborts_with_the_gate_failure_code_and_message() -> None:
    result = await _finalize_guard(
        {
            "curated": _CURATED,
            "extracted_facts": _FACTS,
            "quality_gate_failure": "Quality gate failed — analysis: empty body",
        }
    )

    assert result == {
        "failure_code": QUALITY_GATE_FAILED_FAILURE_CODE,
        "error": "Quality gate failed — analysis: empty body",
    }


@pytest.mark.asyncio
async def test_guard_lets_a_passed_gate_through_and_keeps_evidence_failures_first() -> None:
    assert await _finalize_guard({"curated": _CURATED, "extracted_facts": _FACTS, "quality_gate_failure": None}) == {}

    no_evidence = await _finalize_guard({"curated": [], "quality_gate_failure": "x"})
    assert no_evidence["failure_code"] == NO_EVIDENCE_FAILURE_CODE


@pytest.mark.asyncio
async def test_reentry_clears_the_previous_attempts_remediation_ledger() -> None:
    cleared = await _reset_failure_state({})

    assert cleared["quality_gate_failure"] is None
    assert cleared["dropped_claim_ids"] == {}
    assert cleared["rewritten_claim_ids"] == {}
    assert cleared["retried_claim_ids"] == {}
    assert cleared["critic_warnings"] == []
    assert cleared["claim_plans"] is None
    for key in ("section_paragraphs", "sections", "section_citations", "best_sections", "best_section_metrics"):
        assert cleared[key] == {}
    assert cleared["critique"] is None
    assert cleared["revision_count"] == 0


def test_gate_failure_is_transient_so_the_circuit_breaker_does_not_hold_the_retry() -> None:
    assert QUALITY_GATE_FAILED_FAILURE_CODE not in _CIRCUIT_BREAKER_FAILURE_CODES


def test_minimum_length_ratio_is_validated() -> None:
    assert Settings(acolyte_db_dsn="x").section_min_length_ratio == pytest.approx(0.5)
    bad_values: tuple[float, ...] = (0, -0.1, 1.5)
    for bad in bad_values:
        with pytest.raises(ValidationError):
            Settings(acolyte_db_dsn="x", section_min_length_ratio=bad)


def _service(run_state: FakeRunState | None, repo: _LockingRepo) -> AcolyteConnectService:
    service = AcolyteConnectService(Settings(acolyte_db_dsn="x"), cast("ReportRepositoryPort", repo), llm=_SlowLLM())
    if run_state is not None:
        service.set_run_state(run_state)
    return service


def _request(report_id: object, section_key: str) -> acolyte_pb2.RerunSectionRequest:
    return acolyte_pb2.RerunSectionRequest(report_id=str(report_id), section_key=section_key)


@pytest.mark.asyncio
async def test_rerun_without_a_checkpoint_is_a_failed_precondition_that_names_the_cause() -> None:
    report_id = uuid4()
    repo = _LockingRepo(report_id)

    with pytest.raises(ConnectError) as excinfo:
        await _service(FakeRunState(), repo).rerun_section(
            _request(report_id, "analysis"), ctx=make_request_ctx("RerunSection")
        )

    assert excinfo.value.code == Code.FAILED_PRECONDITION
    assert "checkpoint" in excinfo.value.message
    assert repo.report.current_version == 1


@pytest.mark.asyncio
async def test_rerun_that_would_have_no_citation_is_a_failed_precondition_and_writes_nothing() -> None:
    report_id = uuid4()
    repo = _LockingRepo(report_id)
    run_state = FakeRunState({RUN_ID: make_run_state(evidence=False)})

    with pytest.raises(ConnectError) as excinfo:
        await _service(run_state, repo).rerun_section(
            _request(report_id, "analysis"), ctx=make_request_ctx("RerunSection")
        )

    assert excinfo.value.code == Code.FAILED_PRECONDITION
    assert "no citation" in excinfo.value.message
    assert repo.report.current_version == 1
    assert repo.orphaned_section_bodies() == []


@pytest.mark.asyncio
async def test_rerun_without_a_run_state_store_is_unimplemented_not_a_silent_fallback() -> None:
    report_id = uuid4()

    with pytest.raises(ConnectError) as excinfo:
        await _service(None, _LockingRepo(report_id)).rerun_section(
            _request(report_id, "analysis"), ctx=make_request_ctx("RerunSection")
        )

    assert excinfo.value.code == Code.UNIMPLEMENTED
