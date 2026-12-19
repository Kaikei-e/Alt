#!/usr/bin/env python3
"""Pin ADR-001092: every Pact file hitting DataHubService must name provider alt-data-hub.

Scans all four Pact directories published by scripts/pact-check.sh and fails if:
  1. Any pact file whose interactions invoke `/services.datahub.v1.DataHubService/...`
     declares provider `alt-backend` (or anything other than `alt-data-hub`).
  2. Any of the four migrated consumers (pre-processor, recap-worker,
     search-indexer, tag-generator) lacks a `*-alt-data-hub.json` pact file
     covering DataHubService.
  3. recap-worker's `alt-data-hub` pact is missing any of its six DataHubService
     procedures (the four migrated from alt-backend plus the two existing ones).
  4. The legitimate BFF pact `pacts/alt-butterfly-facade-alt-backend.json` is
     missing or hits DataHubService.

Run:
    python3 scripts/tests/test-pact-datahub-provider.py
"""

from __future__ import annotations

import json
import pathlib
import sys

ROOT = pathlib.Path(__file__).resolve().parents[2]
PACT_DIRS = (
    ROOT / "pacts",
    ROOT / "alt-backend" / "pacts",
    ROOT / "rag-orchestrator" / "pacts",
    ROOT / "altctl" / "pacts",
)
DATAHUB_PREFIX = "/services.datahub.v1.DataHubService/"
MIGRATED_CONSUMERS = (
    "pre-processor",
    "recap-worker",
    "search-indexer",
    "tag-generator",
)
RECAP_WORKER_REQUIRED_PROCS = (
    f"{DATAHUB_PREFIX}ListRecapArticles",
    f"{DATAHUB_PREFIX}BatchGetTagsByArticleIDs",
    f"{DATAHUB_PREFIX}ListFeedsInWindow",
    f"{DATAHUB_PREFIX}GetAllReadFeedIDs",
    f"{DATAHUB_PREFIX}EnqueueNotification",
    f"{DATAHUB_PREFIX}BatchGetArticlesByIDs",
)


def _audit_pact_file(
    path: pathlib.Path,
    datahub_by_consumer: dict[str, set[str]],
    failures: list[str],
) -> bool:
    rel = path.relative_to(ROOT).as_posix()
    doc = json.loads(path.read_text(encoding="utf-8"))
    consumer = doc.get("consumer", {}).get("name", "")
    provider = doc.get("provider", {}).get("name", "")
    paths = {
        interaction.get("request", {}).get("path", "")
        for interaction in doc.get("interactions", [])
        if isinstance(interaction, dict)
    }
    datahub_paths = {p for p in paths if p.startswith(DATAHUB_PREFIX)}

    if datahub_paths and provider != "alt-data-hub":
        failures.append(
            f"{rel}: hits DataHubService ({len(datahub_paths)} proc(s)) "
            f"but names provider {provider!r} instead of 'alt-data-hub'"
        )

    if datahub_paths and provider == "alt-data-hub":
        datahub_by_consumer.setdefault(consumer, set()).update(datahub_paths)

    if rel == "pacts/alt-butterfly-facade-alt-backend.json":
        if provider != "alt-backend":
            failures.append(f"{rel}: expected provider 'alt-backend', got {provider!r}")
        if datahub_paths:
            failures.append(f"{rel}: unexpected DataHubService paths {sorted(datahub_paths)}")
        return True
    return False


def main() -> int:
    failures: list[str] = []
    datahub_by_consumer: dict[str, set[str]] = {}
    bff_seen = False

    pact_files = sorted(p for d in PACT_DIRS if d.is_dir() for p in d.glob("*.json"))
    if not pact_files:
        sys.stderr.write("FAIL: no pact JSON files found\n")
        return 1

    for path in pact_files:
        if _audit_pact_file(path, datahub_by_consumer, failures):
            bff_seen = True

    failures.extend(
        f"missing alt-data-hub pact for migrated consumer {consumer!r} "
        f"(expected pacts/{consumer}-alt-data-hub.json)"
        for consumer in MIGRATED_CONSUMERS
        if consumer not in datahub_by_consumer
    )

    recap_procs = datahub_by_consumer.get("recap-worker", set())
    missing_recap = [p for p in RECAP_WORKER_REQUIRED_PROCS if p not in recap_procs]
    if missing_recap:
        failures.append(
            "pacts/recap-worker-alt-data-hub.json is missing migrated procedures: "
            + ", ".join(missing_recap)
        )

    if not bff_seen:
        failures.append(
            "missing legitimate alt-backend pact pacts/alt-butterfly-facade-alt-backend.json"
        )

    if failures:
        sys.stdout.write("FAIL: DataHubService Pact provider audit failed:\n")
        for item in failures:
            sys.stdout.write(f"  - {item}\n")
        return 1

    sys.stdout.write(
        f"PASS: all DataHubService pacts across {len(pact_files)} pact files name provider 'alt-data-hub'\n"
    )
    return 0


if __name__ == "__main__":
    sys.exit(main())
