#!/usr/bin/env python3
"""Tests for scripts/compose-env-file-audit.py and the variables it makes explicit.

Banning the shared env_file is only safe while every variable a service reads
is named under `environment:`. A name that is missing there does not fail the
render: the service starts on its code default, or does not start at all.

Run:
    python3 scripts/tests/test-compose-env-file-audit.py
"""

from __future__ import annotations

import importlib
import importlib.util
import pathlib
import re
import sys
import tempfile
from collections.abc import Iterator

ROOT = pathlib.Path(__file__).resolve().parents[2]
SCRIPTS = ROOT / "scripts"
sys.path.insert(0, str(SCRIPTS))

compose_include = importlib.import_module("compose_include")
load_yaml = compose_include.load_yaml
production_services = compose_include.production_services

spec = importlib.util.spec_from_file_location(
    "env_file_audit", SCRIPTS / "compose-env-file-audit.py"
)
assert spec is not None
assert spec.loader is not None
audit = importlib.util.module_from_spec(spec)
spec.loader.exec_module(audit)


class _Results:
    def __init__(self) -> None:
        self.passed = 0
        self.failed = 0


RESULTS = _Results()


def check(name: str, condition: bool, detail: object = "") -> None:
    if condition:
        sys.stdout.write(f"  PASS  {name}\n")
        RESULTS.passed += 1
    else:
        sys.stdout.write(f"  FAIL  {name}{f': {detail}' if detail else ''}\n")
        RESULTS.failed += 1


def audit_text(**files: str) -> list[str]:
    with tempfile.TemporaryDirectory() as tmp:
        root = pathlib.Path(tmp)
        (root / "compose").mkdir()
        for name, text in files.items():
            (root / "compose" / f"{name}.yaml").write_text(text, encoding="utf-8")
        return audit.violations(audit.compose_files(root), root)


sys.stdout.write("violations\n")
for form, value in (
    ("string", "../.env"),
    ("list", "[../.env]"),
    ("path mapping", "[{path: ../.env, required: false}]"),
    ("interpolated", "'${ENV_FILE:-../.env}'"),
    ("local variant", "../.env.local"),
):
    found = audit_text(a=f"services:\n  web:\n    env_file: {value}\n")
    check(f"the shared dotenv is refused in {form} form", len(found) == 1, found)
found = audit_text(a="x-shared: &shared\n  env_file: ../.env\nservices: {}\n")
check("an x- fragment is refused before a service uses it", len(found) == 1, found)
found = audit_text(
    a="services:\n  web:\n    env_file: ../web/settings.env\n",
    b="services:\n  job:\n    env_file: [../web/settings.env]\n",
)
check(
    "one env file used by two services is refused",
    len(found) == 1 and "job, web" in found[0],
    found,
)
found = audit_text(
    a="services:\n  web:\n    env_file: ../web/settings.env\n",
    overlay="services:\n  web:\n    env_file: ../web/settings.env\n",
)
check("a service and its overlay may share the service's own file", not found, found)
found = audit_text(
    a="include:\n  - path: b.yaml\n    env_file: ../.env\nservices: {}\n", b="services: {}\n"
)
check("include's env_file only interpolates and is allowed", not found, found)

sys.stdout.write("repository\n")
found = audit.violations(audit.compose_files())
check("no compose file hands out a shared dotenv", not found, f"{len(found)} finding(s)")


def env_map(service: dict) -> dict[str, str | None]:
    """`environment` as a mapping; None marks a name without a value."""
    env = service.get("environment") or {}
    if isinstance(env, dict):
        return {str(k): None if v is None else str(v) for k, v in env.items()}
    pairs = (str(item).partition("=") for item in env)
    return {key: value if sep else None for key, sep, value in pairs}


def defaulted(**defaults: str) -> dict[str, str | None]:
    return {name: f"${{{name}:-{default}}}" for name, default in defaults.items()}


def passed_through(*names: str) -> dict[str, str | None]:
    return dict.fromkeys(names)


# On in deploy/desired-env.lkal, off in the code: compose carries neither value.
KNOWLEDGE_HOME_FLAGS = (
    "KNOWLEDGE_HOME_ENABLE_PAGE",
    "KNOWLEDGE_HOME_ENABLE_TRACKING",
    "KNOWLEDGE_HOME_ENABLE_PROJECTION_V2",
    "KNOWLEDGE_HOME_ROLLOUT_PERCENTAGE",
    "KNOWLEDGE_HOME_ENABLE_LENS",
    "KNOWLEDGE_HOME_ENABLE_STREAM_UPDATES",
    "KNOWLEDGE_HOME_ENABLE_SUPERSEDE_UX",
)
DEPLOYMENT = defaulted(DEPLOYMENT_ENV="development")
GO_BINARY = defaulted(APP_ENV="development") | DEPLOYMENT
OTLP = defaulted(OTEL_EXPORTER_OTLP_PROTOCOL="http/protobuf")

