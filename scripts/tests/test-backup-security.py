#!/usr/bin/env python3
"""
scripts/tests/test-backup-security.py
Comprehensive unit and security verification suite for Alt Platform D05 daemonless backup.

Covers:
1. Dockerfile client version known exact 18 & removal of docker-cli
2. Compose backup.yaml daemonless contracts (no socket, no proxy, no DOCKER_HOST)
3. ClickHouse backup disk XML configuration validity and schema
4. Host-only restore-verify.sh fail-fast container guard & host execution flow
5. Networked PG dump role/credentials pairing (alt_db_user + postgres_password, kratos_user)
6. Error propagation and fail-closed security for required vs optional services
7. HTTP mock tests for ClickHouse (POST, DB=rask_logs) and Meilisearch (POST + task poll)
"""

from __future__ import annotations

import json
import os
import re
import shutil
import socket
import subprocess
import tempfile
import time
import unittest
import xml.etree.ElementTree as ET
from dataclasses import dataclass
from pathlib import Path
from typing import TYPE_CHECKING, ClassVar

if TYPE_CHECKING:
    from collections.abc import Sequence

REPO_ROOT = Path(__file__).resolve().parent.parent.parent
BASH_BIN = shutil.which("bash")
EXPECTED_REQUIRED_PG_DUMPS = 4
EXPECTED_ALL_DATABASES = 8
REQUIRED_VOLUMES = (
    "db_data_17",
    "kratos_db_data",
    "knowledge-sovereign-db-data",
    "pre_processor_db_data",
    "step_ca_data",
)


def _require_bash() -> str:
    assert BASH_BIN is not None, "bash executable not found on PATH"
    return BASH_BIN


def run_script(
    script: Path, args: Sequence[str], env: dict[str, str], timeout: int, cwd: Path | None = None
) -> subprocess.CompletedProcess[str]:
    return subprocess.run(  # noqa: S603 - fixed argv built in this test
        [_require_bash(), str(script), *args],
        env=env,
        cwd=cwd,
        capture_output=True,
        text=True,
        timeout=timeout,
        check=False,
    )


@dataclass(frozen=True)
class MockDockerConfig:
    dump_dbs: str = (
        "alt-db kratos-db knowledge-sovereign-db pre-processor-db "
        "recap-db rag-db pact-db acolyte-db"
    )
    unreadable_dbs: str = ""
    volume_id: str = "volsnap1"
    restore_rc: int = 0
    cp_rc: int = 0
    pg_restore_rc: int = 0
    table_count: int = 10
    tcp_ready_after: int = 0
    volumes: Sequence[str] = REQUIRED_VOLUMES
    empty_volumes: Sequence[str] = ()


DOCKER_MOCK_TEMPLATE = r"""#!/bin/bash
echo "docker $*" >> "@LOG@"
args="$*"
if [[ "$args" =~ exec\ alt-backup\ restic ]]; then
    if [[ "$args" =~ \ snapshots\  ]]; then
        if [[ "$args" =~ --json ]]; then
            if [[ "$args" =~ --tag\ scheduled ]]; then
                if [[ -n "@VOLUME_ID@" ]]; then
                    echo '[{"short_id":"@VOLUME_ID@","id":"@VOLUME_ID@full","time":"2026-10-02T12:00:00Z"}]'
                else
                    echo '[]'
                fi
            elif [[ "$args" =~ --tag\ pg-([a-z-]+) ]]; then
                if [[ " @DUMP_DBS@ @UNREADABLE_DBS@ " == *" ${BASH_REMATCH[1]} "* ]]; then
                    echo '[{"short_id":"pgsnap1","time":"2026-10-03T12:00:00Z"}]'
                else
                    echo '[]'
                fi
            fi
        fi
        exit 0
    fi
    if [[ "$args" =~ \ dump\  ]]; then
        if [[ "$args" =~ /postgres/([a-z-]+)\.dump ]]; then
            db="${BASH_REMATCH[1]}"
            for d in @DUMP_DBS@; do
                if [[ "$d" == "$db" ]]; then
                    echo "pgdump:$db"
                    exit 0
                fi
            done
        fi
        echo "Fatal: no matching snapshot" >&2
        exit 1
    fi
    if [[ "$args" =~ \ restore\  ]]; then
        target=""
        a=("$@")
        for ((i=0; i<${#a[@]}; i++)); do
            if [[ "${a[i]}" == "--target" ]]; then target="${a[i+1]}"; fi
        done
        if [[ -n "$target" ]]; then
            rel="${target#/}"
            for v in @VOLUMES@ @EMPTY_VOLUMES@; do mkdir -p "@CONTAINER_ROOT@/$rel/data/$v"; done
            for v in @VOLUMES@; do touch "@CONTAINER_ROOT@/$rel/data/$v/file"; done
        fi
        exit @RESTORE_RC@
    fi
    exit 0
fi
if [[ "$args" =~ mktemp ]]; then
    echo "/tmp/alt-restore-verify-ctr-test$RANDOM"
    exit 0
fi
if [[ "$1" == "cp" ]]; then
    if [[ @CP_RC@ -ne 0 ]]; then echo "docker cp: error" >&2; exit @CP_RC@; fi
    if [[ "$2" =~ ^[^:]+:(.*) ]]; then
        p="${BASH_REMATCH[1]}"; p="${p%/}"; p="${p%/.}"
        mkdir -p "$3"
        cp -r "@CONTAINER_ROOT@/${p#/}/." "$3/"
        exit 0
    fi
    exit 1
fi
if [[ "$args" =~ pg_isready ]]; then
    # The entrypoint first runs an init server that listens on the socket only.
    [[ "$args" =~ -h\ 127\.0\.0\.1 ]] || exit 0
    echo x >> "@LOG@.tcp-probes"
    [[ $(wc -l < "@LOG@.tcp-probes") -gt @TCP_READY_AFTER@ ]]
    exit
fi
if [[ "$args" =~ pg_restore ]]; then
    if [[ @TCP_READY_AFTER@ -gt 0 && ! -f "@LOG@.tcp-probes" ]]; then
        echo 'FATAL: database "verify_db" does not exist' >&2
        exit 1
    fi
    echo "pg_restore stdin: $(cat)" >> "@LOG@"
    exit @PG_RESTORE_RC@
fi
if [[ "$args" =~ information_schema.tables ]]; then
    echo "@TABLE_COUNT@"
    exit 0
fi
exit 0
"""


def run_restore_verify(
    script_path: Path,
    tmpdir: str,
    extra_args: Sequence[str],
    config: MockDockerConfig | None = None,
) -> tuple[subprocess.CompletedProcess[str], str]:
    cfg = config or MockDockerConfig()
    mock_bin = Path(tmpdir) / "bin"
    mock_bin.mkdir()
    mock_log = Path(tmpdir) / "mock_docker.log"
    backup_root = Path(tmpdir) / "backups"
    backup_root.mkdir()
    container_root = Path(tmpdir) / "container_fs"
    container_root.mkdir()
    body = DOCKER_MOCK_TEMPLATE
    for key, value in {
        "@LOG@": str(mock_log),
        "@VOLUME_ID@": cfg.volume_id,
        "@DUMP_DBS@": cfg.dump_dbs,
        "@UNREADABLE_DBS@": cfg.unreadable_dbs,
        "@CONTAINER_ROOT@": str(container_root),
        "@RESTORE_RC@": str(cfg.restore_rc),
        "@CP_RC@": str(cfg.cp_rc),
        "@PG_RESTORE_RC@": str(cfg.pg_restore_rc),
        "@TABLE_COUNT@": str(cfg.table_count),
        "@TCP_READY_AFTER@": str(cfg.tcp_ready_after),
        "@VOLUMES@": " ".join(cfg.volumes),
        "@EMPTY_VOLUMES@": " ".join(cfg.empty_volumes),
    }.items():
        body = body.replace(key, value)
    docker = mock_bin / "docker"
    docker.write_text(body)
    docker.chmod(0o755)

    env = os.environ.copy()
    env["PATH"] = f"{mock_bin}:{env['PATH']}"
    env["BACKUP_ROOT"] = str(backup_root)
    env["LOG_FILE"] = str(backup_root / "restore.log")
    env["METRICS_DIR"] = str(backup_root / "metrics")
    env["RESTIC_REPOSITORY"] = str(backup_root / "restic-repo")
    env["TMPDIR"] = str(Path(tmpdir) / "tmp")
    Path(env["TMPDIR"]).mkdir()
    env.pop("IN_CONTAINER", None)
    bash_bin = _require_bash()
    res = subprocess.run(  # noqa: S603 - fixed argv built in this test
        [bash_bin, str(script_path), *extra_args],
        env=env,
        capture_output=True,
        text=True,
        timeout=30,
        check=False,
    )
    return res, mock_log.read_text() if mock_log.exists() else ""


class TestBackupDockerfile(unittest.TestCase):
    """Verify docker/backup/Dockerfile specifications."""

    def setUp(self) -> None:
        self.dockerfile = REPO_ROOT / "docker/backup/Dockerfile"
        assert self.dockerfile.is_file(), "Dockerfile must exist"
        self.content = self.dockerfile.read_text()

    def test_no_docker_cli(self) -> None:
        """Dockerfile must NOT install or contain docker-cli."""
        assert "docker-cli" not in self.content, "docker-cli must be removed from restic-backup"

    def test_postgres_client_version_exact_18(self) -> None:
        """Dockerfile must specify base image or package with exact PostgreSQL 18 client."""
        has_pg18 = ("postgres:18" in self.content) or ("postgresql18-client" in self.content)
        assert has_pg18, "Dockerfile must use exact PostgreSQL 18 client base or package"

    def test_supercronic_pinned_and_verified(self) -> None:
        """Supercronic binary must be checksum verified."""
        assert "SUPERCRONIC_VERSION=" in self.content, self.content
        assert "sha256sum -c" in self.content, self.content


class TestBackupComposeConfig(unittest.TestCase):
    """Verify compose/backup.yaml daemonless architecture."""

    def setUp(self) -> None:
        self.compose_file = REPO_ROOT / "compose/backup.yaml"
        assert self.compose_file.is_file(), "compose/backup.yaml must exist"
        self.content = self.compose_file.read_text()

    def test_no_docker_socket_mount(self) -> None:
        """No Docker socket bind mount allowed."""
        assert "/var/run/docker.sock" not in self.content, self.content

    def test_no_docker_socket_proxy(self) -> None:
        """docker-socket-proxy service must be removed."""
        assert "docker-socket-proxy" not in self.content, self.content
        assert "backup-docker-proxy" not in self.content, self.content

    def test_retention_counts_one_host_across_container_recreation(self) -> None:
        assert "hostname: alt-backup" in self.content

    def test_no_docker_host_env(self) -> None:
        """DOCKER_HOST env var must not be present."""
        assert "DOCKER_HOST=" not in self.content, self.content

    def test_required_secrets_mounted(self) -> None:
        """Verify necessary secrets are mounted into restic-backup."""
        for sec in [
            "restic_password",
            "postgres_password",
            "db_password",
            "kratos_db_password",
            "clickhouse_password",
            "meili_master_key",
        ]:
            assert f"- {sec}" in self.content, f"Secret {sec} must be mounted in backup.yaml"

    def test_sovereign_preprocessor_and_acolyte_secrets_and_volumes_mounted(self) -> None:
        """restic-backup mounts existing DB secrets and auxiliary volumes for the three DBs."""
        assert "- alt-network" in self.content, "restic-backup must stay on alt-network"
        for sec in ("sovereign_db_password", "pp_db_password", "acolyte_db_password"):
            assert f"- {sec}" in self.content, (
                f"Secret {sec} must be mounted in compose/backup.yaml"
            )
        for mount in (
            "knowledge-sovereign-db-data:/data/knowledge-sovereign-db-data:ro",
            "pre_processor_db_data:/data/pre_processor_db_data:ro",
            "acolyte_db_data:/data/acolyte_db_data:ro",
            "step_ca_data:/data/step_ca_data:ro",
        ):
            assert f"- {mount}" in self.content, (
                f"Volume {mount} must be mounted in compose/backup.yaml"
            )

    def test_healthcheck_asks_whether_backups_are_made(self) -> None:
        assert 'test: ["CMD", "/scripts/healthcheck.sh"]' in self.content, self.content
        assert os.access(REPO_ROOT / "scripts/backup/healthcheck.sh", os.X_OK)


class TestClickHouseBackupDiskConfig(unittest.TestCase):
    """Verify clickhouse/config/backup_disk.xml format and paths."""

    def setUp(self) -> None:
        self.xml_file = REPO_ROOT / "clickhouse/config/backup_disk.xml"
        assert self.xml_file.is_file(), "backup_disk.xml must exist"

    def test_valid_xml_structure(self) -> None:
        """XML must be well-formed with matching tags."""
        tree = ET.parse(self.xml_file)  # noqa: S314 - parses trusted repo XML config in this test
        root = tree.getroot()
        assert root.tag == "clickhouse", root.tag

        disk_path = root.find("./storage_configuration/disks/backups/path")
        assert disk_path is not None, "Storage disk 'backups' path must be defined"
        assert (disk_path.text or "").strip() == "/backups/clickhouse/", disk_path.text

        allowed_disk = root.find("./backups/allowed_disk")
        assert allowed_disk is not None, "backups/allowed_disk must be defined"
        assert (allowed_disk.text or "").strip() == "backups", allowed_disk.text

        allowed_path = root.find("./backups/allowed_path")
        assert allowed_path is not None, "backups/allowed_path must be defined"
        assert (allowed_path.text or "").strip() == "/backups/clickhouse/", allowed_path.text


