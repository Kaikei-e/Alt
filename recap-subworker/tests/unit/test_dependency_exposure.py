"""The lock and the image keep out the packages and downloads ADR-001101 removed."""

from __future__ import annotations

import re
import tomllib
from pathlib import Path

SERVICE_ROOT = Path(__file__).resolve().parents[2]
PACKAGES_WITHOUT_A_FIXED_RELEASE = {"orjson", "pillow"}


def test_lock_excludes_packages_without_a_fixed_release() -> None:
    lock = tomllib.loads((SERVICE_ROOT / "uv.lock").read_text(encoding="utf-8"))
    locked = {package["name"] for package in lock["package"]}

    assert "transformers" in locked
    assert locked.isdisjoint(PACKAGES_WITHOUT_A_FIXED_RELEASE)


def test_runtime_image_disables_hub_kernel_downloads() -> None:
    dockerfile = (SERVICE_ROOT / "Dockerfile.recap-subworker").read_text(encoding="utf-8")
    runtime_stage = dockerfile.rsplit("\nFROM ", 1)[1]

    assert re.search(r"^(?:ENV)?\s+USE_HUB_KERNELS=NO\b", runtime_stage, re.MULTILINE)
