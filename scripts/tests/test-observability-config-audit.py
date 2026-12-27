#!/usr/bin/env python3
"""Tests for scripts/observability-config-audit.py file attachments.

Wave 1 moved prometheus.yml / alertmanager.yml / grafana.ini from short-syntax
bind mounts onto Compose `configs:`. The structural audit must treat a
configs: attachment as a real source→target mapping and still fail when the
source name, file: path, or container target is wrong — not merely when the
service exists.

Run:
    python3 scripts/tests/test-observability-config-audit.py
"""

from __future__ import annotations

import copy
import importlib.util
import pathlib
import sys
import tempfile
import textwrap
from collections.abc import Callable

import yaml

ROOT = pathlib.Path(__file__).resolve().parents[2]
SCRIPTS = ROOT / "scripts"
sys.path.insert(0, str(SCRIPTS))

spec = importlib.util.spec_from_file_location(
    "obs_audit", SCRIPTS / "observability-config-audit.py"
)
assert spec is not None
assert spec.loader is not None
audit = importlib.util.module_from_spec(spec)
spec.loader.exec_module(audit)

PKI_INPROCESS_PARENT_COUNT = 17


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


def reset_audit() -> None:
    audit.errors.clear()
    audit.warnings.clear()


def write_tree(
    host: pathlib.Path, compose_body: str, *, am: bool = True, prom: bool = True
) -> None:
    (host / "compose").mkdir(parents=True, exist_ok=True)
    (host / "observability" / "alertmanager").mkdir(parents=True, exist_ok=True)
    (host / "observability" / "prometheus").mkdir(parents=True, exist_ok=True)
    (host / "observability" / "grafana").mkdir(parents=True, exist_ok=True)
    (host / "compose" / "observability.yaml").write_text(
        textwrap.dedent(compose_body), encoding="utf-8"
    )
    if am:
        (host / "observability" / "alertmanager" / "alertmanager.yml").write_text(
            "route:\n  receiver: null\nreceivers:\n  - name: null\n",
            encoding="utf-8",
        )
    if prom:
        (host / "observability" / "prometheus" / "prometheus.yml").write_text(
            textwrap.dedent(
                """\
                alerting:
                  alertmanagers:
                    - static_configs:
                        - targets: ["alertmanager:9093"]
                """
            ),
            encoding="utf-8",
        )


CONFIGS_COMPOSE = """\
services:
  alertmanager:
    image: prom/alertmanager:v0.28.1
    volumes:
      - alertmanager_data:/alertmanager
    configs:
      - source: alertmanager_yml
        target: /etc/alertmanager/alertmanager.yml
configs:
  alertmanager_yml:
    file: ../observability/alertmanager/alertmanager.yml
volumes:
  alertmanager_data:
"""

BIND_COMPOSE = """\
services:
  alertmanager:
    image: prom/alertmanager:v0.28.1
    volumes:
      - ../observability/alertmanager/alertmanager.yml:/etc/alertmanager/alertmanager.yml:ro
"""

sys.stdout.write("parse_file_attachments\n")

with tempfile.TemporaryDirectory() as tmp:
    host = pathlib.Path(tmp)
    write_tree(host, CONFIGS_COMPOSE)
    compose = str(host / "compose" / "observability.yaml")
    mounts = audit.parse_mounts(compose)
    am = mounts.get("alertmanager") or []
    check(
        "configs: attachment is collected as a host→container mapping",
        any(
            pathlib.Path(src).name == "alertmanager.yml"
            and dest == "/etc/alertmanager/alertmanager.yml"
            for src, dest in am
        ),
    )
    check(
        "named volume is not treated as a file attachment",
        all("alertmanager_data" not in src for src, _ in am),
    )
    host_cfg = audit.container_to_host("/etc/alertmanager/alertmanager.yml", am)
    check(
        "container_to_host resolves configs: target to the file: source",
        host_cfg is not None
        and pathlib.Path(host_cfg).resolve()
        == (host / "observability/alertmanager/alertmanager.yml").resolve(),
    )

with tempfile.TemporaryDirectory() as tmp:
    host = pathlib.Path(tmp)
    write_tree(host, BIND_COMPOSE)
    mounts = audit.parse_mounts(str(host / "compose" / "observability.yaml"))
    host_cfg = audit.container_to_host(
        "/etc/alertmanager/alertmanager.yml", mounts.get("alertmanager") or []
    )
    check(
        "short-syntax bind mount is still a valid attachment",
        host_cfg is not None
        and pathlib.Path(host_cfg).resolve()
        == (host / "observability/alertmanager/alertmanager.yml").resolve(),
    )

