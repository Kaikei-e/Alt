#!/usr/bin/env python3
"""Tests for scripts/check-env-overrides.py.

A host .env outlives the compose change that retired one of its values:
compose keeps reading `${VAR:-default}` from it, so a stale value silently
beats the fixed default. The checker applies the deploy/host-prereqs.yaml
env rules to a host env file and reports key names and rule ids only, since
the file it reads is the production one.

Run:
    python3 scripts/tests/test-check-env-overrides.py
"""

from __future__ import annotations

import importlib.util
import pathlib
import subprocess
import sys
import tempfile

ROOT = pathlib.Path(__file__).resolve().parents[2]
SCRIPT = ROOT / "scripts" / "check-env-overrides.py"
MANIFEST = ROOT / "deploy" / "host-prereqs.yaml"

spec = importlib.util.spec_from_file_location("check_env_overrides", SCRIPT)
assert spec is not None
assert spec.loader is not None
checker = importlib.util.module_from_spec(spec)
spec.loader.exec_module(checker)


class _Results:
    def __init__(self) -> None:
        self.passed = 0
        self.failed = 0


RESULTS = _Results()


def check(name: str, condition: bool, detail: str = "") -> None:
    if condition:
        sys.stdout.write(f"  PASS  {name}\n")
        RESULTS.passed += 1
    else:
        suffix = f" ({detail})" if detail else ""
        sys.stdout.write(f"  FAIL  {name}{suffix}\n")
        RESULTS.failed += 1


def pairs(findings: list[object]) -> set[tuple[str, str, str]]:
    return {(f.severity, f.key, f.rule) for f in findings}


def run_cli(*env_texts: str, extra_args: tuple[str, ...] = ()) -> subprocess.CompletedProcess[str]:
    with tempfile.TemporaryDirectory() as tmp:
        args = [sys.executable, str(SCRIPT)]
        for i, text in enumerate(env_texts):
            path = pathlib.Path(tmp) / f"host-{i}.env"
            path.write_text(text, encoding="utf-8")
            args += ["--env-file", str(path)]
        return subprocess.run(  # noqa: S603 - fixed argv built in this test
            [*args, *extra_args],
            capture_output=True,
            text=True,
            check=False,
        )


REQUIRED_HOST_PATH_KEYS = {
    "CLICKHOUSE_BACKUP_HOST_PATH",
    "KNOWLEDGE_SOVEREIGN_SNAPSHOTS_HOST_PATH",
    "PLECTO_ARTIFACTS_HOST_PATH",
    "PLECTO_PUBLIC_KEY_HOST_PATH",
    "TAG_GENERATOR_ONNX_HOST_PATH",
}
REQUIRED_HOST_PATHS_MAP = {
    "CLICKHOUSE_BACKUP_HOST_PATH": "/var/lib/alt-clickhouse-backups",
    "KNOWLEDGE_SOVEREIGN_SNAPSHOTS_HOST_PATH": "/var/lib/alt-knowledge-sovereign-snapshots",
    "PLECTO_ARTIFACTS_HOST_PATH": "/var/lib/alt-plecto/artifacts/stale-chunk-heal",
    "PLECTO_PUBLIC_KEY_HOST_PATH": "/var/lib/alt-plecto/dev-key.pub",
    "TAG_GENERATOR_ONNX_HOST_PATH": "/var/lib/alt-tag-generator-onnx",
}
REQUIRED_HOST_PATHS_ENV = (
    "\n".join(f"{k}={v}" for k, v in sorted(REQUIRED_HOST_PATHS_MAP.items())) + "\n"
)


rules = checker.load_rules(MANIFEST)

sys.stdout.write("parse_env_file\n")
parsed = checker.parse_env_file(
    "\n".join(
        [
            "# comment",
            "",
            "PLAIN=value",
            "export EXPORTED=exported-value",
            'DOUBLE="double quoted # not a comment"',
            "SINGLE='single quoted'",
            "INLINE=bare # trailing comment",
            "EMPTY=",
            "  SPACED = spaced value  ",
            "not a pair",
        ]
    )
)
check(
    "reads plain, exported, quoted, inline-commented, empty and spaced pairs",
    parsed
    == {
        "PLAIN": "value",
        "EXPORTED": "exported-value",
        "DOUBLE": "double quoted # not a comment",
        "SINGLE": "single quoted",
        "INLINE": "bare",
        "EMPTY": "",
        "SPACED": "spaced value",
    },
    repr(parsed),
)

