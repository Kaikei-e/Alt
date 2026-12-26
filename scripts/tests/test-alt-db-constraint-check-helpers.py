#!/usr/bin/env python3
"""Tests for scripts/alt-db-constraint-check.sh with a stand-in for docker.

Run:
    python3 scripts/tests/test-alt-db-constraint-check-helpers.py
"""

from __future__ import annotations

import os
import pathlib
import subprocess
import sys
import tempfile
import unittest

ROOT = pathlib.Path(__file__).resolve().parents[2]
COULD_NOT_COMPARE = 2
PRIMARY_KEY = "feed_links feed_links_pkey PRIMARY KEY (id)\n"
UNIQUE_URL = "feed_links feed_links_url_key UNIQUE (url)\n"
CREATED = PRIMARY_KEY + UNIQUE_URL

# One running alt-db and one new database, told apart by the container name.
FAKE_DOCKER = r"""#!/bin/sh
echo "$*" >>"$FAKE/calls"
case "$*" in
  inspect*Image*) echo postgres:test ;;
  inspect*) echo "--security-opt=apparmor:profile " ;;
  *pg_isready*) ;;
  exec*)
    case "$(cat)" in
      *atlas_schema_revisions*) [ -e "$FAKE/no_history" ] || echo 20260101000000 ;;
      *) case "$*" in *" alt-db "*) cat "$FAKE/running" ;; *) cat "$FAKE/created" ;; esac ;;
    esac ;;
  *"migrate apply"*) if [ -e "$FAKE/migrator_fails" ]; then echo "Error: checksum mismatch"; exit 1; fi ;;
esac
"""


class ConstraintCheckTest(unittest.TestCase):
    def setUp(self) -> None:
        folder = tempfile.TemporaryDirectory()
        self.addCleanup(folder.cleanup)
        self.fake = pathlib.Path(folder.name)
        (self.fake / "docker").write_text(FAKE_DOCKER)
        (self.fake / "docker").chmod(0o755)
        (self.fake / "created").write_text(CREATED)

    def check(self, running: str) -> tuple[int, str]:
        (self.fake / "running").write_text(running)
        env = {**os.environ, "PATH": f"{self.fake}:{os.environ['PATH']}", "FAKE": str(self.fake)}
        done = subprocess.run(
            ["/bin/bash", "scripts/alt-db-constraint-check.sh"],
            cwd=ROOT,
            env=env,
            stdout=subprocess.PIPE,
            stderr=subprocess.STDOUT,
            text=True,
            check=False,
        )
        return done.returncode, done.stdout

    def docker_calls(self) -> list[str]:
        return (self.fake / "calls").read_text().splitlines()

    def test_same_constraints_exit_zero(self) -> None:
        code, out = self.check(UNIQUE_URL + PRIMARY_KEY)
        assert code == 0, out
        assert "2 constraints" in out

    def test_a_lost_constraint_is_named(self) -> None:
        code, out = self.check(PRIMARY_KEY)
        assert (code, out) == (1, f"missing: {UNIQUE_URL}")

    def test_a_constraint_no_migration_creates_is_named(self) -> None:
        code, out = self.check(CREATED + "feeds by_hand CHECK (true)\n")
        assert (code, out) == (1, "unexpected: feeds by_hand CHECK (true)\n")

    def test_a_failed_migration_is_not_reported_as_a_difference(self) -> None:
        (self.fake / "migrator_fails").touch()
        code, out = self.check(PRIMARY_KEY)
        assert code == COULD_NOT_COMPARE, out
        assert "checksum mismatch" in out
        assert "missing" not in out
        removed = [" ".join(c.split()[:2]) for c in self.docker_calls()[-2:]]
        assert removed == ["rm -f", "network rm"]

    def test_a_database_without_a_migration_history_cannot_be_compared(self) -> None:
        (self.fake / "no_history").touch()
        code, out = self.check(CREATED)
        assert code == COULD_NOT_COMPARE, out
        assert "no applied migration" in out

    def test_the_running_database_is_only_read_as_far_as_it_is_migrated(self) -> None:
        self.check(CREATED)
        on_running = [c for c in self.docker_calls() if " alt-db" in c.replace("alt-db-", "")]
        assert {c.split()[0] for c in on_running} == {"inspect", "exec"}
        assert all(
            "default_transaction_read_only=on" in c for c in on_running if c.startswith("exec")
        )
        assert any(c.endswith("--to-version 20260101000000") for c in self.docker_calls())


if __name__ == "__main__":
    sys.exit(not unittest.main(exit=False).result.wasSuccessful())
