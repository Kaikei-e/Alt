#!/usr/bin/env python3
"""Security hygiene regression tests for operational scripts and env templates.

Pins:
- scripts/pact-check.sh passes PACT_BROKER_PASSWORD via environment only (not argv).
- migrations-atlas/docker/scripts/migrate.sh masks URL credentials in migration_status().
- .env.template keeps DB_USER == POSTGRES_USER consistent with ADR-000371 and .env.example.
"""

from __future__ import annotations

import importlib.util
import os
import pathlib
import re
import shutil
import subprocess
import tempfile
import textwrap
import unittest
from typing import TYPE_CHECKING

if TYPE_CHECKING:
    from collections.abc import Callable

REPO_ROOT = pathlib.Path(__file__).resolve().parents[2]
PACT_CHECK_SH = REPO_ROOT / "scripts" / "pact-check.sh"
MIGRATE_SH = REPO_ROOT / "migrations-atlas" / "docker" / "scripts" / "migrate.sh"
ENV_TEMPLATE = REPO_ROOT / ".env.template"
ENV_EXAMPLE = REPO_ROOT / ".env.example"
CHECK_OVERRIDES = REPO_ROOT / "scripts" / "check-env-overrides.py"


def _load_env_parser() -> Callable[[str], dict[str, str]]:
    spec = importlib.util.spec_from_file_location("check_env_overrides", CHECK_OVERRIDES)
    if spec is None or spec.loader is None:
        msg = f"cannot load {CHECK_OVERRIDES}"
        raise RuntimeError(msg)
    mod = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(mod)
    return mod.parse_env_file


def _extract_sh_function(text: str, name: str) -> str:
    match = re.search(rf"^{re.escape(name)}\(\)\s*\{{.*?^\}}", text, re.MULTILINE | re.DOTALL)
    if match is None:
        msg = f"function {name}() not found"
        raise AssertionError(msg)
    return match.group(0)


def _require_executable(name: str) -> str:
    path = shutil.which(name)
    assert path is not None, f"{name} executable not found on PATH"
    return path


class TestPactCheckPasswordEnv(unittest.TestCase):
    def test_pact_check_does_not_pass_broker_password_on_argv(self) -> None:
        text = PACT_CHECK_SH.read_text(encoding="utf-8")
        publish_match = re.search(
            r'publish_args=\((.*?)\)\n.*?"\$PACT_BROKER_BIN" "\$\{publish_args\[@\]\}"',
            text,
            re.DOTALL,
        )
        assert publish_match is not None, "publish_args block not found in scripts/pact-check.sh"
        publish_block = publish_match.group(0)

        assert "--broker-password" not in publish_block, (
            "scripts/pact-check.sh must not pass --broker-password on argv; rely on PACT_BROKER_PASSWORD env var"
        )
        assert "export PACT_BROKER_BASE_URL PACT_BROKER_USERNAME PACT_BROKER_PASSWORD" in text, (
            "scripts/pact-check.sh must export PACT_BROKER_PASSWORD for pact-broker-cli"
        )

    def test_pact_check_publish_block_sends_password_via_env_only(self) -> None:
        text = PACT_CHECK_SH.read_text(encoding="utf-8")
        publish_match = re.search(
            r'(publish_args=\(.*?\n\s*"\$PACT_BROKER_BIN" "\$\{publish_args\[@\]\}")',
            text,
            re.DOTALL,
        )
        assert publish_match is not None, "publish_args block not found in scripts/pact-check.sh"
        publish_block = publish_match.group(1)

        sentinel = "sentinel-broker-pw-98765"
        with tempfile.TemporaryDirectory() as tmp:
            stub = pathlib.Path(tmp) / "pact-broker-cli"
            stub.write_text(
                textwrap.dedent(
                    """\
                    #!/usr/bin/env bash
                    printf 'ARGV=%s\\n' "$*"
                    printf 'ENV_PW_SET=%s\\n' "${PACT_BROKER_PASSWORD:+yes}"
                    """
                ),
                encoding="utf-8",
            )
            stub.chmod(0o700)
            env = {
                "PATH": os.environ.get("PATH", ""),
                "PACT_BROKER_BIN": str(stub),
                "PACT_BROKER_BASE_URL": "http://stub.invalid",
                "PACT_BROKER_USERNAME": "pact",
                "PACT_BROKER_PASSWORD": sentinel,
            }
            driver = textwrap.dedent(
                f"""\
                set -euo pipefail
                FILES_TO_PUBLISH=("pacts/example.json")
                VERSION="0123456789abcdef0123456789abcdef01234567"
                BRANCH="main"
                {publish_block}
                """
            )
            bash_bin = _require_executable("bash")
            proc = subprocess.run(  # noqa: S603 - fixed argv built in this test
                [bash_bin, "-c", driver],
                env=env,
                capture_output=True,
                text=True,
                check=True,
            )
        assert sentinel not in proc.stdout, (
            f"pact-broker-cli received broker password on argv: {proc.stdout!r}"
        )
        assert "--broker-password" not in proc.stdout
        assert "ENV_PW_SET=yes" in proc.stdout