class TestRestoreHintAndDailyAlerts(unittest.TestCase):
    """The printed restore command and the alerts must hold for a real, used database."""

    HINT_DUMP: ClassVar[dict[str, str]] = {
        "sql": "psql -v ON_ERROR_STOP=1 -U app -d postgres",
        "custom": "pg_restore --exit-on-error --clean --if-exists --create -U app -d postgres",
        "directory": "pg_restore --exit-on-error --clean --if-exists --create -U app -d postgres",
    }

    def test_restore_hint_replaces_the_database_instead_of_adding_to_it(self) -> None:
        for fmt, expected in self.HINT_DUMP.items():
            with self.subTest(fmt=fmt), tempfile.TemporaryDirectory() as tmp:
                work = Path(tmp)
                shutil.copy(REPO_ROOT / "backup-postgres-docker.sh", work)
                (work / ".env").write_text(
                    "POSTGRES_USER=app\nPOSTGRES_DB=appdb\nPOSTGRES_PASSWORD=unused\n"
                )
                bin_dir = work / "bin"
                bin_dir.mkdir()
                docker = bin_dir / "docker"
                docker.write_text(
                    "#!/bin/bash\n"
                    'case "$*" in\n'
                    '  *" cp "*) mkdir -p "${@: -1}" ;;\n'
                    '  *" ps "*) echo "db Up (healthy)" ;;\n'
                    "  *) echo dump ;;\n"
                    "esac\n"
                )
                docker.chmod(0o755)
                result = run_script(
                    work / "backup-postgres-docker.sh",
                    ["-f", fmt, "-o", str(work / "out")],
                    {"PATH": f"{bin_dir}:{os.environ['PATH']}", "HOME": tmp},
                    30,
                    cwd=work,
                )
                assert result.returncode == 0, result.stdout + result.stderr
                hint = result.stdout.split("復元方法")[1]
                assert expected in hint, hint

    def test_daily_jobs_alert_after_a_missed_day_and_not_before(self) -> None:
        for rel in ("alerts", "grafana/provisioning/alerting"):
            text = (REPO_ROOT / "observability" / rel / "backup-rules.yaml").read_text()
            rules = {r.split("\n", 1)[0].strip(): r for r in text.split("- uid: ")[1:]}
            for uid, expr in (
                ("backup-full-stale", 'backup_last_success_timestamp{type="full"}'),
                ("backup-offsite-stale", "backup_offsite_last_success_timestamp"),
            ):
                with self.subTest(file=rel, uid=uid):
                    assert uid in rules, sorted(rules)
                    assert f"time() - {expr}" in rules[uid]
                    assert re.search(r"params:\n\s+- 108000\b", rules[uid]), rules[uid]


class TestRestoreVerifyScript(unittest.TestCase):
    """Verify restore-verify.sh container fail-fast guard and bash syntax."""

    def setUp(self) -> None:
        self.script_path = REPO_ROOT / "scripts/backup/restore-verify.sh"
        assert self.script_path.is_file(), self.script_path

    def test_bash_n_syntax(self) -> None:
        """restore-verify.sh must pass bash -n check."""
        bash_bin = _require_bash()
        res = subprocess.run(  # noqa: S603 - fixed argv built in this test
            [bash_bin, "-n", str(self.script_path)], capture_output=True, text=True, check=False
        )
        assert res.returncode == 0, f"bash -n failed: {res.stderr}"

    def test_fail_fast_when_in_container(self) -> None:
        """restore-verify.sh must exit non-zero immediately when IN_CONTAINER is set."""
        bash_bin = _require_bash()
        env = os.environ.copy()
        env["IN_CONTAINER"] = "1"
        res = subprocess.run(  # noqa: S603 - fixed argv built in this test
            [bash_bin, str(self.script_path), "--dry-run"],
            env=env,
            capture_output=True,
            text=True,
            timeout=15,
            check=False,
        )
        assert res.returncode != 0, res.stderr
        assert "must be run on the host" in res.stderr, res.stderr

    def test_host_flow_mock_docker(self) -> None:
        """Dry-run on the host plans the volume check and per-database dump fetches without restoring anything."""
        with tempfile.TemporaryDirectory() as tmpdir:
            res, log = run_restore_verify(self.script_path, tmpdir, ["--dry-run", "--skip-cleanup"])
            assert res.returncode == 0, f"{res.stderr}\n{res.stdout}"
            assert "Nothing was restored" in res.stdout, res.stdout
            assert "Restore verification PASSED" not in res.stdout, res.stdout
            assert "pg_restore" not in log, log

    def test_volume_snapshot_selected_by_scheduled_tag(self) -> None:
        """The /data check uses the latest snapshot carrying the volume backup tag, not the newest snapshot of any kind."""
        with tempfile.TemporaryDirectory() as tmpdir:
            res, log = run_restore_verify(self.script_path, tmpdir, ["--skip-cleanup"])
            assert res.returncode == 0, f"{res.stdout}\n{res.stderr}"
            assert "snapshots --tag scheduled --json" in log, log
            assert "Using snapshot: volsnap1" in res.stdout, res.stdout
            assert "restore volsnap1" in log, log

    def test_dumps_come_from_latest_good_pg_snapshot_per_database(self) -> None:
        with tempfile.TemporaryDirectory() as tmpdir:
            res, log = run_restore_verify(self.script_path, tmpdir, ["--skip-cleanup"])
            assert res.returncode == 0, f"{res.stdout}\n{res.stderr}"
            for db in ["alt-db", "kratos-db", "recap-db", "rag-db", "pact-db"]:
                assert f"dump latest /postgres/{db}.dump --tag pg-{db}" in log, log
                assert f"pg_restore stdin: pgdump:{db}" in log, log
                assert f"PostgreSQL restore verification passed for {db}" in res.stdout, res.stdout

    def test_optional_database_without_dump_snapshot_is_skipped(self) -> None:
        with tempfile.TemporaryDirectory() as tmpdir:
            res, log = run_restore_verify(
                self.script_path,
                tmpdir,
                ["--skip-cleanup"],
                config=MockDockerConfig(
                    dump_dbs="alt-db kratos-db knowledge-sovereign-db pre-processor-db"
                ),
            )
            assert res.returncode == 0, f"{res.stdout}\n{res.stderr}"
            assert "PostgreSQL restore verification passed for alt-db" in res.stdout, res.stdout
            assert "pg_restore stdin: pgdump:rag-db" not in log, log

    def test_optional_database_with_an_unreadable_dump_fails(self) -> None:
        with tempfile.TemporaryDirectory() as tmpdir:
            res, _log = run_restore_verify(
                self.script_path,
                tmpdir,
                [],
                config=MockDockerConfig(
                    dump_dbs="alt-db kratos-db knowledge-sovereign-db pre-processor-db",
                    unreadable_dbs="rag-db",
                ),
            )
            assert res.returncode != 0, res.stdout + res.stderr

    def test_required_database_without_dump_snapshot_fails(self) -> None:
        with tempfile.TemporaryDirectory() as tmpdir:
            res, _log = run_restore_verify(
                self.script_path,
                tmpdir,
                ["--skip-cleanup"],
                config=MockDockerConfig(dump_dbs="alt-db"),
            )
            assert res.returncode != 0, res.stdout + res.stderr
            assert "Restore verification FAILED" in res.stdout + res.stderr, res.stdout + res.stderr

    def test_explicit_snapshot_id_selects_the_volume_snapshot_only(self) -> None:
        with tempfile.TemporaryDirectory() as tmpdir:
            res, log = run_restore_verify(
                self.script_path,
                tmpdir,
                ["--snapshot", "customsnap99", "--skip-cleanup"],
                config=MockDockerConfig(volume_id="customsnap99"),
            )
            assert res.returncode == 0, f"{res.stdout}\n{res.stderr}"
            assert "Using snapshot: customsnap99" in res.stdout, res.stdout
            assert "restore customsnap99" in log, log
            assert "dump latest /postgres/alt-db.dump --tag pg-alt-db" in log, log

    def test_explicit_snapshot_id_outside_volume_snapshots_fails(self) -> None:
        with tempfile.TemporaryDirectory() as tmpdir:
            res, log = run_restore_verify(
                self.script_path, tmpdir, ["--snapshot", "pgsnap1", "--skip-cleanup"]
            )
            assert res.returncode != 0, res.stdout + res.stderr
            assert "restore pgsnap1" not in log, log

    def test_no_volume_snapshot_fails(self) -> None:
        with tempfile.TemporaryDirectory() as tmpdir:
            res, _log = run_restore_verify(
                self.script_path,
                tmpdir,
                ["--skip-cleanup"],
                config=MockDockerConfig(volume_id=""),
            )
            assert res.returncode != 0, res.stdout + res.stderr
            assert "Restore verification FAILED" in res.stdout + res.stderr, res.stdout + res.stderr

    def test_pg_restore_failure_fails_closed(self) -> None:
        with tempfile.TemporaryDirectory() as tmpdir:
            res, _log = run_restore_verify(
                self.script_path,
                tmpdir,
                ["--skip-cleanup"],
                config=MockDockerConfig(pg_restore_rc=1),
            )
            assert res.returncode != 0, "Restore must FAIL when pg_restore fails"
            assert "Restore verification FAILED" in res.stdout + res.stderr, res.stdout + res.stderr
            assert "PostgreSQL dump format valid" not in res.stdout, res.stdout

    def test_restore_requires_table_count_greater_than_zero(self) -> None:
        with tempfile.TemporaryDirectory() as tmpdir:
            res, _log = run_restore_verify(
                self.script_path,
                tmpdir,
                ["--skip-cleanup"],
                config=MockDockerConfig(table_count=0),
            )
            assert res.returncode != 0, res.stdout + res.stderr
            assert "zero public tables restored" in res.stdout + res.stderr, res.stdout + res.stderr

    def test_failed_volume_restore_skips_pg_verify(self) -> None:
        with tempfile.TemporaryDirectory() as tmpdir:
            res, log = run_restore_verify(
                self.script_path,
                tmpdir,
                ["--skip-cleanup"],
                config=MockDockerConfig(restore_rc=1),
            )
            assert res.returncode != 0, res.stdout + res.stderr
            assert "Restore verification FAILED" in res.stdout + res.stderr, res.stdout + res.stderr
            assert "pg_restore" not in log, log

    def test_failed_docker_cp_skips_pg_verify(self) -> None:
        with tempfile.TemporaryDirectory() as tmpdir:
            res, log = run_restore_verify(
                self.script_path,
                tmpdir,
                ["--skip-cleanup"],
                config=MockDockerConfig(cp_rc=1),
            )
            assert res.returncode != 0, res.stdout + res.stderr
            assert "Restore verification FAILED" in res.stdout + res.stderr, res.stdout + res.stderr
            assert "pg_restore" not in log, log

    def test_container_namespace_docker_cp(self) -> None:
        with tempfile.TemporaryDirectory() as tmpdir:
            res, log = run_restore_verify(self.script_path, tmpdir, ["--skip-cleanup"])
            assert res.returncode == 0, f"{res.stdout}\n{res.stderr}"
            assert "docker cp alt-backup:" in log, log

    def test_restore_uses_matching_pg18_images(self) -> None:
        with tempfile.TemporaryDirectory() as tmpdir:
            res, log = run_restore_verify(self.script_path, tmpdir, ["--skip-cleanup"])
            assert res.returncode == 0, f"{res.stdout}\n{res.stderr}"
            assert "postgres:17-alpine" not in log, log
            assert "postgres:18.6-alpine" in log, log
            assert "postgres:18.6-bookworm" not in log, log
            assert "alt-recap-db" in log, log
            assert "shared_preload_libraries=pg_cron" in log, log
            assert "cron.database_name=verify_db" in log, log
            assert "cron.launch_active_jobs=off" in log, log
            assert "/var/lib/postgresql/data" not in log, log
            assert ":/var/lib/postgresql" in log, log
            assert "--no-owner" in log, log
            assert "--no-privileges" in log, log

    def test_restore_includes_pact_db(self) -> None:
        content = self.script_path.read_text()
        assert "pact-db" in content, content

    def test_restore_verify_covers_sovereign_preprocessor_and_acolyte_dbs(self) -> None:
        all_dbs = (
            "alt-db kratos-db recap-db rag-db pact-db "
            "knowledge-sovereign-db pre-processor-db acolyte-db"
        )
        with tempfile.TemporaryDirectory() as tmpdir:
            res, log = run_restore_verify(
                self.script_path,
                tmpdir,
                ["--skip-cleanup"],
                config=MockDockerConfig(dump_dbs=all_dbs),
            )
            assert res.returncode == 0, f"{res.stdout}\n{res.stderr}"
            for db in ("knowledge-sovereign-db", "pre-processor-db", "acolyte-db"):
                assert f"dump latest /postgres/{db}.dump --tag pg-{db}" in log, log
                assert f"pg_restore stdin: pgdump:{db}" in log, log
                assert f"PostgreSQL restore verification passed for {db}" in res.stdout, res.stdout

    def test_restore_verify_fails_closed_when_sovereign_or_preprocessor_dump_missing(self) -> None:
        required = ("alt-db", "kratos-db", "knowledge-sovereign-db", "pre-processor-db")
        for missing in ("knowledge-sovereign-db", "pre-processor-db"):
            present = " ".join(db for db in required if db != missing)
            with self.subTest(missing=missing), tempfile.TemporaryDirectory() as tmpdir:
                res, _log = run_restore_verify(
                    self.script_path,
                    tmpdir,
                    ["--skip-cleanup"],
                    config=MockDockerConfig(dump_dbs=present),
                )
                assert res.returncode != 0, (
                    f"Missing required {missing} dump snapshot must fail verification: {res.stdout}"
                )
                assert "Restore verification FAILED" in res.stdout + res.stderr, (
                    res.stdout + res.stderr
                )

    def test_missing_or_empty_required_volume_fails(self) -> None:
        for broken in REQUIRED_VOLUMES:
            kept = tuple(v for v in REQUIRED_VOLUMES if v != broken)
            for empty in ((), (broken,)):
                with (
                    self.subTest(volume=broken, empty=empty),
                    tempfile.TemporaryDirectory() as tmpdir,
                ):
                    res, _log = run_restore_verify(
                        self.script_path,
                        tmpdir,
                        ["--skip-pg"],
                        MockDockerConfig(volumes=kept, empty_volumes=empty),
                    )
                    assert res.returncode != 0, res.stdout
                    assert re.search(rf"ERROR.*{broken}", res.stdout), res.stdout

    def test_empty_volume_is_not_counted_as_verified(self) -> None:
        with tempfile.TemporaryDirectory() as tmpdir:
            res, _log = run_restore_verify(
                self.script_path,
                tmpdir,
                ["--skip-pg"],
                MockDockerConfig(empty_volumes=("grafana_data",)),
            )
            assert res.returncode == 0, res.stdout + res.stderr
            assert f"{len(REQUIRED_VOLUMES)} verified, 1 empty, 0 failed" in res.stdout, res.stdout

    def test_fetched_dumps_live_in_private_temp_dir(self) -> None:
        content = self.script_path.read_text()
        assert "umask 077" in content, content
        assert 'mktemp -d "${TMPDIR:-/tmp}/${VERIFY_PREFIX}-dumps' in content, content
        assert 'dump latest "/postgres/${db}.dump" --tag "pg-${db}"' in content, content


