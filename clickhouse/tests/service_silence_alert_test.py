#!/usr/bin/env python3
"""Runs the "service went silent" Grafana rule against synthetic logs (needs Docker).

    python3 clickhouse/tests/service_silence_alert_test.py
"""

from __future__ import annotations

import operator
import os
import pathlib
import subprocess
import sys

import yaml

ROOT = pathlib.Path(__file__).resolve().parents[2]
RULES = ROOT / "observability/grafana/provisioning/alerting/rask-system-rules.yaml"
IMAGE = os.environ.get("CLICKHOUSE_IMAGE", "clickhouse/clickhouse-server:25.9")

SCHEMA = """
CREATE TABLE otel_logs (Timestamp DateTime64(9, 'UTC'), ServiceName LowCardinality(String))
  ENGINE = MergeTree ORDER BY Timestamp;
CREATE TABLE logs (timestamp DateTime64(3, 'UTC'), service_name LowCardinality(String))
  ENGINE = MergeTree ORDER BY timestamp;
"""

# The longest silence each service showed on a normal day, in minutes.
NORMAL_SILENCE = {
    ("logs", "alt-data-hub"): 1,
    ("logs", "alt-harvester"): 58,
    ("logs", "dashboard"): 1,
    ("logs", "news-creator"): 1,
    ("logs", "news-creator-backend"): 30,
    ("logs", "pre-processor"): 5,
    ("logs", "rag-orchestrator"): 15,
    ("logs", "recap-evaluator"): 1,
    ("logs", "recap-subworker"): 1,
    ("logs", "recap-worker"): 5,
    ("logs", "search-indexer"): 5,
    ("logs", "tag-generator"): 1,
    ("otel_logs", "acolyte-orchestrator"): 1,
    ("otel_logs", "alt-data-hub"): 1,
    ("otel_logs", "alt-harvester"): 58,
    ("otel_logs", "news-creator"): 30,
    ("otel_logs", "pre-processor"): 5,
    ("otel_logs", "rag-orchestrator"): 15,
    ("otel_logs", "search-indexer"): 5,
    ("otel_logs", "tag-generator"): 5,
    # Writes only when something happens, so its silence means nothing.
    ("logs", "mq-hub"): 955,
}


def _rule() -> tuple[str, float, str]:
    doc = yaml.safe_load(RULES.read_text(encoding="utf-8"))
    rule = next(
        r for g in doc["groups"] for r in g["rules"] if r["uid"] == "rask-service-no-logs"
    )
    by_ref = {q["refId"]: q["model"] for q in rule["data"]}
    evaluator = by_ref["C"]["conditions"][0]["evaluator"]
    return by_ref["A"]["rawSql"], float(evaluator["params"][0]), evaluator["type"]


def _firing(silence: dict[tuple[str, str], int | None]) -> set[tuple[str, str]]:
    """The series past the threshold when each service's last log is that many minutes old."""
    sql, limit, comparison = _rule()
    script = SCHEMA
    for (table, service), minutes in silence.items():
        if minutes is not None:
            script += (
                f"INSERT INTO {table} VALUES (now() - INTERVAL {minutes} MINUTE, '{service}');\n"
            )
    script += f"{sql.rstrip().rstrip(';')}\nFORMAT TSVWithNames;\n"
    out = subprocess.run(
        ["docker", "run", "--rm", "-i", "--memory", "1g", "--network", "none", "--entrypoint"]
        + ["clickhouse", IMAGE, "local", "--multiquery"],
        input=script,
        capture_output=True,
        text=True,
        check=True,
    ).stdout.splitlines()
    names = out[0].split("\t")
    rows = [dict(zip(names, line.split("\t"), strict=True)) for line in out[1:]]
    value = next(n for n in names if n not in {"service_name", "log_table"})
    return {
        (row.get("log_table", "otel_logs"), row["service_name"])
        for row in rows
        if {"gt": operator.gt, "lt": operator.lt}[comparison](float(row[value]), limit)
    }


def main() -> int:
    failed = 0
    for name, change, expected in (
        ("everybody writes as usual", {}, set()),
        (
            "one service has been silent for hours",
            {("logs", "recap-worker"): 240},
            {("logs", "recap-worker")},
        ),
        (
            "one service has written nothing all day",
            {("otel_logs", "tag-generator"): None},
            {("otel_logs", "tag-generator")},
        ),
        (
            "only the OTLP path of a service broke",
            {("otel_logs", "alt-harvester"): 240},
            {("otel_logs", "alt-harvester")},
        ),
        (
            "nothing arrives from anybody",
            dict.fromkeys(NORMAL_SILENCE),
            set(NORMAL_SILENCE) - {("logs", "mq-hub")},
        ),
    ):
        got = _firing(NORMAL_SILENCE | change)
        ok = got == expected
        failed += not ok
        sys.stdout.write(f"{'PASS' if ok else 'FAIL'}  {name}\n")
        if not ok:
            sys.stdout.write(f"      expected {sorted(expected)}\n      got      {sorted(got)}\n")
    return 1 if failed else 0


if __name__ == "__main__":
    raise SystemExit(main())
