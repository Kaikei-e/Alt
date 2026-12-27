#!/usr/bin/env python3
"""Behaviour tests for clickhouse/entrypoint-wrapper.sh.

Runs the wrapper script directly on the host with a stub upstream entrypoint
and a stub clickhouse-client on PATH (no Docker daemon, no network).

Run:
    python3 scripts/tests/test-clickhouse-entrypoint-wrapper.py
"""

from __future__ import annotations

import asyncio
import os
import pathlib
import sys
import tempfile
from collections.abc import Callable
from dataclasses import dataclass

ROOT = pathlib.Path(__file__).resolve().parents[2]
WRAPPER_SCRIPT = ROOT / "clickhouse" / "entrypoint-wrapper.sh"
BASH_BIN = "/bin/bash"

CH_USER = "alt_test_user"
CH_DB = "rask_logs_test"
AUTH_VALUE = "test-clickhouse-auth"
SAMPLE_SQL = (
    "CREATE TABLE IF NOT EXISTS sample_logs (id UInt64) ENGINE = MergeTree() ORDER BY id;\n"
)
UPSTREAM_EXIT_CODE = 42
REFUSED_MIGRATOR_EXIT_CODE = 2


@dataclass(frozen=True)
class RunSpec:
    argv: tuple[str, ...] = ()
    upstream_exit_code: int = 0
    extra_env: dict[str, str] | None = None


@dataclass
class RunResult:
    returncode: int
    stdout: str
    stderr: str
    upstream_ran: bool
    upstream_env: dict[str, str]
    upstream_argv: list[str]
    client_calls: list[list[str]]
    applied_sql: list[str]


def _write_executable(path: pathlib.Path, content: str) -> None:
    path.write_text(content, encoding="utf-8")
    path.chmod(0o700)


def _read_nul_records(log_file: pathlib.Path) -> list[list[str]]:
    if not log_file.is_file():
        return []
    calls: list[list[str]] = []
    for raw_record in log_file.read_bytes().split(b"\x1e"):
        parts = [p.decode("utf-8") for p in raw_record.split(b"\x00") if p]
        if parts:
            calls.append(parts)
    return calls


def _read_nul_list(path: pathlib.Path) -> list[str]:
    if not path.is_file():
        return []
    return [p.decode("utf-8") for p in path.read_bytes().split(b"\x00") if p]


def _read_sql_records(path: pathlib.Path) -> list[str]:
    if not path.is_file():
        return []
    records: list[str] = []
    for raw in path.read_bytes().split(b"\x1e"):
        text = raw.decode("utf-8")
        if text:
            records.append(text)
    return records


def _parse_env_file(path: pathlib.Path) -> dict[str, str]:
    if not path.is_file():
        return {}
    parsed: dict[str, str] = {}
    for line in path.read_text(encoding="utf-8").splitlines():
        if "=" in line:
            key, value = line.split("=", 1)
            parsed[key] = value
    return parsed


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


def _extract_flag_value(argv: list[str], flag: str) -> str | None:
    for idx, token in enumerate(argv):
        if token == flag and idx + 1 < len(argv):
            return argv[idx + 1]
    return None


