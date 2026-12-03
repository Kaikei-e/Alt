"""Offline unit tests for news-creator/entrypoint-llamacpp.sh (no network, no GPU)."""

from __future__ import annotations

import asyncio
import os
import shutil
import stat
from dataclasses import dataclass
from pathlib import Path

import pytest

ENTRYPOINT = Path(__file__).resolve().parents[3] / "entrypoint-llamacpp.sh"
FIXED_MODEL_DIR_LINE = 'readonly MODEL_DIR="/models"'
EXPECTED_BIND_HOST = ".".join(("0", "0", "0", "0"))

EXPECTED_GGUF_URL = (
    "https://huggingface.co/google/gemma-4-E4B-it-qat-q4_0-gguf/resolve/"
    "4b4a2c1d584be7264f87aac328a1bc739ce81b6c/gemma-4-E4B_q4_0-it.gguf"
)
EXPECTED_MTP_URL = (
    "https://huggingface.co/ggml-org/gemma-4-E4B-it-GGUF/resolve/"
    "27cd6836f8e2a6e5e6b57ea0e77fa72490706985/mtp-gemma-4-E4B-it-Q4_0.gguf"
)
EXPECTED_GGUF_SHA256 = (
    "676c35070db6dbe52f93e9c864ee0fba4eddea94b9c875d9cb10daff453fbaee"
)
EXPECTED_MTP_SHA256 = "d19a11e4fd5019967d9296f77f4d3e139c8903909f70c3a9cf009c9af4b9b88d"

CLEAN_ENV_KEYS = (
    "GGUF_URL",
    "MTP_GGUF_URL",
    "GGUF_SHA256_EXPECTED",
    "MTP_SHA256_EXPECTED",
    "FORCE_MODEL_REFRESH",
    "LLAMACPP_MODEL_DIR",
    "MODEL_DIR",
    "LLM_NUM_CTX",
    "OLLAMA_NUM_PARALLEL",
    "OLLAMA_NUM_BATCH",
    "LLAMA_BATCH_SIZE",
    "LLAMA_PARALLEL",
    "LLAMA_CACHE_TYPE_K",
    "LLAMA_CACHE_TYPE_V",
    "LLAMA_FLASH_ATTN",
    "LLAMA_NGL",
    "LLAMA_ARG_CACHE_RAM",
    "LLAMA_SPEC_TYPE",
    "LLAMA_SPEC_DRAFT_N_MAX",
    "LLAMA_REASONING",
    "LLAMA_HOST",
    "LLAMA_PORT",
    "LLAMA_MODEL_ALIAS",
    "LLAMA_SERVER_BIN",
)


def _write_executable(path: Path, body: str) -> None:
    path.write_text(body, encoding="utf-8")
    path.chmod(path.stat().st_mode | stat.S_IXUSR | stat.S_IXGRP | stat.S_IXOTH)


@dataclass(frozen=True)
class CommandResult:
    returncode: int
    stdout: str
    stderr: str


async def _exec_script(
    bash_bin: str,
    script: Path,
    env: dict[str, str],
) -> CommandResult:
    proc = await asyncio.create_subprocess_exec(
        bash_bin,
        str(script),
        env=env,
        stdout=asyncio.subprocess.PIPE,
        stderr=asyncio.subprocess.PIPE,
    )
    stdout_bytes, stderr_bytes = await proc.communicate()
    assert proc.returncode is not None
    return CommandResult(
        returncode=proc.returncode,
        stdout=stdout_bytes.decode("utf-8"),
        stderr=stderr_bytes.decode("utf-8"),
    )