class TestBackupAllScriptBehavior(unittest.TestCase):
    """Verify backup-all.sh offline behavior, argv contracts, role credentials, and error handling."""

    def setUp(self) -> None:
        self.script_path = REPO_ROOT / "scripts/backup/backup-all.sh"
        assert self.script_path.is_file(), self.script_path

    def test_bash_n_syntax(self) -> None:
        """backup-all.sh must pass bash -n check."""
        bash_bin = _require_bash()
        res = subprocess.run(  # noqa: S603 - fixed argv built in this test
            [bash_bin, "-n", str(self.script_path)],
            capture_output=True,
            text=True,
            timeout=15,
            check=False,
        )
        assert res.returncode == 0, f"bash -n failed: {res.stderr}"

    def _run_backup_all(
        self,
        extra_args: Sequence[str],
        env: dict[str, str],
        *,
        timeout: int = 15,
    ) -> subprocess.CompletedProcess[str]:
        return run_script(self.script_path, extra_args, env, timeout)

    def test_in_container_enforcement(self) -> None:
        """backup-all.sh must refuse to run if IN_CONTAINER is not set."""
        env = os.environ.copy()
        env.pop("IN_CONTAINER", None)
        res = self._run_backup_all((), env)
        assert res.returncode != 0, res.stdout + res.stderr
        assert "must run IN the backup container" in res.stdout + res.stderr, (
            res.stdout + res.stderr
        )

    def test_no_checkpoint_crash_consistency_false_claim(self) -> None:
        """backup-all.sh must not claim CHECKPOINT provides crash-consistency or PITR for raw volume copies."""
        content = self.script_path.read_text()
        assert "providing crash-consistency" not in content, (
            "False crash-consistency claim must be removed"
        )
        assert "auxiliary" in content, (
            "Must explain that raw volume copies are auxiliary/best-effort"
        )

    def test_backup_all_configurable_backup_root_and_log_file_no_mkdir_mock(self) -> None:
        """backup-all.sh must support configurable BACKUP_ROOT, LOG_FILE, and METRICS_DIR without mkdir mocks."""
        bash_bin = _require_bash()
        with tempfile.TemporaryDirectory() as tmpdir:
            mock_bin = Path(tmpdir) / "bin"
            mock_bin.mkdir()
            secrets_dir = Path(tmpdir) / "secrets"
            secrets_dir.mkdir()
            backup_dir = Path(tmpdir) / "custom_backups"
            backup_dir.mkdir()
            (backup_dir / "clickhouse").mkdir()
            custom_log = backup_dir / "logs" / "custom_backup.log"
            custom_metrics = backup_dir / "metrics"

            (secrets_dir / "restic_password").write_text("secret_restic")
            (secrets_dir / "postgres_password").write_text("secret_postgres")
            (secrets_dir / "kratos_db_password").write_text("secret_kratos")
            (secrets_dir / "sovereign_db_password").write_text("secret_sovereign")
            (secrets_dir / "pp_db_password").write_text("secret_pp")

            for cmd in ["restic", "pg_dump", "psql", "curl", "jq"]:
                p = mock_bin / cmd
                p.write_text("#!/bin/bash\nexit 0\n")
                p.chmod(0o755)

            (mock_bin / "getent").write_text("""#!/bin/bash
if [[ "$2" == "alt-db" || "$2" == "kratos-db" || "$2" == "knowledge-sovereign-db" || "$2" == "pre-processor-db" ]]; then
    exit 0
fi
exit 1
""")
            (mock_bin / "getent").chmod(0o755)

            env = {
                "PATH": f"{mock_bin}:{os.environ['PATH']}",
                "IN_CONTAINER": "1",
                "BACKUP_ROOT": str(backup_dir),
                "LOG_FILE": str(custom_log),
                "METRICS_DIR": str(custom_metrics),
                "RESTIC_REPOSITORY": str(backup_dir / "restic-repo"),
                "RESTIC_PASSWORD_FILE": str(secrets_dir / "restic_password"),
                "ALT_DB_PASSWORD_FILE": str(secrets_dir / "postgres_password"),
                "KRATOS_DB_PASSWORD_FILE": str(secrets_dir / "kratos_db_password"),
                "SOVEREIGN_DB_PASSWORD_FILE": str(secrets_dir / "sovereign_db_password"),
                "PP_DB_PASSWORD_FILE": str(secrets_dir / "pp_db_password"),
            }

            # Run with real system /bin/mkdir (no mock mkdir!)
            res = subprocess.run(  # noqa: S603 - fixed argv built in this test
                [bash_bin, str(self.script_path)],
                env=env,
                capture_output=True,
                text=True,
                timeout=15,
                check=False,
            )
            assert res.returncode == 0, (
                f"backup-all.sh must succeed with real mkdir and custom BACKUP_ROOT/LOG_FILE: {res.stdout}\n{res.stderr}"
            )
            assert custom_log.is_file(), f"LOG_FILE {custom_log} must be created"
            log_text = custom_log.read_text()
            assert "Backup completed successfully" in log_text, log_text

    def test_successful_backup_flow_and_argv_contracts(self) -> None:
        """Test full backup run with mock commands, verifying actual argv, roles, and HTTP POST queries."""
        bash_bin = _require_bash()
        with tempfile.TemporaryDirectory() as tmpdir:
            mock_bin = Path(tmpdir) / "bin"
            mock_bin.mkdir()
            mock_log = Path(tmpdir) / "commands.log"
            secrets_dir = Path(tmpdir) / "secrets"
            secrets_dir.mkdir()
            backup_dir = Path(tmpdir) / "backups"
            backup_dir.mkdir()
            (backup_dir / "clickhouse").mkdir()

            # Create test secret files
            (secrets_dir / "postgres_password").write_text("secret_alt_postgres_pass")
            (secrets_dir / "db_password").write_text("secret_alt_app_pass")
            (secrets_dir / "kratos_db_password").write_text("secret_kratos_pass")
            (secrets_dir / "recap_db_password").write_text("secret_recap_pass")
            (secrets_dir / "rag_db_password").write_text("secret_rag_pass")
            (secrets_dir / "pact_db_password").write_text("secret_pact_pass")
            (secrets_dir / "sovereign_db_password").write_text("secret_sovereign_pass")
            (secrets_dir / "pp_db_password").write_text("secret_pp_pass")
            (secrets_dir / "acolyte_db_password").write_text("secret_acolyte_pass")
            (secrets_dir / "clickhouse_password").write_text("secret_ch_pass")
            (secrets_dir / "meili_master_key").write_text("secret_meili_key")
            (secrets_dir / "restic_password").write_text("secret_restic_pass")

            # Mock restic
            (mock_bin / "restic").write_text(f"""#!/bin/bash
echo "restic $*" >> "{mock_log}"
if [[ "$*" =~ "--stdin" ]]; then
    while [[ "$1" != "--" ]]; do shift; done; shift; "$@" > /dev/null
    exit
fi
if [[ "$*" =~ "snapshots" ]]; then
    echo '[]'
    exit 0
fi
if [[ "$*" =~ "stats" ]]; then
    echo '{{"total_size": 1024}}'
    exit 0
fi
exit 0
""")
            (mock_bin / "restic").chmod(0o755)

            # Mock pg_dump
            (mock_bin / "pg_dump").write_text(f"""#!/bin/bash
echo "pg_dump PGPASS=$(cat "$PGPASSFILE") $*" >> "{mock_log}"
echo "fake dump payload"
exit 0
""")
            (mock_bin / "pg_dump").chmod(0o755)

            # Mock psql
            (mock_bin / "psql").write_text(f"""#!/bin/bash
echo "psql PGPASS=$(cat "$PGPASSFILE") $*" >> "{mock_log}"
exit 0
""")
            (mock_bin / "psql").chmod(0o755)

            # Mock getent (simulate all services present in DNS)
            (mock_bin / "getent").write_text("""#!/bin/bash
exit 0
""")
            (mock_bin / "getent").chmod(0o755)

            # Mock curl
            (mock_bin / "curl").write_text(f"""#!/bin/bash
echo "curl $*" >> "{mock_log}"
out_file=""
args=("$@")
for ((i=0; i<${{#args[@]}}; i++)); do
    if [[ "${{args[i]}}" == "-o" && $((i+1)) -lt ${{#args[@]}} ]]; then
        out_file="${{args[i+1]}}"
    fi
done

if [[ "$*" =~ "/snapshots" ]]; then
    [[ -n "$out_file" ]] && echo '{{"taskUid": 42, "status": "enqueued"}}' > "$out_file"
    echo -n "202"
    exit 0
elif [[ "$*" =~ "/tasks/42" ]]; then
    [[ -n "$out_file" ]] && echo '{{"status": "succeeded"}}' > "$out_file"
    echo -n "200"
    exit 0
elif [[ "$*" =~ "clickhouse" ]]; then
    [[ -n "$out_file" ]] && echo "OK" > "$out_file"
    echo -n "200"
    exit 0
else
    echo -n "200"
    exit 0
fi
""")
            (mock_bin / "curl").chmod(0o755)

            # Mock jq
            (mock_bin / "jq").write_text("""#!/bin/bash
if [[ "$*" =~ "taskUid" ]]; then
    echo "42"
elif [[ "$*" =~ "status" ]]; then
    echo "succeeded"
elif [[ "$*" =~ "length" ]]; then
    echo "0"
elif [[ "$*" =~ "total_size" ]]; then
    echo "1024"
else
    echo ""
fi
""")
            (mock_bin / "jq").chmod(0o755)

            env = {
                "PATH": f"{mock_bin}:{os.environ['PATH']}",
                "IN_CONTAINER": "1",
                "BACKUP_ROOT": str(backup_dir),
                "LOG_FILE": str(backup_dir / "logs" / "backup.log"),
                "METRICS_DIR": str(backup_dir / "metrics"),
                "RESTIC_REPOSITORY": str(backup_dir / "restic-repo"),
                "RESTIC_PASSWORD_FILE": str(secrets_dir / "restic_password"),
                "ALT_DB_PASSWORD_FILE": str(secrets_dir / "postgres_password"),
                "KRATOS_DB_PASSWORD_FILE": str(secrets_dir / "kratos_db_password"),
                "RECAP_DB_PASSWORD_FILE": str(secrets_dir / "recap_db_password"),
                "RAG_DB_PASSWORD_FILE": str(secrets_dir / "rag_db_password"),
                "PACT_DB_PASSWORD_FILE": str(secrets_dir / "pact_db_password"),
                "SOVEREIGN_DB_PASSWORD_FILE": str(secrets_dir / "sovereign_db_password"),
                "PP_DB_PASSWORD_FILE": str(secrets_dir / "pp_db_password"),
                "ACOLYTE_DB_PASSWORD_FILE": str(secrets_dir / "acolyte_db_password"),
                "CLICKHOUSE_PASSWORD_FILE": str(secrets_dir / "clickhouse_password"),
                "MEILI_MASTER_KEY_FILE": str(secrets_dir / "meili_master_key"),
                "MEILI_POLL_INTERVAL": "1",
                "MEILI_POLL_TIMEOUT": "5",
            }

            res = subprocess.run(  # noqa: S603 - fixed argv built in this test
                [bash_bin, str(self.script_path), "--prune", "--verify"],
                env=env,
                capture_output=True,
                text=True,
                timeout=30,
                check=False,
            )
            assert res.returncode == 0, (
                f"backup-all.sh failed:\nSTDOUT:\n{res.stdout}\nSTDERR:\n{res.stderr}"
            )
            assert "Backup completed successfully" in res.stdout, res.stdout

            log_content = mock_log.read_text()

            # Verify PostgreSQL argv and exact credentials pairing
            assert (
                "pg_dump PGPASS=alt-db:*:alt:alt_db_user:secret_alt_postgres_pass -h alt-db -U alt_db_user -d alt"
                in log_content
            ), log_content
            assert (
                "pg_dump PGPASS=kratos-db:*:kratos:kratos_user:secret_kratos_pass -h kratos-db -U kratos_user -d kratos"
                in log_content
            ), log_content

            # Verify ClickHouse HTTP POST native BACKUP with DB=rask_logs
            assert "BACKUP DATABASE rask_logs TO Disk('backups'" in log_content, log_content
            assert "-X POST" in log_content, log_content

            # Verify Meilisearch snapshot trigger and task poll
            assert "http://meilisearch:7700/snapshots" in log_content, log_content
            assert "http://meilisearch:7700/tasks/42" in log_content, log_content

            # Verify restic operations
            assert "backup --tag scheduled" in log_content, log_content
            assert "forget --keep-hourly 24" in log_content, log_content
            assert "check" in log_content, log_content

    def test_missing_credentials_fails_closed(self) -> None:
        """Missing credentials for detected database must cause backup failure (fail-closed)."""
        bash_bin = _require_bash()
        with tempfile.TemporaryDirectory() as tmpdir:
            mock_bin = Path(tmpdir) / "bin"
            mock_bin.mkdir()
            secrets_dir = Path(tmpdir) / "secrets"
            secrets_dir.mkdir()
            backup_dir = Path(tmpdir) / "backups"
            backup_dir.mkdir()
            (backup_dir / "clickhouse").mkdir()

            # Only create restic password, missing alt-db password!
            (secrets_dir / "restic_password").write_text("secret_restic")

            # Fake commands
            for cmd in ["restic", "pg_dump", "psql", "curl", "jq"]:
                p = mock_bin / cmd
                p.write_text("#!/bin/bash\nexit 0\n")
                p.chmod(0o755)

            # getent reports services exist
            (mock_bin / "getent").write_text("#!/bin/bash\nexit 0\n")
            (mock_bin / "getent").chmod(0o755)

            env = {
                "PATH": f"{mock_bin}:{os.environ['PATH']}",
                "IN_CONTAINER": "1",
                "BACKUP_ROOT": str(backup_dir),
                "LOG_FILE": str(backup_dir / "logs" / "backup.log"),
                "METRICS_DIR": str(backup_dir / "metrics"),
                "RESTIC_REPOSITORY": str(backup_dir / "restic-repo"),
                "RESTIC_PASSWORD_FILE": str(secrets_dir / "restic_password"),
                "ALT_DB_PASSWORD_FILE": str(secrets_dir / "non_existent_pwd_file"),
            }

            res = subprocess.run(  # noqa: S603 - fixed argv built in this test
                [bash_bin, str(self.script_path)],
                env=env,
                capture_output=True,
                text=True,
                timeout=15,
                check=False,
            )
            assert res.returncode != 0, (
                "Missing credentials file must fail closed with non-zero exit"
            )
            assert "Missing credentials file" in res.stdout + res.stderr, res.stdout + res.stderr
            assert "Backup FAILED" in res.stdout + res.stderr, res.stdout + res.stderr

    def test_required_dns_failure_fails_closed(self) -> None:
        """Required DB (alt-db) DNS failure must fail whole backup non-zero."""
        bash_bin = _require_bash()
        with tempfile.TemporaryDirectory() as tmpdir:
            mock_bin = Path(tmpdir) / "bin"
            mock_bin.mkdir()
            secrets_dir = Path(tmpdir) / "secrets"
            secrets_dir.mkdir()
            backup_dir = Path(tmpdir) / "backups"
            backup_dir.mkdir()
            (backup_dir / "clickhouse").mkdir()

            (secrets_dir / "restic_password").write_text("secret_restic")
            (secrets_dir / "postgres_password").write_text("secret_postgres")

            for cmd in ["restic", "pg_dump", "psql", "curl", "jq"]:
                p = mock_bin / cmd
                p.write_text("#!/bin/bash\nexit 0\n")
                p.chmod(0o755)

            # getent fails for all DNS queries
            (mock_bin / "getent").write_text("#!/bin/bash\nexit 1\n")
            (mock_bin / "getent").chmod(0o755)

            env = {
                "PATH": f"{mock_bin}:{os.environ['PATH']}",
                "IN_CONTAINER": "1",
                "BACKUP_ROOT": str(backup_dir),
                "LOG_FILE": str(backup_dir / "logs" / "backup.log"),
                "METRICS_DIR": str(backup_dir / "metrics"),
                "RESTIC_REPOSITORY": str(backup_dir / "restic-repo"),
                "RESTIC_PASSWORD_FILE": str(secrets_dir / "restic_password"),
                "ALT_DB_PASSWORD_FILE": str(secrets_dir / "postgres_password"),
            }

            res = subprocess.run(  # noqa: S603 - fixed argv built in this test
                [bash_bin, str(self.script_path)],
                env=env,
                capture_output=True,
                text=True,
                timeout=15,
                check=False,
            )
            assert res.returncode != 0, "Required DB DNS failure must fail whole backup"
            assert "Required database service alt-db" in res.stdout + res.stderr, (
                res.stdout + res.stderr
            )
            assert "Backup FAILED" in res.stdout + res.stderr, res.stdout + res.stderr

    def test_optional_service_skip_without_daemon(self) -> None:
        """Optional service not resolvable in DNS is safely skipped without error when required services pass."""
        bash_bin = _require_bash()
        with tempfile.TemporaryDirectory() as tmpdir:
            mock_bin = Path(tmpdir) / "bin"
            mock_bin.mkdir()
            secrets_dir = Path(tmpdir) / "secrets"
            secrets_dir.mkdir()
            backup_dir = Path(tmpdir) / "backups"
            backup_dir.mkdir()
            (backup_dir / "clickhouse").mkdir()

            (mock_bin / "mkdir").write_text(f"""#!/bin/bash
args=("$@")
new_args=()
for arg in "${{args[@]}}"; do
    if [[ "$arg" == /backups/* ]]; then
        rel="${{arg#/backups/}}"
        target="{backup_dir}/$rel"
        new_args+=("$target")
    else
        new_args+=("$arg")
    fi
done
/bin/mkdir "${{new_args[@]}}"
""")
            (mock_bin / "mkdir").chmod(0o755)

            (secrets_dir / "restic_password").write_text("secret_restic")
            (secrets_dir / "postgres_password").write_text("secret_postgres")
            (secrets_dir / "kratos_db_password").write_text("secret_kratos")
            (secrets_dir / "sovereign_db_password").write_text("secret_sovereign")
            (secrets_dir / "pp_db_password").write_text("secret_pp")

            for cmd in ["restic", "pg_dump", "psql", "curl", "jq"]:
                p = mock_bin / cmd
                p.write_text("#!/bin/bash\nexit 0\n")
                p.chmod(0o755)

            # getent: resolves required DBs, but fails for optional services
            (mock_bin / "getent").write_text("""#!/bin/bash
if [[ "$2" == "alt-db" || "$2" == "kratos-db" || "$2" == "knowledge-sovereign-db" || "$2" == "pre-processor-db" ]]; then
    exit 0
fi
exit 1
""")
            (mock_bin / "getent").chmod(0o755)

            env = {
                "PATH": f"{mock_bin}:{os.environ['PATH']}",
                "IN_CONTAINER": "1",
                "BACKUP_ROOT": str(backup_dir),
                "LOG_FILE": str(backup_dir / "logs" / "backup.log"),
                "METRICS_DIR": str(backup_dir / "metrics"),
                "RESTIC_REPOSITORY": str(backup_dir / "restic-repo"),
                "RESTIC_PASSWORD_FILE": str(secrets_dir / "restic_password"),
                "ALT_DB_PASSWORD_FILE": str(secrets_dir / "postgres_password"),
                "KRATOS_DB_PASSWORD_FILE": str(secrets_dir / "kratos_db_password"),
                "SOVEREIGN_DB_PASSWORD_FILE": str(secrets_dir / "sovereign_db_password"),
                "PP_DB_PASSWORD_FILE": str(secrets_dir / "pp_db_password"),
            }

            res = subprocess.run(  # noqa: S603 - fixed argv built in this test
                [bash_bin, str(self.script_path)],
                env=env,
                capture_output=True,
                text=True,
                timeout=15,
                check=False,
            )
            assert res.returncode == 0, (
                f"Optional services absence should not fail backup: {res.stdout}"
            )
            assert (
                "Optional database service recap-db (recap-db) not found in DNS; skipping"
                in res.stdout
            ), res.stdout
            assert (
                "Optional database service acolyte-db (acolyte-db) not found in DNS; skipping"
                in res.stdout
            ), res.stdout
            assert "Backup completed successfully" in res.stdout, res.stdout

    def test_clickhouse_error_fails_closed(self) -> None:
        """ClickHouse backup failure or missing credentials when detected must fail whole backup."""
        bash_bin = _require_bash()
        with tempfile.TemporaryDirectory() as tmpdir:
            mock_bin = Path(tmpdir) / "bin"
            mock_bin.mkdir()
            secrets_dir = Path(tmpdir) / "secrets"
            secrets_dir.mkdir()
            backup_dir = Path(tmpdir) / "backups"
            backup_dir.mkdir()
            (backup_dir / "clickhouse").mkdir()

            (secrets_dir / "restic_password").write_text("secret_restic")
            (secrets_dir / "postgres_password").write_text("secret_postgres")
            (secrets_dir / "kratos_db_password").write_text("secret_kratos")
            # missing clickhouse_password!

            for cmd in ["restic", "pg_dump", "psql", "curl", "jq"]:
                p = mock_bin / cmd
                p.write_text("#!/bin/bash\nexit 0\n")
                p.chmod(0o755)

            # clickhouse is in DNS
            (mock_bin / "getent").write_text("""#!/bin/bash
if [[ "$2" == "alt-db" || "$2" == "kratos-db" || "$2" == "clickhouse" ]]; then
    exit 0
fi
exit 1
""")
            (mock_bin / "getent").chmod(0o755)

            env = {
                "PATH": f"{mock_bin}:{os.environ['PATH']}",
                "IN_CONTAINER": "1",
                "BACKUP_ROOT": str(backup_dir),
                "LOG_FILE": str(backup_dir / "logs" / "backup.log"),
                "METRICS_DIR": str(backup_dir / "metrics"),
                "RESTIC_REPOSITORY": str(backup_dir / "restic-repo"),
                "RESTIC_PASSWORD_FILE": str(secrets_dir / "restic_password"),
                "ALT_DB_PASSWORD_FILE": str(secrets_dir / "postgres_password"),
                "KRATOS_DB_PASSWORD_FILE": str(secrets_dir / "kratos_db_password"),
                "CLICKHOUSE_PASSWORD_FILE": str(secrets_dir / "clickhouse_password"),
            }

            res = subprocess.run(  # noqa: S603 - fixed argv built in this test
                [bash_bin, str(self.script_path)],
                env=env,
                capture_output=True,
                text=True,
                timeout=15,
                check=False,
            )
            assert res.returncode != 0, res.stdout + res.stderr
            assert "Missing credentials file" in res.stdout, res.stdout
            assert "Backup FAILED" in res.stdout, res.stdout

    def test_meilisearch_task_failure_fails_closed(self) -> None:
        """Meilisearch snapshot failure during polling must fail whole backup."""
        bash_bin = _require_bash()
        with tempfile.TemporaryDirectory() as tmpdir:
            mock_bin = Path(tmpdir) / "bin"
            mock_bin.mkdir()
            secrets_dir = Path(tmpdir) / "secrets"
            secrets_dir.mkdir()
            backup_dir = Path(tmpdir) / "backups"
            backup_dir.mkdir()
            (backup_dir / "clickhouse").mkdir()

            (secrets_dir / "restic_password").write_text("secret_restic")
            (secrets_dir / "postgres_password").write_text("secret_postgres")
            (secrets_dir / "kratos_db_password").write_text("secret_kratos")
            (secrets_dir / "meili_master_key").write_text("secret_meili")

            for cmd in ["restic", "pg_dump", "psql"]:
                p = mock_bin / cmd
                p.write_text("#!/bin/bash\nexit 0\n")
                p.chmod(0o755)

            # meilisearch is in DNS
            (mock_bin / "getent").write_text("""#!/bin/bash
if [[ "$2" == "alt-db" || "$2" == "kratos-db" || "$2" == "meilisearch" ]]; then
    exit 0
fi
exit 1
""")
            (mock_bin / "getent").chmod(0o755)

            # curl: snapshot triggered, but task status is failed
            (mock_bin / "curl").write_text("""#!/bin/bash
out_file=""
args=("$@")
for ((i=0; i<${#args[@]}; i++)); do
    if [[ "${args[i]}" == "-o" && $((i+1)) -lt ${#args[@]} ]]; then
        out_file="${args[i+1]}"
    fi
done

if [[ "$*" =~ "/snapshots" ]]; then
    [[ -n "$out_file" ]] && echo '{"taskUid": 99}' > "$out_file"
    echo -n "202"
    exit 0
elif [[ "$*" =~ "/tasks/99" ]]; then
    [[ -n "$out_file" ]] && echo '{"status": "failed", "error": {"message": "disk full"}}' > "$out_file"
    echo -n "200"
    exit 0
fi
echo -n "200"
exit 0
""")
            (mock_bin / "curl").chmod(0o755)

            (mock_bin / "jq").write_text("""#!/bin/bash
if [[ "$*" =~ "taskUid" ]]; then
    echo "99"
elif [[ "$*" =~ "status" ]]; then
    echo "failed"
elif [[ "$*" =~ "error.message" ]]; then
    echo "disk full"
else
    echo ""
fi
""")
            (mock_bin / "jq").chmod(0o755)

            env = {
                "PATH": f"{mock_bin}:{os.environ['PATH']}",
                "IN_CONTAINER": "1",
                "BACKUP_ROOT": str(backup_dir),
                "LOG_FILE": str(backup_dir / "logs" / "backup.log"),
                "METRICS_DIR": str(backup_dir / "metrics"),
                "RESTIC_REPOSITORY": str(backup_dir / "restic-repo"),
                "RESTIC_PASSWORD_FILE": str(secrets_dir / "restic_password"),
                "ALT_DB_PASSWORD_FILE": str(secrets_dir / "postgres_password"),
                "KRATOS_DB_PASSWORD_FILE": str(secrets_dir / "kratos_db_password"),
                "MEILI_MASTER_KEY_FILE": str(secrets_dir / "meili_master_key"),
                "MEILI_POLL_INTERVAL": "1",
                "MEILI_POLL_TIMEOUT": "3",
            }

            res = subprocess.run(  # noqa: S603 - fixed argv built in this test
                [bash_bin, str(self.script_path)],
                env=env,
                capture_output=True,
                text=True,
                timeout=15,
                check=False,
            )
            assert res.returncode != 0, res.stdout + res.stderr
            assert "Meilisearch snapshot task failed" in res.stdout, res.stdout
            assert "Backup FAILED" in res.stdout, res.stdout

    def test_restic_failure_propagates_non_zero(self) -> None:
        """Restic backup failure must fail whole backup."""
        bash_bin = _require_bash()
        with tempfile.TemporaryDirectory() as tmpdir:
            mock_bin = Path(tmpdir) / "bin"
            mock_bin.mkdir()
            secrets_dir = Path(tmpdir) / "secrets"
            secrets_dir.mkdir()
            backup_dir = Path(tmpdir) / "backups"
            backup_dir.mkdir()
            (backup_dir / "clickhouse").mkdir()

            (secrets_dir / "restic_password").write_text("secret_restic")
            (secrets_dir / "postgres_password").write_text("secret_postgres")
            (secrets_dir / "kratos_db_password").write_text("secret_kratos")
            (secrets_dir / "sovereign_db_password").write_text("secret_sovereign")
            (secrets_dir / "pp_db_password").write_text("secret_pp")

            for cmd in ["pg_dump", "psql", "curl", "jq"]:
                p = mock_bin / cmd
                p.write_text("#!/bin/bash\nexit 0\n")
                p.chmod(0o755)

            (mock_bin / "getent").write_text("""#!/bin/bash
if [[ "$2" == "alt-db" || "$2" == "kratos-db" || "$2" == "knowledge-sovereign-db" || "$2" == "pre-processor-db" ]]; then
    exit 0
fi
exit 1
""")
            (mock_bin / "getent").chmod(0o755)

            # Restic fails
            (mock_bin / "restic").write_text("""#!/bin/bash
if [[ "$*" =~ "--stdin" ]]; then
    while [[ "$1" != "--" ]]; do shift; done; shift; "$@" > /dev/null
    exit
fi
if [[ "$*" =~ " tag " ]]; then
    exit 0
fi
echo "Fatal: repository locked" >&2
exit 1
""")
            (mock_bin / "restic").chmod(0o755)

            env = {
                "PATH": f"{mock_bin}:{os.environ['PATH']}",
                "IN_CONTAINER": "1",
                "BACKUP_ROOT": str(backup_dir),
                "LOG_FILE": str(backup_dir / "logs" / "backup.log"),
                "METRICS_DIR": str(backup_dir / "metrics"),
                "RESTIC_REPOSITORY": str(backup_dir / "restic-repo"),
                "RESTIC_PASSWORD_FILE": str(secrets_dir / "restic_password"),
                "ALT_DB_PASSWORD_FILE": str(secrets_dir / "postgres_password"),
                "KRATOS_DB_PASSWORD_FILE": str(secrets_dir / "kratos_db_password"),
                "SOVEREIGN_DB_PASSWORD_FILE": str(secrets_dir / "sovereign_db_password"),
                "PP_DB_PASSWORD_FILE": str(secrets_dir / "pp_db_password"),
            }

            res = subprocess.run(  # noqa: S603 - fixed argv built in this test
                [bash_bin, str(self.script_path)],
                env=env,
                capture_output=True,
                text=True,
                timeout=15,
                check=False,
            )
            assert res.returncode != 0, res.stdout + res.stderr
            assert "Restic volume backup failed" in res.stdout, res.stdout
            assert "Backup FAILED" in res.stdout, res.stdout

    def test_dumps_checkpoints_and_volumes_include_sovereign_preprocessor_acolyte(self) -> None:
        """backup-all.sh must pg_dump, CHECKPOINT, and include volumes for sovereign, pre-processor, and acolyte DBs."""
        with tempfile.TemporaryDirectory() as tmpdir:
            mock_bin = Path(tmpdir) / "bin"
            mock_bin.mkdir()
            mock_log = Path(tmpdir) / "commands.log"
            secrets_dir = Path(tmpdir) / "secrets"
            secrets_dir.mkdir()
            backup_dir = Path(tmpdir) / "backups"
            backup_dir.mkdir()
            (backup_dir / "clickhouse").mkdir()

            secret_values = {
                "postgres_password": "secret_alt_postgres_pass",
                "kratos_db_password": "secret_kratos_pass",
                "recap_db_password": "secret_recap_pass",
                "rag_db_password": "secret_rag_pass",
                "pact_db_password": "secret_pact_pass",
                "sovereign_db_password": "secret_sovereign_pass",
                "pp_db_password": "secret_pp_pass",
                "acolyte_db_password": "secret_acolyte_pass",
                "clickhouse_password": "secret_ch_pass",
                "meili_master_key": "secret_meili_key",
                "restic_password": "secret_restic_pass",
            }
            for name, value in secret_values.items():
                (secrets_dir / name).write_text(value)

            (mock_bin / "restic").write_text(f"""#!/bin/bash
echo "restic $*" >> "{mock_log}"
if [[ "$*" =~ "--stdin" ]]; then while [[ "$1" != "--" ]]; do shift; done; shift; "$@" > /dev/null; exit; fi
if [[ "$*" =~ "snapshots" ]]; then echo '[]'; exit 0; fi
if [[ "$*" =~ "stats" ]]; then echo '{{"total_size": 1024}}'; exit 0; fi
exit 0
""")
            (mock_bin / "restic").chmod(0o755)

            (mock_bin / "pg_dump").write_text(f"""#!/bin/bash
echo "pg_dump PGPASS=$(cat "$PGPASSFILE") $*" >> "{mock_log}"
echo "fake dump payload"
exit 0
""")
            (mock_bin / "pg_dump").chmod(0o755)

            (mock_bin / "psql").write_text(f"""#!/bin/bash
echo "psql PGPASS=$(cat "$PGPASSFILE") $*" >> "{mock_log}"
exit 0
""")
            (mock_bin / "psql").chmod(0o755)

            (mock_bin / "getent").write_text("#!/bin/bash\nexit 0\n")
            (mock_bin / "getent").chmod(0o755)

            (mock_bin / "curl").write_text("""#!/bin/bash
out_file=""
args=("$@")
for ((i=0; i<${#args[@]}; i++)); do
    if [[ "${args[i]}" == "-o" && $((i+1)) -lt ${#args[@]} ]]; then
        out_file="${args[i+1]}"
    fi
done
if [[ "$*" =~ "/snapshots" ]]; then
    [[ -n "$out_file" ]] && echo '{"taskUid": 42}' > "$out_file"
    echo -n "202"
elif [[ "$*" =~ "/tasks/42" ]]; then
    [[ -n "$out_file" ]] && echo '{"status": "succeeded"}' > "$out_file"
    echo -n "200"
else
    echo -n "200"
fi
""")
            (mock_bin / "curl").chmod(0o755)

            (mock_bin / "jq").write_text("""#!/bin/bash
if [[ "$*" =~ "taskUid" ]]; then echo "42"
elif [[ "$*" =~ "status" ]]; then echo "succeeded"
elif [[ "$*" =~ "length" ]]; then echo "0"
elif [[ "$*" =~ "total_size" ]]; then echo "1024"
else echo ""
fi
""")
            (mock_bin / "jq").chmod(0o755)

            env = {
                "PATH": f"{mock_bin}:{os.environ['PATH']}",
                "IN_CONTAINER": "1",
                "BACKUP_ROOT": str(backup_dir),
                "LOG_FILE": str(backup_dir / "logs" / "backup.log"),
                "METRICS_DIR": str(backup_dir / "metrics"),
                "RESTIC_REPOSITORY": str(backup_dir / "restic-repo"),
                "RESTIC_PASSWORD_FILE": str(secrets_dir / "restic_password"),
                "ALT_DB_PASSWORD_FILE": str(secrets_dir / "postgres_password"),
                "KRATOS_DB_PASSWORD_FILE": str(secrets_dir / "kratos_db_password"),
                "RECAP_DB_PASSWORD_FILE": str(secrets_dir / "recap_db_password"),
                "RAG_DB_PASSWORD_FILE": str(secrets_dir / "rag_db_password"),
                "PACT_DB_PASSWORD_FILE": str(secrets_dir / "pact_db_password"),
                "SOVEREIGN_DB_PASSWORD_FILE": str(secrets_dir / "sovereign_db_password"),
                "PP_DB_PASSWORD_FILE": str(secrets_dir / "pp_db_password"),
                "ACOLYTE_DB_PASSWORD_FILE": str(secrets_dir / "acolyte_db_password"),
                "CLICKHOUSE_PASSWORD_FILE": str(secrets_dir / "clickhouse_password"),
                "MEILI_MASTER_KEY_FILE": str(secrets_dir / "meili_master_key"),
                "MEILI_POLL_INTERVAL": "1",
                "MEILI_POLL_TIMEOUT": "5",
            }

            res = self._run_backup_all((), env, timeout=30)
            assert res.returncode == 0, f"{res.stdout}\n{res.stderr}"
            log_content = mock_log.read_text()

            expected_targets = [
                (
                    "knowledge-sovereign-db",
                    "sovereign",
                    "knowledge_sovereign",
                    "secret_sovereign_pass",
                ),
                ("pre-processor-db", "pp_user", "pre_processor", "secret_pp_pass"),
                ("acolyte-db", "acolyte_user", "acolyte", "secret_acolyte_pass"),
            ]
            for host, user, dbname, secret in expected_targets:
                pgpass = f"PGPASS={host}:*:{dbname}:{user}:{secret}"
                assert f"pg_dump {pgpass} -h {host} -U {user} -d {dbname}" in log_content, (
                    log_content
                )
                assert f"--stdin-filename postgres/{host}.dump" in log_content, log_content
                assert f"--tag pg-dump --tag pg-{host} " in log_content, log_content
                ckpt_pgpass = f"PGPASS={host}:*:postgres:{user}:{secret}"
                assert (
                    f"psql {ckpt_pgpass} -h {host} -U {user} -d postgres -c CHECKPOINT;"
                    in log_content
                ), log_content

            dry = self._run_backup_all(("--volumes-only", "--dry-run"), env)
            assert dry.returncode == 0, f"{dry.stdout}\n{dry.stderr}"
            for vol_path in (
                "/data/knowledge-sovereign-db-data",
                "/data/pre_processor_db_data",
                "/data/acolyte_db_data",
            ):
                assert vol_path in dry.stdout, dry.stdout

    def test_required_sovereign_and_preprocessor_dns_failure_fails_closed(self) -> None:
        """knowledge-sovereign-db and pre-processor-db are always-on DBs and must not be silently skipped."""
        all_required = ("alt-db", "kratos-db", "knowledge-sovereign-db", "pre-processor-db")
        for missing_host in ("knowledge-sovereign-db", "pre-processor-db"):
            with self.subTest(missing_host=missing_host), tempfile.TemporaryDirectory() as tmpdir:
                mock_bin = Path(tmpdir) / "bin"
                mock_bin.mkdir()
                secrets_dir = Path(tmpdir) / "secrets"
                secrets_dir.mkdir()
                backup_dir = Path(tmpdir) / "backups"
                backup_dir.mkdir()

                for name in (
                    "restic_password",
                    "postgres_password",
                    "kratos_db_password",
                    "sovereign_db_password",
                    "pp_db_password",
                ):
                    (secrets_dir / name).write_text(f"secret_{name}")

                for cmd in ("restic", "pg_dump", "psql", "curl", "jq"):
                    p = mock_bin / cmd
                    p.write_text("#!/bin/bash\nexit 0\n")
                    p.chmod(0o755)

                resolvable = " ".join(h for h in all_required if h != missing_host)
                (mock_bin / "getent").write_text(f"""#!/bin/bash
for h in {resolvable}; do
    if [[ "$2" == "$h" ]]; then exit 0; fi
done
exit 1
""")
                (mock_bin / "getent").chmod(0o755)

                env = {
                    "PATH": f"{mock_bin}:{os.environ['PATH']}",
                    "IN_CONTAINER": "1",
                    "BACKUP_ROOT": str(backup_dir),
                    "LOG_FILE": str(backup_dir / "logs" / "backup.log"),
                    "METRICS_DIR": str(backup_dir / "metrics"),
                    "RESTIC_REPOSITORY": str(backup_dir / "restic-repo"),
                    "RESTIC_PASSWORD_FILE": str(secrets_dir / "restic_password"),
                    "ALT_DB_PASSWORD_FILE": str(secrets_dir / "postgres_password"),
                    "KRATOS_DB_PASSWORD_FILE": str(secrets_dir / "kratos_db_password"),
                    "SOVEREIGN_DB_PASSWORD_FILE": str(secrets_dir / "sovereign_db_password"),
                    "PP_DB_PASSWORD_FILE": str(secrets_dir / "pp_db_password"),
                }

                res = self._run_backup_all(("--pg-only",), env)
                assert res.returncode != 0, (
                    f"Missing required {missing_host} in DNS must fail closed: {res.stdout}"
                )
                assert f"Required database service {missing_host}" in res.stdout + res.stderr, (
                    res.stdout + res.stderr
                )

    def test_explicitly_enabled_acolyte_dns_failure_fails_closed(self) -> None:
        """BACKUP_ACOLYTE_DB=true must fail closed if acolyte-db cannot be resolved."""
        with tempfile.TemporaryDirectory() as tmpdir:
            mock_bin = Path(tmpdir) / "bin"
            mock_bin.mkdir()
            secrets_dir = Path(tmpdir) / "secrets"
            secrets_dir.mkdir()
            backup_dir = Path(tmpdir) / "backups"
            backup_dir.mkdir()

            for name in (
                "restic_password",
                "postgres_password",
                "kratos_db_password",
                "sovereign_db_password",
                "pp_db_password",
                "acolyte_db_password",
            ):
                (secrets_dir / name).write_text(f"secret_{name}")

            for cmd in ("restic", "pg_dump", "psql", "curl", "jq"):
                p = mock_bin / cmd
                p.write_text("#!/bin/bash\nexit 0\n")
                p.chmod(0o755)

            (mock_bin / "getent").write_text("""#!/bin/bash
for h in alt-db kratos-db knowledge-sovereign-db pre-processor-db; do
    if [[ "$2" == "$h" ]]; then exit 0; fi
done
exit 1
""")
            (mock_bin / "getent").chmod(0o755)

            env = {
                "PATH": f"{mock_bin}:{os.environ['PATH']}",
                "IN_CONTAINER": "1",
                "BACKUP_ROOT": str(backup_dir),
                "LOG_FILE": str(backup_dir / "logs" / "backup.log"),
                "METRICS_DIR": str(backup_dir / "metrics"),
                "RESTIC_REPOSITORY": str(backup_dir / "restic-repo"),
                "RESTIC_PASSWORD_FILE": str(secrets_dir / "restic_password"),
                "ALT_DB_PASSWORD_FILE": str(secrets_dir / "postgres_password"),
                "KRATOS_DB_PASSWORD_FILE": str(secrets_dir / "kratos_db_password"),
                "SOVEREIGN_DB_PASSWORD_FILE": str(secrets_dir / "sovereign_db_password"),
                "PP_DB_PASSWORD_FILE": str(secrets_dir / "pp_db_password"),
                "ACOLYTE_DB_PASSWORD_FILE": str(secrets_dir / "acolyte_db_password"),
                "BACKUP_ACOLYTE_DB": "true",
            }

            res = self._run_backup_all(("--pg-only",), env)
            assert res.returncode != 0, (
                f"BACKUP_ACOLYTE_DB=true with missing DNS must fail closed: {res.stdout}"
            )
            assert "Required database service acolyte-db" in res.stdout + res.stderr, (
                res.stdout + res.stderr
            )

    def test_missing_credentials_for_new_dbs_fails_closed(self) -> None:
        """Missing credential file for any of the three new DBs must fail closed."""
        cases = [
            ("knowledge-sovereign-db", "SOVEREIGN_DB_PASSWORD_FILE"),
            ("pre-processor-db", "PP_DB_PASSWORD_FILE"),
            ("acolyte-db", "ACOLYTE_DB_PASSWORD_FILE"),
        ]
        for db_name, env_var in cases:
            with self.subTest(db=db_name), tempfile.TemporaryDirectory() as tmpdir:
                mock_bin = Path(tmpdir) / "bin"
                mock_bin.mkdir()
                secrets_dir = Path(tmpdir) / "secrets"
                secrets_dir.mkdir()
                backup_dir = Path(tmpdir) / "backups"
                backup_dir.mkdir()

                for name in (
                    "restic_password",
                    "postgres_password",
                    "kratos_db_password",
                    "recap_db_password",
                    "rag_db_password",
                    "pact_db_password",
                    "sovereign_db_password",
                    "pp_db_password",
                    "acolyte_db_password",
                ):
                    (secrets_dir / name).write_text(f"secret_{name}")

                for cmd in ("restic", "pg_dump", "psql", "curl", "jq"):
                    p = mock_bin / cmd
                    p.write_text("#!/bin/bash\nexit 0\n")
                    p.chmod(0o755)

                (mock_bin / "getent").write_text("#!/bin/bash\nexit 0\n")
                (mock_bin / "getent").chmod(0o755)

                env = {
                    "PATH": f"{mock_bin}:{os.environ['PATH']}",
                    "IN_CONTAINER": "1",
                    "BACKUP_ROOT": str(backup_dir),
                    "LOG_FILE": str(backup_dir / "logs" / "backup.log"),
                    "METRICS_DIR": str(backup_dir / "metrics"),
                    "RESTIC_REPOSITORY": str(backup_dir / "restic-repo"),
                    "RESTIC_PASSWORD_FILE": str(secrets_dir / "restic_password"),
                    "ALT_DB_PASSWORD_FILE": str(secrets_dir / "postgres_password"),
                    "KRATOS_DB_PASSWORD_FILE": str(secrets_dir / "kratos_db_password"),
                    "RECAP_DB_PASSWORD_FILE": str(secrets_dir / "recap_db_password"),
                    "RAG_DB_PASSWORD_FILE": str(secrets_dir / "rag_db_password"),
                    "PACT_DB_PASSWORD_FILE": str(secrets_dir / "pact_db_password"),
                    "SOVEREIGN_DB_PASSWORD_FILE": str(secrets_dir / "sovereign_db_password"),
                    "PP_DB_PASSWORD_FILE": str(secrets_dir / "pp_db_password"),
                    "ACOLYTE_DB_PASSWORD_FILE": str(secrets_dir / "acolyte_db_password"),
                    "BACKUP_MEILISEARCH": "false",
                    "BACKUP_CLICKHOUSE": "false",
                }
                env[env_var] = str(secrets_dir / "missing_secret")

                res = self._run_backup_all(("--pg-only",), env)
                assert res.returncode != 0, (
                    f"Missing credentials for {db_name} must fail closed: {res.stdout}"
                )
                assert f"Missing credentials file {env[env_var]} for {db_name}" in (
                    res.stdout + res.stderr
                ), res.stdout + res.stderr


