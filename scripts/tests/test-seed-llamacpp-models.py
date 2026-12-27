#!/usr/bin/env python3
"""Behaviour tests for scripts/seed-llamacpp-models.sh and its in-container seed logic.

Runs the POSIX sh seed script directly on the host with stub wget, sha256sum,
and sleep executables on PATH (no Docker daemon, no network, zero real waits),
plus verifies the outer docker wrapper via a stub docker binary.

Run:
    python3 -m pytest scripts/tests/test-seed-llamacpp-models.py
    python3 scripts/tests/test-seed-llamacpp-models.py
"""

from __future__ import annotations

import asyncio
import hashlib
import json
import os
import pathlib
import sys
import tempfile
from collections.abc import Callable
from dataclasses import dataclass

ROOT = pathlib.Path(__file__).resolve().parents[2]
WRAPPER_SCRIPT = ROOT / "scripts" / "seed-llamacpp-models.sh"
INNER_SCRIPT = ROOT / "scripts" / "seed-llamacpp-models-inner.sh"
EMBEDDER_SCRIPT = ROOT / "scripts" / "seed-embedder-model.sh"
OLLAMA_MANIFEST = "manifests/registry.ollama.ai/library/bge-m3/latest"
SH_BIN = "/bin/sh"
BASH_BIN = "/bin/bash"

GGUF_NAME = "gemma-4-E4B_q4_0-it.gguf"
MTP_NAME = "mtp-gemma-4-E4B-it-Q4_0.gguf"
GGUF_URL = "https://example.invalid/gemma-4-E4B_q4_0-it.gguf"
MTP_URL = "https://example.invalid/mtp-gemma-4-E4B-it-Q4_0.gguf"

DEFAULT_ATTEMPTS = 5
DEFAULT_TIMEOUT_SECS = "60"
DEFAULT_WAITS_COUNT = DEFAULT_ATTEMPTS - 1
TWO_ATTEMPTS = 2
THREE_ATTEMPTS = 3
CUSTOM_TIMEOUT_SECS = "15"
DOCKER_CALLS_WITH_CREATE = 3


@dataclass(frozen=True)
class RunSpec:
    wget_body: str
    gguf_expected: str
    mtp_expected: str
    extra_env: dict[str, str] | None = None
    sha256sum_body: str | None = None
    fail_on_sleep: bool = False


@dataclass
class RunResult:
    returncode: int
    stdout: str
    stderr: str
    wget_calls: list[list[str]]
    sleep_calls: list[str]
    models_dir: pathlib.Path


def sha256_hex(data: bytes) -> str:
    return hashlib.sha256(data).hexdigest()


def _write_executable(path: pathlib.Path, content: str) -> None:
    path.write_text(content, encoding="utf-8")
    path.chmod(0o755)


def _read_nul_records(log_file: pathlib.Path) -> list[list[str]]:
    if not log_file.is_file():
        return []
    calls: list[list[str]] = []
    for raw_record in log_file.read_bytes().split(b"\x1e"):
        parts = [p.decode("utf-8") for p in raw_record.split(b"\x00") if p]
        if parts:
            calls.append(parts)
    return calls