def _run_wrapper(tmp: pathlib.Path, spec: RunSpec) -> RunResult:
    bin_dir = tmp / "bin"
    bin_dir.mkdir(exist_ok=True)
    migrations_dir = tmp / "migrations"
    migrations_dir.mkdir(exist_ok=True)
    (migrations_dir / "001_sample.sql").write_text(SAMPLE_SQL, encoding="utf-8")

    auth_file = tmp / "ch_auth"
    auth_file.write_text(AUTH_VALUE, encoding="utf-8")

    client_log = tmp / "client.log"
    sql_log = tmp / "sql.log"
    upstream_ran_file = tmp / "upstream.ran"
    upstream_env_file = tmp / "upstream.env"
    upstream_argv_file = tmp / "upstream.argv"

    client_stub = (
        "#!/bin/sh\n"
        f'printf "%s\\0" "$@" >> "{client_log}"\n'
        f'printf "\\036" >> "{client_log}"\n'
        'for arg in "$@"; do\n'
        '  if [ "$arg" = "--multiquery" ]; then\n'
        f'    cat >> "{sql_log}"\n'
        f'    printf "\\036" >> "{sql_log}"\n'
        "    break\n"
        "  fi\n"
        "done\n"
        "exit 0\n"
    )
    _write_executable(bin_dir / "clickhouse-client", client_stub)

    upstream_script = tmp / "upstream-entrypoint.sh"
    upstream_stub = (
        "#!/bin/sh\n"
        f': > "{upstream_ran_file}"\n'
        f'env > "{upstream_env_file}"\n'
        'if [ "$#" -gt 0 ]; then\n'
        f'  printf "%s\\0" "$@" > "{upstream_argv_file}"\n'
        "fi\n"
        f"exit {spec.upstream_exit_code}\n"
    )
    _write_executable(upstream_script, upstream_stub)

    env = dict(os.environ)
    env["PATH"] = f"{bin_dir}:{env.get('PATH', '')}"
    env["CLICKHOUSE_USER"] = CH_USER
    env["CLICKHOUSE_DB"] = CH_DB
    env["CLICKHOUSE_PASSWORD_FILE"] = str(auth_file)
    env["CLICKHOUSE_MIGRATIONS_DIR"] = str(migrations_dir)
    env["CLICKHOUSE_UPSTREAM_ENTRYPOINT"] = str(upstream_script)
    env.pop("CLICKHOUSE_MIGRATE_HOST", None)
    env.pop("CLICKHOUSE_READY_TIMEOUT", None)
    if spec.extra_env:
        env.update(spec.extra_env)

    rc, stdout, stderr = asyncio.run(_exec([BASH_BIN, str(WRAPPER_SCRIPT), *spec.argv], env))
    return RunResult(
        returncode=rc,
        stdout=stdout,
        stderr=stderr,
        upstream_ran=upstream_ran_file.is_file(),
        upstream_env=_parse_env_file(upstream_env_file),
        upstream_argv=_read_nul_list(upstream_argv_file),
        client_calls=_read_nul_records(client_log),
        applied_sql=_read_sql_records(sql_log),
    )


def test_server_mode_strips_clickhouse_db_from_upstream_and_applies_schema() -> None:
    with tempfile.TemporaryDirectory() as tmpdir:
        server_arg = "--config-file=/etc/clickhouse-server/config.xml"
        res = _run_wrapper(pathlib.Path(tmpdir), RunSpec(argv=(server_arg,)))

        assert res.returncode == 0, f"stdout={res.stdout!r} stderr={res.stderr!r}"
        assert res.upstream_ran, "upstream entrypoint override was not invoked"
        seen_db = res.upstream_env.get("CLICKHOUSE_DB")
        assert "CLICKHOUSE_DB" not in res.upstream_env, (
            f"upstream entrypoint unexpectedly received CLICKHOUSE_DB={seen_db!r}"
        )
        assert res.upstream_env.get("CLICKHOUSE_USER") == CH_USER
        assert res.upstream_argv == [server_arg]

        queries = [
            q
            for argv in res.client_calls
            if (q := _extract_flag_value(argv, "--query")) is not None
        ]
        assert "SELECT 1" in queries, f"missing readiness query in {queries}"
        assert f"CREATE DATABASE IF NOT EXISTS {CH_DB}" in queries, (
            f"missing CREATE DATABASE query in {queries}"
        )

        multiquery_calls = [argv for argv in res.client_calls if "--multiquery" in argv]
        assert len(multiquery_calls) == 1, f"expected 1 migration call, got {multiquery_calls}"
        assert _extract_flag_value(multiquery_calls[0], "--database") == CH_DB
        assert _extract_flag_value(multiquery_calls[0], "--host") == "localhost"
        assert _extract_flag_value(multiquery_calls[0], "--user") == CH_USER
        assert res.applied_sql == [SAMPLE_SQL]


def test_server_mode_waits_for_upstream_exit_status() -> None:
    with tempfile.TemporaryDirectory() as tmpdir:
        res = _run_wrapper(
            pathlib.Path(tmpdir),
            RunSpec(upstream_exit_code=UPSTREAM_EXIT_CODE),
        )

        assert res.upstream_ran, "upstream entrypoint override was not invoked"
        assert res.returncode == UPSTREAM_EXIT_CODE, (
            f"expected exit {UPSTREAM_EXIT_CODE}, got {res.returncode}"
        )