class TestBackupAllNoPlaintextNoArgvSecrets(unittest.TestCase):
    """Credentials stay off command lines and dumps never reach disk unencrypted."""

    FIXTURE_FILES: ClassVar[dict[str, str]] = {
        "postgres_password": "secret_alt_postgres_pass",
        "kratos_db_password": "secret_kratos_pass",
        "sovereign_db_password": "secret_sovereign_pass",
        "pp_db_password": "secret_pp_pass",
        "clickhouse_password": "secret_ch_pass",
        "meili_master_key": "secret_meili_key",
        "restic_password": "secret_restic_pass",
    }

    def setUp(self) -> None:
        self.script_path = REPO_ROOT / "scripts/backup/backup-all.sh"

    def _run(
        self,
        tmpdir: str,
        extra_args: Sequence[str] = (),
        *,
        restic_script: str | None = None,
        drop_restic_password: bool = False,
    ) -> tuple[subprocess.CompletedProcess[str], str, Path]:
        bash_bin = _require_bash()
        mock_bin = Path(tmpdir) / "bin"
        mock_bin.mkdir()
        mock_log = Path(tmpdir) / "commands.log"
        secrets_dir = Path(tmpdir) / "secrets"
        secrets_dir.mkdir()
        backup_dir = Path(tmpdir) / "backups"
        backup_dir.mkdir()
        (backup_dir / "clickhouse").mkdir()
        for name, value in self.FIXTURE_FILES.items():
            if drop_restic_password and name == "restic_password":
                continue
            (secrets_dir / name).write_text(value)

        scripts = {
            "restic": restic_script
            or f"""#!/bin/bash
echo "restic $*" >> "{mock_log}"
if [[ "$*" =~ "--stdin" ]]; then
    while [[ "$1" != "--" ]]; do shift; done; shift; "$@" > /dev/null
    exit
fi
if [[ "$*" =~ "snapshots" ]]; then echo '[]'; fi
if [[ "$*" =~ "stats" ]]; then echo '{{"total_size": 1}}'; fi
exit 0
""",
            "pg_dump": f"""#!/bin/bash
echo "pg_dump env_has_PGPASSWORD=${{PGPASSWORD:+yes}} file=$PGPASSFILE mode=$(stat -c %a "$PGPASSFILE") args=$*" >> "{mock_log}"
echo "fake dump payload"
""",
            "psql": f"""#!/bin/bash
echo "psql env_has_PGPASSWORD=${{PGPASSWORD:+yes}} args=$*" >> "{mock_log}"
""",
            "getent": '#!/bin/bash\n[[ "$2" == "alt-db" || "$2" == "kratos-db" || "$2" == "knowledge-sovereign-db" || "$2" == "pre-processor-db" || "$2" == "clickhouse" || "$2" == "meilisearch" ]]\n',
            "curl": f"""#!/bin/bash
echo "curl argv: $*" >> "{mock_log}"
out_file=""; cfg=""
args=("$@")
for ((i=0; i<${{#args[@]}}; i++)); do
    case "${{args[i]}}" in
        -o) out_file="${{args[i+1]}}" ;;
        -K|--config) cfg="${{args[i+1]}}" ;;
    esac
done
if [[ -n "$cfg" && "$cfg" != "-" ]]; then
    echo "curl cfg mode=$(stat -c %a "$cfg") body=$(cat "$cfg")" >> "{mock_log}"
fi
if [[ "$*" =~ "/snapshots" ]]; then
    [[ -n "$out_file" ]] && echo '{{"taskUid": 42}}' > "$out_file"
    echo -n 202
elif [[ "$*" =~ "/tasks/42" ]]; then
    [[ -n "$out_file" ]] && echo '{{"status": "succeeded"}}' > "$out_file"
    echo -n 200
else
    echo -n 200
fi
""",
        }
        scripts["jq"] = (
            "#!/bin/bash\n"
            'if [[ "$*" =~ "taskUid" ]]; then echo 42\n'
            'elif [[ "$*" =~ "status" ]]; then echo succeeded\n'
            'elif [[ "$*" == *".id"* ]]; then exec /usr/bin/jq "$@"\n'
            "else echo 0; fi\n"
        )
        for name, body in scripts.items():
            f = mock_bin / name
            f.write_text(body)
            f.chmod(0o755)

        env = {
            "PATH": f"{mock_bin}:{os.environ['PATH']}",
            "IN_CONTAINER": "1",
            "BACKUP_ROOT": str(backup_dir),
            "LOG_FILE": str(backup_dir / "logs" / "backup.log"),
            "METRICS_DIR": str(backup_dir / "metrics"),
            "RESTIC_REPOSITORY": str(backup_dir / "restic-repo"),
            "RESTIC_PASSWORD_FILE": str(secrets_dir / "restic_password"),
            "ALT_DB_PASSWORD_FILE": str(secrets_dir / "postgres_password"),
            "KRATOS_DB_PASSWORD_FILE": str(secrets_dir / "kratos_db_password"),
            "SOVEREIGN_DB_PASSWORD_FILE": str(secrets_dir / "sovereign_db_password"),
            "PP_DB_PASSWORD_FILE": str(secrets_dir / "pp_db_password"),
            "CLICKHOUSE_PASSWORD_FILE": str(secrets_dir / "clickhouse_password"),
            "MEILI_MASTER_KEY_FILE": str(secrets_dir / "meili_master_key"),
            "MEILI_POLL_INTERVAL": "1",
            "MEILI_POLL_TIMEOUT": "5",
        }
        res = subprocess.run(  # noqa: S603 - fixed argv built in this test
            [bash_bin, str(self.script_path), *extra_args],
            env=env,
            capture_output=True,
            text=True,
            timeout=30,
            check=False,
        )
        log = mock_log.read_text() if mock_log.exists() else ""
        return res, log, backup_dir

    def test_no_secret_value_on_any_command_line(self) -> None:
        with tempfile.TemporaryDirectory() as tmpdir:
            res, log, _ = self._run(tmpdir)
            assert res.returncode == 0, res.stdout + res.stderr
            for line in log.splitlines():
                if line.startswith("curl cfg"):
                    continue
                for value in self.FIXTURE_FILES.values():
                    assert value not in line, f"secret leaked on command line: {line}"
            assert "env_has_PGPASSWORD=yes" not in log, log

    def test_curl_credentials_come_from_private_config_file(self) -> None:
        with tempfile.TemporaryDirectory() as tmpdir:
            res, log, _ = self._run(tmpdir)
            assert res.returncode == 0, res.stdout + res.stderr
            cfg_lines = [line for line in log.splitlines() if line.startswith("curl cfg")]
            assert any("secret_ch_pass" in line for line in cfg_lines), cfg_lines
            assert any("secret_meili_key" in line for line in cfg_lines), cfg_lines
            for line in cfg_lines:
                assert "mode=600" in line, line

    def test_pg_dump_uses_private_passfile(self) -> None:
        with tempfile.TemporaryDirectory() as tmpdir:
            res, log, _ = self._run(tmpdir)
            assert res.returncode == 0, res.stdout + res.stderr
            dump_lines = [line for line in log.splitlines() if line.startswith("pg_dump")]
            assert len(dump_lines) == EXPECTED_REQUIRED_PG_DUMPS, dump_lines
            for line in dump_lines:
                assert "mode=600" in line, line

    def test_dumps_stream_into_restic_and_never_touch_disk(self) -> None:
        with tempfile.TemporaryDirectory() as tmpdir:
            res, log, backup_dir = self._run(tmpdir, ("--pg-only",))
            assert res.returncode == 0, res.stdout + res.stderr
            dumped = list(backup_dir.rglob("*.dump"))
            assert dumped == [], dumped
            stdin_lines = [
                line for line in log.splitlines() if line.startswith("restic") and "--stdin" in line
            ]
            assert len(stdin_lines) == EXPECTED_REQUIRED_PG_DUMPS, stdin_lines
            assert any("--stdin-filename postgres/alt-db.dump" in line for line in stdin_lines), (
                stdin_lines
            )
            assert any(
                "--stdin-filename postgres/kratos-db.dump" in line for line in stdin_lines
            ), stdin_lines

    def test_dry_run_creates_no_dump_paths(self) -> None:
        with tempfile.TemporaryDirectory() as tmpdir:
            res, _log, backup_dir = self._run(tmpdir, ("--dry-run",))
            assert res.returncode == 0, res.stdout + res.stderr
            dumped = list(backup_dir.rglob("*.dump"))
            assert dumped == [], dumped
            assert not (backup_dir / "postgres").exists(), backup_dir

    def test_missing_restic_password_is_an_error(self) -> None:
        with tempfile.TemporaryDirectory() as tmpdir:
            res, log, backup_dir = self._run(tmpdir, drop_restic_password=True)
            assert res.returncode != 0, res.stdout + res.stderr
            assert "restic password file" in (res.stdout + res.stderr).lower(), (
                res.stdout + res.stderr
            )
            assert "pg_dump" not in log, log
            dumped = list(backup_dir.rglob("*.dump"))
            assert dumped == [], dumped

    def test_failed_dump_stream_fails_backup(self) -> None:
        with tempfile.TemporaryDirectory() as tmpdir:
            restic = f"""#!/bin/bash
echo "restic $*" >> "{Path(tmpdir) / "commands.log"}"
if [[ "$*" =~ "--stdin" ]]; then exit 1; fi
exit 0
"""
            res, _log, _ = self._run(tmpdir, ("--pg-only",), restic_script=restic)
            assert res.returncode != 0, res.stdout + res.stderr
            assert "Backup FAILED" in res.stdout, res.stdout

    def test_empty_dump_is_forgotten_by_id(self) -> None:
        """restic saves the snapshot and exits with 3 when the dump has no data."""
        with tempfile.TemporaryDirectory() as tmpdir:
            log_path = Path(tmpdir) / "commands.log"
            restic = f"""#!/bin/bash
echo "restic $*" >> "{log_path}"
if [[ "$*" =~ "--stdin" ]]; then exit 3; fi
if [[ "$*" =~ "snapshots" && "$*" =~ "--tag pgdump-" ]]; then
    echo '[{{"id":"deadbeef01"}}]'
    exit 0
fi
if [[ "$*" =~ "snapshots" ]]; then echo '[]'; fi
exit 0
"""
            res, log, _ = self._run(tmpdir, ("--pg-only",), restic_script=restic)
            assert res.returncode != 0, res.stdout + res.stderr
            assert "Backup FAILED" in res.stdout, res.stdout
            assert "forget deadbeef01" in log, log

    def test_failed_snapshot_cleanup_is_reported_as_error(self) -> None:
        with tempfile.TemporaryDirectory() as tmpdir:
            log_path = Path(tmpdir) / "commands.log"
            restic = f"""#!/bin/bash
echo "restic $*" >> "{log_path}"
if [[ "$*" =~ "--stdin" ]]; then exit 3; fi
if [[ "$*" =~ "snapshots" && "$*" =~ "--tag pgdump-" ]]; then echo '[{{"id":"deadbeef01"}}]'; exit 0; fi
if [[ "$*" =~ "forget" && ! "$*" =~ "--prune" ]]; then echo "Fatal: locked" >&2; exit 1; fi
if [[ "$*" =~ "snapshots" ]]; then echo '[]'; fi
exit 0
"""
            res, _log, _ = self._run(tmpdir, ("--pg-only",), restic_script=restic)
            assert res.returncode != 0, res.stdout + res.stderr
            assert "Failed to remove incomplete dump snapshot deadbeef01" in res.stdout, res.stdout

    def test_scripts_have_no_inline_credentials(self) -> None:
        for name in ("backup-all.sh", "sync-offsite.sh", "restore-verify.sh", "backup-metrics.sh"):
            content = (REPO_ROOT / "scripts/backup" / name).read_text()
            assert "PGPASSWORD" not in content, name
            assert not re.search(r"Bearer \$\{?[A-Za-z_]", content), name
            assert '-u "${' not in content, name