sys.stdout.write("audit_alertmanager\n")

with tempfile.TemporaryDirectory() as tmp:
    host = pathlib.Path(tmp)
    write_tree(host, CONFIGS_COMPOSE)
    reset_audit()
    mounts = audit.parse_mounts(str(host / "compose" / "observability.yaml"))
    present = audit.audit_alertmanager(str(host), mounts)
    check("configs: with matching source and target is clean", present and not audit.errors)

with tempfile.TemporaryDirectory() as tmp:
    host = pathlib.Path(tmp)
    write_tree(
        host,
        """\
        services:
          alertmanager:
            configs:
              - source: alertmanager_yml
                target: /etc/alertmanager/wrong.yml
        configs:
          alertmanager_yml:
            file: ../observability/alertmanager/alertmanager.yml
        """,
    )
    reset_audit()
    mounts = audit.parse_mounts(str(host / "compose" / "observability.yaml"))
    audit.audit_alertmanager(str(host), mounts)
    check(
        "wrong configs: target is a violation",
        any(
            "alertmanager.yml" in e and "/etc/alertmanager/alertmanager.yml" in e
            for e in audit.errors
        ),
    )

with tempfile.TemporaryDirectory() as tmp:
    host = pathlib.Path(tmp)
    write_tree(
        host,
        """\
        services:
          alertmanager:
            configs:
              - source: alertmanager_yml
                target: /etc/alertmanager/alertmanager.yml
        configs:
          alertmanager_yml:
            file: ../observability/alertmanager/other.yml
        """,
    )
    (host / "observability" / "alertmanager" / "other.yml").write_text("x\n", encoding="utf-8")
    reset_audit()
    mounts = audit.parse_mounts(str(host / "compose" / "observability.yaml"))
    audit.audit_alertmanager(str(host), mounts)
    check(
        "configs: file: pointing at a different path is a violation",
        any("alertmanager.yml" in e for e in audit.errors),
    )

with tempfile.TemporaryDirectory() as tmp:
    host = pathlib.Path(tmp)
    write_tree(
        host,
        """\
        services:
          alertmanager:
            volumes:
              - alertmanager_data:/alertmanager
        volumes:
          alertmanager_data:
        """,
    )
    reset_audit()
    mounts = audit.parse_mounts(str(host / "compose" / "observability.yaml"))
    audit.audit_alertmanager(str(host), mounts)
    check(
        "service without configs: or bind of the yml is a violation",
        any("alertmanager.yml" in e for e in audit.errors),
    )

with tempfile.TemporaryDirectory() as tmp:
    host = pathlib.Path(tmp)
    write_tree(host, BIND_COMPOSE)
    reset_audit()
    mounts = audit.parse_mounts(str(host / "compose" / "observability.yaml"))
    present = audit.audit_alertmanager(str(host), mounts)
    check("legacy short-syntax bind of the yml is still clean", present and not audit.errors)

sys.stdout.write("production\n")
reset_audit()
prod_compose = str(ROOT / "compose" / "observability.yaml")
prod_mounts = audit.parse_mounts(prod_compose)
am_host = audit.container_to_host(
    "/etc/alertmanager/alertmanager.yml", prod_mounts.get("alertmanager") or []
)
prom_host = audit.container_to_host(
    "/etc/prometheus/prometheus.yml", prod_mounts.get("prometheus") or []
)
grafana_host = audit.container_to_host("/etc/grafana/grafana.ini", prod_mounts.get("grafana") or [])
check(
    "production alertmanager attaches observability/alertmanager/alertmanager.yml",
    am_host is not None
    and pathlib.Path(am_host).resolve()
    == (ROOT / "observability/alertmanager/alertmanager.yml").resolve(),
)
check(
    "production prometheus attaches observability/prometheus/prometheus.yml",
    prom_host is not None
    and pathlib.Path(prom_host).resolve()
    == (ROOT / "observability/prometheus/prometheus.yml").resolve(),
)
check(
    "production grafana attaches observability/grafana/grafana.ini",
    grafana_host is not None
    and pathlib.Path(grafana_host).resolve()
    == (ROOT / "observability/grafana/grafana.ini").resolve(),
)
reset_audit()
audit.audit_alertmanager(str(ROOT), prod_mounts)
check("production audit_alertmanager is clean", not audit.errors)

sys.stdout.write("pki ops YAML surface\n")