def test_apply_mode_applies_schema_without_starting_upstream() -> None:
    with tempfile.TemporaryDirectory() as tmpdir:
        res = _run_wrapper(
            pathlib.Path(tmpdir),
            RunSpec(
                argv=("apply",),
                upstream_exit_code=99,
                extra_env={"CLICKHOUSE_MIGRATE_HOST": "clickhouse"},
            ),
        )

        assert res.returncode == 0, f"stdout={res.stdout!r} stderr={res.stderr!r}"
        assert not res.upstream_ran, "apply mode must not start the upstream entrypoint"
        assert res.client_calls, "expected clickhouse-client calls in apply mode"
        for argv in res.client_calls:
            assert _extract_flag_value(argv, "--host") == "clickhouse"

        queries = [
            q
            for argv in res.client_calls
            if (q := _extract_flag_value(argv, "--query")) is not None
        ]
        assert "SELECT 1" in queries
        assert f"CREATE DATABASE IF NOT EXISTS {CH_DB}" in queries
        assert not any("system.tables" in q for q in queries), (
            f"apply mode must not run legacy logs table rebuild: {queries}"
        )

        multiquery_calls = [argv for argv in res.client_calls if "--multiquery" in argv]
        assert len(multiquery_calls) == 1
        assert _extract_flag_value(multiquery_calls[0], "--database") == CH_DB
        assert res.applied_sql == [SAMPLE_SQL]


def test_server_mode_refuses_non_local_migrate_host() -> None:
    with tempfile.TemporaryDirectory() as tmpdir:
        res = _run_wrapper(
            pathlib.Path(tmpdir),
            RunSpec(
                upstream_exit_code=99,
                extra_env={"CLICKHOUSE_MIGRATE_HOST": "clickhouse"},
            ),
        )

        assert res.returncode == REFUSED_MIGRATOR_EXIT_CODE
        assert not res.upstream_ran
        assert res.client_calls == []


async def _terminate_once_started(cmd: list[str], env: dict[str, str]) -> int | None:
    proc = await asyncio.create_subprocess_exec(*cmd, env=env, stdout=asyncio.subprocess.PIPE)
    assert proc.stdout is not None
    async with asyncio.timeout(20):
        await proc.stdout.readuntil(b"schema-applied\n")
        proc.terminate()
        return await proc.wait()


def test_server_mode_passes_a_stop_signal_on_and_waits_for_the_server() -> None:
    with tempfile.TemporaryDirectory() as tmpdir:
        tmp = pathlib.Path(tmpdir)
        (tmp / "bin").mkdir()
        (tmp / "migrations").mkdir()
        (tmp / "migrations" / "001_sample.sql").write_text(SAMPLE_SQL, encoding="utf-8")
        (tmp / "ch_auth").write_text(AUTH_VALUE, encoding="utf-8")
        flushed = tmp / "flushed"
        ready = tmp / "ready"
        # The last query of the start-up is the one that asks for the partition key.
        _write_executable(
            tmp / "bin" / "clickhouse-client",
            f'#!/bin/sh\ncase "$*" in *partition_key*) : > "{ready}";; esac\n',
        )
        server = tmp / "server.sh"
        _write_executable(
            server,
            "#!/bin/bash\n"
            f"trap 'sleep 0.3; : > \"{flushed}\"; exit {UPSTREAM_EXIT_CODE}' TERM\n"
            f'for _ in $(seq 200); do [ -e "{ready}" ] && echo schema-applied; sleep 0.05; done\n',
        )
        env = dict(os.environ)
        env.update(
            PATH=f"{tmp / 'bin'}:{env.get('PATH', '')}",
            CLICKHOUSE_USER=CH_USER,
            CLICKHOUSE_DB=CH_DB,
            CLICKHOUSE_PASSWORD_FILE=str(tmp / "ch_auth"),
            CLICKHOUSE_MIGRATIONS_DIR=str(tmp / "migrations"),
            CLICKHOUSE_UPSTREAM_ENTRYPOINT=str(server),
        )
        env.pop("CLICKHOUSE_MIGRATE_HOST", None)

        rc = asyncio.run(_terminate_once_started([BASH_BIN, str(WRAPPER_SCRIPT)], env))

        assert flushed.exists(), "the wrapper ended before the server had finished"
        assert rc == UPSTREAM_EXIT_CODE, f"expected the server's exit status, got {rc}"


ALL_TESTS: list[Callable[[], None]] = [
    test_server_mode_strips_clickhouse_db_from_upstream_and_applies_schema,
    test_server_mode_waits_for_upstream_exit_status,
    test_apply_mode_applies_schema_without_starting_upstream,
    test_server_mode_refuses_non_local_migrate_host,
    test_server_mode_passes_a_stop_signal_on_and_waits_for_the_server,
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
