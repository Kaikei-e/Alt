#!/usr/bin/env python3
"""Contract tests for scripts/seed-reranker-model.sh (ADR-001070 §4).

Checks static invariants (matching RerankUsecase.DEFAULT_MODEL, compose volume
name/labels, and mount path) plus CLI behavior via a stub docker binary in a
temporary PATH. Does not require a running Docker daemon.

Run:
    python3 scripts/tests/test-seed-reranker-model.py
"""

from __future__ import annotations

import ast
import asyncio
import os
import pathlib
import stat
import sys
import tempfile
from collections.abc import Callable

ROOT = pathlib.Path(__file__).resolve().parents[2]
SCRIPT = ROOT / "scripts" / "seed-reranker-model.sh"
RERANK_USECASE = ROOT / "news-creator" / "app" / "news_creator" / "usecase" / "rerank_usecase.py"
DOCKERFILE = ROOT / "news-creator" / "Dockerfile"
EXPECTED_COMPOSE_VOLUME = "news_creator_hf_cache"
EXPECTED_MOUNT_PATH = "/home/appuser/.cache/huggingface"
CALLS_WITH_CREATE = 3
CALLS_EXISTING_VOLUME = 2
BASH_BIN = "/bin/bash"


class _Results:
    def __init__(self) -> None:
        self.passed = 0
        self.failed = 0


RESULTS = _Results()


def check(name: str, condition: Callable[[], bool]) -> None:
    try:
        ok = bool(condition())
    except (AssertionError, OSError, ValueError) as exc:
        sys.stdout.write(f"  FAIL  {name} ({type(exc).__name__}: {exc})\n")
        RESULTS.failed += 1
        return
    if ok:
        sys.stdout.write(f"  PASS  {name}\n")
        RESULTS.passed += 1
    else:
        sys.stdout.write(f"  FAIL  {name}\n")
        RESULTS.failed += 1


def extract_rerank_default_model() -> str:
    tree = ast.parse(RERANK_USECASE.read_text(encoding="utf-8"))
    for node in tree.body:
        if isinstance(node, ast.ClassDef) and node.name == "RerankUsecase":
            for stmt in node.body:
                if (
                    isinstance(stmt, ast.Assign)
                    and isinstance(stmt.value, ast.Constant)
                    and isinstance(stmt.value.value, str)
                    and any(
                        isinstance(t, ast.Name) and t.id == "DEFAULT_MODEL" for t in stmt.targets
                    )
                ):
                    return stmt.value.value
    msg = "RerankUsecase.DEFAULT_MODEL not found"
    raise AssertionError(msg)


async def _exec_script(args: list[str], env: dict[str, str]) -> tuple[int, str, str]:
    proc = await asyncio.create_subprocess_exec(
        BASH_BIN,
        str(SCRIPT),
        *args,
        stdout=asyncio.subprocess.PIPE,
        stderr=asyncio.subprocess.PIPE,
        env=env,
    )
    stdout_bytes, stderr_bytes = await proc.communicate()
    return (
        proc.returncode if proc.returncode is not None else -1,
        stdout_bytes.decode("utf-8"),
        stderr_bytes.decode("utf-8"),
    )


def run_with_stub_docker(
    args: list[str], *, volume_exists: bool
) -> tuple[int, str, str, list[list[str]]]:
    with tempfile.TemporaryDirectory() as tmpdir:
        tmp = pathlib.Path(tmpdir)
        log_file = tmp / "docker.log"
        stub = tmp / "docker"
        inspect_rc = "0" if volume_exists else "1"
        stub.write_text(
            "#!/usr/bin/env bash\n"
            "set -euo pipefail\n"
            f'printf "%s\\0" "$@" >> "{log_file}"\n'
            f'printf "\\n" >> "{log_file}"\n'
            'if [ "${1:-}" = "volume" ] && [ "${2:-}" = "inspect" ]; then\n'
            f"  exit {inspect_rc}\n"
            "fi\n"
            "exit 0\n",
            encoding="utf-8",
        )
        stub.chmod(0o755)
        env = dict(os.environ)
        env["PATH"] = f"{tmp}:{env.get('PATH', '')}"
        returncode, stdout, stderr = asyncio.run(_exec_script(args, env))
        calls: list[list[str]] = []
        if log_file.is_file():
            for raw_line in log_file.read_bytes().splitlines():
                parts = [p.decode("utf-8") for p in raw_line.split(b"\x00") if p]
                if parts:
                    calls.append(parts)
        return returncode, stdout, stderr, calls


sys.stdout.write("seed-reranker-model.sh contract\n")

expected_model = extract_rerank_default_model()