class TestRestoreVerifyStreamedDumps(unittest.TestCase):
    def test_restore_verify_does_not_search_restored_tree_for_dumps(self) -> None:
        content = (REPO_ROOT / "scripts/backup/restore-verify.sh").read_text()
        assert '-name "${db}' not in content, content

    def test_metrics_read_dump_status_from_snapshots_not_plaintext_dir(self) -> None:
        content = (REPO_ROOT / "scripts/backup/backup-metrics.sh").read_text()
        assert "POSTGRES_BACKUP_DIR" not in content, content
        assert "pg-${db}" in content, content

    def test_backup_metrics_tracks_all_eight_databases(self) -> None:
        content = (REPO_ROOT / "scripts/backup/backup-metrics.sh").read_text()
        for db in (
            "alt-db",
            "kratos-db",
            "recap-db",
            "rag-db",
            "pact-db",
            "knowledge-sovereign-db",
            "pre-processor-db",
            "acolyte-db",
        ):
            assert f'"{db}"' in content, f"{db} must be listed in backup-metrics.sh DATABASES"


class TestBackupRunbookCoverage(unittest.TestCase):
    """Verify docs/runbooks/backup-restore.md enumerates the same PostgreSQL set."""

    def test_runbook_critical_table_and_dr_cover_all_eight_databases(self) -> None:
        content = (REPO_ROOT / "docs/runbooks/backup-restore.md").read_text()
        critical_lines = [line for line in content.splitlines() if line.startswith("| CRITICAL |")]
        assert critical_lines, "CRITICAL row missing from docs/runbooks/backup-restore.md"
        critical_row = critical_lines[0]
        for db in (
            "alt-db",
            "kratos-db",
            "recap-db",
            "rag-db",
            "pact-db",
            "knowledge-sovereign-db",
            "pre-processor-db",
            "acolyte-db",
        ):
            assert db in critical_row, f"{db} missing from CRITICAL table row: {critical_row}"
        assert "**Known gap**" not in content, (
            "Stale known-gap note must be removed once the three DBs are backed up"
        )
        rows = content.partition("done <<'EOF'\n")[2].partition("\nEOF")[0].splitlines()
        # Columns: database, user, database name, secret, as in backup-all.sh
        script = (REPO_ROOT / "scripts/backup/backup-all.sh").read_text()
        script = script.replace("${default_alt_user}", "alt_db_user")
        dumped = script.replace("${alt_pwd_file}", "postgres_password").splitlines()
        assert len(rows) == EXPECTED_ALL_DATABASES, rows
        for row in rows:
            assert any(all(column in line for column in row.split()) for line in dumped), row

    def test_runbook_does_not_restore_databases_from_raw_volumes(self) -> None:
        """Raw copies leave out pg_wal, so PostgreSQL cannot start from them."""
        content = (REPO_ROOT / "docs/runbooks/backup-restore.md").read_text()
        for volume in ("db_data_17", "kratos_db_data", "knowledge-sovereign-db-data"):
            assert f"restore/data/{volume}" not in content, volume
        for line in content.splitlines():
            if line.strip().startswith("for vol in "):
                assert "db" not in line, line

    def test_runbook_volume_restore_reports_a_failure_and_keeps_the_volume(self) -> None:
        content = (REPO_ROOT / "docs/runbooks/backup-restore.md").read_text()
        function = (
            "restore_volume() {" + content.partition("restore_volume() {")[2].partition("\n}\n")[0]
        )
        for failing in ("restic", "cp", ""):
            with tempfile.TemporaryDirectory() as tmpdir:
                volume = Path(tmpdir) / "volume"
                volume.mkdir()
                (volume / "stale").touch()
                script = Path(tmpdir) / "restore.sh"
                script.write_text(
                    f"""docker() {{
                        case "$1 $3" in
                            "exec restic") [[ "{failing}" != restic ]] ;;
                            "cp "*) [[ "{failing}" != cp ]] && tar -c -C /etc hostname ;;
                            "run "*) sh -c "$(sed 's#/data#{volume}#g' <<< "${{@: -1}}")" ;;
                        esac
                    }}
                    {function}
                    }}
                    restore_volume grafana_data
                    """
                )
                res = run_script(script, [], dict(os.environ), timeout=20)
                kept = sorted(p.name for p in volume.iterdir())
            if failing:
                assert res.returncode != 0, failing
                assert kept == ["stale"], (failing, kept)
            else:
                assert res.returncode == 0, res.stderr
                assert kept == ["hostname"], kept

    def test_runbook_never_takes_an_untagged_latest_snapshot(self) -> None:
        """The newest snapshot is an hourly dump, whatever the reader wants to restore."""
        content = (REPO_ROOT / "docs/runbooks/backup-restore.md").read_text()
        for line in content.splitlines():
            if re.search(r"(restore|dump) latest\b", line):
                assert "--tag" in line, line


