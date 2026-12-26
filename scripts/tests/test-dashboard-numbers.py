#!/usr/bin/env python3
"""Contract tests for dashboard numbers, retention honesty, and alert metric hygiene.

Checks:
  B. observability/grafana/dashboards/slo-overview.json does not claim a 30d
     window over ClickHouse tables with 1-day TTL (http_logs, otel_traces).
  C. recap-genre-rules.yaml (both copies) does not contain the dead
     recap-tag-* rules referencing unemitted metrics, and prometheus.yml
     remains explicit about whether Grafana is scraped.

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
PROMETHEUS_CONFIG = ROOT / "observability/prometheus/prometheus.yml"
CH_TTL_MIGRATION = ROOT / "clickhouse/migrations/007_update_ttl_1day.sql"

WINDOWED_PANEL_IDS = {1, 2, 3, 5, 6}
DEAD_RULE_UIDS = {"recap-tag-payload-missing-high", "recap-tag-graph-inactive"}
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


def _check_clickhouse_retention_unchanged() -> None:
    text = CH_TTL_MIGRATION.read_text(encoding="utf-8")
    assert "ALTER TABLE http_logs MODIFY TTL timestamp + INTERVAL 1 DAY DELETE;" in text
    assert "ALTER TABLE otel_traces MODIFY TTL Timestamp + INTERVAL 1 DAY DELETE;" in text


def _check_recap_genre_alert_rules() -> None:
    for path in RECAP_ALERT_FILES:
        doc = yaml.safe_load(path.read_text(encoding="utf-8"))
        assert isinstance(doc, dict), f"{path} must be a YAML mapping"
        assert doc.get("apiVersion") == 1, f"{path} must keep apiVersion: 1"
        groups = doc.get("groups")
        assert isinstance(groups, list), f"{path} groups must be a list"
        for group in groups:
            for rule in group.get("rules") or []:
                uid = rule.get("uid", "")
                assert uid not in DEAD_RULE_UIDS, f"{path} still defines dead rule {uid}"
                for item in rule.get("data") or []:
                    expr = str((item.get("model") or {}).get("expr", ""))
                    for metric in UNEMITTED_METRICS:
                        assert metric not in expr, (
                            f"{path} rule {uid} still queries unemitted metric {metric}"
                        )


def _check_prometheus_does_not_scrape_grafana() -> None:
    prom = yaml.safe_load(PROMETHEUS_CONFIG.read_text(encoding="utf-8"))
    jobs = [j.get("job_name", "") for j in prom.get("scrape_configs") or []]
    assert "grafana" not in jobs, (
        "grafana scrape job exists now; consider adding a failed-notification alert"
    )


def main() -> int:
    checks = (
        ("no panel claims 30d in title or SQL", _check_no_panel_claims_30d),
        ("windowed panels use 24h matching ClickHouse TTL", _check_windowed_panels_use_24h),
        ("ClickHouse retention is not raised", _check_clickhouse_retention_unchanged),
        ("recap-genre alert files free of dead recap-tag rules", _check_recap_genre_alert_rules),
        ("Prometheus does not scrape Grafana", _check_prometheus_does_not_scrape_grafana),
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