class TestMigrateStatusMasking(unittest.TestCase):
    def _run_migration_status(
        self, *, exit_code: int, sentinel: str
    ) -> subprocess.CompletedProcess[str]:
        script_text = MIGRATE_SH.read_text(encoding="utf-8")
        mask_fn = _extract_sh_function(script_text, "mask_secrets")
        status_fn = _extract_sh_function(script_text, "migration_status")

        with tempfile.TemporaryDirectory() as tmp:
            bin_dir = pathlib.Path(tmp) / "bin"
            bin_dir.mkdir()
            stub_atlas = bin_dir / "atlas"
            stub_atlas.write_text(
                textwrap.dedent(
                    f"""\
                    #!/bin/sh
                    printf 'status for postgres://alt:{sentinel}@db.example:5432/alt?sslmode=disable\\n'
                    exit {exit_code}
                    """
                ),
                encoding="utf-8",
            )
            stub_atlas.chmod(0o700)
            harness = textwrap.dedent(
                f"""\
                set -eu
                DATABASE_URL="postgres://alt:{sentinel}@db.example:5432/alt?sslmode=disable"
                MIGRATION_DIR="{tmp}"
                ATLAS_REVISIONS_SCHEMA="public"
                log_info() {{ :; }}
                log_warn() {{ :; }}
                log_error() {{ :; }}
                ensure_hash_file() {{ :; }}
                baseline_existing_schema() {{ :; }}
                run_atlas() {{ :; }}
                {mask_fn}
                {status_fn}
                migration_status
                """
            )
            sh_bin = _require_executable("sh")
            env = {"PATH": f"{bin_dir}:{os.environ.get('PATH', '')}"}
            return subprocess.run(  # noqa: S603 - fixed argv built in this test
                [sh_bin, "-c", harness],
                env=env,
                capture_output=True,
                text=True,
                check=False,
            )

    def test_migration_status_masks_url_password_on_error(self) -> None:
        sentinel = "s3cr3t-err-pw-42"
        proc = self._run_migration_status(exit_code=1, sentinel=sentinel)
        combined = proc.stdout + proc.stderr
        assert proc.returncode == 1
        assert sentinel not in combined, (
            f"migration_status leaked password on failure: {combined!r}"
        )
        assert "****@" in combined

    def test_migration_status_masks_url_password_on_success(self) -> None:
        sentinel = "s3cr3t-ok-pw-42"
        proc = self._run_migration_status(exit_code=0, sentinel=sentinel)
        combined = proc.stdout + proc.stderr
        assert proc.returncode == 0
        assert sentinel not in combined, (
            f"migration_status leaked password on success: {combined!r}"
        )
        assert "****@" in combined


class TestEnvTemplateDbUserParity(unittest.TestCase):
    def test_env_template_db_user_matches_postgres_user_per_adr_000371(self) -> None:
        parse_env_file = _load_env_parser()
        tpl = parse_env_file(ENV_TEMPLATE.read_text(encoding="utf-8"))
        example = parse_env_file(ENV_EXAMPLE.read_text(encoding="utf-8"))

        assert tpl.get("DB_USER") == tpl.get("POSTGRES_USER"), (
            f".env.template violates ADR-000371: DB_USER={tpl.get('DB_USER')!r} != POSTGRES_USER={tpl.get('POSTGRES_USER')!r}"
        )
        assert tpl.get("POSTGRES_USER") == example.get("POSTGRES_USER"), (
            f".env.template POSTGRES_USER={tpl.get('POSTGRES_USER')!r} differs from .env.example={example.get('POSTGRES_USER')!r}"
        )
        assert tpl.get("DB_USER") == example.get("DB_USER"), (
            f".env.template DB_USER={tpl.get('DB_USER')!r} differs from .env.example={example.get('DB_USER')!r}"
        )


if __name__ == "__main__":
    unittest.main()
