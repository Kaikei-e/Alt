#!/usr/bin/env python3
"""Checks that dashboards and Grafana alert files say what their data can support.

Run:
    python3 scripts/tests/test-dashboard-numbers.py
"""

from __future__ import annotations

import json
import pathlib
import sys

import yaml

ROOT = pathlib.Path(__file__).resolve().parents[2]

SLO_DASHBOARD = ROOT / "observability/grafana/dashboards/slo-overview.json"
RECAP_ALERT_FILES = (
    ROOT / "observability/alerts/recap-genre-rules.yaml",
    ROOT / "observability/grafana/provisioning/alerting/recap-genre-rules.yaml",
)
EDGE_DASHBOARD = ROOT / "observability/grafana/dashboards/nginx-metrics.json"
GOLDEN_DASHBOARD = ROOT / "observability/grafana/dashboards/golden-signals.json"
PROVISIONED = ROOT / "observability/grafana/provisioning/alerting"

WINDOWED_PANEL_IDS = {1, 2, 3, 5, 6}
DEAD_RULE_UIDS = {"recap-tag-payload-missing-high", "recap-tag-graph-inactive"}
DROPPED_RULES = {
    PROVISIONED / "recap-genre-rules.yaml": DEAD_RULE_UIDS,
    PROVISIONED / "knowledge-home-slo-rules.yaml": {
        "kh-availability-burn-elevated",
        "kh-availability-burn-high",
        "kh-degraded-response-high",
        "kh-empty-response-high",
        "kh-freshness-critical",
        "kh-freshness-stale",
        "kh-malformed-why-high",
        "kh-stream-disconnect-surge",
        "kh-tracking-failure-high",
    },
}
UNEMITTED_METRICS = (
    "recap_genre_tag_missing_ratio",
    "recap_genre_coarse_assignments_total",
)


def _check_no_panel_claims_30d() -> None:
    dashboard = json.loads(SLO_DASHBOARD.read_text(encoding="utf-8"))
    for panel in dashboard["panels"]:
        title = panel.get("title", "")
        assert "30d" not in title.lower(), f"panel {panel.get('id')} title claims 30d"
        assert "30 day" not in title.lower(), f"panel {panel.get('id')} title claims 30 day"
        for target in panel.get("targets") or []:
            sql = target.get("rawSql", "")
            assert "INTERVAL 30 DAY" not in sql.upper(), (
                f"panel {panel.get('id')} queries INTERVAL 30 DAY over 1-day TTL tables"
            )


def _check_windowed_panels_use_24h() -> None:
    dashboard = json.loads(SLO_DASHBOARD.read_text(encoding="utf-8"))
    panels_by_id = {p["id"]: p for p in dashboard["panels"] if "id" in p}
    for panel_id in sorted(WINDOWED_PANEL_IDS):
        panel = panels_by_id[panel_id]
        title = panel.get("title", "")
        assert "24h" in title, f"panel {panel_id} title should show 24h window"
        sqls = [t.get("rawSql", "") for t in panel.get("targets") or []]
        assert any("INTERVAL 24 HOUR" in s.upper() for s in sqls), (
            f"panel {panel_id} query should use INTERVAL 24 HOUR"
        )
        desc = panel.get("description", "").lower()
        assert "1-day ttl" in desc or "1 day ttl" in desc, (
            f"panel {panel_id} description should note 1-day ClickHouse TTL"
        )


def _check_latency_panels_measure_edge_requests() -> None:
    for path in (SLO_DASHBOARD, GOLDEN_DASHBOARD):
        for panel in json.loads(path.read_text(encoding="utf-8"))["panels"]:
            for target in panel.get("targets") or []:
                sql = target.get("rawSql", "")
                if "FROM otel_traces" in sql and "Duration / 1000000" in sql:
                    assert "ServiceName = 'plecto' AND SpanKind = 'SERVER'" in sql, (
                        f"{path.name} panel {panel.get('id')} mixes health checks and internal spans into the latency"
                    )


def _check_otel_logs_time_column() -> None:
    for panel in json.loads(GOLDEN_DASHBOARD.read_text(encoding="utf-8"))["panels"]:
        for target in panel.get("targets") or []:
            sql = target.get("rawSql", "")
            if "FROM otel_logs" in sql:
                assert "(timestamp)" not in sql, f"otel_logs has no column timestamp: {sql}"


def _check_edge_dashboard_reads_what_plecto_reports() -> None:
    dashboard = json.loads(EDGE_DASHBOARD.read_text(encoding="utf-8"))
    for panel in dashboard["panels"]:
        for target in panel.get("targets") or []:
            query = target.get("expr") or target.get("rawSql") or ""
            assert "nginx_" not in query, f"panel {panel['id']} asks for an nginx metric: {query}"
            assert "response_size" not in query, (
                f"panel {panel['id']} shows a response size that no log line carries"
            )
    exprs = [t["expr"] for p in dashboard["panels"] for t in p.get("targets") or [] if "expr" in t]
    assert any("plecto_requests_total" in expr for expr in exprs), "no panel reads the edge"


def _check_dropped_rules_are_deleted() -> None:
    for path, uids in DROPPED_RULES.items():
        doc = yaml.safe_load(path.read_text(encoding="utf-8"))
        deleted = {rule["uid"] for rule in doc.get("deleteRules") or []}
        assert uids <= deleted, (
            f"{path.name}: Grafana keeps {sorted(uids - deleted)} in its database"
        )


def _check_recap_genre_alert_rules() -> None:
    for path in RECAP_ALERT_FILES:
        doc = yaml.safe_load(path.read_text(encoding="utf-8"))
        assert isinstance(doc, dict), f"{path} must be a YAML mapping"
        assert doc.get("apiVersion") == 1, f"{path} must keep apiVersion: 1"
        for group in doc.get("groups") or []:
            for rule in group.get("rules") or []:
                uid = rule.get("uid", "")
                assert uid not in DEAD_RULE_UIDS, f"{path} still defines dead rule {uid}"
                for item in rule.get("data") or []:
                    expr = str((item.get("model") or {}).get("expr", ""))
                    for metric in UNEMITTED_METRICS:
                        assert metric not in expr, (
                            f"{path} rule {uid} still queries unemitted metric {metric}"
                        )


def main() -> int:
    checks = (
        ("no panel claims 30d in title or SQL", _check_no_panel_claims_30d),
        ("windowed panels use 24h matching ClickHouse TTL", _check_windowed_panels_use_24h),
        (
            "latency panels measure requests at the edge",
            _check_latency_panels_measure_edge_requests,
        ),
        ("otel_logs panels use its time column", _check_otel_logs_time_column),
        ("edge panels read what Plecto reports", _check_edge_dashboard_reads_what_plecto_reports),
        ("recap-genre alert files free of dead recap-tag rules", _check_recap_genre_alert_rules),
        ("rules dropped from the files are deleted in Grafana", _check_dropped_rules_are_deleted),
    )
    failed = 0
    for name, fn in checks:
        try:
            fn()
            sys.stdout.write(f"  PASS  {name}\n")
        except AssertionError as exc:
            sys.stdout.write(f"  FAIL  {name}: {exc}\n")
            failed += 1
    sys.stdout.write(f"{len(checks) - failed} passed, {failed} failed\n")
    return 1 if failed else 0


if __name__ == "__main__":
    sys.exit(main())
