#!/usr/bin/env python3
"""Tests for scripts/compose-init-edge-audit.py.

A `service_completed_successfully` edge onto a `restart: "no"` (or
omitted, which Compose defaults to `no`) service is the PM-2026-037
shape: rolling `up --no-deps` never starts the one-shot. The allowlist
is the only thing that keeps a new edge from landing unreviewed.

YAML merge (`<<: *anchor`) plus an overriding `depends_on:` must be
visible to the parser — pki-agent sidecars use both.

Run:
    python3 scripts/tests/test-compose-init-edge-audit.py
"""

from __future__ import annotations

import importlib.util
import json
import pathlib
import sys

ROOT = pathlib.Path(__file__).resolve().parents[2]
SCRIPTS = ROOT / "scripts"
sys.path.insert(0, str(SCRIPTS))

from compose_include import production_services  # noqa: E402 - needs the sys.path entry added above

spec = importlib.util.spec_from_file_location(
    "init_edge_audit", SCRIPTS / "compose-init-edge-audit.py"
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


def check(name: str, condition: bool) -> None:
    if condition:
        sys.stdout.write(f"  PASS  {name}\n")
        RESULTS.passed += 1
    else:
        sys.stdout.write(f"  FAIL  {name}\n")
        RESULTS.failed += 1


sys.stdout.write("restart_is_no\n")
check("explicit no", audit.restart_is_no({"restart": "no"}))
check("quoted no", audit.restart_is_no({"restart": '"no"'}))
check("omitted defaults to no", audit.restart_is_no({}))
check("unless-stopped is not no", not audit.restart_is_no({"restart": "unless-stopped"}))
check("always is not no", not audit.restart_is_no({"restart": "always"}))

sys.stdout.write("init_edges\n")
SERVICES = {
    "migrate": {"restart": "no"},
    "alt-data-hub": {
        "depends_on": {
            "migrate": {"condition": "service_completed_successfully"},
            "pgbouncer": {"condition": "service_healthy"},
        }
    },
    "pgbouncer": {"restart": "always"},
    "kratos": {
        "depends_on": {
            "kratos-migrate": {"condition": "service_completed_successfully"},
        }
    },
    "kratos-migrate": {"restart": "no"},
    "running": {
        "restart": "unless-stopped",
        "depends_on": {"pgbouncer": {"condition": "service_healthy"}},
    },
}
edges = audit.init_edges(SERVICES)
check(
    "only service_completed_successfully edges onto restart-no targets",
    edges
    == [
        ("alt-data-hub", "migrate"),
        ("kratos", "kratos-migrate"),
    ],
)

sys.stdout.write("audit_init_edges\n")
allow = {"alt-data-hub -> migrate", "kratos -> kratos-migrate"}
check(
    "matching allowlist is clean",
    audit.audit_init_edges(SERVICES, allow) == [],
)
extra = audit.audit_init_edges(SERVICES, {"alt-data-hub -> migrate"})
check(
    "an unlisted edge is a violation",
    any("kratos -> kratos-migrate" in v and "unlisted" in v for v in extra),
)
stale = audit.audit_init_edges(SERVICES, allow | {"ghost -> gone"})
check(
    "a stale allowlist row is a violation",
    any("ghost -> gone" in v and "stale" in v for v in stale),
)

NO_RESTART_TARGET = {
    "migrate": {},  # omitted restart = no
    "alt-data-hub": {"depends_on": {"migrate": {"condition": "service_completed_successfully"}}},
}
check(
    "omitted restart on the SCS target still counts as a one-shot edge",
    audit.init_edges(NO_RESTART_TARGET) == [("alt-data-hub", "migrate")],
)

sys.stdout.write("production allowlist pin\n")
EXPECTED_EDGE_COUNT = 25

PROD = production_services()
PROD_EDGES = [audit.edge_key(c, t) for c, t in audit.init_edges(PROD)]
BASELINE = json.loads((SCRIPTS / "ops-surface-baseline.json").read_text(encoding="utf-8"))
ALLOW = BASELINE["init_edges_allowlist"]
EXPECTED_25 = [
    "acolyte-orchestrator -> acolyte-db-migrator",
    "acolyte-orchestrator -> step-ca-bootstrap",
    "alt-backend -> step-ca-bootstrap",
    "alt-butterfly-facade -> step-ca-bootstrap",
    "alt-data-hub -> migrate",
    "alt-data-hub -> step-ca-bootstrap",
    "alt-harvester -> step-ca-bootstrap",
    "alt-notifier -> step-ca-bootstrap",
    "auth-hub -> step-ca-bootstrap",
    "auth-token-manager -> oauth-token-init",
    "knowledge-sovereign -> knowledge-sovereign-db-migrator",
    "knowledge-sovereign -> step-ca-bootstrap",
    "kratos -> kratos-migrate",
    "mq-hub -> step-ca-bootstrap",
    "news-creator -> step-ca-bootstrap",
    "pre-processor -> pre-processor-db-migrator",
    "pre-processor -> step-ca-bootstrap",
    "pre-processor-sidecar -> oauth-token-init",
    "pre-processor-sidecar -> pre-processor-db-migrator",
    "rag-orchestrator -> step-ca-bootstrap",
    "recap-evaluator -> step-ca-bootstrap",
    "recap-subworker -> step-ca-bootstrap",
    "recap-worker -> step-ca-bootstrap",
    "search-indexer -> step-ca-bootstrap",
    "tag-generator -> step-ca-bootstrap",
]
check(
    "production has exactly 25 one-shot SCS edges (sovereign, evaluator, and mq-hub enroll in-process)",
    len(PROD_EDGES) == EXPECTED_EDGE_COUNT and len(ALLOW) == EXPECTED_EDGE_COUNT,
)
check(
    "production edges match the exact 25 allowlist pairs",
    PROD_EDGES == EXPECTED_25 and ALLOW == EXPECTED_25,
)

sys.stdout.write(f"\n{RESULTS.passed} passed, {RESULTS.failed} failed\n")
sys.exit(1 if RESULTS.failed else 0)
