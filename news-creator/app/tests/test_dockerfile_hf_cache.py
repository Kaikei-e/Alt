"""Dockerfile prepares writable Hugging Face cache dir for appuser (ADR-001070)."""

from __future__ import annotations

import re
from pathlib import Path

DOCKERFILE = Path(__file__).resolve().parents[2] / "Dockerfile"
HF_CACHE_DIR = "/home/appuser/.cache/huggingface"


def _runtime_stage(text: str) -> str:
    marker = "AS runtime"
    assert marker in text
    return text.split(marker, 1)[1]


def test_dockerfile_creates_hf_cache_dir_owned_by_appuser_before_user_switch() -> None:
    """Fresh named volumes mounted at HF cache inherit appuser (1000:1000) ownership."""
    runtime = _runtime_stage(DOCKERFILE.read_text(encoding="utf-8"))
    user_switch = runtime.index("USER appuser")
    before_user = runtime[:user_switch]

    assert HF_CACHE_DIR in before_user, (
        f"runtime stage must create {HF_CACHE_DIR} before USER appuser"
    )
    assert re.search(
        r"chown\s+(?:-R\s+)?appuser:appuser\s+/home/appuser/\.cache(?:/huggingface)?\b"
        r"|install\s+-d\s+[^\n]*-o\s+appuser\s+-g\s+appuser[^\n]*/home/appuser/\.cache/huggingface",
        before_user,
    ), f"runtime stage must assign appuser:appuser ownership to {HF_CACHE_DIR}"
