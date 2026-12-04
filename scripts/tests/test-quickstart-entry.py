#!/usr/bin/env python3
"""Contract tests for the ADR-001070 §1 quickstart entry point.

Tests CLI parsing, dry-run step order and side-effect isolation, golang image
digest pinning against repo Dockerfiles, Compose >= 5.4.0 semver checks,
.gitignore entries, and README Quick start content without calling Docker.

Run:
    python3 scripts/tests/test-quickstart-entry.py
"""

from __future__ import annotations

import os
import pathlib
import re
import stat
import subprocess
import sys
import tempfile

import safe_log
from safe_log import check

safe_log.reset()

ROOT = pathlib.Path(__file__).resolve().parents[2]
EXIT_USAGE = 2
MIN_STEP_COUNT = 7

QUICKSTART = ROOT / "quickstart.sh"
README = ROOT / "README.md"
GITIGNORE = ROOT / ".gitignore"
REF_DOCKERFILE = ROOT / "alt-backend" / "Dockerfile.backend"
APPARMOR_SCRIPT = ROOT / "scripts" / "install-apparmor-profile.sh"


def extract_readme_quickstart(text: str) -> str:
    match = re.search(
        r"^## Quick start\s*\n(.*?)(?=^## |\Z)",
        text,
        flags=re.MULTILINE | re.DOTALL,
    )
    return match.group(1) if match else ""


def extract_shell_function(script_text: str, name: str) -> str:
    pattern = rf"^{re.escape(name)}\(\)\s*\{{.*?^\}}"
    match = re.search(pattern, script_text, flags=re.MULTILINE | re.DOTALL)
    return match.group(0) if match else ""


sys.stdout.write("quickstart.sh presence and CLI contract\n")

qs_exists = QUICKSTART.is_file()
check("quickstart.sh exists at repo root", qs_exists)

if qs_exists:
    mode = QUICKSTART.stat().st_mode
    check("quickstart.sh is executable", bool(mode & stat.S_IXUSR))
    qs_text = QUICKSTART.read_text(encoding="utf-8")
else:
    check("quickstart.sh is executable", False)
    qs_text = ""

check("quickstart.sh uses set -euo pipefail", "set -euo pipefail" in qs_text)

# CLI argument validation
if qs_exists:
    no_gpu = subprocess.run(
        ["/bin/bash", "quickstart.sh"],
        cwd=str(ROOT),
        capture_output=True,
        text=True,
        check=False,
    )
    no_gpu_out = no_gpu.stdout + no_gpu.stderr
    check(
        "missing --gpu exits 2",
        no_gpu.returncode == EXIT_USAGE,
    )
    check(
        "missing --gpu explains how to choose cuda or vulkan",
        "cuda" in no_gpu_out and "vulkan" in no_gpu_out,
    )

    bad_gpu = subprocess.run(
        ["/bin/bash", "quickstart.sh", "--gpu", "metal"],
        cwd=str(ROOT),
        capture_output=True,
        text=True,
        check=False,
    )
    check(
        "invalid --gpu value exits 2",
        bad_gpu.returncode == EXIT_USAGE,
    )

    missing_gpu_val = subprocess.run(
        ["/bin/bash", "quickstart.sh", "--gpu"],
        cwd=str(ROOT),
        capture_output=True,
        text=True,
        check=False,
    )
    check(
        "dangling --gpu flag without value exits 2",
        missing_gpu_val.returncode == EXIT_USAGE,
    )

    help_res = subprocess.run(
        ["/bin/bash", "quickstart.sh", "-h"],
        cwd=str(ROOT),
        capture_output=True,
        text=True,
        check=False,
    )
    help_out = help_res.stdout + help_res.stderr
    check(
        "-h exits 0 and documents --gpu and --dry-run",
        help_res.returncode == 0 and "--gpu" in help_out and "--dry-run" in help_out,
    )
else:
    for _ in range(5):
        check("cli check skipped (quickstart.sh missing)", False)