@dataclass(frozen=True)
class EntrypointHarness:
    case_dir: Path
    bin_dir: Path
    models_dir: Path
    curl_log: Path
    argv_file: Path
    isolated_entrypoint: Path

    def base_env(self, extra: dict[str, str | None] | None = None) -> dict[str, str]:
        env = dict(os.environ)
        for key in CLEAN_ENV_KEYS:
            env.pop(key, None)
        env["PATH"] = f"{self.bin_dir}:{env.get('PATH', '/usr/bin:/bin')}"
        env["STUB_CURL_LOG"] = str(self.curl_log)
        env["STUB_ARGV_FILE"] = str(self.argv_file)
        env["STUB_SHA256_GGUF"] = EXPECTED_GGUF_SHA256
        env["STUB_SHA256_MTP"] = EXPECTED_MTP_SHA256
        env["LLM_NUM_CTX"] = "12288"
        env["LLAMA_PARALLEL"] = "1"
        env["LLAMA_MODEL_ALIAS"] = "gemma4-e4b-12k"
        if extra:
            for key, value in extra.items():
                if value is None:
                    env.pop(key, None)
                else:
                    env[key] = value
        return env

    def run(
        self,
        extra_env: dict[str, str | None] | None = None,
        *,
        use_real_entrypoint: bool = False,
        bash_bin: str = "bash",
    ) -> CommandResult:
        script = ENTRYPOINT if use_real_entrypoint else self.isolated_entrypoint
        return asyncio.run(_exec_script(bash_bin, script, self.base_env(extra_env)))

    def read_argv(self) -> list[str]:
        assert self.argv_file.is_file(), "llama-server stub was not exec'd"
        return self.argv_file.read_text(encoding="utf-8").splitlines()


def _assert_flag_pair(argv: list[str], flag: str, expected: str) -> None:
    for idx, token in enumerate(argv[:-1]):
        if token == flag and argv[idx + 1] == expected:
            return
    pytest.fail(f"expected flag pair {flag!r} {expected!r} in argv: {argv}")


@pytest.fixture
def harness(tmp_path: Path) -> EntrypointHarness:
    bin_dir = tmp_path / "bin"
    models_dir = tmp_path / "models"
    curl_log = tmp_path / "curl.log"
    argv_file = tmp_path / "argv.txt"
    bin_dir.mkdir()
    models_dir.mkdir()
    curl_log.write_text("", encoding="utf-8")

    _write_executable(
        bin_dir / "curl",
        """#!/usr/bin/env bash
set -euo pipefail
out=""
url=""
while [ $# -gt 0 ]; do
  case "$1" in
    -o|--output)
      out="$2"
      shift 2
      ;;
    -*)
      shift
      ;;
    *)
      url="$1"
      shift
      ;;
  esac
done
printf '%s\\t%s\\n' "$url" "$out" >>"${STUB_CURL_LOG}"
if [ "${STUB_CURL_FAIL:-0}" = "1" ]; then
  exit 22
fi
printf 'stub-bytes:%s\\n' "$url" >"$out"
""",
    )

    _write_executable(
        bin_dir / "sha256sum",
        """#!/usr/bin/env bash
set -euo pipefail
target="$1"
case "$(basename "$target")" in
  gemma-4-E4B_q4_0-it.gguf*)
    printf '%s  %s\\n' "${STUB_SHA256_GGUF}" "$target"
    ;;
  mtp-gemma-4-E4B-it-Q4_0.gguf*)
    printf '%s  %s\\n' "${STUB_SHA256_MTP}" "$target"
    ;;
  *)
    printf '%s  %s\\n' "0000000000000000000000000000000000000000000000000000000000000000" "$target"
    ;;
esac
""",
    )

    _write_executable(
        bin_dir / "llama-server",
        """#!/usr/bin/env bash
set -euo pipefail
: >"${STUB_ARGV_FILE}"
for arg in "$@"; do
  printf '%s\\n' "$arg" >>"${STUB_ARGV_FILE}"
done
""",
    )

    # MODEL_DIR is intentionally a fixed constant in the production script (no env override).
    # Substitute only that single constant in an isolated copy so tests never touch /models.
    source = ENTRYPOINT.read_text(encoding="utf-8")
    assert source.count(FIXED_MODEL_DIR_LINE) == 1
    isolated = tmp_path / "entrypoint-llamacpp.sh"
    _write_executable(
        isolated,
        source.replace(FIXED_MODEL_DIR_LINE, f'readonly MODEL_DIR="{models_dir}"', 1),
    )

    return EntrypointHarness(
        case_dir=tmp_path,
        bin_dir=bin_dir,
        models_dir=models_dir,
        curl_log=curl_log,
        argv_file=argv_file,
        isolated_entrypoint=isolated,
    )