FAKE_RESTIC = r'''#!/usr/bin/env python3
"""restic with just enough state: snapshots per repository, and the lock rules of restic 0.17."""
import json, os, pathlib, subprocess, sys, time

state = pathlib.Path(os.environ["FAKE_RESTIC_STATE"])
args = sys.argv[1:]
child = []
if "--stdin-from-command" in args and "--" in args:
    cut = args.index("--")
    args, child = args[:cut], args[cut + 1 :]


def values(flag):
    return [args[i + 1] for i, a in enumerate(args[:-1]) if a == flag]


def db(repo):
    return state / (repo.strip("/").replace("/", "_").replace(":", "_") + ".json")


def load(repo):
    return json.loads(db(repo).read_text()) if db(repo).exists() else []


def matching(snaps):
    tags = values("--tag")
    return [s for s in snaps if not tags or set(tags).intersection(s["tags"])]


def add(tags, paths, size):
    snaps = load(repo)
    snaps.append(
        {
            "id": f"{len(snaps):08x}",
            "time": os.environ.get("FAKE_RESTIC_TIME", "2026-12-26T08:00:00.123456789+09:00"),
            "tags": tags,
            "paths": paths,
            "summary": {"total_bytes_processed": size},
        }
    )
    db(repo).write_text(json.dumps(snaps))


with (state / "commands.log").open("a") as log:
    log.write("restic " + " ".join(sys.argv[1:]) + "\n")
repo = (values("-r") + values("--repo") + [""])[0]
command = next(a for a in args if a in {
    "backup", "cat", "check", "copy", "forget", "init", "snapshots", "stats", "tag", "unlock"})
stale = state / "stale-lock"
if command == "unlock":
    stale.unlink(missing_ok=True)
    sys.exit(0)
if (state / "broken").exists():
    sys.exit("Fatal: wrong password or no key found")
if stale.exists() and "--no-lock" not in args and command != "init":
    sys.exit("Fatal: unable to create lock in backend: repository is already locked exclusively")
if (state / f"{command}-fails").exists():
    sys.exit(f"Fatal: {command} failed")
if (state / "remote-hangs").exists() and repo.startswith("sftp:"):
    time.sleep(60)
exclusive = command in {"check", "forget", "tag"}
if (state / "other-reader").exists() and exclusive and not values("--retry-lock"):
    sys.exit("Fatal: unable to create lock in backend: repository is already locked")

if command == "backup" and values("--stdin-filename"):
    if child:
        run = subprocess.run(child, stdout=subprocess.PIPE)
        if run.returncode:
            sys.exit("Fatal: unable to save snapshot: command failed")
        data = run.stdout
    else:
        data = sys.stdin.buffer.read()
    add(values("--tag"), ["/" + values("--stdin-filename")[0]], len(data))
elif command == "backup":
    add(values("--tag"), ["/data"], 1)
    errors = os.environ.get("FAKE_RESTIC_VOLUME_ERRORS", "")
    if errors:
        print(errors, file=sys.stderr)
        sys.exit(3)
elif command == "tag":
    snaps = load(repo)
    for snap in matching(snaps):
        snap["tags"] += values("--add")
    db(repo).write_text(json.dumps(snaps))
elif command == "forget" and "--prune" not in args:
    db(repo).write_text(json.dumps([s for s in load(repo) if s["id"] not in args]))
elif command == "snapshots" and "--json" in args:
    print(json.dumps(matching(load(repo))))
elif command == "stats":
    print('{"total_size": 1024, "total_file_count": 7}')
elif command == "copy":
    source = values("--from-repo")[0]
    db(repo).write_text(json.dumps(load(repo) + matching(load(source))))
'''