sys.stdout.write("dry-run execution, side-effect isolation, and step order\n")

dry_vulkan_out = ""
dry_cuda_out = ""

if qs_exists:
    with tempfile.TemporaryDirectory() as tmpdir:
        tmp = pathlib.Path(tmpdir)
        sentinel = tmp / "docker-was-called"
        fake_docker = tmp / "docker"
        fake_docker.write_text(
            f"#!/bin/sh\ntouch {sentinel}\nexit 99\n",
            encoding="utf-8",
        )
        fake_docker.chmod(0o755)
        isolated_env = os.environ.copy()
        isolated_env["PATH"] = f"{tmp}:{os.environ.get('PATH', '')}"

        res_vulkan = subprocess.run(
            ["/bin/bash", "quickstart.sh", "--dry-run", "--gpu", "vulkan"],
            cwd=str(ROOT),
            env=isolated_env,
            capture_output=True,
            text=True,
            check=False,
        )
        dry_vulkan_out = res_vulkan.stdout
        check(
            "--dry-run --gpu vulkan exits 0",
            res_vulkan.returncode == 0,
        )
        check(
            "--dry-run --gpu vulkan makes zero docker calls",
            not sentinel.exists(),
        )

        res_cuda = subprocess.run(
            ["/bin/bash", "quickstart.sh", "--dry-run", "--gpu", "cuda"],
            cwd=str(ROOT),
            env=isolated_env,
            capture_output=True,
            text=True,
            check=False,
        )
        dry_cuda_out = res_cuda.stdout
        check(
            "--dry-run --gpu cuda exits 0",
            res_cuda.returncode == 0,
        )
        check(
            "--dry-run --gpu cuda makes zero docker calls",
            not sentinel.exists(),
        )
        check(
            "--dry-run --gpu cuda passes --gpu cuda --open-registration to altctl init",
            "altctl init --gpu cuda --open-registration" in dry_cuda_out,
        )
else:
    for _ in range(5):
        check("dry-run check skipped (quickstart.sh missing)", False)

step_headers = re.findall(r"^==> step (\d+)/(\d+):", dry_vulkan_out, flags=re.MULTILINE)
check(
    "dry-run prints numbered ==> step N/M: headers",
    len(step_headers) >= MIN_STEP_COUNT
    and all(int(n) == idx + 1 for idx, (n, _) in enumerate(step_headers))
    and len({m for _, m in step_headers}) == 1
    and int(step_headers[0][1]) == len(step_headers),
)

ordered_markers = [
    ("init", "./bin/altctl init --gpu vulkan --open-registration"),
    ("pki", "./bin/altctl up pki"),
    ("bootstrap", "pki-agent/scripts/bootstrap-pki-provisioner.sh"),
    ("mq", "./bin/altctl up mq"),
    ("group", "XGROUP CREATE alt:events:articles search-indexer-group 0 MKSTREAM"),
    ("seed-llamacpp", "scripts/seed-llamacpp-models.sh --project alt"),
    ("pull-news-creator", "pull news-creator"),
    ("seed-reranker", "scripts/seed-reranker-model.sh --project alt --image"),
    ("up", "./bin/altctl up core workers bff ai"),
]
positions = [dry_vulkan_out.find(marker) for _, marker in ordered_markers]
check(
    "all expected pipeline commands appear in dry-run output",
    all(pos >= 0 for pos in positions),
)
check(
    "step order is init -> pki -> bootstrap -> mq -> group -> seeds -> up",
    all(positions[i] < positions[i + 1] for i in range(len(positions) - 1)),
)

check(
    "consumer group creation uses streams_consumer ACL user and secret file via REDISCLI_AUTH",
    all(
        token in dry_vulkan_out
        for token in (
            "streams_consumer",
            "/run/secrets/redis_streams_consumer_password",
            "REDISCLI_AUTH",
            "BUSYGROUP",
        )
    ),
)