sys.stdout.write("manifest rules\n")
check(
    "rule ids are unique across retired_env, dead_env_values, and required_env_overrides",
    len(rules.rule_ids()) == len(set(rules.rule_ids())),
)
check(
    "every rule carries a reason the report can print instead of the value",
    all(rules.reason(rule_id) for rule_id in rules.rule_ids()),
)
check(
    "AUTH_HUB_MTLS_ALLOWED_PEERS requires the peers auth-hub serves today",
    {"alt-backend", "alt-data-hub", "search-indexer", "knowledge-sovereign"}
    <= set(rules.allowlists.get("AUTH_HUB_MTLS_ALLOWED_PEERS", ())),
)
required_override_keys = (
    rules.required_override_keys() if hasattr(rules, "required_override_keys") else []
)
check(
    "required_env_overrides lists exactly the five production host_paths keys",
    set(required_override_keys) == REQUIRED_HOST_PATH_KEYS
    and len(required_override_keys) == len(REQUIRED_HOST_PATH_KEYS),
    repr(required_override_keys),
)

sys.stdout.write("evaluate: the pre-rollout host .env\n")
STALE = {
    "AUTH_HUB_INTERNAL_URL": "http://auth-hub:8888",
    "OLLAMA_EMBED_URL": "http://knowledge-embedder-local:11434",
    "EMBEDDER_EXTERNAL": "http://knowledge-embedder-local:11434",
    "BACKEND_CONNECT_URL": "http://alt-backend:9101",
    "ACOLYTE_SEARCH_URL": "http://search-indexer:9300",
    "AUTH_HUB_MTLS_ALLOWED_PEERS": "alt-backend,alt-butterfly-facade,alt-data-hub",
    "AUGUR_EXTERNAL": "http://news-creator-backend:11435",
    "QUERY_EXPANSION_URL": "http://news-creator:11434",
}
found = pairs(checker.evaluate(STALE, rules))
expected = {
    ("error", "AUTH_HUB_INTERNAL_URL", "auth-hub-health-only-port"),
    ("error", "AUTH_HUB_INTERNAL_URL", "https-only-upstream"),
    ("error", "OLLAMA_EMBED_URL", "embedder-raw-network"),
    ("error", "EMBEDDER_EXTERNAL", "embedder-raw-network"),
    ("error", "BACKEND_CONNECT_URL", "frontend-connect-bypasses-bff"),
    ("error", "ACOLYTE_SEARCH_URL", "https-only-upstream"),
    ("error", "AUTH_HUB_MTLS_ALLOWED_PEERS", "allowlist-missing-peer"),
    ("warning", "AUTH_HUB_MTLS_ALLOWED_PEERS", "allowlist-extra-peer"),
    ("warning", "AUGUR_EXTERNAL", "rag-orchestrator-pinned-upstreams"),
    ("warning", "QUERY_EXPANSION_URL", "rag-orchestrator-pinned-upstreams"),
}
check(
    "flags every stale override with its rule",
    found == expected,
    f"missing={expected - found} extra={found - expected}",
)

