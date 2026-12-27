#!/usr/bin/env python3
"""Contract tests for the ADR-001070 §1 quickstart entry point.

Tests CLI parsing, dry-run step order and side-effect isolation, golang image
digest pinning against repo Dockerfiles, Compose version checks,
.gitignore entries, and README Quick start content without calling Docker.

Run:
    python3 scripts/tests/test-quickstart-entry.py
"""

from __future__ import annotations

import asyncio
import http.server
import json
import os
import pathlib
import re
import shlex
import stat
import subprocess
import sys
import tempfile
import threading

import safe_log
from safe_log import check

safe_log.reset()

ROOT = pathlib.Path(__file__).resolve().parents[2]
EXIT_USAGE = 2
MIN_STEP_COUNT = 7
PULL_MAX_ATTEMPTS = 3
PULL_EXPECTED_WAITS = ["10", "30"]
BASH_BIN = "/bin/bash"

QUICKSTART = ROOT / "quickstart.sh"
README = ROOT / "README.md"
GITIGNORE = ROOT / ".gitignore"
REF_DOCKERFILE = ROOT / "alt-backend" / "Dockerfile.backend"
APPARMOR_SCRIPT = ROOT / "scripts" / "install-apparmor-profile.sh"
MEILI_SCRIPT = ROOT / "scripts" / "quickstart-meilisearch-inner.sh"
MEILI_MASTER_KEY = "stub-master-key-for-tests"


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
        isolated_env["MEILI_HYBRID_EMBEDDER"] = ""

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
            "--dry-run --gpu cuda passes --gpu cuda --open-registration --sync-env to altctl init",
            "altctl init --gpu cuda --open-registration --sync-env" in dry_cuda_out,
        )

        isolated_env["MEILI_HYBRID_EMBEDDER"] = "bge-m3"
        res_hybrid = subprocess.run(
            ["/bin/bash", "quickstart.sh", "--dry-run", "--gpu", "cuda"],
            cwd=str(ROOT),
            env=isolated_env,
            capture_output=True,
            text=True,
            check=False,
        )
        check(
            "with hybrid search configured, quickstart leaves search-indexer and its embedder alone",
            res_hybrid.returncode == 0
            and "stop search-indexer" not in res_hybrid.stdout
            and re.search(r"' sh bge-m3$", res_hybrid.stdout, flags=re.MULTILINE) is not None,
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
    ("db", "./bin/altctl up db"),
    ("stop-search-indexer", "compose/compose.yaml stop search-indexer"),
    ("search-key", "./bin/altctl exec meilisearch -- sh -c "),
    ("seed-llamacpp", "scripts/seed-llamacpp-models.sh --project alt"),
    ("seed-embedder", "scripts/seed-embedder-model.sh --project alt"),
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
    "step order: init, pki, bootstrap, mq, group, db, search-indexer stop, search key, seeds, up",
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
digest_match = re.search(r"golang:1\.27\.5-alpine@sha256:[0-9a-f]{64}", ref_df)
check("reference Dockerfile has digest-pinned golang:1.27.5-alpine", digest_match is not None)
expected_golang_image = digest_match.group(0) if digest_match else ""

check(
    "quickstart.sh pins golang:1.27.5-alpine to repo Dockerfile digest",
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
        ("5.6.1", True),
        ("v5.6.1", True),
        ("5.6.10", True),
        ("5.7.0", True),
        ("6.0.0", True),
        ("5.6.1-desktop.1", True),
        ("5.6.0", False),
        ("5.6", False),
        ("5.5.0", False),
        ("v5.4.0", False),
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
    for _ in range(13):
        check("compose_version_ok check skipped", False)

sys.stdout.write("gitignore and README Quick start contract\n")

gitignore_lines = [line.strip() for line in GITIGNORE.read_text(encoding="utf-8").splitlines()]
check(".gitignore ignores /bin/", "/bin/" in gitignore_lines)
check(".gitignore ignores /.alt-data/", "/.alt-data/" in gitignore_lines)

readme_qs = extract_readme_quickstart(README.read_text(encoding="utf-8"))
CI_COMPOSE_VERSION = re.search(
    r"COMPOSE_VERSION:-(v[0-9.]+)}",
    (ROOT / "scripts/ci-install-compose.sh").read_text(encoding="utf-8"),
)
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
    "README and quickstart.sh ask for the Compose version CI installs, and README names the AppArmor installer",
    CI_COMPOSE_VERSION is not None
    and f"Compose {CI_COMPOSE_VERSION[1]} or newer" in readme_qs
    and f"readonly MIN_COMPOSE_VERSION={CI_COMPOSE_VERSION[1].removeprefix('v')}\n" in qs_text
    and "5.4" not in readme_qs
    and "sudo ./scripts/install-apparmor-profile.sh" in readme_qs,
)
check(
    "README Quick start says where it works and how to come back from down --volumes",
    all(
        phrase in " ".join(readme_qs.split())
        for phrase in (
            "x86-64 Linux",
            "only works at `http://localhost` on the same machine",
            "run `./quickstart.sh` again",
        )
    ),
)
check(
    "README verify commands use ${PLECTO_ADMIN_HOST_PORT:-8080}",
    "${PLECTO_ADMIN_HOST_PORT:-8080}" in readme_qs
    and "http://localhost:8080/readyz" not in readme_qs,
)

sys.stdout.write("news-creator pull bounded retry and dry-run isolation\n")


async def _exec_bash_script(
    script_body: str, cwd: pathlib.Path, env: dict[str, str]
) -> tuple[int, str, str]:
    proc = await asyncio.create_subprocess_exec(
        BASH_BIN,
        "-euo",
        "pipefail",
        "-c",
        script_body,
        cwd=str(cwd),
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


def _setup_pull_stubs(
    tmp: pathlib.Path, fail_pull_count: int
) -> tuple[pathlib.Path, pathlib.Path, pathlib.Path, pathlib.Path]:
    bin_dir = tmp / "bin"
    bin_dir.mkdir()
    scripts_dir = tmp / "scripts"
    scripts_dir.mkdir()

    docker_log = tmp / "docker.log"
    sleep_log = tmp / "sleep.log"
    pull_counter = tmp / "pull-count"
    reranker_marker = tmp / "reranker-ran"

    stub_docker = bin_dir / "docker"
    stub_docker.write_text(
        "#!/bin/sh\n"
        f'printf "%s\\0" "$@" >> "{docker_log}"\n'
        f'printf "\\n" >> "{docker_log}"\n'
        'case " $* " in\n'
        '  *" pull news-creator "*)\n'
        f'    count=0; [ -f "{pull_counter}" ] && count="$(cat "{pull_counter}")"\n'
        "    count=$((count + 1))\n"
        f'    printf "%s" "$count" > "{pull_counter}"\n'
        f'    if [ "$count" -le {fail_pull_count} ]; then\n'
        '      echo "failed to copy: read: network is unreachable" >&2\n'
        "      exit 1\n"
        "    fi\n"
        "    exit 0\n"
        "    ;;\n"
        '  *" --images news-creator "*)\n'
        '    echo "ghcr.io/kaikei-e/alt-news-creator:main"\n'
        "    exit 0\n"
        "    ;;\n"
        "esac\n"
        "exit 0\n",
        encoding="utf-8",
    )
    stub_docker.chmod(0o755)

    stub_sleep = bin_dir / "sleep"
    stub_sleep.write_text(
        f'#!/bin/sh\nprintf "%s\\n" "$1" >> "{sleep_log}"\nexit 0\n',
        encoding="utf-8",
    )
    stub_sleep.chmod(0o755)

    stub_llama = scripts_dir / "seed-llamacpp-models.sh"
    stub_llama.write_text("#!/bin/sh\nexit 0\n", encoding="utf-8")
    stub_llama.chmod(0o755)
    stub_embedder = scripts_dir / "seed-embedder-model.sh"
    stub_embedder.write_text("#!/bin/sh\nexit 0\n", encoding="utf-8")
    stub_embedder.chmod(0o755)

    stub_reranker = scripts_dir / "seed-reranker-model.sh"
    stub_reranker.write_text(
        f'#!/bin/sh\ntouch "{reranker_marker}"\nexit 0\n',
        encoding="utf-8",
    )
    stub_reranker.chmod(0o755)

    return bin_dir, docker_log, sleep_log, reranker_marker


def _run_seed_models_with_stubs(
    *, fail_pull_count: int, dry_run: bool = False
) -> tuple[int, str, str, list[list[str]], list[str], bool]:
    fn_names = (
        "print_cmd",
        "run_cmd",
        "run_cmd_with_retry",
        "resolve_news_creator_image",
        "seed_models",
    )
    extracted = "\n".join(
        body for name in fn_names if (body := extract_shell_function(qs_text, name))
    )
    with tempfile.TemporaryDirectory() as tmpdir:
        tmp = pathlib.Path(tmpdir)
        bin_dir, docker_log, sleep_log, reranker_marker = _setup_pull_stubs(tmp, fail_pull_count)

        env = dict(os.environ)
        env["PATH"] = f"{bin_dir}:{env.get('PATH', '')}"
        dry_val = "1" if dry_run else "0"
        harness = f'PROJECT="alt"\nDRY_RUN={dry_val}\n{extracted}\nseed_models\n'
        rc, stdout, stderr = asyncio.run(_exec_bash_script(harness, tmp, env))

        docker_calls: list[list[str]] = []
        if docker_log.is_file():
            for raw_line in docker_log.read_bytes().splitlines():
                parts = [p.decode("utf-8") for p in raw_line.split(b"\x00") if p]
                if parts:
                    docker_calls.append(parts)
        sleep_calls = (
            [line for line in sleep_log.read_text(encoding="utf-8").splitlines() if line]
            if sleep_log.is_file()
            else []
        )
        return rc, stdout, stderr, docker_calls, sleep_calls, reranker_marker.exists()


if qs_exists:
    rc_ok, _out_ok, err_ok, calls_ok, sleeps_ok, reranker_ok = _run_seed_models_with_stubs(
        fail_pull_count=2
    )
    pull_calls_ok = [c for c in calls_ok if c[-2:] == ["pull", "news-creator"]]
    check(
        "news-creator pull recovers after 2 transient failures (3rd attempt succeeds)",
        rc_ok == 0 and len(pull_calls_ok) == PULL_MAX_ATTEMPTS and reranker_ok,
    )
    check(
        "news-creator pull waits 10s then 30s between attempts",
        sleeps_ok == PULL_EXPECTED_WAITS,
    )
    check(
        "news-creator pull prints each failed attempt to stderr",
        "1/3" in err_ok and "2/3" in err_ok,
    )

    rc_first, _out_first, _err_first, calls_first, sleeps_first, reranker_first = (
        _run_seed_models_with_stubs(fail_pull_count=0)
    )
    pull_calls_first = [c for c in calls_first if c[-2:] == ["pull", "news-creator"]]
    check(
        "news-creator pull succeeding on attempt 1 makes 1 pull call and 0 sleeps",
        rc_first == 0 and len(pull_calls_first) == 1 and sleeps_first == [] and reranker_first,
    )

    rc_fail, _out_fail, err_fail, calls_fail, sleeps_fail, reranker_fail = (
        _run_seed_models_with_stubs(fail_pull_count=PULL_MAX_ATTEMPTS)
    )
    pull_calls_fail = [c for c in calls_fail if c[-2:] == ["pull", "news-creator"]]
    check(
        "news-creator pull failing all 3 attempts exits non-zero after 10s and 30s waits",
        rc_fail != 0
        and len(pull_calls_fail) == PULL_MAX_ATTEMPTS
        and sleeps_fail == PULL_EXPECTED_WAITS
        and not reranker_fail,
    )
    check(
        "final pull failure reports attempt count on stderr",
        "3" in err_fail and "1/3" in err_fail and "2/3" in err_fail,
    )

    rc_dry, out_dry, _err_dry, calls_dry, sleeps_dry, reranker_dry = _run_seed_models_with_stubs(
        fail_pull_count=PULL_MAX_ATTEMPTS, dry_run=True
    )
    check(
        "dry-run seed_models prints pull once with zero docker or sleep calls",
        rc_dry == 0
        and calls_dry == []
        and sleeps_dry == []
        and not reranker_dry
        and out_dry.count("pull news-creator") == 1,
    )
else:
    for _ in range(7):
        check("pull retry check skipped (quickstart.sh missing)", False)

sys.stdout.write("ready summary effective PLECTO_ADMIN_HOST_PORT and README note\n")

if qs_exists:
    summary_fns = "\n".join(
        body
        for name in ("effective_plecto_admin_port", "print_ready_summary")
        if (body := extract_shell_function(qs_text, name))
    )
    check(
        "print_ready_summary helper is defined in quickstart.sh",
        bool(extract_shell_function(qs_text, "print_ready_summary")),
    )

    with tempfile.TemporaryDirectory() as tmpdir:
        tmp = pathlib.Path(tmpdir)
        clean_env = {k: v for k, v in os.environ.items() if k != "PLECTO_ADMIN_HOST_PORT"}

        # Case 1: .env sets PLECTO_ADMIN_HOST_PORT=18080 -> prints concrete 18080 URL
        (tmp / ".env").write_text(
            "POSTGRES_DB=alt\nPLECTO_ADMIN_HOST_PORT=18080\n",
            encoding="utf-8",
        )
        rc_set, out_set, _ = asyncio.run(
            _exec_bash_script(f"{summary_fns}\nprint_ready_summary\n", tmp, clean_env)
        )
        check(
            "print_ready_summary prints effective port 18080 from .env",
            rc_set == 0
            and "http://localhost:18080/readyz" in out_set
            and "${PLECTO_ADMIN_HOST_PORT:-8080}" not in out_set,
        )

        # Case 2: .env lacks PLECTO_ADMIN_HOST_PORT -> falls back to default expression
        (tmp / ".env").write_text("POSTGRES_DB=alt\n", encoding="utf-8")
        rc_unset, out_unset, _ = asyncio.run(
            _exec_bash_script(f"{summary_fns}\nprint_ready_summary\n", tmp, clean_env)
        )
        check(
            "print_ready_summary falls back when .env omits PLECTO_ADMIN_HOST_PORT",
            rc_unset == 0
            and "${PLECTO_ADMIN_HOST_PORT:-8080}" in out_unset
            and "/readyz" in out_unset,
        )

        # Case 3: process environment overrides .env
        (tmp / ".env").write_text(
            "POSTGRES_DB=alt\nPLECTO_ADMIN_HOST_PORT=18080\n",
            encoding="utf-8",
        )
        override_env = dict(clean_env)
        override_env["PLECTO_ADMIN_HOST_PORT"] = "19090"
        rc_env, out_env, _ = asyncio.run(
            _exec_bash_script(f"{summary_fns}\nprint_ready_summary\n", tmp, override_env)
        )
        check(
            "print_ready_summary prefers process env PLECTO_ADMIN_HOST_PORT over .env",
            rc_env == 0 and "http://localhost:19090/readyz" in out_env and "18080" not in out_env,
        )

    check(
        "README quickstart verify section notes init may choose another admin port in .env",
        "8080" in readme_qs
        and "altctl init" in readme_qs
        and ".env" in readme_qs
        and "PLECTO_ADMIN_HOST_PORT" in readme_qs
        and ("another" in readme_qs.lower() or "free port" in readme_qs.lower()),
    )
else:
    for _ in range(5):
        check("ready summary check skipped (quickstart.sh missing)", False)

sys.stdout.write("Meilisearch search-key registration (scripts/quickstart-meilisearch-inner.sh)\n")


class _MeiliStub:
    """Loopback HTTP stub that records requests and replays canned answers."""

    def __init__(
        self, answers: dict[tuple[str, str], tuple[int, dict]], hybrid_embedder: str = "bge-m3"
    ) -> None:
        self.hybrid_embedder = hybrid_embedder
        self.requests: list[tuple[str, str, str, dict | None]] = []
        stub = self

        class Handler(http.server.BaseHTTPRequestHandler):
            def _serve(self) -> None:
                length = int(self.headers.get("Content-Length") or 0)
                raw = self.rfile.read(length)
                stub.requests.append(
                    (
                        self.command,
                        self.path,
                        self.headers.get("Authorization", ""),
                        json.loads(raw) if raw else None,
                    )
                )
                status, body = answers.get((self.command, self.path), (404, {"code": "not_found"}))
                payload = json.dumps(body, separators=(",", ":")).encode()
                self.send_response(status)
                self.send_header("Content-Length", str(len(payload)))
                self.end_headers()
                self.wfile.write(payload)

            def do_GET(self) -> None:
                self._serve()

            def do_POST(self) -> None:
                self._serve()

            def do_DELETE(self) -> None:
                self._serve()

            def log_message(self, *_args: object) -> None:
                pass

        self.server = http.server.ThreadingHTTPServer(("127.0.0.1", 0), Handler)
        self.url = f"http://127.0.0.1:{self.server.server_address[1]}"

    def run(self) -> tuple[int, str]:
        threading.Thread(target=self.server.serve_forever, daemon=True).start()
        with tempfile.TemporaryDirectory() as tmpdir:
            key_file = pathlib.Path(tmpdir) / "master"
            key_file.write_text(MEILI_MASTER_KEY + "\n", encoding="utf-8")
            env = {
                "PATH": os.environ.get("PATH", ""),
                "MEILI_POLL_SECS": "0",
                "MEILI_URL": self.url,
                "MEILI_MASTER_KEY_FILE": str(key_file),
            }
            command = shlex.join(["/bin/sh", str(MEILI_SCRIPT), self.hybrid_embedder])
            rc, stdout, stderr = asyncio.run(_exec_bash_script(command, ROOT, env))
        self.server.shutdown()
        self.server.server_close()
        return rc, stdout + stderr


created = _MeiliStub({("POST", "/keys"): (201, {"key": "returned-key-value"})})
rc, out = created.run()
key_posts = [r for r in created.requests if r[:2] == ("POST", "/keys")]
check("registering the search key succeeds", rc == 0 and len(key_posts) == 1)
check(
    "the registered key can only search",
    bool(key_posts)
    and key_posts[0][3] is not None
    and key_posts[0][3].get("actions") == ["search"]
    and key_posts[0][3].get("expiresAt", "") is None,
)
check(
    "the master key authenticates the call and no key value is printed",
    bool(key_posts)
    and key_posts[0][2] == f"Bearer {MEILI_MASTER_KEY}"
    and MEILI_MASTER_KEY not in out
    and "returned-key-value" not in out,
)

rerun = _MeiliStub({("POST", "/keys"): (409, {"code": "api_key_already_exists"})})
rc, _ = rerun.run()
check("a key registered by an earlier run is accepted", rc == 0 and len(rerun.requests) >= 1)

refused = _MeiliStub({("POST", "/keys"): (403, {"code": "invalid_api_key"})})
rc, out = refused.run()
check("a refused registration fails loudly", rc != 0 and "invalid_api_key" in out)

EMBEDDERS = "/indexes/articles/settings/embedders"
KEY_OK = {("POST", "/keys"): (201, {"key": "returned-key-value"})}

fresh = _MeiliStub({**KEY_OK, ("GET", EMBEDDERS): (404, {"code": "index_not_found"})}, "")
rc, _ = fresh.run()
check(
    "a new Meilisearch without an articles index needs no embedder cleanup",
    rc == 0 and [r[0] for r in fresh.requests] == ["POST", "GET"],
)

clean = _MeiliStub({**KEY_OK, ("GET", EMBEDDERS): (200, {})}, "")
rc, _ = clean.run()
check(
    "an articles index without an embedder is left alone",
    rc == 0 and [r[0] for r in clean.requests] == ["POST", "GET"],
)

leftover_answers = {
    **KEY_OK,
    ("GET", EMBEDDERS): (200, {"bge-m3": {"source": "rest"}}),
    ("POST", "/tasks/cancel?indexUids=articles&statuses=enqueued,processing"): (
        200,
        {"taskUid": 7, "status": "enqueued"},
    ),
    ("DELETE", EMBEDDERS): (202, {"taskUid": 8, "status": "enqueued"}),
}
leftover = _MeiliStub(
    {**leftover_answers, ("GET", "/tasks/8"): (200, {"uid": 8, "status": "succeeded"})}, ""
)
rc, _ = leftover.run()
check(
    "an embedder nothing serves is removed and the removal is awaited",
    rc == 0
    and [r[:2] for r in leftover.requests][-2:] == [("DELETE", EMBEDDERS), ("GET", "/tasks/8")],
)

stuck = _MeiliStub(
    {**leftover_answers, ("GET", "/tasks/8"): (200, {"uid": 8, "status": "failed"})}, ""
)
rc, _ = stuck.run()
check(
    "a failed embedder removal fails loudly",
    rc != 0 and ("GET", "/tasks/8") in [r[:2] for r in stuck.requests],
)

configured = _MeiliStub(leftover_answers, "bge-m3")
rc, _ = configured.run()
check(
    "a configured embedder is never touched",
    rc == 0 and [r[0] for r in configured.requests] == ["POST"],
)

sys.stdout.write(f"\n{safe_log.PASS} passed, {safe_log.FAIL} failed\n")
sys.exit(1 if safe_log.FAIL else 0)