def test_entrypoint_declares_fixed_constants_without_legacy_knobs() -> None:
    source = ENTRYPOINT.read_text(encoding="utf-8")
    assert FIXED_MODEL_DIR_LINE in source
    assert "FORCE_MODEL_REFRESH" not in source
    assert "OLLAMA_" not in source


def test_downloads_verifies_and_execs_expected_argv(harness: EntrypointHarness) -> None:
    proc = harness.run()
    assert proc.returncode == 0, f"stdout={proc.stdout}\nstderr={proc.stderr}"

    gguf_path = harness.models_dir / "gemma-4-E4B_q4_0-it.gguf"
    mtp_path = harness.models_dir / "mtp-gemma-4-E4B-it-Q4_0.gguf"
    assert gguf_path.is_file()
    assert mtp_path.is_file()

    curl_log = harness.curl_log.read_text(encoding="utf-8")
    assert EXPECTED_GGUF_URL in curl_log
    assert EXPECTED_MTP_URL in curl_log

    argv = harness.read_argv()
    _assert_flag_pair(argv, "--model", str(gguf_path))
    _assert_flag_pair(argv, "--alias", "gemma4-e4b-12k")
    _assert_flag_pair(argv, "--model-draft", str(mtp_path))
    _assert_flag_pair(argv, "--spec-type", "draft-mtp")
    _assert_flag_pair(argv, "--spec-draft-n-max", "4")
    _assert_flag_pair(argv, "--ctx-size", "12288")
    _assert_flag_pair(argv, "--batch-size", "1024")
    # Ollama runs its runner with -ub 1024; llama-server defaults to 512.
    _assert_flag_pair(argv, "--ubatch-size", "1024")
    _assert_flag_pair(argv, "--parallel", "1")
    assert "--no-kv-unified" in argv
    _assert_flag_pair(argv, "--cache-type-k", "f16")
    _assert_flag_pair(argv, "--cache-type-v", "f16")
    _assert_flag_pair(argv, "--flash-attn", "auto")
    _assert_flag_pair(argv, "-ngl", "all")
    _assert_flag_pair(argv, "--cache-ram", "2048")
    _assert_flag_pair(argv, "--reasoning", "off")
    assert "--jinja" in argv
    assert "--metrics" in argv
    _assert_flag_pair(argv, "--host", EXPECTED_BIND_HOST)
    _assert_flag_pair(argv, "--port", "11435")

    combined_output = proc.stdout + proc.stderr
    startup_lines = [
        line
        for line in combined_output.splitlines()
        if "Starting llama-server:" in line
    ]
    assert len(startup_lines) == 1, f"expected 1 startup log line, got {startup_lines}"
    assert "--spec-draft-n-max 4" in startup_lines[0]
    assert "--port 11435" in startup_lines[0]


@pytest.mark.parametrize(
    ("num_ctx", "parallel", "expected_ctx_size"),
    [
        ("12288", "1", "12288"),
        ("12288", "2", "24576"),
        ("8192", "3", "24576"),
    ],
)
def test_ctx_size_equals_llm_num_ctx_times_parallel(
    harness: EntrypointHarness,
    num_ctx: str,
    parallel: str,
    expected_ctx_size: str,
) -> None:
    proc = harness.run(
        {
            "LLM_NUM_CTX": num_ctx,
            "LLAMA_PARALLEL": parallel,
            "LLAMA_MODEL_ALIAS": "custom-alias",
        }
    )
    assert proc.returncode == 0, f"stdout={proc.stdout}\nstderr={proc.stderr}"

    argv = harness.read_argv()
    _assert_flag_pair(argv, "--ctx-size", expected_ctx_size)
    _assert_flag_pair(argv, "--parallel", parallel)
    _assert_flag_pair(argv, "--alias", "custom-alias")
    assert "--no-kv-unified" in argv