sys.stdout.write("evaluate: overrides that still work\n")
CURRENT = {
    "AUTH_HUB_INTERNAL_URL": "https://auth-hub:8443",
    "OLLAMA_EMBED_URL": "http://embedding-proxy:11436",
    "EMBEDDER_EXTERNAL": "http://embedding-proxy:11436",
    "BACKEND_CONNECT_URL": "http://alt-butterfly-facade:9250",
    "ACOLYTE_SEARCH_URL": "https://search-indexer:9443",
    "AUTH_HUB_MTLS_ALLOWED_PEERS": "knowledge-sovereign,search-indexer,alt-data-hub,alt-backend",
    "RECAP_DB_DSN": "postgres://${RECAP_DB_USER}:${RECAP_DB_PASSWORD}@${RECAP_DB_HOST}:${RECAP_DB_PORT}/${RECAP_DB_NAME}",
    "MEILI_MASTER_KEY": "not-a-url",
}
check("current values, reordered peer lists and DSNs pass", checker.evaluate(CURRENT, rules) == [])
check(
    "an empty value leaves the compose default in charge",
    checker.evaluate({"BACKEND_CONNECT_URL": "", "AUTH_HUB_MTLS_ALLOWED_PEERS": ""}, rules) == [],
)
check(
    "a raw-embedder host is dead under any key and without a scheme",
    pairs(checker.evaluate({"SOME_NEW_URL": "knowledge-embedder-local:11434"}, rules))
    == {("error", "SOME_NEW_URL", "embedder-raw-network")},
)
check(
    "a retired key is reported even when empty",
    pairs(checker.evaluate({"RERANK_URL": ""}, rules))
    == {("warning", "RERANK_URL", "rag-orchestrator-pinned-upstreams")},
)
sovereign_3c_retired = {
    "EVENT_AUTH",
    "EVENT_TOKEN",
    "EVENT_TOKEN_FILE",
    "SOVEREIGN_EVENT_AUTH_MODE",
}
sovereign_3c_findings = checker.evaluate(dict.fromkeys(sovereign_3c_retired, ""), rules)
check(
    "Stage 3c retired sovereign provider keys are flagged as warnings even when empty",
    {f.key for f in sovereign_3c_findings if f.severity == "warning"} == sovereign_3c_retired,
    repr(sovereign_3c_findings),
)
check(
    "an https-only upstream without a scheme is dead",
    pairs(checker.evaluate({"ACOLYTE_SEARCH_URL": "search-indexer:9443"}, rules))
    == {("error", "ACOLYTE_SEARCH_URL", "https-only-upstream")},
)
check(
    "mq-hub:9500 is dead and MQHUB_CONNECT_URL requires https",
    pairs(checker.evaluate({"MQHUB_CONNECT_URL": "http://mq-hub:9500"}, rules))
    == {
        ("error", "MQHUB_CONNECT_URL", "mq-hub-health-only-port"),
        ("error", "MQHUB_CONNECT_URL", "https-only-upstream"),
    },
)
check(
    "retired MQHUB_AUTH_TOKEN keys emit warnings only",
    pairs(
        checker.evaluate(
            {
                "MQHUB_AUTH_TOKEN": "leftover",
                "MQHUB_AUTH_TOKEN_FILE": "/run/secrets/mqhub_auth_token",
            },
            rules,
        )
    )
    == {
        ("warning", "MQHUB_AUTH_TOKEN", "mq-hub-bearer-token-retired"),
        ("warning", "MQHUB_AUTH_TOKEN_FILE", "mq-hub-bearer-token-retired"),
    },
)

sys.stdout.write("evaluate: required_env_overrides\n")
try:
    req_absent = pairs(checker.evaluate({}, rules, check_required=True))
    req_empty = pairs(
        checker.evaluate(
            {**REQUIRED_HOST_PATHS_MAP, "CLICKHOUSE_BACKUP_HOST_PATH": ""},
            rules,
            check_required=True,
        )
    )
    req_all_present = checker.evaluate(REQUIRED_HOST_PATHS_MAP, rules, check_required=True)
except TypeError as exc:
    req_absent = {("type_error", str(exc), "")}
    req_empty = set()
    req_all_present = [exc]
req_rule_ids = {rule for _sev, _key, rule in req_absent}
check(
    "check_required flags all five absent host_paths keys as errors",
    {key for sev, key, _rule in req_absent if sev == "error"} == REQUIRED_HOST_PATH_KEYS
    and len(req_rule_ids) == 1
    and all(rules.reason(rule_id) for rule_id in req_rule_ids),
    repr(req_absent),
)
check(
    "check_required flags an empty required host_paths key as an error",
    {key for sev, key, _rule in req_empty if sev == "error"} == {"CLICKHOUSE_BACKUP_HOST_PATH"},
    repr(req_empty),
)
check(
    "check_required passes when all five host_paths keys are non-empty",
    req_all_present == [],
    repr(req_all_present),
)

with tempfile.TemporaryDirectory() as tmp_schema:
    bad_manifest = pathlib.Path(tmp_schema) / "bad-host-prereqs.yaml"
    bad_manifest.write_text(
        'required_env_overrides:\n  - id: bad-wildcard\n    keys: ["*"]\n    reason: wildcard not allowed\n',
        encoding="utf-8",
    )
    wildcard_rejected = False
    try:
        checker.load_rules(bad_manifest)
    except ValueError:
        wildcard_rejected = True
    check(
        "load_rules rejects wildcard '*' in required_env_overrides",
        wildcard_rejected,
    )