prom = audit.load_yaml(str(ROOT / "observability/prometheus/prometheus.yml"))
rules = audit.load_yaml(str(ROOT / "observability/prometheus/rules/pki-agent-alerts.yml"))
check(
    "production PKI ops surface is clean",
    audit.audit_pki_ops_surface(prom, rules) == [],
)

omitted = copy.deepcopy(prom)
removed = False
for job in omitted.get("scrape_configs") or []:
    for block in job.get("static_configs") or []:
        targets = block.get("targets") or []
        if "news-creator:9110" in targets:
            targets.remove("news-creator:9110")
            removed = True
omit_v = audit.audit_pki_ops_surface(omitted, rules)
check("omitting one :9110 target is a violation", removed)
check(
    "omitting news-creator:9110 is detected",
    any("news-creator:9110" in v for v in omit_v),
)

sidecar = copy.deepcopy(prom)
scrape = sidecar.setdefault("scrape_configs", [])
scrape.append(
    {
        "job_name": "pki-agent",
        "metrics_path": "/metrics",
        "static_configs": [{"targets": ["pki-agent-news-creator:9510"]}],
    }
)
sidecar_v = audit.audit_pki_ops_surface(sidecar, rules)
check(
    "a leftover pki-agent scrape job is detected",
    any("pki-agent" in v for v in sidecar_v),
)

wrong_path = copy.deepcopy(prom)
for job in wrong_path.get("scrape_configs") or []:
    for block in job.get("static_configs") or []:
        if "auth-hub:9110" in (block.get("targets") or []):
            job["metrics_path"] = "/metrics/prometheus"
path_v = audit.audit_pki_ops_surface(wrong_path, rules)
check(
    "wrong metrics_path on a :9110 job is detected",
    any("metrics_path" in v for v in path_v),
)

no_absent = copy.deepcopy(rules)
for group in no_absent.get("groups") or []:
    for rule in group.get("rules") or []:
        if rule.get("alert") == "PkiEnrollmentWorkloadMetricsAbsent":
            rule["expr"] = 'absent(pki_enrollment_healthy{subject="alt-backend"})'
absent_v = audit.audit_pki_ops_surface(prom, no_absent)
check(
    "dropping an absent() subject is detected",
    any("missing=" in v and "news-creator" in v for v in absent_v),
)

comment_cfg = {
    "scrape_configs": [
        {
            "job_name": "prometheus",
            "static_configs": [{"targets": ["prometheus:9090"]}],
        }
    ]
}
comment_v = audit.audit_pki_ops_surface(comment_cfg, rules)
check(
    "a scrape graph without :9110 jobs cannot satisfy the 17-parent pin",
    any("missing alt-backend:9110" in v for v in comment_v),
)

check(
    "knowledge-sovereign, recap-evaluator, and mq-hub are pinned in-process parents",
    {"knowledge-sovereign", "recap-evaluator", "mq-hub"} <= set(audit.PKI_INPROCESS_PARENTS)
    and len(audit.PKI_INPROCESS_PARENTS) == PKI_INPROCESS_PARENT_COUNT,
)
check(
    "knowledge-sovereign's :9110 job is distinct from its :9501 app job",
    audit.PKI_OPS_JOBS["knowledge-sovereign"] == "knowledge-sovereign-ops",
)
check(
    "mq-hub's :9110 job is distinct from its :9500 app job",
    audit.PKI_OPS_JOBS["mq-hub"] == "mq-hub-ops",
)
fleet14 = copy.deepcopy(rules)
for group in fleet14.get("groups") or []:
    for rule in group.get("rules") or []:
        if rule.get("alert") == "PkiEnrollmentFleetIncomplete":
            rule["expr"] = rule["expr"].replace("!= 17", "!= 14")
check(
    "a fleet pin that still says 14 is detected",
    any("exactly 17" in v for v in audit.audit_pki_ops_surface(prom, fleet14)),
)

sys.stdout.write("grafana alerting\n")

GRAFANA_DOC = yaml.safe_load(
    """
contactPoints:
  - name: am
    receivers:
      - type: prometheus-alertmanager
        settings: {url: "http://alertmanager:9093"}
policies:
  - {receiver: am, group_interval: 1m, repeat_interval: 28m}
groups:
  - rules:
      - uid: log-rule
        condition: C
        labels: {stack: logs}
        data:
          - refId: A
            relativeTimeRange: {from: 300, to: 0}
            model:
              rawSql: |
                SELECT ServiceName, countIf(SeverityNumber >= 17) / count() AS ratio
                FROM otel_logs GROUP BY ServiceName
          - refId: C
            model: {type: threshold, conditions: [{evaluator: {params: [5], type: gt}}]}
      - uid: metric-rule
        condition: C
        labels: {stack: backup}
        data:
          - refId: A
            relativeTimeRange: {from: 604800, to: 0}
            model: {expr: up}
          - refId: C
            model: {type: threshold, conditions: [{evaluator: {params: [1], type: lt}}]}
"""
)
GRAFANA_PROM = {
    "alerting": {"alertmanagers": [{"static_configs": [{"targets": ["alertmanager:9093"]}]}]}
}
GRAFANA_AM = {"global": {"resolve_timeout": "1h"}}