# date as BusyBox ships it in the backup image: -d does not read RFC 3339.
BUSYBOX_LIKE_DATE = r"""#!/bin/bash
if [[ "$1" == "-d" ]]; then echo "date: invalid date '$2'" >&2; exit 1; fi
if [[ -n "${FAKE_DATE_STAMP:-}" && "$1" == "+%Y%m%d_%H%M%S" ]]; then echo "$FAKE_DATE_STAMP"; exit 0; fi
exec /usr/bin/date "$@"
"""

REQUIRED_DATABASES = ("alt-db", "kratos-db", "knowledge-sovereign-db", "pre-processor-db")
RESTORE_VERIFY_RESULT = "backup_restore_verify.result"
SNAPSHOT_EPOCH = 1798239600  # 2026-12-26T08:00:00+09:00


class BackupSandbox:
    """The backup scripts with /backups and /run/secrets moved into a temporary directory."""

    def __init__(self, tmpdir: str) -> None:
        self.root = Path(tmpdir)
        self.backups = self.root / "backups"
        self.state = self.root / "restic-state"
        self.scripts = self.root / "scripts"
        self.bin = self.root / "bin"
        self.metrics_file = self.backups / "metrics/backup_metrics.prom"
        self.local_repo = str(self.backups / "restic-repo")
        self.remote_repo = "sftp:backup-server:/repo"
        secrets = self.root / "secrets"
        for d in (
            self.backups / "clickhouse",
            self.backups / "restic-repo",
            self.backups / "data/db_data_17",
            self.state,
            self.scripts,
            self.bin,
            secrets,
        ):
            d.mkdir(parents=True)
        for name in (
            "restic_password",
            "postgres_password",
            "kratos_db_password",
            "sovereign_db_password",
            "pp_db_password",
            "clickhouse_password",
            "meili_master_key",
        ):
            (secrets / name).write_text("x")
        for src in (REPO_ROOT / "scripts/backup").glob("*.sh"):
            dst = self.scripts / src.name
            dst.write_text(
                src.read_text()
                .replace("/run/secrets", str(secrets))
                .replace('"/data/', f'"{self.backups}/data/')
                .replace("/backups", str(self.backups))
            )
            dst.chmod(0o755)
        self.tool("restic", FAKE_RESTIC)
        self.tool("date", BUSYBOX_LIKE_DATE)
        self.tool("pg_dump", '#!/bin/bash\necho "dump of $*"\nexit "${FAKE_PG_DUMP_RC:-0}"\n')
        self.tool("psql", f'#!/bin/bash\necho "psql $*" >> "{self.state}/commands.log"\n')
        for reachable in ("ssh", "tailscale"):
            self.tool(reachable, "#!/bin/bash\nexit 0\n")
        self.tool("curl", f'#!/bin/bash\necho "curl $*" >> "{self.state}/commands.log"\n')
        self.tool(
            "getent",
            '#!/bin/bash\n[[ " ' + " ".join(REQUIRED_DATABASES) + ' 127.0.0.1 " == *" $2 "* ]]\n',
        )

    def tool(self, name: str, body: str) -> None:
        path = self.bin / name
        path.write_text(body)
        path.chmod(0o755)

    def run(self, script: str, *args: str, **env: str) -> subprocess.CompletedProcess[str]:
        return run_script(
            self.scripts / script,
            args,
            {
                "PATH": f"{self.bin}:{os.environ['PATH']}",
                "IN_CONTAINER": "1",
                "BACKUP_ROOT": str(self.backups),
                "RESTIC_REPOSITORY": self.local_repo,
                "RESTIC_PASSWORD_FILE": str(self.root / "secrets/restic_password"),
                "FAKE_RESTIC_STATE": str(self.state),
                **env,
            },
            timeout=20,
        )

    def backup(self, *args: str, **env: str) -> None:
        res = self.run("backup-all.sh", *args, **env)
        assert res.returncode == 0, res.stdout + res.stderr

    def _repo_file(self, repo: str) -> Path:
        return self.state / (repo.strip("/").replace("/", "_").replace(":", "_") + ".json")

    def add_snapshot(self, tag: str) -> None:
        path = self._repo_file(self.local_repo)
        found = json.loads(path.read_text())
        path.write_text(json.dumps([*found, {**found[-1], "id": tag, "tags": [tag]}]))

    def snapshots(self, repo: str, tag: str) -> list[dict[str, object]]:
        path = self._repo_file(repo)
        found = json.loads(path.read_text()) if path.exists() else []
        return [s for s in found if tag in s["tags"]]

    def commands(self) -> str:
        path = self.state / "commands.log"
        return path.read_text() if path.exists() else ""

    def metrics(self, **env: str) -> dict[str, float]:
        """Run the exporter and return its samples."""
        res = self.run("backup-metrics.sh", **env)
        assert res.returncode == 0, res.stdout + res.stderr
        return self.read_metrics()

    def read_metrics(self) -> dict[str, float]:
        samples = [
            line.rsplit(" ", 1)
            for line in self.metrics_file.read_text().splitlines()
            if line and not line.startswith("#")
        ]
        return {name: float(value) for name, value in samples}


class SandboxTestCase(unittest.TestCase):
    def setUp(self) -> None:
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.box = BackupSandbox(tmp.name)


class TestBackupRunsNextToOtherJobs(SandboxTestCase):
    """The crontab starts the hourly dump, the daily run and the offsite copy at shared times."""

    def test_dump_is_selectable_while_another_job_reads_the_repository(self) -> None:
        (self.box.state / "other-reader").touch()
        self.box.backup("--pg-only")
        for db in REQUIRED_DATABASES:
            assert len(self.box.snapshots(self.box.local_repo, f"pg-{db}")) == 1, db

    def test_daily_run_waits_for_another_job_that_reads_the_repository(self) -> None:
        (self.box.state / "other-reader").touch()
        self.box.backup("--prune", "--verify")

    def test_failed_dump_never_becomes_selectable(self) -> None:
        res = self.box.run("backup-all.sh", "--pg-only", FAKE_PG_DUMP_RC="1")
        assert res.returncode != 0, res.stdout
        assert self.box.snapshots(self.box.local_repo, "pg-dump") == []

    def test_failed_run_keeps_dumps_of_a_run_started_in_the_same_second(self) -> None:
        stamp = "20261226_030000"
        self.box.backup("--pg-only", FAKE_DATE_STAMP=stamp)
        res = self.box.run("backup-all.sh", "--pg-only", FAKE_DATE_STAMP=stamp, FAKE_PG_DUMP_RC="1")
        assert res.returncode != 0, res.stdout
        assert len(self.box.snapshots(self.box.local_repo, "pg-alt-db")) == 1

    def test_lock_left_by_a_killed_run_does_not_stop_the_next_one(self) -> None:
        (self.box.state / "stale-lock").touch()
        self.box.backup("--pg-only")


class TestHourlyRunIsCheap(SandboxTestCase):
    def test_hourly_run_copies_postgres_only(self) -> None:
        reachable = {"MEILI_HOST": "127.0.0.1", "CLICKHOUSE_HOST": "127.0.0.1"}
        self.box.backup("--pg-only", **reachable)
        assert "http://127.0.0.1" not in self.box.commands(), self.box.commands()
        self.box.run("backup-all.sh", **reachable)
        assert "http://127.0.0.1" in self.box.commands(), self.box.commands()

    def test_compression_is_left_to_restic(self) -> None:
        """restic finds no known chunks behind the first changed row of a compressed table."""
        self.box.backup("--pg-only")
        dumps = [line for line in self.box.commands().splitlines() if " pg_dump " in line]
        assert len(dumps) == EXPECTED_REQUIRED_PG_DUMPS, dumps
        assert all(" --compress=0 " in line for line in dumps), dumps


class TestFailedStepStopsTheStepsThatNeedIt(SandboxTestCase):
    def test_repository_that_cannot_be_created_fails_the_run(self) -> None:
        (self.box.state / "cat-fails").touch()
        (self.box.state / "init-fails").touch()
        res = self.box.run("backup-all.sh", "--init")
        assert res.returncode != 0, res.stdout
        assert "pg_dump" not in self.box.commands(), self.box.commands()

    def test_failed_copy_does_not_prune_the_offsite_repository(self) -> None:
        self.box.backup("--pg-only")
        (self.box.state / "copy-fails").touch()
        res = self.box.run("sync-offsite.sh", "--prune-remote", REMOTE_REPO=self.box.remote_repo)
        assert res.returncode != 0, res.stdout
        assert "--prune" not in self.box.commands(), self.box.commands()