# Read from the host dotenv, with the code's own default, or None for a bare name.
READS: dict[str, dict[str, str | None]] = {
    "alt-frontend-sv": {},
    "alt-backend": GO_BINARY
    | passed_through(*KNOWLEDGE_HOME_FLAGS)
    | defaulted(
        KNOWLEDGE_HOME_ALLOWED_USER_IDS="",
        MEILISEARCH_HOST="http://meilisearch:7700",
        IMAGE_PROXY_ENABLED="true",
    ),
    "alt-harvester": GO_BINARY | defaulted(IMAGE_PROXY_ENABLED="true"),
    "alt-notifier": GO_BINARY,
    "alt-data-hub": GO_BINARY,
    "news-creator": DEPLOYMENT
    | OTLP
    | defaulted(LLM_TIMEOUT_SECONDS="300")
    | passed_through("HF_TOKEN"),
    "pre-processor": DEPLOYMENT,
    "pre-processor-sidecar": {},
    "recap-worker": OTLP
    | defaulted(
        RECAP_GENRE_REFINE_ENABLED="false",
        RECAP_GENRE_REFINE_ROLLOUT_PERCENT="100",
        RECAP_SUBGENRE_MAX_DOCS_PER_GENRE="200",
        RECAP_SUBGENRE_TARGET_DOCS_PER_SUBGENRE="50",
        RECAP_SUBGENRE_MAX_K="10",
        RECAP_CLUSTERING_GENRE_TIMEOUT_SECS="1500",
        TAG_GENERATOR_BASE_URL="http://tag-generator:9400",
    )
    | passed_through("RECAP_DB_DSN", "HF_TOKEN"),
    "recap-subworker": DEPLOYMENT | OTLP,
    "dashboard": passed_through("RECAP_DB_DSN"),
    "search-indexer": DEPLOYMENT,
    "tag-generator": DEPLOYMENT | OTLP | passed_through("HF_TOKEN"),
}

services = production_services()
sys.stdout.write("every variable a service reads is named for it\n")
for name, reads in READS.items():
    env = env_map(services[name])
    wrong = sorted(k for k, v in reads.items() if k not in env or env[k] != v)
    check(f"{name} is given the {len(reads)} variable(s) it reads", not wrong, wrong)

sys.stdout.write("credentials reach only the service that reads them\n")
CREDENTIAL = re.compile(r"(PASSWORD|SECRET|TOKEN|_KEY|DSN)$")
for name, reads in READS.items():
    held = {
        key
        for key, value in env_map(services[name]).items()
        if any(CREDENTIAL.search(v) for v in [key, *re.findall(r"\$\{(\w+)", value or "")])
    }
    allowed = {key for key in reads if CREDENTIAL.search(key)}
    check(f"{name} holds {sorted(allowed) or 'no credential'}", held == allowed, sorted(held))

BACKEND = "alt-backend/app/"
SOURCES = {
    "alt-frontend-sv": "alt-frontend-sv/",
    "alt-backend": BACKEND,
    "alt-harvester": BACKEND,
    "alt-notifier": BACKEND,
    "alt-data-hub": BACKEND,
    "news-creator": "news-creator/app/",
    "pre-processor": "pre-processor/app/",
    "pre-processor-sidecar": "pre-processor-sidecar/app/",
    "recap-worker": "recap-worker/recap-worker/",
    "recap-subworker": "recap-subworker/recap_subworker/",
    "dashboard": "dashboard/",
    "search-indexer": "search-indexer/app/",
    "tag-generator": "tag-generator/app/",
}
CODE = re.compile(r"\.(go|py|rs|ts|js|svelte)$")
NOT_SHIPPED = re.compile(
    r"(^|/)(tests?|__tests__|e2e|testdata|mocks|scripts|benches|examples)/"
    r"|_test\.go$|/(test_[^/]*|conftest)\.py$|\.(test|spec|config)\.[jt]s$"
)
GENERATED = {"node_modules", ".venv", "target", "build", "dist", ".svelte-kit", "__pycache__"}
NAME_IN_CODE = re.compile(r"""["'`]([A-Z][A-Z0-9_]+)["'`]|\benv\.([A-Z][A-Z0-9_]+)""")


def shipped_files(source: str) -> Iterator[pathlib.Path]:
    for folder, subfolders, names in (ROOT / source).walk():
        subfolders[:] = [name for name in subfolders if name not in GENERATED]
        for name in names:
            path = (folder / name).relative_to(ROOT).as_posix()
            if CODE.search(path) and not NOT_SHIPPED.search(path):
                yield ROOT / path


