"""How scripts/resume_run.py ends when an operator stops it."""

from __future__ import annotations

import asyncio
import contextlib
import os
import signal
import sys
from pathlib import Path

import pytest

from scripts import resume_run


def _run_script(monkeypatch: pytest.MonkeyPatch, tmp_path: Path, stop: signal.Signals) -> list[str]:
    """Run main() with a resume that receives *stop* while it works; return how that resume ended."""
    ended: list[str] = []

    async def resume(_run_id: str, _token: str) -> None:
        os.kill(os.getpid(), stop)
        try:
            await asyncio.sleep(0.2)
        except asyncio.CancelledError:
            ended.append("cancelled")
            raise
        ended.append("finished")

    token_file = tmp_path / "token"
    token_file.write_text("token")
    monkeypatch.setattr(resume_run, "_resume", resume)
    monkeypatch.setattr(sys, "argv", ["resume_run.py", "--run-id", "run-1", "--token-file", str(token_file)])
    with contextlib.suppress(KeyboardInterrupt, asyncio.CancelledError):
        resume_run.main()
    return ended


@pytest.mark.parametrize("stop", [signal.SIGINT, signal.SIGTERM, signal.SIGHUP])
def test_a_stopped_resume_is_cancelled(stop: signal.Signals, monkeypatch: pytest.MonkeyPatch, tmp_path: Path) -> None:
    previous = signal.getsignal(stop)
    if stop is not signal.SIGINT:
        # Left alone, the signal would end the whole test process while the script does not handle it.
        signal.signal(stop, lambda *_: None)
    try:
        assert _run_script(monkeypatch, tmp_path, stop) == ["cancelled"]
    finally:
        signal.signal(stop, previous)


def test_a_resume_under_nohup_outlives_its_terminal(monkeypatch: pytest.MonkeyPatch, tmp_path: Path) -> None:
    previous = signal.signal(signal.SIGHUP, signal.SIG_IGN)
    try:
        assert _run_script(monkeypatch, tmp_path, signal.SIGHUP) == ["finished"]
    finally:
        signal.signal(signal.SIGHUP, previous)