check(
    "output prints http://localhost/ and verify commands with PLECTO_ADMIN_HOST_PORT",
    "http://localhost/" in dry_vulkan_out
    and "PLECTO_ADMIN_HOST_PORT" in dry_vulkan_out
    and "/readyz" in dry_vulkan_out,
)

sys.stdout.write("image digest pinning, AppArmor, and Compose semver floor\n")

ref_df = REF_DOCKERFILE.read_text(encoding="utf-8")
digest_match = re.search(r"golang:1\.27\.4-alpine@sha256:[0-9a-f]{64}", ref_df)
check("reference Dockerfile has digest-pinned golang:1.27.4-alpine", digest_match is not None)
expected_golang_image = digest_match.group(0) if digest_match else ""

check(
    "quickstart.sh pins golang:1.27.4-alpine to repo Dockerfile digest",
    bool(expected_golang_image) and expected_golang_image in qs_text,
)
check(
    "dry-run prints digest-pinned golang image for altctl build",
    bool(expected_golang_image) and expected_golang_image in dry_vulkan_out,
)
check(
    "altctl build sets invoking user and writable /tmp Go caches",
    "--user" in qs_text and "GOCACHE=/tmp" in qs_text and "GOPATH=/tmp" in qs_text,
)
check(
    "AppArmor probe uses alt-docker-postgres on alpine:3.21 and points to real installer",
    APPARMOR_SCRIPT.is_file()
    and "alt-docker-postgres" in qs_text
    and "alpine:3.21" in qs_text
    and "sudo ./scripts/install-apparmor-profile.sh" in qs_text,
)

semver_fn = extract_shell_function(qs_text, "compose_version_ok")
check("compose_version_ok helper is defined in quickstart.sh", bool(semver_fn))
if semver_fn:
    for version, expected_ok in (
        ("5.4.0", True),
        ("v5.4.0", True),
        ("v5.6.1", True),
        ("6.0.0", True),
        ("5.4.0-desktop.1", True),
        ("5.3.9", False),
        ("v2.29.2", False),
        ("4.99.0", False),
        ("", False),
    ):
        probe = subprocess.run(
            ["/bin/bash"],
            input=f"{semver_fn}\ncompose_version_ok '{version}'\n",
            capture_output=True,
            text=True,
            check=False,
        )
        check(
            f"compose_version_ok({version!r}) == {expected_ok}",
            (probe.returncode == 0) == expected_ok,
        )
else:
    for _ in range(9):
        check("compose_version_ok check skipped", False)

sys.stdout.write("gitignore and README Quick start contract\n")

gitignore_lines = [line.strip() for line in GITIGNORE.read_text(encoding="utf-8").splitlines()]
check(".gitignore ignores /bin/", "/bin/" in gitignore_lines)
check(".gitignore ignores /.alt-data/", "/.alt-data/" in gitignore_lines)

readme_qs = extract_readme_quickstart(README.read_text(encoding="utf-8"))
check("README has Quick start section", bool(readme_qs))
check(
    "README Quick start invokes ./quickstart.sh --gpu vulkan and mentions --gpu cuda",
    "./quickstart.sh --gpu vulkan" in readme_qs and "--gpu cuda" in readme_qs,
)
check(
    "README Quick start no longer requires Go 1.27",
    "Go 1.27" not in readme_qs,
)
check(
    "README Quick start lists Compose >= 5.4 and AppArmor installer",
    "5.4" in readme_qs and "sudo ./scripts/install-apparmor-profile.sh" in readme_qs,
)
check(
    "README verify commands use ${PLECTO_ADMIN_HOST_PORT:-8080}",
    "${PLECTO_ADMIN_HOST_PORT:-8080}" in readme_qs
    and "http://localhost:8080/readyz" not in readme_qs,
)

sys.stdout.write(f"\n{safe_log.PASS} passed, {safe_log.FAIL} failed\n")
sys.exit(1 if safe_log.FAIL else 0)