# Names in the source that have no effect in that container.
ALT_DB = ("DB_HOST", "DB_NAME", "DB_PASSWORD", "DB_PORT", "DB_USER")
UNUSED_PROJECTOR = tuple(
    f"KNOWLEDGE_HOME_PROJECTOR_{suffix}"
    for suffix in (
        "BATCH_SIZE",
        "DIRECT_DB_HOST",
        "DIRECT_DB_PORT",
        "NOTIFY_CHANNEL",
        "POLL_INTERVAL",
        "TIMEOUT",
    )
)
BACKEND_ONLY = (
    *KNOWLEDGE_HOME_FLAGS,
    "KNOWLEDGE_HOME_ALLOWED_USER_IDS",
    "ADMIN_MONITOR_CACHE_TTL",
    "ADMIN_MONITOR_ENABLED",
    "ADMIN_MONITOR_PROMETHEUS_URL",
    "ADMIN_MONITOR_QUERY_TIMEOUT",
    "ADMIN_MONITOR_RATE_LIMIT_BURST",
    "ADMIN_MONITOR_RATE_LIMIT_RPS",
    "ADMIN_MONITOR_STREAM_INTERVAL",
    "MEILISEARCH_HOST",
    "TRUSTED_PROXY_CIDRS",
)
PROJECTOR = dict.fromkeys(UNUSED_PROJECTOR, "validated, but this module runs no projector")
SHARED_CONFIG = PROJECTOR | dict.fromkeys(
    BACKEND_ONLY, "in the shared config struct, used only by cmd/backend"
)
NO_ALT_DB = dict.fromkeys(ALT_DB, "only cmd/datahub opens alt-db")
NOTIFIER_ONLY = {"VAPID_SUBJECT": "only cmd/notifier sends Web Push"}
WITHOUT_EFFECT: dict[str, dict[str, str]] = {
    "alt-backend": PROJECTOR | NO_ALT_DB | NOTIFIER_ONLY,
    "alt-harvester": SHARED_CONFIG | NO_ALT_DB | NOTIFIER_ONLY,
    "alt-notifier": SHARED_CONFIG | NO_ALT_DB,
    "alt-data-hub": SHARED_CONFIG
    | NOTIFIER_ONLY
    | {"DB_PASSWORD": "DB_PASSWORD_FILE is read first"},
    "pre-processor": dict.fromkeys(ALT_DB, "read with a PP_ prefix, which compose declares"),
    "pre-processor-sidecar": {
        "PRE_PROCESSOR_SIDECAR_DB_PASSWORD": "PRE_PROCESSOR_SIDECAR_DB_PASSWORD_FILE is read first"
    },
    "recap-worker": {"RECAP_DB_PASSWORD": "RECAP_DB_PASSWORD_FILE is read first"},
    "dashboard": {"RECAP_DB_PASSWORD": "RECAP_DB_PASSWORD_FILE is read first"},
    "recap-subworker": {
        "OLLAMA_EMBED_MODEL": "compose passes it as RECAP_SUBWORKER_OLLAMA_EMBED_MODEL",
        "OLLAMA_EMBED_URL": "compose passes it as RECAP_SUBWORKER_OLLAMA_EMBED_URL",
    },
    "search-indexer": {"MEILISEARCH_API_KEY": "MEILISEARCH_API_KEY_FILE is read first"},
}

sys.stdout.write("every template variable the source names is passed or known to have no effect\n")
documented = {
    row.partition("=")[0]
    for template in (".env.example", ".env.template")
    for row in (ROOT / template).read_text(encoding="utf-8").splitlines()
    if re.match(r"[A-Za-z_]\w*=", row)
}
for name, source in SOURCES.items():
    files = list(shipped_files(source))
    named = {
        a or b for path in files for a, b in NAME_IN_CODE.findall(path.read_text(encoding="utf-8"))
    }
    check(f"{name} source is found", bool(files))
    unexplained = sorted(
        named.intersection(documented)
        .difference(env_map(services[name]))
        .difference(WITHOUT_EFFECT.get(name, {}))
    )
    check(f"{name} is not missing a documented variable", not unexplained, unexplained)

sys.stdout.write("development and load-test stacks\n")
dev = load_yaml(ROOT / "compose" / "dev.yaml")["services"]
missing = sorted(
    {*BACKEND_ONLY, "APP_ENV", "IMAGE_PROXY_ENABLED"}.difference(env_map(dev["alt-backend"]))
)
check("the dev alt-backend keeps its settings", not missing, missing)
check(
    "the dev migrate keeps its baseline version",
    "MIGRATE_BASELINE_VERSION" in env_map(dev["migrate"]),
)
perf = env_map(load_yaml(ROOT / "compose" / "perf.yaml")["services"]["alt-perf"])
missing = sorted(
    {
        "PERF_TEST_EMAIL",
        "PERF_TEST_PASSWORD",
        "TEST_EMAIL",
        "TEST_PASSWORD",
        "TEST_USER",
    }.difference(perf)
)
check("alt-perf keeps its login", not missing, missing)

sys.stdout.write(f"\n{RESULTS.passed} passed, {RESULTS.failed} failed\n")
sys.exit(1 if RESULTS.failed else 0)
