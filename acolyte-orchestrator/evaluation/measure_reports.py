"""Measure stored Acolyte reports with the deterministic quality metrics.

Input is either a JSONL export (file or ``-`` for stdin) or a live read-only
database connection. The export is produced by the SELECT that
``--print-export-sql`` prints, so a host that only reaches the database
through ``docker exec`` can run::

    uv run python -m evaluation.measure_reports --print-export-sql \\
      | docker exec -i acolyte-db sh -c 'psql -U "$POSTGRES_USER" -d "$POSTGRES_DB" -At -f -' \\
      | uv run python -m evaluation.measure_reports --input - --output result.json

By default every report is measured as published: each section at
``report_sections.current_version``. ``--version N`` measures report version N
and needs the ``--print-export-sql --history`` export: a section's version at N
is the number of ``section:<key>`` change items with ``version_no <= N``. That
mapping is only trusted for a report whose change-item count equals every
section's current version; other reports, and reports whose current version is
below N, are skipped and listed under ``metadata.skipped``. ``--dsn`` (or
``ACOLYTE_DB_DSN`` with ``--from-db``) reads the same rows over a read-only
connection. No model or inference service is called.
"""

from __future__ import annotations

import argparse
import json
import os
import sys
from collections.abc import Iterable, Sequence
from contextlib import AbstractContextManager
from dataclasses import dataclass
from datetime import UTC, datetime
from pathlib import Path
from typing import Any, LiteralString, Protocol, TextIO

import psycopg

from acolyte.domain.report_quality import SectionText
from evaluation.metrics import ReportQualityMetrics, report_quality_metrics
from evaluation.run_eval import aggregate_quality


class _Cursor(Protocol):
    def execute(self, query: LiteralString) -> object: ...
    def fetchall(self) -> Sequence[Any]: ...


class ReadOnlyConnection(Protocol):
    """The part of a psycopg connection the export read uses."""

    @property
    def read_only(self) -> bool | None: ...

    @read_only.setter
    def read_only(self, value: bool | None) -> None: ...

    def cursor(self) -> AbstractContextManager[_Cursor]: ...


@dataclass(frozen=True)
class StoredReport:
    report_id: str
    request: str
    version: int
    sections: tuple[SectionText, ...]


@dataclass(frozen=True)
class SkippedReport:
    report_id: str
    reason: str


@dataclass(frozen=True)
class LoadResult:
    reports: list[StoredReport]
    skipped: list[SkippedReport]


class VersionSelectionError(ValueError):
    """Raised when ``--version`` is asked of input that carries no section history."""

    @classmethod
    def no_history(cls, report_id: str) -> VersionSelectionError:
        return cls(f"report {report_id}: input has no section history, --version needs the --history export")


_EXPORT_SQL = (
    "SELECT json_build_object('report_id', r.report_id::text, 'request', b.topic, 'version', "
    "r.current_version, 'sections', (SELECT json_agg(json_build_object('section_key', s.section_key, "
    "'body', v.body, 'citation_count', coalesce(jsonb_array_length(v.citations_jsonb), 0)) ORDER BY "
    "s.display_order) FROM report_sections s JOIN report_section_versions v ON v.report_id = s.report_id "
    "AND v.section_key = s.section_key AND v.version_no = s.current_version WHERE s.report_id = "
    "r.report_id))::text FROM reports r LEFT JOIN report_briefs b ON b.report_id = r.report_id WHERE "
    "r.current_version > 0 AND EXISTS (SELECT 1 FROM report_sections s WHERE s.report_id = r.report_id) "
    "ORDER BY r.created_at"
)