def grafana_violations(mutate: Callable[[dict, dict, dict], object]) -> list[str]:
    doc = copy.deepcopy(GRAFANA_DOC)
    log_rule, metric_rule = doc["groups"][0]["rules"]
    mutate(doc, log_rule, metric_rule)
    return audit.audit_grafana_alerting([doc], GRAFANA_PROM, GRAFANA_AM)


def set_sql(rule: dict, sql: str) -> None:
    rule["data"][0]["model"]["rawSql"] = sql


check("a routed, evaluable rule set is clean", grafana_violations(lambda *_: None) == [])
for name, needle, mutate in (
    (
        "no notification policy at all is a violation",
        "nobody is told",
        lambda doc, *_: doc.pop("policies"),
    ),
    (
        "a policy whose contact point is not Alertmanager is a violation",
        "nobody is told",
        lambda doc, *_: doc["contactPoints"][0]["receivers"][0].update(type="email"),
    ),
    (
        "an Alertmanager Prometheus does not use is a violation",
        "nobody is told",
        lambda doc, *_: doc["contactPoints"][0]["receivers"][0]["settings"].update(
            url="http://elsewhere:9093"
        ),
    ),
    (
        "re-sending slower than resolve_timeout is a violation",
        "resolve_timeout",
        lambda doc, *_: doc["policies"][0].update(repeat_interval="59m"),
    ),
    (
        "re-sending every few minutes is a violation",
        "open connection",
        lambda doc, *_: doc["policies"][0].update(repeat_interval="3m"),
    ),
    (
        "three numeric columns are a violation",
        "exactly one numeric column",
        lambda _, rule, __: set_sql(rule, "SELECT s, countIf(a, b), count(), sum(c) FROM t"),
    ),
    (
        "matching the severity spelling is a violation",
        "SeverityNumber",
        lambda _, rule, __: set_sql(rule, "SELECT count() FROM t WHERE SeverityText = 'Fatal'"),
    ),
    (
        "an 8 day range query is a violation",
        "11,000 points",
        lambda _, __, rule: rule["data"][0]["relativeTimeRange"].update({"from": 691200}),
    ),
    (
        "a limit on a reduce condition is a violation",
        "ignores its evaluator",
        lambda _, rule, __: rule["data"][1]["model"].update(type="reduce"),
    ),
    (
        "a rule without a stack label is a violation",
        "inhibits it",
        lambda _, rule, __: rule["labels"].pop("stack"),
    ),
):
    found = grafana_violations(mutate)
    check(name, len(found) == 1 and needle in found[0])


def make_instant(_: dict, __: dict, rule: dict) -> None:
    rule["data"][0]["relativeTimeRange"]["from"] = 691200
    rule["data"][0]["model"]["instant"] = True


check("an instant query may look back 8 days", grafana_violations(make_instant) == [])

with tempfile.TemporaryDirectory() as root:
    nested = pathlib.Path(root) / audit.GRAFANA_PROVISIONING_DIR / "alerting" / "team"
    nested.mkdir(parents=True)
    (nested / "new-rules.yml").write_text("groups: [{name: from-yml}]\n")
    loaded = audit.load_grafana_alerting(root)
check(
    "rules in a .yml file or a subfolder are audited",
    [group["name"] for doc in loaded for group in doc["groups"]] == ["from-yml"],
)

prod_violations = audit.audit_grafana_alerting(
    audit.load_grafana_alerting(str(ROOT)),
    audit.load_yaml(str(ROOT / "observability/prometheus/prometheus.yml")),
    audit.load_yaml(str(ROOT / "observability/alertmanager/alertmanager.yml")),
)
check("production Grafana alerts can all reach the operator", prod_violations == [])
for violation in prod_violations:
    sys.stdout.write(f"        {violation}\n")

sys.stdout.write(f"\n{RESULTS.passed} passed, {RESULTS.failed} failed\n")
sys.exit(1 if RESULTS.failed else 0)
