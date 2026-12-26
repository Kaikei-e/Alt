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
import unittest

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


class SloDashboardWindowTests(unittest.TestCase):
    def setUp(self) -> None:
        self.dashboard = json.loads(SLO_DASHBOARD.read_text(encoding="utf-8"))
        self.panels_by_id = {p["id"]: p for p in self.dashboard["panels"] if "id" in p}

    def test_no_panel_claims_30d_in_title_or_sql(self) -> None:
        for panel in self.dashboard["panels"]:
            title = panel.get("title", "")
            self.assertNotIn("30d", title.lower(), f"panel {panel.get('id')} title claims 30d")
            self.assertNotIn("30 day", title.lower(), f"panel {panel.get('id')} title claims 30 day")
            for target in panel.get("targets") or []:
                sql = target.get("rawSql", "")
                self.assertNotIn(
                    "INTERVAL 30 DAY",
                    sql.upper(),
                    f"panel {panel.get('id')} queries INTERVAL 30 DAY over 1-day TTL tables",
                )

    def test_windowed_panels_use_24h_matching_clickhouse_ttl(self) -> None:
        for panel_id in sorted(WINDOWED_PANEL_IDS):
            panel = self.panels_by_id[panel_id]
            title = panel.get("title", "")
            self.assertIn("24h", title, f"panel {panel_id} title should show 24h window")
            sqls = [t.get("rawSql", "") for t in panel.get("targets") or []]
            self.assertTrue(
                any("INTERVAL 24 HOUR" in s.upper() for s in sqls),
                f"panel {panel_id} query should use INTERVAL 24 HOUR",
            )
            desc = panel.get("description", "").lower()
            self.assertTrue(
                "1-day ttl" in desc or "1 day ttl" in desc,
                f"panel {panel_id} description should note 1-day ClickHouse TTL",
            )

    def test_clickhouse_retention_is_not_raised(self) -> None:
        text = CH_TTL_MIGRATION.read_text(encoding="utf-8")
        self.assertIn("ALTER TABLE http_logs MODIFY TTL timestamp + INTERVAL 1 DAY DELETE;", text)
        self.assertIn("ALTER TABLE otel_traces MODIFY TTL Timestamp + INTERVAL 1 DAY DELETE;", text)


class RecapGenreAlertRulesTests(unittest.TestCase):
    def test_alert_files_are_valid_and_free_of_dead_recap_tag_rules(self) -> None:
        for path in RECAP_ALERT_FILES:
            doc = yaml.safe_load(path.read_text(encoding="utf-8"))
            self.assertIsInstance(doc, dict, f"{path} must be a YAML mapping")
            self.assertEqual(doc.get("apiVersion"), 1, f"{path} must keep apiVersion: 1")
            groups = doc.get("groups")
            self.assertIsInstance(groups, list, f"{path} groups must be a list")
            for group in groups:
                for rule in group.get("rules") or []:
                    uid = rule.get("uid", "")
                    self.assertNotIn(uid, DEAD_RULE_UIDS, f"{path} still defines dead rule {uid}")
                    for item in rule.get("data") or []:
                        expr = str((item.get("model") or {}).get("expr", ""))
                        for metric in UNEMITTED_METRICS:
                            self.assertNotIn(
                                metric,
                                expr,
                                f"{path} rule {uid} still queries unemitted metric {metric}",
                            )

    def test_prometheus_does_not_scrape_grafana(self) -> None:
        prom = yaml.safe_load(PROMETHEUS_CONFIG.read_text(encoding="utf-8"))
        jobs = [j.get("job_name", "") for j in prom.get("scrape_configs") or []]
        self.assertNotIn(
            "grafana",
            jobs,
            "grafana scrape job exists now; consider adding a failed-notification alert",
        )


if __name__ == "__main__":
    suite = unittest.defaultTestLoader.loadTestsFromModule(sys.modules[__name__])
    result = unittest.TextTestRunner(verbosity=2).run(suite)
    sys.exit(0 if result.wasSuccessful() else 1)