_EXPORT_HISTORY_SQL = (
    "SELECT json_build_object('report_id', r.report_id::text, 'request', b.topic, 'current_version', "
    "r.current_version, 'sections', (SELECT coalesce(json_agg(json_build_object('section_key', "
    "s.section_key, 'current_version', s.current_version, 'display_order', s.display_order) ORDER BY "
    "s.display_order), '[]'::json) FROM report_sections s WHERE s.report_id = r.report_id), "
    "'change_items', (SELECT coalesce(json_agg(json_build_object('version_no', c.version_no, "
    "'field_name', c.field_name)), '[]'::json) FROM report_change_items c WHERE c.report_id = "
    "r.report_id), 'section_versions', (SELECT coalesce(json_agg(json_build_object('section_key', "
    "v.section_key, 'version_no', v.version_no, 'display_order', s.display_order, 'body', v.body, "
    "'citation_count', coalesce(jsonb_array_length(v.citations_jsonb), 0)) ORDER BY s.display_order, "
    "v.version_no), '[]'::json) FROM report_sections s JOIN report_section_versions v ON v.report_id = "
    "s.report_id AND v.section_key = s.section_key WHERE s.report_id = r.report_id))::text FROM reports "
    "r LEFT JOIN report_briefs b ON b.report_id = r.report_id WHERE r.current_version > 0 AND EXISTS "
    "(SELECT 1 FROM report_sections s WHERE s.report_id = r.report_id) ORDER BY r.created_at"
)


def export_sql(*, history: bool = False) -> LiteralString:
    """One SELECT returning one JSON document per report.

    The default export carries only the bodies GetReport shows (each section at
    ``report_sections.current_version``). ``history=True`` adds every section
    version and the change items, which ``--version`` needs.
    """
    return _EXPORT_HISTORY_SQL if history else _EXPORT_SQL


def _section_text(entry: dict[str, Any], key: str) -> SectionText:
    count = entry.get("citation_count")
    return SectionText(key=key, body=str(entry.get("body") or ""), citation_count=None if count is None else int(count))


def _change_item_count(change_items: list[dict[str, Any]], section_key: str, up_to_version: int) -> int:
    """Each section bump is recorded as one ``section:<key>`` change item."""
    field = f"section:{section_key}"
    return sum(1 for item in change_items if item["field_name"] == field and int(item["version_no"]) <= up_to_version)


def _history_skip_reason(
    current: int, sections_meta: list[dict[str, Any]], items: list[dict[str, Any]], version: int | None
) -> str | None:
    if not sections_meta:
        return "no sections"
    if current < 1:
        return "no current version"
    if version is None:
        return None
    if version < 1 or version > current:
        return f"current version {current} cannot provide requested version {version}"
    for meta in sections_meta:
        key = str(meta["section_key"])
        counted = _change_item_count(items, key, current)
        if counted != int(meta["current_version"]):
            return f"section {key}: {counted} change items but section version {meta['current_version']}"
    return None


def _snapshot_from_history(raw: dict[str, Any], version: int | None) -> StoredReport | SkippedReport:
    report_id = str(raw["report_id"])
    current = int(raw.get("current_version") or 0)
    sections_meta = sorted(raw.get("sections") or [], key=lambda m: int(m.get("display_order") or 0))
    items = raw.get("change_items") or []
    reason = _history_skip_reason(current, sections_meta, items, version)
    if reason is not None:
        return SkippedReport(report_id, reason)
    versions = raw.get("section_versions") or []
    target = current if version is None else version
    sections: list[SectionText] = []
    for meta in sections_meta:
        key = str(meta["section_key"])
        wanted = int(meta["current_version"]) if version is None else _change_item_count(items, key, target)
        if wanted == 0:
            continue
        match = next((v for v in versions if v["section_key"] == key and int(v["version_no"]) == wanted), None)
        if match is None:
            return SkippedReport(report_id, f"section {key}: no stored body for version {wanted}")
        sections.append(_section_text(match, key))
    if not sections:
        return SkippedReport(report_id, "no sections at the requested version")
    return StoredReport(report_id, str(raw.get("request") or ""), target, tuple(sections))


def _snapshot_from_flat(raw: dict[str, Any]) -> StoredReport | SkippedReport:
    report_id = str(raw["report_id"])
    sections = tuple(_section_text(s, str(s["section_key"])) for s in raw.get("sections") or [])
    if not sections:
        return SkippedReport(report_id, "no sections")
    version = int(raw.get("version") or 0)
    if version < 1:
        return SkippedReport(report_id, "no current version")
    return StoredReport(report_id, str(raw.get("request") or ""), version, sections)