check("scripts/seed-reranker-model.sh exists", SCRIPT.is_file)
check(
    "scripts/seed-reranker-model.sh is executable",
    lambda: bool(SCRIPT.stat().st_mode & stat.S_IXUSR),
)
check(
    "script enables set -euo pipefail",
    lambda: "set -euo pipefail" in SCRIPT.read_text(encoding="utf-8"),
)
check(
    f"script pins the same model id as RerankUsecase.DEFAULT_MODEL ({expected_model})",
    lambda: (
        f'"{expected_model}"' in SCRIPT.read_text(encoding="utf-8")
        or f"'{expected_model}'" in SCRIPT.read_text(encoding="utf-8")
    ),
)
check(
    f"script mounts the HF cache at {EXPECTED_MOUNT_PATH}",
    lambda: EXPECTED_MOUNT_PATH in SCRIPT.read_text(encoding="utf-8"),
)
check(
    f"news-creator/Dockerfile prepares {EXPECTED_MOUNT_PATH} for appuser",
    lambda: EXPECTED_MOUNT_PATH in DOCKERFILE.read_text(encoding="utf-8"),
)


def _check_image_required() -> bool:
    returncode, _, stderr, calls = run_with_stub_docker([], volume_exists=False)
    return returncode != 0 and "--image" in stderr and len(calls) == 0


check("--image is required and exits non-zero without invoking docker", _check_image_required)


def _check_creates_volume_and_runs_with_default_project() -> bool:
    image = "ghcr.io/kaikei-e/alt-news-creator:main"
    returncode, _, _, calls = run_with_stub_docker(["--image", image], volume_exists=False)
    if returncode != 0 or len(calls) != CALLS_WITH_CREATE:
        return False
    inspect_cmd, create_cmd, run_cmd = calls
    expected_vol = f"alt_{EXPECTED_COMPOSE_VOLUME}"
    inspect_ok = inspect_cmd == ["volume", "inspect", expected_vol]
    create_ok = (
        create_cmd[:2] == ["volume", "create"]
        and "com.docker.compose.project=alt" in create_cmd
        and f"com.docker.compose.volume={EXPECTED_COMPOSE_VOLUME}" in create_cmd
        and create_cmd[-1] == expected_vol
    )
    joined_run = " ".join(run_cmd)
    run_ok = (
        run_cmd[:2] == ["run", "--rm"]
        and "--user" in run_cmd
        and "1000:1000" in run_cmd
        and f"{expected_vol}:{EXPECTED_MOUNT_PATH}" in run_cmd
        and image in run_cmd
        and "CrossEncoder" in joined_run
        and expected_model in joined_run
        and "device='cpu'" in joined_run
    )
    return inspect_ok and create_ok and run_ok


check(
    "default --project creates compose-labelled volume alt_news_creator_hf_cache and runs CrossEncoder seed",
    _check_creates_volume_and_runs_with_default_project,
)


def _check_custom_project_and_idempotent_existing_volume() -> bool:
    image = "alt-news-creator:local"
    returncode, _, _, calls = run_with_stub_docker(
        ["--project", "altdev", "--image", image], volume_exists=True
    )
    if returncode != 0 or len(calls) != CALLS_EXISTING_VOLUME:
        return False
    inspect_cmd, run_cmd = calls
    expected_vol = f"altdev_{EXPECTED_COMPOSE_VOLUME}"
    return (
        inspect_cmd == ["volume", "inspect", expected_vol]
        and f"{expected_vol}:{EXPECTED_MOUNT_PATH}" in run_cmd
        and image in run_cmd
    )


check(
    "custom --project skips volume create when volume exists (idempotent) and mounts <project>_news_creator_hf_cache",
    _check_custom_project_and_idempotent_existing_volume,
)


def _check_custom_project_labels_when_creating() -> bool:
    image = "alt-news-creator:local"
    returncode, _, _, calls = run_with_stub_docker(
        ["--project", "staging", "--image", image], volume_exists=False
    )
    if returncode != 0 or len(calls) != CALLS_WITH_CREATE:
        return False
    _, create_cmd, _ = calls
    return (
        "com.docker.compose.project=staging" in create_cmd
        and f"com.docker.compose.volume={EXPECTED_COMPOSE_VOLUME}" in create_cmd
        and create_cmd[-1] == f"staging_{EXPECTED_COMPOSE_VOLUME}"
    )


check(
    "custom --project sets matching compose project and volume labels on create",
    _check_custom_project_labels_when_creating,
)

sys.stdout.write(f"\n{RESULTS.passed} passed, {RESULTS.failed} failed\n")
sys.exit(1 if RESULTS.failed else 0)