def test_fixed_constants_ignore_env_overrides(harness: EntrypointHarness) -> None:
    (harness.models_dir / "gemma-4-E4B_q4_0-it.gguf").write_text(
        "cached-base\n", encoding="utf-8"
    )
    (harness.models_dir / "mtp-gemma-4-E4B-it-Q4_0.gguf").write_text(
        "cached-mtp\n", encoding="utf-8"
    )

    proc = harness.run(
        {
            "OLLAMA_NUM_PARALLEL": "8",
            "OLLAMA_NUM_BATCH": "512",
            "LLAMA_BATCH_SIZE": "512",
            "LLAMA_CACHE_TYPE_K": "q8_0",
            "LLAMA_CACHE_TYPE_V": "q8_0",
            "LLAMA_FLASH_ATTN": "off",
            "LLAMA_NGL": "42",
            "LLAMA_ARG_CACHE_RAM": "0",
            "LLAMA_SPEC_TYPE": "none",
            "LLAMA_SPEC_DRAFT_N_MAX": "2",
            "LLAMA_REASONING": "on",
            "LLAMA_HOST": "localhost",
            "LLAMA_PORT": "12345",
            "LLAMACPP_MODEL_DIR": "/nonexistent-override",
            "GGUF_SHA256_EXPECTED": "a" * 64,
            "MTP_SHA256_EXPECTED": "b" * 64,
            "FORCE_MODEL_REFRESH": "1",
        }
    )
    assert proc.returncode == 0, f"stdout={proc.stdout}\nstderr={proc.stderr}"
    assert harness.curl_log.read_text(encoding="utf-8") == ""

    argv = harness.read_argv()
    _assert_flag_pair(argv, "--parallel", "1")
    _assert_flag_pair(argv, "--ctx-size", "12288")
    _assert_flag_pair(argv, "--batch-size", "1024")
    _assert_flag_pair(argv, "--ubatch-size", "1024")
    _assert_flag_pair(argv, "--cache-type-k", "f16")
    _assert_flag_pair(argv, "--cache-type-v", "f16")
    _assert_flag_pair(argv, "--flash-attn", "auto")
    _assert_flag_pair(argv, "-ngl", "all")
    _assert_flag_pair(argv, "--cache-ram", "2048")
    _assert_flag_pair(argv, "--spec-type", "draft-mtp")
    _assert_flag_pair(argv, "--spec-draft-n-max", "4")
    _assert_flag_pair(argv, "--reasoning", "off")
    _assert_flag_pair(argv, "--host", EXPECTED_BIND_HOST)
    _assert_flag_pair(argv, "--port", "11435")


@pytest.mark.parametrize(
    "var_name",
    ["LLM_NUM_CTX", "LLAMA_PARALLEL", "LLAMA_MODEL_ALIAS"],
)
@pytest.mark.parametrize("value", [None, ""])
def test_required_env_var_fails_when_missing_or_empty(
    harness: EntrypointHarness,
    var_name: str,
    value: str | None,
) -> None:
    proc = harness.run({var_name: value}, use_real_entrypoint=True)
    assert proc.returncode != 0
    assert harness.curl_log.read_text(encoding="utf-8") == ""
    assert not harness.argv_file.exists()
    assert var_name in (proc.stdout + proc.stderr)