def load_reports(lines: Iterable[str], version: int | None = None) -> LoadResult:
    """Parse export lines. A report that cannot be measured is skipped with a reason, never fatal."""
    reports: list[StoredReport] = []
    skipped: list[SkippedReport] = []
    for line in lines:
        if not line.strip():
            continue
        raw = json.loads(line)
        has_history = "section_versions" in raw
        if version is not None and not has_history:
            raise VersionSelectionError.no_history(str(raw["report_id"]))
        snapshot = _snapshot_from_history(raw, version) if has_history else _snapshot_from_flat(raw)
        if isinstance(snapshot, StoredReport):
            reports.append(snapshot)
        else:
            skipped.append(snapshot)
    return LoadResult(reports, skipped)


def fetch_reports(conn: ReadOnlyConnection, version: int | None) -> LoadResult:
    conn.read_only = True
    with conn.cursor() as cur:
        cur.execute(export_sql(history=version is not None))
        rows = cur.fetchall()
    return load_reports((str(row[0]) for row in rows), version)


def measure(reports: list[StoredReport]) -> dict[str, Any]:
    results = [
        {
            "report_id": report.report_id,
            "version": report.version,
            "quality": report_quality_metrics(list(report.sections), report.request).as_dict(),
        }
        for report in reports
    ]
    return {
        "results": results,
        "summary": {"cases": len(results), "quality": aggregate_quality([r["quality"] for r in results])},
    }


def _to_tsv(payload: dict[str, Any]) -> str:
    names = ReportQualityMetrics.metric_names()
    rows = ["\t".join(["report_id", "version", *names])]
    for result in payload["results"]:
        cells = [str(result["report_id"]), str(result["version"])]
        cells.extend("" if result["quality"][n] is None else str(result["quality"][n]) for n in names)
        rows.append("\t".join(cells))
    return "\n".join(rows)


def _read_input(source: str, version: int | None) -> LoadResult:
    if source == "-":
        return load_reports(sys.stdin, version)
    stream: TextIO
    with Path(source).open(encoding="utf-8") as stream:
        return load_reports(stream, version)


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(description="Measure stored Acolyte reports with deterministic quality metrics")
    parser.add_argument("--input", help="JSONL export file, or - for stdin")
    parser.add_argument("--dsn", help="PostgreSQL DSN of the acolyte database (read-only SELECT)")
    parser.add_argument("--from-db", action="store_true", help="read the DSN from ACOLYTE_DB_DSN")
    parser.add_argument(
        "--version", type=int, help="measure the report as of this report version (default: each report's current)"
    )
    parser.add_argument("--print-export-sql", action="store_true", help="print the export SELECT and exit")
    parser.add_argument(
        "--history", action="store_true", help="with --print-export-sql: the export that --version needs"
    )
    parser.add_argument("--format", choices=["json", "tsv"], default="json")
    parser.add_argument("--output", default="-", help="output path (default: stdout)")
    args = parser.parse_args(argv)

    if args.print_export_sql:
        sys.stdout.write(export_sql(history=args.history) + "\n")
        return 0

    dsn = args.dsn or (os.environ.get("ACOLYTE_DB_DSN", "") if args.from_db else "")
    if bool(args.input) == bool(dsn):
        parser.error("give exactly one of --input or --dsn/--from-db")

    try:
        if args.input:
            loaded = _read_input(args.input, args.version)
            source = "jsonl"
        else:
            with psycopg.connect(dsn) as conn:
                loaded = fetch_reports(conn, args.version)
            source = "db"
    except VersionSelectionError as exc:
        parser.error(str(exc))

    payload = measure(loaded.reports)
    payload["metadata"] = {
        "source": source,
        "version": args.version,
        "skipped": [{"report_id": item.report_id, "reason": item.reason} for item in loaded.skipped],
        "generated_at": datetime.now(UTC).isoformat(),
    }
    text = _to_tsv(payload) if args.format == "tsv" else json.dumps(payload, ensure_ascii=False, indent=2)
    if args.output == "-":
        sys.stdout.write(text + "\n")
    else:
        Path(args.output).write_text(text + "\n", encoding="utf-8")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