class TestVolumeCopyOfLiveDirectories(SandboxTestCase):
    GONE = "error: lstat /data/clickhouse_data/part_1: no such file or directory"

    def test_paths_removed_by_a_live_service_do_not_fail_the_daily_run(self) -> None:
        res = self.box.run("backup-all.sh", "--prune", FAKE_RESTIC_VOLUME_ERRORS=self.GONE)
        assert res.returncode == 0, res.stdout + res.stderr
        assert "WARN" in res.stdout, res.stdout
        assert "--prune" in self.box.commands(), self.box.commands()

    def test_unreadable_file_fails_the_daily_run(self) -> None:
        denied = "error: open /data/db_data_17/base/1: permission denied"
        res = self.box.run("backup-all.sh", FAKE_RESTIC_VOLUME_ERRORS=f"{self.GONE}\n{denied}")
        assert res.returncode != 0, res.stdout


    def test_every_mounted_volume_is_copied(self) -> None:
        compose = (REPO_ROOT / "compose/backup.yaml").read_text()
        mounted = re.findall(r"^\s+- [\w-]+:/data/([\w-]+):ro$", compose, re.MULTILINE)
        assert set(REQUIRED_VOLUMES) <= set(mounted), mounted
        res = self.box.run("backup-all.sh", "--dry-run")
        copied = re.findall(r"/data/([\w-]+)$", res.stdout, re.MULTILINE)
        assert sorted(copied) == sorted(mounted)


class TestContainerHealthcheck(SandboxTestCase):
    """Docker shows the container as unhealthy once no backup has succeeded for three hours."""

    HOUR = 3600

    def check(self, container_age: int) -> subprocess.CompletedProcess[str]:
        proc = self.box.root / "proc"
        (proc / "1").mkdir(parents=True, exist_ok=True)
        uptime = 1_000_000
        started = (uptime - container_age) * 100
        fields = ["1", "(super cronic)", "S", *["0"] * 18, str(started), "0"]
        (proc / "1/stat").write_text(" ".join(fields) + "\n")
        (proc / "uptime").write_text(f"{uptime}.25 5000000.00\n")
        return self.box.run("healthcheck.sh", PROC_DIR=str(proc))

    def record_success(self, age: int) -> None:
        self.box.metrics_file.parent.mkdir(exist_ok=True)
        last = int(time.time()) - age
        self.box.metrics_file.write_text(
            f'backup_last_success_timestamp{{type="restic"}} {last}\n'
            f'backup_last_success_timestamp{{type="full"}} {int(time.time())}\n'
        )

    def test_recent_backup_is_healthy(self) -> None:
        self.record_success(age=2 * self.HOUR)
        res = self.check(container_age=48 * self.HOUR)
        assert res.returncode == 0, res.stdout + res.stderr

    def test_old_backup_is_unhealthy(self) -> None:
        self.record_success(age=4 * self.HOUR)
        res = self.check(container_age=48 * self.HOUR)
        assert res.returncode == 1, res.stdout + res.stderr
        assert "last successful backup was 4 hours ago" in res.stdout, res.stdout

    def test_no_backup_at_all_is_unhealthy(self) -> None:
        for content in (None, "", 'backup_last_success_timestamp{type="restic"} 0\n'):
            with self.subTest(content=content):
                self.box.metrics_file.parent.mkdir(exist_ok=True)
                if content is not None:
                    self.box.metrics_file.write_text(content)
                res = self.check(container_age=4 * self.HOUR)
                assert res.returncode == 1, res.stdout + res.stderr
                assert "no successful backup" in res.stdout, res.stdout

    def test_container_that_just_started_has_time_for_the_first_backup(self) -> None:
        assert self.check(container_age=2 * self.HOUR).returncode == 0
        self.record_success(age=48 * self.HOUR)
        assert self.check(container_age=2 * self.HOUR).returncode == 0

    def test_values_written_by_the_exporter_are_understood(self) -> None:
        self.box.backup("--pg-only", FAKE_RESTIC_TIME="2026-01-01T00:00:00Z")
        res = self.check(container_age=48 * self.HOUR)
        assert "hours ago" in res.stdout, res.stdout + res.stderr


class TestHttpRequestsHaveATimeLimit(SandboxTestCase):
    def test_service_that_never_answers_fails_the_run_instead_of_blocking_it(self) -> None:
        curl = shutil.which("curl")
        if curl is None:
            self.skipTest("curl not installed")
        self.box.tool("curl", f'#!/bin/bash\nexec {curl} "$@"\n')
        with socket.create_server(("127.0.0.1", 0)) as server:
            port = str(server.getsockname()[1])
            for env in (
                {
                    "MEILI_HOST": "127.0.0.1",
                    "MEILI_PORT": port,
                    "MEILI_POLL_TIMEOUT": "1",
                },
                {
                    "CLICKHOUSE_HOST": "127.0.0.1",
                    "CLICKHOUSE_PORT": port,
                    "CLICKHOUSE_BACKUP_TIMEOUT": "1",
                },
            ):
                res = self.box.run("backup-all.sh", **env)
                assert res.returncode != 0, res.stdout


class TestDryRunChangesNothing(SandboxTestCase):
    def test_backup_all(self) -> None:
        old_log = self.box.backups / "logs/old.log"
        old_log.parent.mkdir()
        old_log.touch()
        os.utime(old_log, (0, 0))
        self.box.metrics_file.parent.mkdir()
        self.box.metrics_file.write_text("backup_repository_initialized 1\n")
        res = self.box.run(
            "backup-all.sh",
            *("--dry-run", "--init", "--prune", "--verify"),
            HEALTHCHECK_URL="http://hc/x",
        )
        assert res.returncode == 0, res.stdout + res.stderr
        assert "DRY-RUN" in res.stdout, res.stdout
        assert self.box.commands() == "", self.box.commands()
        assert self.box.metrics_file.read_text() == "backup_repository_initialized 1\n"
        assert old_log.exists()

    def test_sync_offsite_does_not_report_success(self) -> None:
        self.box.backup("--pg-only")
        res = self.box.run(
            "sync-offsite.sh",
            *("--dry-run", "--prune-remote"),
            REMOTE_REPO=self.box.remote_repo,
            HEALTHCHECK_OFFSITE_URL="http://hc/x",
        )
        assert res.returncode == 0, res.stdout + res.stderr
        assert "http://hc/x" not in self.box.commands(), self.box.commands()
        assert self.box.snapshots(self.box.remote_repo, "pg-dump") == []

    def test_restore_verify_does_not_record_a_verification(self) -> None:
        script = REPO_ROOT / "scripts/backup/restore-verify.sh"
        with tempfile.TemporaryDirectory() as tmpdir:
            res, _log = run_restore_verify(script, tmpdir, ["--dry-run"])
            assert res.returncode == 0, res.stdout + res.stderr
            assert not (Path(tmpdir) / "backups/metrics").exists()


class TestHealthcheckPings(SandboxTestCase):
    URLS: ClassVar[dict[str, str]] = {
        "HEALTHCHECK_HOURLY_URL": "http://hc/hourly",
        "HEALTHCHECK_DAILY_URL": "http://hc/daily",
        "HEALTHCHECK_URL": "http://hc/shared",
    }

    def test_hourly_success_does_not_answer_for_the_daily_run(self) -> None:
        self.box.backup("--pg-only", **self.URLS)
        assert "http://hc/hourly" in self.box.commands(), self.box.commands()
        assert "http://hc/daily" not in self.box.commands(), self.box.commands()
        self.box.run("backup-all.sh", FAKE_PG_DUMP_RC="1", **self.URLS)
        assert "http://hc/daily/fail" in self.box.commands(), self.box.commands()

    def test_shared_url_still_works_alone(self) -> None:
        self.box.backup("--pg-only", HEALTHCHECK_URL="http://hc/shared")
        assert "http://hc/shared" in self.box.commands(), self.box.commands()


class TestOffsiteCopyHoldsTheDumps(SandboxTestCase):
    def test_every_good_dump_reaches_the_remote_repository(self) -> None:
        self.box.backup()
        self.box.add_snapshot("manual-test")
        res = self.box.run("sync-offsite.sh", REMOTE_REPO=self.box.remote_repo)
        assert res.returncode == 0, res.stdout + res.stderr
        for tag in ("scheduled", *(f"pg-{db}" for db in REQUIRED_DATABASES)):
            assert len(self.box.snapshots(self.box.remote_repo, tag)) == 1, tag
        assert self.box.snapshots(self.box.remote_repo, "manual-test") == []

    def test_image_has_the_ssh_client_that_the_copy_needs(self) -> None:
        dockerfile = (REPO_ROOT / "docker/backup/Dockerfile").read_text()
        packages = re.search(r"apk add --no-cache ([\w -]+)", dockerfile)
        assert packages is not None, dockerfile
        assert "openssh-client" in packages.group(1).split(), packages.group(1)


class TestBackupMetricsShowTheRealState(SandboxTestCase):
    def test_last_success_is_the_time_of_the_snapshot(self) -> None:
        self.box.backup("--pg-only")
        metrics = self.box.metrics()
        assert metrics['backup_last_success_timestamp{type="restic"}'] == SNAPSHOT_EPOCH
        for db in REQUIRED_DATABASES:
            key = f'backup_postgres_last_success_timestamp{{database="{db}"}}'
            assert metrics[key] == SNAPSHOT_EPOCH, db
        assert metrics['backup_postgres_last_success_timestamp{database="recap-db"}'] == 0

    def test_latest_snapshot_is_chosen_by_time_not_by_text(self) -> None:
        self.box.backup("--pg-only")
        self.box.backup("--pg-only", FAKE_RESTIC_TIME="2026-12-26T01:00:00.5Z")
        two_hours = 7200
        assert (
            self.box.metrics()['backup_last_success_timestamp{type="restic"}']
            == SNAPSHOT_EPOCH + two_hours
        )

    def test_only_a_run_with_volumes_counts_as_a_full_backup(self) -> None:
        full = 'backup_last_success_timestamp{type="full"}'
        self.box.backup("--pg-only")
        assert self.box.metrics()[full] == 0
        self.box.backup()
        assert self.box.metrics()[full] == SNAPSHOT_EPOCH

    def test_backup_run_leaves_the_complete_file(self) -> None:
        self.box.backup("--pg-only")
        metrics = self.box.read_metrics()
        assert metrics["backup_repository_initialized"] == 1
        assert metrics['backup_postgres_last_success_timestamp{database="alt-db"}'] > 0
        assert metrics["backup_metrics_generated_timestamp"] > 0

    def test_file_is_readable_for_a_collector_that_is_not_root(self) -> None:
        self.box.backup("--pg-only")
        others_read, others_enter = 0o004, 0o005
        assert self.box.metrics_file.stat().st_mode & others_read
        assert self.box.metrics_file.parent.stat().st_mode & others_enter == others_enter

    def test_each_metric_is_declared_once(self) -> None:
        self.box.backup("--pg-only")
        self.box.metrics()
        for kind in ("HELP", "TYPE"):
            declared = [
                line.split()[2]
                for line in self.box.metrics_file.read_text().splitlines()
                if line.startswith(f"# {kind} ")
            ]
            assert declared, kind
            assert len(declared) == len(set(declared)), sorted(declared)

    def test_repository_that_cannot_be_opened_is_not_an_empty_one(self) -> None:
        (self.box.state / "broken").touch()
        metrics = self.box.metrics()
        assert metrics["backup_repository_initialized"] == 0
        assert "backup_restic_snapshot_count" not in metrics, metrics

    def test_metrics_do_not_need_the_lock_that_prune_holds(self) -> None:
        self.box.backup("--pg-only")
        (self.box.state / "stale-lock").touch()
        assert self.box.metrics()["backup_restic_snapshot_count"] == len(REQUIRED_DATABASES)

    def test_offsite_state(self) -> None:
        self.box.backup("--pg-only")
        res = self.box.run("sync-offsite.sh", REMOTE_REPO=self.box.remote_repo)
        assert res.returncode == 0, res.stdout + res.stderr
        metrics = self.box.metrics(REMOTE_REPO=self.box.remote_repo)
        assert metrics["backup_offsite_reachable"] == 1
        assert metrics["backup_offsite_last_success_timestamp"] == SNAPSHOT_EPOCH

    def test_offsite_host_that_never_answers_does_not_block_the_exporter(self) -> None:
        self.box.backup("--pg-only")
        (self.box.state / "remote-hangs").touch()
        metrics = self.box.metrics(REMOTE_REPO=self.box.remote_repo, REMOTE_TIMEOUT="1")
        assert metrics["backup_offsite_reachable"] == 0

    def test_failed_export_leaves_no_partial_file(self) -> None:
        self.box.backup("--pg-only")
        self.box.tool("df", "#!/bin/bash\nexit 1\n")
        assert self.box.run("backup-metrics.sh").returncode != 0
        assert [p.name for p in self.box.metrics_file.parent.iterdir()] == [
            self.box.metrics_file.name
        ]

    def test_restore_verification_that_never_ran_is_visible(self) -> None:
        self.box.backup("--pg-only")
        key = "backup_restore_verify_last_timestamp"
        assert self.box.metrics()[key] == 0
        recorded = self.box.metrics_file.parent / RESTORE_VERIFY_RESULT
        recorded.write_text(f"{key} {SNAPSHOT_EPOCH}\nbackup_restore_verify_success 1\n")
        assert self.box.metrics()[key] == SNAPSHOT_EPOCH


class TestRestoreVerifyOnTheHost(unittest.TestCase):
    SCRIPT = REPO_ROOT / "scripts/backup/restore-verify.sh"

    def test_waits_for_the_final_server_not_the_init_server(self) -> None:
        with tempfile.TemporaryDirectory() as tmpdir:
            res, _log = run_restore_verify(
                self.SCRIPT, tmpdir, [], MockDockerConfig(dump_dbs="alt-db", tcp_ready_after=1)
            )
            assert "verification passed for alt-db" in res.stdout, res.stdout

    def test_result_reaches_the_collector_only_through_the_exporter(self) -> None:
        """The collector rejects a metric that two *.prom files declare."""
        with tempfile.TemporaryDirectory() as tmpdir:
            run_restore_verify(self.SCRIPT, tmpdir, [])
            written = list((Path(tmpdir) / "backups/metrics").iterdir())
            assert [p.name for p in written] == [RESTORE_VERIFY_RESULT], written

    def test_restored_data_goes_to_tmpdir(self) -> None:
        with tempfile.TemporaryDirectory() as tmpdir:
            run_restore_verify(self.SCRIPT, tmpdir, ["--skip-cleanup"])
            kept = [p.name for p in (Path(tmpdir) / "tmp").glob("alt-restore-verify-*")]
            assert any("-host-" in name for name in kept), kept
            assert any("-dumps-" in name for name in kept), kept


if __name__ == "__main__":
    unittest.main(verbosity=2)