async def _exec(cmd: list[str], env: dict[str, str]) -> tuple[int, str, str]:
    proc = await asyncio.create_subprocess_exec(
        *cmd,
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


def _make_stub_sleep(bin_dir: pathlib.Path, sleep_log: pathlib.Path, *, fail: bool = False) -> None:
    if fail:
        body = "#!/bin/sh\necho 'sleep should not be called' >&2\nexit 99\n"
    else:
        body = f'#!/bin/sh\nprintf "%s\\n" "$1" >> "{sleep_log}"\nexit 0\n'
    _write_executable(bin_dir / "sleep", body)


def _run_inner(tmp: pathlib.Path, spec: RunSpec) -> RunResult:
    bin_dir = tmp / "bin"
    bin_dir.mkdir(exist_ok=True)
    models_dir = tmp / "models"
    models_dir.mkdir(exist_ok=True)
    source_dir = tmp / "source"
    source_dir.mkdir(exist_ok=True)

    wget_log = tmp / "wget.log"
    sleep_log = tmp / "sleep.log"
    _write_executable(bin_dir / "wget", spec.wget_body.format(wget_log=wget_log, tmp=tmp))
    _make_stub_sleep(bin_dir, sleep_log, fail=spec.fail_on_sleep)
    if spec.sha256sum_body is not None:
        _write_executable(bin_dir / "sha256sum", spec.sha256sum_body)

    env = dict(os.environ)
    env["PATH"] = f"{bin_dir}:{env.get('PATH', '')}"
    env["MODELS_DIR"] = str(models_dir)
    env["SOURCE_DIR"] = str(source_dir)
    env["GGUF_URL"] = GGUF_URL
    env["MTP_GGUF_URL"] = MTP_URL
    env["GGUF_SHA256_EXPECTED"] = spec.gguf_expected
    env["MTP_SHA256_EXPECTED"] = spec.mtp_expected
    for key in ("SEED_MAX_ATTEMPTS", "SEED_RETRY_BASE_WAIT", "SEED_WGET_TIMEOUT"):
        env.pop(key, None)
    if spec.extra_env:
        env.update(spec.extra_env)

    rc, stdout, stderr = asyncio.run(_exec([SH_BIN, str(INNER_SCRIPT)], env))
    sleep_calls = (
        [line for line in sleep_log.read_text(encoding="utf-8").splitlines() if line]
        if sleep_log.is_file()
        else []
    )
    return RunResult(
        returncode=rc,
        stdout=stdout,
        stderr=stderr,
        wget_calls=_read_nul_records(wget_log),
        sleep_calls=sleep_calls,
        models_dir=models_dir,
    )


def _extract_flag_value(argv: list[str], flag: str) -> str | None:
    for idx, token in enumerate(argv):
        if token == flag and idx + 1 < len(argv):
            return argv[idx + 1]
    return None


def test_existing_valid_files_are_left_alone() -> None:
    with tempfile.TemporaryDirectory() as tmpdir:
        tmp = pathlib.Path(tmpdir)
        models_dir = tmp / "models"
        models_dir.mkdir()
        gguf_data = b"already-here-gguf"
        mtp_data = b"already-here-mtp"
        (models_dir / GGUF_NAME).write_bytes(gguf_data)
        (models_dir / MTP_NAME).write_bytes(mtp_data)

        res = _run_inner(
            tmp,
            RunSpec(
                wget_body="#!/bin/sh\necho 'wget should not be called' >&2\nexit 99\n",
                gguf_expected=sha256_hex(gguf_data),
                mtp_expected=sha256_hex(mtp_data),
                fail_on_sleep=True,
            ),
        )

        assert res.returncode == 0, res.stderr
        assert res.wget_calls == []
        assert f"{GGUF_NAME}: already present with matching sha256" in res.stdout
        assert f"{MTP_NAME}: already present with matching sha256" in res.stdout


def test_resumes_partial_download_with_continue_and_60s_timeout() -> None:
    with tempfile.TemporaryDirectory() as tmpdir:
        tmp = pathlib.Path(tmpdir)
        models_dir = tmp / "models"
        models_dir.mkdir()
        mtp_data = b"mtp-present"
        (models_dir / MTP_NAME).write_bytes(mtp_data)
        full_gguf = b"first-chunk-second-chunk"

        wget_body = (
            "#!/bin/sh\n"
            'printf "%s\\0" "$@" >> "{wget_log}"\n'
            'printf "\\036" >> "{wget_log}"\n'
            'out=""\n'
            'prev=""\n'
            'for arg in "$@"; do\n'
            '  if [ "$prev" = "-O" ]; then out="$arg"; fi\n'
            '  prev="$arg"\n'
            "done\n"
            'count_file="{tmp}/wget-count"\n'
            "count=0\n"
            'if [ -f "$count_file" ]; then count="$(cat "$count_file")"; fi\n'
            "count=$((count + 1))\n"
            'printf "%s" "$count" > "$count_file"\n'
            'if [ "$count" -eq 1 ]; then\n'
            '  printf "first-chunk-" > "$out"\n'
            '  echo "wget: download timed out" >&2\n'
            "  exit 1\n"
            "fi\n"
            'if [ ! -f "$out" ] || [ "$(cat "$out")" != "first-chunk-" ]; then\n'
            '  echo "expected .part to be preserved before resume" >&2\n'
            "  exit 98\n"
            "fi\n"
            'printf "second-chunk" >> "$out"\n'
            "exit 0\n"
        )

        res = _run_inner(
            tmp,
            RunSpec(
                wget_body=wget_body,
                gguf_expected=sha256_hex(full_gguf),
                mtp_expected=sha256_hex(mtp_data),
            ),
        )

        assert res.returncode == 0, res.stderr
        assert len(res.wget_calls) == TWO_ATTEMPTS
        for argv in res.wget_calls:
            assert "-c" in argv, f"missing -c in {argv}"
            assert _extract_flag_value(argv, "-T") == DEFAULT_TIMEOUT_SECS, (
                f"expected -T {DEFAULT_TIMEOUT_SECS} in {argv}"
            )
        assert len(res.sleep_calls) == 1
        assert int(res.sleep_calls[0]) > 0
        assert (models_dir / GGUF_NAME).read_bytes() == full_gguf
        assert not (models_dir / f"{GGUF_NAME}.part").exists()
        assert "attempt 1" in res.stderr.lower()


def test_sha256_mismatch_deletes_part_and_retries_from_zero() -> None:
    with tempfile.TemporaryDirectory() as tmpdir:
        tmp = pathlib.Path(tmpdir)
        models_dir = tmp / "models"
        models_dir.mkdir()
        mtp_data = b"mtp-present"
        (models_dir / MTP_NAME).write_bytes(mtp_data)
        good_gguf = b"clean-redownloaded-gguf"

        wget_body = (
            "#!/bin/sh\n"
            'printf "%s\\0" "$@" >> "{wget_log}"\n'
            'printf "\\036" >> "{wget_log}"\n'
            'out=""\n'
            'prev=""\n'
            'for arg in "$@"; do\n'
            '  if [ "$prev" = "-O" ]; then out="$arg"; fi\n'
            '  prev="$arg"\n'
            "done\n"
            'count_file="{tmp}/wget-count"\n'
            "count=0\n"
            'if [ -f "$count_file" ]; then count="$(cat "$count_file")"; fi\n'
            "count=$((count + 1))\n"
            'printf "%s" "$count" > "$count_file"\n'
            'if [ "$count" -eq 1 ]; then\n'
            '  printf "corrupt-bytes" > "$out"\n'
            "  exit 0\n"
            "fi\n"
            'if [ -e "$out" ]; then\n'
            '  echo "corrupt .part was not deleted before retry" >&2\n'
            "  exit 97\n"
            "fi\n"
            'printf "clean-redownloaded-gguf" > "$out"\n'
            "exit 0\n"
        )

        res = _run_inner(
            tmp,
            RunSpec(
                wget_body=wget_body,
                gguf_expected=sha256_hex(good_gguf),
                mtp_expected=sha256_hex(mtp_data),
            ),
        )

        assert res.returncode == 0, res.stderr
        assert len(res.wget_calls) == TWO_ATTEMPTS
        assert (models_dir / GGUF_NAME).read_bytes() == good_gguf
        assert not (models_dir / f"{GGUF_NAME}.part").exists()
        assert "sha256" in res.stderr.lower()


def test_http_416_on_complete_part_verifies_and_uses_file_without_looping() -> None:
    with tempfile.TemporaryDirectory() as tmpdir:
        tmp = pathlib.Path(tmpdir)
        models_dir = tmp / "models"
        models_dir.mkdir()
        mtp_data = b"mtp-present"
        (models_dir / MTP_NAME).write_bytes(mtp_data)
        full_gguf = b"already-complete-part-payload"
        (models_dir / f"{GGUF_NAME}.part").write_bytes(full_gguf)

        wget_body = (
            "#!/bin/sh\n"
            'printf "%s\\0" "$@" >> "{wget_log}"\n'
            'printf "\\036" >> "{wget_log}"\n'
            'out=""\n'
            'prev=""\n'
            'for arg in "$@"; do\n'
            '  if [ "$prev" = "-O" ]; then out="$arg"; fi\n'
            '  prev="$arg"\n'
            "done\n"
            'if [ ! -f "$out" ]; then\n'
            '  echo "complete .part was deleted before wget -c" >&2\n'
            "  exit 96\n"
            "fi\n"
            'echo "wget: server returned error: HTTP/1.1 416 Range Not Satisfiable" >&2\n'
            "exit 1\n"
        )

        res = _run_inner(
            tmp,
            RunSpec(
                wget_body=wget_body,
                gguf_expected=sha256_hex(full_gguf),
                mtp_expected=sha256_hex(mtp_data),
                fail_on_sleep=True,
            ),
        )

        assert res.returncode == 0, res.stderr
        assert len(res.wget_calls) == 1
        assert (models_dir / GGUF_NAME).read_bytes() == full_gguf
        assert not (models_dir / f"{GGUF_NAME}.part").exists()
        assert f"{GGUF_NAME}: sha256 verified" in res.stdout


def test_http_416_on_corrupt_part_discards_and_retries_from_zero() -> None:
    with tempfile.TemporaryDirectory() as tmpdir:
        tmp = pathlib.Path(tmpdir)
        models_dir = tmp / "models"
        models_dir.mkdir()
        mtp_data = b"mtp-present"
        (models_dir / MTP_NAME).write_bytes(mtp_data)
        good_gguf = b"fresh-after-416"
        (models_dir / f"{GGUF_NAME}.part").write_bytes(b"oversized-corrupt-partial")

        wget_body = (
            "#!/bin/sh\n"
            'printf "%s\\0" "$@" >> "{wget_log}"\n'
            'printf "\\036" >> "{wget_log}"\n'
            'out=""\n'
            'prev=""\n'
            'for arg in "$@"; do\n'
            '  if [ "$prev" = "-O" ]; then out="$arg"; fi\n'
            '  prev="$arg"\n'
            "done\n"
            'count_file="{tmp}/wget-count"\n'
            "count=0\n"
            'if [ -f "$count_file" ]; then count="$(cat "$count_file")"; fi\n'
            "count=$((count + 1))\n"
            'printf "%s" "$count" > "$count_file"\n'
            'if [ "$count" -eq 1 ]; then\n'
            '  echo "wget: server returned error: HTTP/1.1 416 Range Not Satisfiable" >&2\n'
            "  exit 1\n"
            "fi\n"
            'if [ -e "$out" ]; then\n'
            '  echo "corrupt .part survived HTTP 416" >&2\n'
            "  exit 95\n"
            "fi\n"
            'printf "fresh-after-416" > "$out"\n'
            "exit 0\n"
        )

        res = _run_inner(
            tmp,
            RunSpec(
                wget_body=wget_body,
                gguf_expected=sha256_hex(good_gguf),
                mtp_expected=sha256_hex(mtp_data),
            ),
        )

        assert res.returncode == 0, res.stderr
        assert len(res.wget_calls) == TWO_ATTEMPTS
        assert (models_dir / GGUF_NAME).read_bytes() == good_gguf
        assert not (models_dir / f"{GGUF_NAME}.part").exists()


def test_exhausted_default_attempts_uses_growing_waits_and_reports_file_and_count() -> None:
    with tempfile.TemporaryDirectory() as tmpdir:
        tmp = pathlib.Path(tmpdir)
        models_dir = tmp / "models"
        models_dir.mkdir()
        mtp_data = b"mtp-present"
        (models_dir / MTP_NAME).write_bytes(mtp_data)

        wget_body = (
            "#!/bin/sh\n"
            'printf "%s\\0" "$@" >> "{wget_log}"\n'
            'printf "\\036" >> "{wget_log}"\n'
            'echo "wget: download timed out" >&2\n'
            "exit 1\n"
        )

        res = _run_inner(
            tmp,
            RunSpec(
                wget_body=wget_body,
                gguf_expected=sha256_hex(b"never-downloaded"),
                mtp_expected=sha256_hex(mtp_data),
            ),
        )

        assert res.returncode != 0
        assert len(res.wget_calls) == DEFAULT_ATTEMPTS
        for argv in res.wget_calls:
            assert "-c" in argv
            assert _extract_flag_value(argv, "-T") == DEFAULT_TIMEOUT_SECS
        waits = [int(w) for w in res.sleep_calls]
        assert len(waits) == DEFAULT_WAITS_COUNT
        assert waits[0] > 0
        assert all(waits[i] < waits[i + 1] for i in range(len(waits) - 1)), (
            f"expected strictly growing waits, got {waits}"
        )
        assert GGUF_NAME in res.stderr
        assert str(DEFAULT_ATTEMPTS) in res.stderr
        for attempt_num in range(1, DEFAULT_ATTEMPTS + 1):
            assert f"{attempt_num}/{DEFAULT_ATTEMPTS}" in res.stderr


def test_env_overrides_control_attempts_wait_and_timeout() -> None:
    with tempfile.TemporaryDirectory() as tmpdir:
        tmp = pathlib.Path(tmpdir)
        models_dir = tmp / "models"
        models_dir.mkdir()
        mtp_data = b"mtp-present"
        (models_dir / MTP_NAME).write_bytes(mtp_data)

        wget_body = (
            "#!/bin/sh\n"
            'printf "%s\\0" "$@" >> "{wget_log}"\n'
            'printf "\\036" >> "{wget_log}"\n'
            'echo "wget: connection reset" >&2\n'
            "exit 1\n"
        )

        res = _run_inner(
            tmp,
            RunSpec(
                wget_body=wget_body,
                gguf_expected=sha256_hex(b"never-downloaded"),
                mtp_expected=sha256_hex(mtp_data),
                extra_env={
                    "SEED_MAX_ATTEMPTS": str(THREE_ATTEMPTS),
                    "SEED_RETRY_BASE_WAIT": "2",
                    "SEED_WGET_TIMEOUT": CUSTOM_TIMEOUT_SECS,
                },
            ),
        )

        assert res.returncode != 0
        assert len(res.wget_calls) == THREE_ATTEMPTS
        for argv in res.wget_calls:
            assert _extract_flag_value(argv, "-T") == CUSTOM_TIMEOUT_SECS
        assert res.sleep_calls == ["2", "4"]
        assert GGUF_NAME in res.stderr
        assert str(THREE_ATTEMPTS) in res.stderr


def test_zero_base_wait_skips_sleep() -> None:
    with tempfile.TemporaryDirectory() as tmpdir:
        tmp = pathlib.Path(tmpdir)
        models_dir = tmp / "models"
        models_dir.mkdir()
        mtp_data = b"mtp-present"
        (models_dir / MTP_NAME).write_bytes(mtp_data)
        good_gguf = b"ok-on-second"

        wget_body = (
            "#!/bin/sh\n"
            'printf "%s\\0" "$@" >> "{wget_log}"\n'
            'printf "\\036" >> "{wget_log}"\n'
            'out=""\n'
            'prev=""\n'
            'for arg in "$@"; do\n'
            '  if [ "$prev" = "-O" ]; then out="$arg"; fi\n'
            '  prev="$arg"\n'
            "done\n"
            'count_file="{tmp}/wget-count"\n'
            "count=0\n"
            'if [ -f "$count_file" ]; then count="$(cat "$count_file")"; fi\n'
            "count=$((count + 1))\n"
            'printf "%s" "$count" > "$count_file"\n'
            'if [ "$count" -eq 1 ]; then exit 1; fi\n'
            'printf "ok-on-second" > "$out"\n'
            "exit 0\n"
        )

        res = _run_inner(
            tmp,
            RunSpec(
                wget_body=wget_body,
                gguf_expected=sha256_hex(good_gguf),
                mtp_expected=sha256_hex(mtp_data),
                extra_env={"SEED_MAX_ATTEMPTS": str(TWO_ATTEMPTS), "SEED_RETRY_BASE_WAIT": "0"},
                fail_on_sleep=True,
            ),
        )

        assert res.returncode == 0, res.stderr
        assert len(res.wget_calls) == TWO_ATTEMPTS
        assert (models_dir / GGUF_NAME).read_bytes() == good_gguf


def test_persistent_sha256_mismatch_never_keeps_corrupt_file() -> None:
    with tempfile.TemporaryDirectory() as tmpdir:
        tmp = pathlib.Path(tmpdir)
        models_dir = tmp / "models"
        models_dir.mkdir()
        mtp_data = b"mtp-present"
        (models_dir / MTP_NAME).write_bytes(mtp_data)

        wget_body = (
            "#!/bin/sh\n"
            'printf "%s\\0" "$@" >> "{wget_log}"\n'
            'printf "\\036" >> "{wget_log}"\n'
            'out=""\n'
            'prev=""\n'
            'for arg in "$@"; do\n'
            '  if [ "$prev" = "-O" ]; then out="$arg"; fi\n'
            '  prev="$arg"\n'
            "done\n"
            'printf "always-corrupt" > "$out"\n'
            "exit 0\n"
        )
        # Use a stub sha256sum that always returns a mismatched hash for .part files.
        bad_digest = "0" * 64
        mtp_digest = sha256_hex(mtp_data)
        sha256sum_body = (
            "#!/bin/sh\n"
            'case "$1" in\n'
            f'  *{MTP_NAME}) printf "%s  %s\\n" "{mtp_digest}" "$1" ;;\n'
            f'  *) printf "%s  %s\\n" "{bad_digest}" "$1" ;;\n'
            "esac\n"
        )

        res = _run_inner(
            tmp,
            RunSpec(
                wget_body=wget_body,
                gguf_expected="1" * 64,
                mtp_expected=mtp_digest,
                extra_env={"SEED_MAX_ATTEMPTS": str(TWO_ATTEMPTS), "SEED_RETRY_BASE_WAIT": "0"},
                sha256sum_body=sha256sum_body,
                fail_on_sleep=True,
            ),
        )

        assert res.returncode != 0
        assert len(res.wget_calls) == TWO_ATTEMPTS
        assert not (models_dir / GGUF_NAME).exists()
        assert not (models_dir / f"{GGUF_NAME}.part").exists()
        assert GGUF_NAME in res.stderr
        assert str(TWO_ATTEMPTS) in res.stderr


def test_source_volume_copy_verifies_without_wget() -> None:
    with tempfile.TemporaryDirectory() as tmpdir:
        tmp = pathlib.Path(tmpdir)
        source_dir = tmp / "source"
        source_dir.mkdir()
        gguf_data = b"copied-gguf"
        mtp_data = b"copied-mtp"
        (source_dir / GGUF_NAME).write_bytes(gguf_data)
        (source_dir / MTP_NAME).write_bytes(mtp_data)

        res = _run_inner(
            tmp,
            RunSpec(
                wget_body="#!/bin/sh\necho 'wget should not be called' >&2\nexit 99\n",
                gguf_expected=sha256_hex(gguf_data),
                mtp_expected=sha256_hex(mtp_data),
                fail_on_sleep=True,
            ),
        )

        assert res.returncode == 0, res.stderr
        assert res.wget_calls == []
        assert (res.models_dir / GGUF_NAME).read_bytes() == gguf_data
        assert (res.models_dir / MTP_NAME).read_bytes() == mtp_data


def test_outer_wrapper_passes_inner_script_and_retry_env_to_docker() -> None:
    with tempfile.TemporaryDirectory() as tmpdir:
        tmp = pathlib.Path(tmpdir)
        docker_log = tmp / "docker.log"
        stub_docker = tmp / "docker"
        _write_executable(
            stub_docker,
            "#!/bin/sh\n"
            f'printf "%s\\0" "$@" >> "{docker_log}"\n'
            f'printf "\\036" >> "{docker_log}"\n'
            'if [ "${1:-}" = "volume" ] && [ "${2:-}" = "inspect" ]; then exit 1; fi\n'
            "exit 0\n",
        )
        env = dict(os.environ)
        env["PATH"] = f"{tmp}:{env.get('PATH', '')}"
        for key in ("SEED_MAX_ATTEMPTS", "SEED_RETRY_BASE_WAIT", "SEED_WGET_TIMEOUT"):
            env.pop(key, None)

        rc, _stdout, stderr = asyncio.run(_exec([BASH_BIN, str(WRAPPER_SCRIPT)], env))

        assert rc == 0, stderr
        calls = _read_nul_records(docker_log)
        assert len(calls) == DOCKER_CALLS_WITH_CREATE
        run_cmd = calls[2]
        assert run_cmd[:2] == ["run", "--rm"]
        assert f"SEED_MAX_ATTEMPTS={DEFAULT_ATTEMPTS}" in run_cmd
        assert f"SEED_WGET_TIMEOUT={DEFAULT_TIMEOUT_SECS}" in run_cmd
        assert any(arg.startswith("SEED_RETRY_BASE_WAIT=") for arg in run_cmd)
        assert run_cmd[-1].strip() == INNER_SCRIPT.read_text(encoding="utf-8").strip()


def _seed_embedder(tmp: pathlib.Path, wget_body: str) -> tuple[int, str, pathlib.Path]:
    """Runs the program the embedder script hands to its container against a local store."""
    bin_dir = tmp / "bin"
    bin_dir.mkdir(exist_ok=True)
    docker_log = tmp / "docker.log"
    _write_executable(
        bin_dir / "docker",
        f'#!/bin/sh\nprintf "%s\\0" "$@" >> "{docker_log}"\nprintf "\\036" >> "{docker_log}"\nexit 0\n',
    )
    env = {**os.environ, "PATH": f"{bin_dir}:{os.environ.get('PATH', '')}"}
    rc, _out, err = asyncio.run(_exec(["bash", str(EMBEDDER_SCRIPT), "--project", "demo"], env))
    assert rc == 0, err
    run_cmd = next(c for c in reversed(_read_nul_records(docker_log)) if c[0] == "run")
    assert "demo_knowledge_embedder_local_models:/models" in run_cmd

    store = tmp / "store"
    (store / "blobs").mkdir(parents=True, exist_ok=True)
    _write_executable(bin_dir / "wget", wget_body.format(wget_log=tmp / "wget.log"))
    _make_stub_sleep(bin_dir, tmp / "sleep.log")
    _write_executable(
        bin_dir / "sha256sum",
        '#!/bin/sh\n[ "$(cat "$1")" = good ] || { echo "bad  $1"; exit 0; }\n'
        'name="${1##*/sha256-}"\necho "${name%.part}  $1"\n',
    )
    env.update(a.split("=", 1) for a in run_cmd if a.startswith("MANIFEST="))
    env["MODELS_DIR"] = str(store / "blobs")
    program = run_cmd[run_cmd.index("-euc") + 1 :]
    rc, _out, err = asyncio.run(_exec([SH_BIN, "-euc", *program], env))
    return rc, err, store


WGET_WRITES = """#!/bin/sh
printf '%s\\0' "$@" >> "{wget_log}"; printf '\\036' >> "{wget_log}"
while [ $# -gt 1 ]; do [ "$1" = -O ] && printf '%s' BODY > "$2"; shift; done
"""


def test_embedder_seed_writes_the_store_ollama_reads() -> None:
    with tempfile.TemporaryDirectory() as tmpdir:
        tmp = pathlib.Path(tmpdir)
        rc, err, store = _seed_embedder(tmp, WGET_WRITES.replace("BODY", "good"))
        assert rc == 0, err
        manifest = json.loads((store / OLLAMA_MANIFEST).read_text(encoding="utf-8"))
        digests = {part["digest"] for part in [manifest["config"], *manifest["layers"]]}
        assert {f.name for f in (store / "blobs").iterdir()} == {
            digest.replace(":", "-") for digest in digests
        }
        urls = {call[-1] for call in _read_nul_records(tmp / "wget.log")}
        assert urls == {
            f"https://registry.ollama.ai/v2/library/bge-m3/blobs/{digest}" for digest in digests
        }


def test_embedder_seed_leaves_an_existing_model_alone() -> None:
    with tempfile.TemporaryDirectory() as tmpdir:
        tmp = pathlib.Path(tmpdir)
        manifest = tmp / "store" / OLLAMA_MANIFEST
        manifest.parent.mkdir(parents=True)
        manifest.write_text("pulled earlier", encoding="utf-8")
        rc, err, _store = _seed_embedder(tmp, WGET_WRITES.replace("BODY", "good"))
        assert rc == 0, err
        assert manifest.read_text(encoding="utf-8") == "pulled earlier"
        assert _read_nul_records(tmp / "wget.log") == []


def test_embedder_seed_never_announces_a_corrupt_model() -> None:
    with tempfile.TemporaryDirectory() as tmpdir:
        rc, _err, store = _seed_embedder(
            pathlib.Path(tmpdir), WGET_WRITES.replace("BODY", "corrupt")
        )
        assert rc != 0
        assert not (store / OLLAMA_MANIFEST).exists()


ALL_TESTS: list[Callable[[], None]] = [
    test_embedder_seed_writes_the_store_ollama_reads,
    test_embedder_seed_leaves_an_existing_model_alone,
    test_embedder_seed_never_announces_a_corrupt_model,
    test_existing_valid_files_are_left_alone,
    test_resumes_partial_download_with_continue_and_60s_timeout,
    test_sha256_mismatch_deletes_part_and_retries_from_zero,
    test_http_416_on_complete_part_verifies_and_uses_file_without_looping,
    test_http_416_on_corrupt_part_discards_and_retries_from_zero,
    test_exhausted_default_attempts_uses_growing_waits_and_reports_file_and_count,
    test_env_overrides_control_attempts_wait_and_timeout,
    test_zero_base_wait_skips_sleep,
    test_persistent_sha256_mismatch_never_keeps_corrupt_file,
    test_source_volume_copy_verifies_without_wget,
    test_outer_wrapper_passes_inner_script_and_retry_env_to_docker,
]


def main() -> int:
    passed = 0
    failed = 0
    for fn in ALL_TESTS:
        try:
            fn()
        except AssertionError as exc:
            sys.stdout.write(f"  FAIL  {fn.__name__}: {exc}\n")
            failed += 1
        else:
            sys.stdout.write(f"  PASS  {fn.__name__}\n")
            passed += 1
    sys.stdout.write(f"\n{passed} passed, {failed} failed\n")
    return 1 if failed else 0


if __name__ == "__main__":
    sys.exit(main())