sys.stdout.write("CLI: prints key names and rule ids, never values\n")
MARKED = "\n".join(
    [
        "AUTH_HUB_INTERNAL_URL=http://auth-hub:8888/leak-marker-a1",
        "OLLAMA_EMBED_URL=http://knowledge-embedder-local:11434/leak-marker-b2",
        "BACKEND_CONNECT_URL=http://alt-backend:9101/leak-marker-c3",
        "AUTH_HUB_MTLS_ALLOWED_PEERS=alt-backend,leak-marker-d4",
        "AUGUR_EXTERNAL=http://news-creator-backend:11435/leak-marker-e5",
        "MEILI_MASTER_KEY=leak-marker-f6",
    ]
)
cli = run_cli(MARKED)
output = cli.stdout + cli.stderr
check("exits 1 when an override is dead", cli.returncode == 1, f"rc={cli.returncode}")
check("never prints a value from the env file", "leak-marker" not in output)
check(
    "names each offending key with its rule id",
    all(
        key in output and rule in output
        for key, rule in (
            ("AUTH_HUB_INTERNAL_URL", "auth-hub-health-only-port"),
            ("OLLAMA_EMBED_URL", "embedder-raw-network"),
            ("BACKEND_CONNECT_URL", "frontend-connect-bypasses-bff"),
            ("AUTH_HUB_MTLS_ALLOWED_PEERS", "allowlist-missing-peer"),
            ("AUGUR_EXTERNAL", "rag-orchestrator-pinned-upstreams"),
        )
    ),
    output,
)
check("does not mention keys no rule matched", "MEILI_MASTER_KEY" not in output)

warn_only = run_cli(REQUIRED_HOST_PATHS_ENV + "QUERY_EXPANSION_URL=http://news-creator:11434\n")
check(
    "exits 0 when only warnings remain, still naming the key",
    warn_only.returncode == 0 and "QUERY_EXPANSION_URL" in warn_only.stdout,
    f"rc={warn_only.returncode}",
)

clean = run_cli(
    REQUIRED_HOST_PATHS_ENV
    + "AUTH_HUB_INTERNAL_URL=https://auth-hub:8443\nMEILI_MASTER_KEY=leak-marker-g7\n"
)
check(
    "exits 0 on a clean env file without echoing it",
    clean.returncode == 0 and "leak-marker" not in clean.stdout + clean.stderr,
    f"rc={clean.returncode}",
)

missing_req_cli = run_cli(
    "AUTH_HUB_INTERNAL_URL=https://auth-hub:8443\n"
    "CLICKHOUSE_BACKUP_HOST_PATH=/var/lib/leak-marker-h8\n"
    "MEILI_MASTER_KEY=leak-marker-i9\n"
)
missing_req_out = missing_req_cli.stdout + missing_req_cli.stderr
expected_missing_req = REQUIRED_HOST_PATH_KEYS - {"CLICKHOUSE_BACKUP_HOST_PATH"}
check(
    "CLI exits 1 when required_env_overrides keys are absent, printing only key names and rule id",
    missing_req_cli.returncode == 1
    and all(k in missing_req_out for k in expected_missing_req)
    and "CLICKHOUSE_BACKUP_HOST_PATH" not in missing_req_out
    and "leak-marker" not in missing_req_out,
    f"rc={missing_req_cli.returncode} out={missing_req_out!r}",
)

empty_req_cli = run_cli(
    REQUIRED_HOST_PATHS_ENV.replace(
        "TAG_GENERATOR_ONNX_HOST_PATH=/var/lib/alt-tag-generator-onnx",
        "TAG_GENERATOR_ONNX_HOST_PATH=",
    )
    + "MEILI_MASTER_KEY=leak-marker-j0\n"
)
empty_req_out = empty_req_cli.stdout + empty_req_cli.stderr
check(
    "CLI exits 1 when a required_env_overrides key is empty, without leaking values",
    empty_req_cli.returncode == 1
    and "TAG_GENERATOR_ONNX_HOST_PATH" in empty_req_out
    and "leak-marker" not in empty_req_out
    and "/var/lib/alt-" not in empty_req_out,
    f"rc={empty_req_cli.returncode} out={empty_req_out!r}",
)

both = run_cli(
    REQUIRED_HOST_PATHS_ENV + "AUTH_HUB_INTERNAL_URL=https://auth-hub:8443\n",
    REQUIRED_HOST_PATHS_ENV + "EMBEDDER_EXTERNAL=http://knowledge-embedder-local:11434\n",
)
check(
    "checks every --env-file it is given",
    both.returncode == 1 and "EMBEDDER_EXTERNAL" in both.stdout,
    f"rc={both.returncode}",
)

MISSING_FILE_EXIT_CODE = 2
missing = subprocess.run(  # noqa: S603 - fixed argv built in this test
    [sys.executable, str(SCRIPT), "--env-file", str(ROOT / "does-not-exist.env")],
    capture_output=True,
    text=True,
    check=False,
)
check(
    "exits 2 when the env file is missing",
    missing.returncode == MISSING_FILE_EXIT_CODE,
    f"rc={missing.returncode}",
)

sys.stdout.write(f"\n{RESULTS.passed} passed, {RESULTS.failed} failed\n")
sys.exit(1 if RESULTS.failed else 0)