@pytest.mark.parametrize(
    ("var_name", "bad_value"),
    [
        ("LLM_NUM_CTX", "0"),
        ("LLM_NUM_CTX", "abc"),
        ("LLAMA_PARALLEL", "0"),
        ("LLAMA_PARALLEL", "-2"),
        ("LLAMA_PARALLEL", "two"),
    ],
)
def test_non_positive_integer_inputs_fail_fast(
    harness: EntrypointHarness,
    var_name: str,
    bad_value: str,
) -> None:
    proc = harness.run({var_name: bad_value}, use_real_entrypoint=True)
    assert proc.returncode != 0
    assert harness.curl_log.read_text(encoding="utf-8") == ""
    assert not harness.argv_file.exists()
    assert var_name in (proc.stdout + proc.stderr)


def test_gguf_sha256_mismatch_exits_nonzero_and_removes_file(
    harness: EntrypointHarness,
) -> None:
    proc = harness.run({"STUB_SHA256_GGUF": "deadbeef" * 8})
    assert proc.returncode != 0
    assert "SHA256 mismatch" in (proc.stdout + proc.stderr)
    assert not (harness.models_dir / "gemma-4-E4B_q4_0-it.gguf").exists()
    assert not (harness.models_dir / "gemma-4-E4B_q4_0-it.gguf.part").exists()
    assert not harness.argv_file.exists()


def test_mtp_sha256_mismatch_exits_nonzero_and_removes_file(
    harness: EntrypointHarness,
) -> None:
    proc = harness.run({"STUB_SHA256_MTP": "badc0ffe" * 8})
    assert proc.returncode != 0
    assert "SHA256 mismatch" in (proc.stdout + proc.stderr)
    assert not (harness.models_dir / "mtp-gemma-4-E4B-it-Q4_0.gguf").exists()
    assert not (harness.models_dir / "mtp-gemma-4-E4B-it-Q4_0.gguf.part").exists()
    assert not harness.argv_file.exists()


def test_existing_valid_files_skip_download(harness: EntrypointHarness) -> None:
    (harness.models_dir / "gemma-4-E4B_q4_0-it.gguf").write_text(
        "cached-base\n", encoding="utf-8"
    )
    (harness.models_dir / "mtp-gemma-4-E4B-it-Q4_0.gguf").write_text(
        "cached-mtp\n", encoding="utf-8"
    )

    proc = harness.run()
    assert proc.returncode == 0, f"stdout={proc.stdout}\nstderr={proc.stderr}"
    assert harness.curl_log.read_text(encoding="utf-8") == ""
    assert harness.argv_file.is_file()


def test_existing_corrupt_file_is_removed_and_exits_nonzero(
    harness: EntrypointHarness,
) -> None:
    gguf_path = harness.models_dir / "gemma-4-E4B_q4_0-it.gguf"
    gguf_path.write_text("tampered\n", encoding="utf-8")

    proc = harness.run({"STUB_SHA256_GGUF": "f" * 64})
    assert proc.returncode != 0
    assert not gguf_path.exists()
    assert harness.curl_log.read_text(encoding="utf-8") == ""
    assert not harness.argv_file.exists()


@pytest.mark.parametrize("missing_tool", ["curl", "sha256sum"])
def test_missing_required_tool_exits_nonzero(
    harness: EntrypointHarness,
    missing_tool: str,
) -> None:
    restricted = harness.case_dir / f"restricted_{missing_tool}"
    restricted.mkdir()
    for util in ("mkdir", "rm", "mv"):
        resolved = shutil.which(util)
        assert resolved is not None, f"expected {util} on host PATH"
        (restricted / util).symlink_to(resolved)
    (restricted / "llama-server").symlink_to(harness.bin_dir / "llama-server")
    if missing_tool != "curl":
        (restricted / "curl").symlink_to(harness.bin_dir / "curl")
    if missing_tool != "sha256sum":
        (restricted / "sha256sum").symlink_to(harness.bin_dir / "sha256sum")
    bash_bin = shutil.which("bash")
    assert bash_bin is not None

    proc = harness.run(
        {"PATH": str(restricted)},
        use_real_entrypoint=True,
        bash_bin=bash_bin,
    )
    assert proc.returncode != 0
    assert missing_tool in (proc.stdout + proc.stderr)
    assert not harness.argv_file.exists()
