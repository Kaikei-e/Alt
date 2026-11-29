"""Stored-report measurement CLI, aggregation and before/after comparison on synthetic data."""

from __future__ import annotations

import io
import json
from pathlib import Path
from typing import Any, LiteralString

import pytest

from acolyte.domain.report_quality import SectionText
from evaluation import compare, measure_reports, run_eval
from evaluation.dataset import EvalCase
from evaluation.metrics import ReportQualityMetrics

FOOTER = "\n\n---\nSources:\n[S1] Example Source A\n"
REQUEST = "半導体業界におけるサンプル社の新型チップ戦略について"
BOILERPLATE_PARAGRAPH = "サンプル社の出荷は増加している[S1]。この動向は市場の変化を示唆している[S1]。"
PLAIN_PARAGRAPH = "新しい物流拠点の稼働により、地方の配送時間は平均で半日短縮される見通しである[S2][S3]。"
FIRST_DRAFT = "最初の版の本文であり、三十文字を超える長さを持つ、比較の対象になる段落である[S1]。"
RERUN_DRAFT = "再実行された版の本文であり、三十文字を超える長さを持つ、別の段落である[S2]。"
UNPUBLISHED_DRAFT = "公開されていない版の本文であり、三十文字を超える長さを持つ、別の段落である[S3]。"
EXEC_V2 = "要約を二度目に書き直した版であり、三十文字を超える長さを持つ段落である[S1]。"
SECOND_VERSION = 2
FAILED_RERUN_VERSION = 4
THIRD_SECTION_VERSION = 3
CURRENT_VERSION = 3
REPORT_COUNT = 2
MAX_PARAGRAPHS = 2
SMALL_SAMPLE = 2
LARGE_SAMPLE = 4
WORST_SOURCE_COUNT = 4
EXPECTED_UNIQUE_SOURCES_PLAIN = 2
NEUTRAL_PARAGRAPH_MAX = 18


def _flat(report_id: str, paragraphs: list[str], version: int = 2) -> dict[str, Any]:
    return {
        "report_id": report_id,
        "request": REQUEST,
        "version": version,
        "sections": [
            {"section_key": "analysis", "body": "\n\n".join(paragraphs) + FOOTER, "citation_count": len(paragraphs)}
        ],
    }


def _version(key: str, version_no: int, order: int, text: str) -> dict[str, Any]:
    return {
        "section_key": key,
        "version_no": version_no,
        "display_order": order,
        "body": text + FOOTER,
        "citation_count": 1,
    }


def _history(report_id: str = "r1") -> dict[str, Any]:
    """Report v1 writes three sections; v2 reruns analysis only; v3 reruns the summary only."""
    items = [{"version_no": 1, "field_name": f"section:{k}"} for k in ("executive_summary", "analysis", "conclusion")]
    items += [
        {"version_no": 2, "field_name": "section:analysis"},
        {"version_no": 3, "field_name": "section:executive_summary"},
    ]
    return {
        "report_id": report_id,
        "request": REQUEST,
        "current_version": 3,
        "sections": [
            {"section_key": "executive_summary", "current_version": 2, "display_order": 0},
            {"section_key": "analysis", "current_version": 2, "display_order": 1},
            {"section_key": "conclusion", "current_version": 1, "display_order": 2},
        ],
        "change_items": items,
        "section_versions": [
            _version("executive_summary", 1, 0, FIRST_DRAFT),
            _version("executive_summary", 2, 0, EXEC_V2),
            _version("analysis", 1, 1, FIRST_DRAFT),
            _version("analysis", 2, 1, RERUN_DRAFT),
            _version("conclusion", 1, 2, PLAIN_PARAGRAPH),
        ],
    }


def _jsonl(*records: dict[str, Any]) -> str:
    return "\n".join(json.dumps(r, ensure_ascii=False) for r in records) + "\n"


def _bodies(report: measure_reports.StoredReport) -> dict[str, str]:
    return {s.key: s.body.removesuffix(FOOTER) for s in report.sections}


def test_load_reports_parses_flat_jsonl_and_skips_blank_lines() -> None:
    reports = measure_reports.load_reports(io.StringIO(_jsonl(_flat("r1", [PLAIN_PARAGRAPH])) + "\n")).reports
    assert [r.report_id for r in reports] == ["r1"]
    assert reports[0].request == REQUEST
    assert reports[0].version == SECOND_VERSION
    assert reports[0].sections[0].citation_count == 1


def test_load_reports_tolerates_missing_request_and_null_citation_count() -> None:
    record = {
        "report_id": "r1",
        "request": None,
        "version": 1,
        "sections": [{"section_key": "a", "body": "x", "citation_count": None}],
    }
    report = measure_reports.load_reports(io.StringIO(_jsonl(record))).reports[0]
    assert report.request == ""
    assert report.sections[0].citation_count is None


def test_reports_without_sections_or_version_are_skipped() -> None:
    empty = {"report_id": "r0", "request": REQUEST, "version": 0, "sections": []}
    no_version = _flat("r2", [PLAIN_PARAGRAPH], version=0)
    history_empty = {**_history("r3"), "section_versions": [], "change_items": []}
    result = measure_reports.load_reports(
        io.StringIO(_jsonl(empty, no_version, history_empty, _flat("r4", [PLAIN_PARAGRAPH])))
    )
    assert [r.report_id for r in result.reports] == ["r4"]
    assert {item.report_id for item in result.skipped} == {"r0", "r2", "r3"}
    assert all(item.reason for item in result.skipped)


class TestVersionMapping:
    def test_default_is_the_current_version_of_each_section(self) -> None:
        report = measure_reports.load_reports([json.dumps(_history())]).reports[0]
        assert report.version == CURRENT_VERSION
        assert _bodies(report) == {"executive_summary": EXEC_V2, "analysis": RERUN_DRAFT, "conclusion": PLAIN_PARAGRAPH}

    def test_a_rerun_of_one_section_leaves_the_others_at_their_earlier_version(self) -> None:
        report = measure_reports.load_reports([json.dumps(_history())], version=2).reports[0]
        assert report.version == SECOND_VERSION
        assert _bodies(report) == {
            "executive_summary": FIRST_DRAFT,
            "analysis": RERUN_DRAFT,
            "conclusion": PLAIN_PARAGRAPH,
        }

    def test_first_version_gets_the_first_draft_of_every_section(self) -> None:
        report = measure_reports.load_reports([json.dumps(_history())], version=1).reports[0]
        assert report.version == 1
        assert _bodies(report) == {
            "executive_summary": FIRST_DRAFT,
            "analysis": FIRST_DRAFT,
            "conclusion": PLAIN_PARAGRAPH,
        }

    def test_sections_keep_display_order(self) -> None:
        report = measure_reports.load_reports([json.dumps(_history())]).reports[0]
        assert [s.key for s in report.sections] == ["executive_summary", "analysis", "conclusion"]

    @pytest.mark.parametrize("version", [0, 4])
    def test_versions_outside_the_history_are_skipped_with_a_reason(self, version: int) -> None:
        result = measure_reports.load_reports([json.dumps(_history())], version=version)
        assert result.reports == []
        assert [item.report_id for item in result.skipped] == ["r1"]
        assert str(version) in result.skipped[0].reason

    def test_a_section_that_did_not_exist_yet_is_left_out(self) -> None:
        record = _history()
        record["change_items"] = [i for i in record["change_items"] if i["field_name"] != "section:conclusion"] + [
            {"version_no": 2, "field_name": "section:conclusion"}
        ]
        record["section_versions"] = [v for v in record["section_versions"] if v["section_key"] != "conclusion"] + [
            _version("conclusion", 1, 2, PLAIN_PARAGRAPH)
        ]
        report = measure_reports.load_reports([json.dumps(record)], version=1).reports[0]
        assert [s.key for s in report.sections] == ["executive_summary", "analysis"]

    def test_a_missing_current_body_skips_the_report_with_a_reason(self) -> None:
        record = _history()
        record["section_versions"] = [
            v for v in record["section_versions"] if v["version_no"] != SECOND_VERSION or v["section_key"] != "analysis"
        ]
        result = measure_reports.load_reports([json.dumps(record), json.dumps(_history("r2"))])
        assert [r.report_id for r in result.reports] == ["r2"]
        assert "analysis" in result.skipped[0].reason

    def test_a_change_item_without_a_body_does_not_change_the_default_measurement(self) -> None:
        """A rerun committed the report bump and its change item, then the section write was rejected."""
        record = _history()
        record["current_version"] = 4
        record["change_items"].append({"version_no": 4, "field_name": "section:analysis"})
        report = measure_reports.load_reports([json.dumps(record)]).reports[0]
        assert report.version == FAILED_RERUN_VERSION
        assert _bodies(report)["analysis"] == RERUN_DRAFT

    def test_a_change_item_without_a_body_skips_the_version_run_for_that_report_only(self) -> None:
        record = _history()
        record["current_version"] = 4
        record["change_items"].append({"version_no": 4, "field_name": "section:analysis"})
        result = measure_reports.load_reports([json.dumps(record), json.dumps(_history("r2"))], version=2)
        assert [r.report_id for r in result.reports] == ["r2"]
        assert [item.report_id for item in result.skipped] == ["r1"]
        assert "analysis" in result.skipped[0].reason

    def test_section_versions_without_change_items_are_measured_as_published_by_default(self) -> None:
        """A finalizer retried after a mid-loop failure wrote section versions that have no change item."""
        record = _history()
        record["sections"][1]["current_version"] = THIRD_SECTION_VERSION
        record["section_versions"].append(_version("analysis", THIRD_SECTION_VERSION, 1, UNPUBLISHED_DRAFT))
        report = measure_reports.load_reports([json.dumps(record)]).reports[0]
        assert _bodies(report)["analysis"] == UNPUBLISHED_DRAFT

    def test_section_versions_without_change_items_skip_the_version_run_for_that_report_only(self) -> None:
        record = _history()
        record["sections"][1]["current_version"] = THIRD_SECTION_VERSION
        record["section_versions"].append(_version("analysis", THIRD_SECTION_VERSION, 1, UNPUBLISHED_DRAFT))
        result = measure_reports.load_reports([json.dumps(record), json.dumps(_history("r2"))], version=1)
        assert [r.report_id for r in result.reports] == ["r2"]
        assert "analysis" in result.skipped[0].reason

    def test_skipped_reports_are_listed_in_the_output_metadata(self, tmp_path: Path) -> None:
        record = _history()
        record["sections"][1]["current_version"] = THIRD_SECTION_VERSION
        record["section_versions"].append(_version("analysis", THIRD_SECTION_VERSION, 1, UNPUBLISHED_DRAFT))
        src = tmp_path / "in.jsonl"
        src.write_text(_jsonl(record, _history("r2")), encoding="utf-8")
        out = tmp_path / "out.json"
        assert measure_reports.main(["--input", str(src), "--version", "1", "--output", str(out)]) == 0
        payload = json.loads(out.read_text(encoding="utf-8"))
        assert [r["report_id"] for r in payload["results"]] == ["r2"]
        assert payload["metadata"]["skipped"][0]["report_id"] == "r1"
        assert payload["metadata"]["skipped"][0]["reason"]

    def test_flat_input_cannot_be_asked_for_a_version(self) -> None:
        with pytest.raises(measure_reports.VersionSelectionError):
            measure_reports.load_reports([json.dumps(_flat("r1", [PLAIN_PARAGRAPH]))], version=1)

    def test_main_rejects_version_for_input_without_history(self, tmp_path: Path) -> None:
        src = tmp_path / "in.jsonl"
        src.write_text(_jsonl(_flat("r1", [PLAIN_PARAGRAPH])), encoding="utf-8")
        with pytest.raises(SystemExit):
            measure_reports.main(["--input", str(src), "--version", "1"])

    def test_main_labels_rows_with_the_measured_version(self, tmp_path: Path) -> None:
        src = tmp_path / "in.jsonl"
        src.write_text(_jsonl(_history()), encoding="utf-8")
        out = tmp_path / "out.json"
        assert measure_reports.main(["--input", str(src), "--version", "2", "--output", str(out)]) == 0
        payload = json.loads(out.read_text(encoding="utf-8"))
        assert payload["results"][0]["version"] == SECOND_VERSION
        assert payload["metadata"]["version"] == SECOND_VERSION


def test_measure_returns_metrics_per_report_and_summary() -> None:
    reports = measure_reports.load_reports(
        io.StringIO(_jsonl(_flat("r1", [PLAIN_PARAGRAPH]), _flat("r2", [BOILERPLATE_PARAGRAPH, PLAIN_PARAGRAPH])))
    ).reports
    payload = measure_reports.measure(reports)
    assert [r["report_id"] for r in payload["results"]] == ["r1", "r2"]
    assert payload["results"][1]["quality"]["boilerplate_paragraph_rate"] == pytest.approx(0.5)
    quality = payload["summary"]["quality"]
    assert quality["boilerplate_paragraph_rate"]["worst"] == pytest.approx(0.5)
    assert quality["boilerplate_paragraph_rate"]["median"] == pytest.approx(0.25)
    assert payload["summary"]["cases"] == REPORT_COUNT


def test_worst_is_the_minimum_for_higher_is_better_metrics() -> None:
    reports = measure_reports.load_reports(
        io.StringIO(_jsonl(_flat("r1", [PLAIN_PARAGRAPH]), _flat("r2", [BOILERPLATE_PARAGRAPH])))
    ).reports
    quality = measure_reports.measure(reports)["summary"]["quality"]
    assert quality["unique_source_count"]["worst"] == 1
    assert quality["unique_source_count"]["median"] == pytest.approx(1.5)


def test_neutral_metrics_report_min_and_max_instead_of_worst() -> None:
    reports = measure_reports.load_reports(
        io.StringIO(_jsonl(_flat("r1", [PLAIN_PARAGRAPH]), _flat("r2", [BOILERPLATE_PARAGRAPH, PLAIN_PARAGRAPH])))
    ).reports
    entry = measure_reports.measure(reports)["summary"]["quality"]["paragraph_count"]
    assert "worst" not in entry
    assert (entry["min"], entry["max"]) == (1, MAX_PARAGRAPHS)


def test_main_reads_jsonl_file_and_writes_json(tmp_path: Path) -> None:
    src = tmp_path / "in.jsonl"
    src.write_text(_jsonl(_flat("r1", [PLAIN_PARAGRAPH])), encoding="utf-8")
    out = tmp_path / "out.json"
    assert measure_reports.main(["--input", str(src), "--output", str(out)]) == 0
    payload = json.loads(out.read_text(encoding="utf-8"))
    assert payload["results"][0]["report_id"] == "r1"
    assert payload["metadata"]["source"] == "jsonl"


def test_main_reads_stdin_and_writes_tsv(monkeypatch: pytest.MonkeyPatch, capsys: pytest.CaptureFixture[str]) -> None:
    monkeypatch.setattr("sys.stdin", io.StringIO(_jsonl(_flat("r1", [PLAIN_PARAGRAPH]))))
    assert measure_reports.main(["--input", "-", "--format", "tsv"]) == 0
    lines = capsys.readouterr().out.strip().splitlines()
    header = lines[0].split("\t")
    assert header[0] == "report_id"
    assert "opening_similarity_rate" in header
    assert lines[1].split("\t")[0] == "r1"


def test_main_requires_exactly_one_source() -> None:
    with pytest.raises(SystemExit):
        measure_reports.main([])


def _assert_read_only_select(sql: str) -> None:
    assert sql.lstrip().upper().startswith("SELECT")
    assert ";" not in sql
    assert not any(word in sql.upper() for word in ("INSERT", "UPDATE", "DELETE", "DROP", "ALTER", "TRUNCATE"))


def test_default_export_reads_only_the_published_bodies() -> None:
    sql = measure_reports.export_sql()
    _assert_read_only_select(sql)
    assert "version_no = s.current_version" in sql
    assert "report_change_items" not in sql
    assert "current_version > 0" in sql


def test_history_export_adds_change_items_and_every_section_version() -> None:
    sql = measure_reports.export_sql(history=True)
    _assert_read_only_select(sql)
    assert "report_change_items" in sql
    assert "version_no = s.current_version" not in sql
    assert "current_version > 0" in sql


def test_main_print_export_sql(capsys: pytest.CaptureFixture[str]) -> None:
    assert measure_reports.main(["--print-export-sql"]) == 0
    assert capsys.readouterr().out.strip() == measure_reports.export_sql()
    assert measure_reports.main(["--print-export-sql", "--history"]) == 0
    assert capsys.readouterr().out.strip() == measure_reports.export_sql(history=True)


class _Cursor:
    def __init__(self, rows: list[tuple[str]], log: list[str]) -> None:
        self._rows = rows
        self._log = log

    def __enter__(self) -> _Cursor:
        return self

    def __exit__(self, *exc: object) -> None:
        return None

    def execute(self, query: LiteralString) -> None:
        self._log.append(query)

    def fetchall(self) -> list[tuple[str]]:
        return self._rows


class _Conn:
    def __init__(self, rows: list[tuple[str]]) -> None:
        self.rows = rows
        self.read_only: bool | None = None
        self.log: list[str] = []

    def cursor(self) -> _Cursor:
        return _Cursor(self.rows, self.log)


def test_fetch_reports_uses_a_read_only_connection_and_only_the_default_export_select() -> None:
    conn = _Conn([(json.dumps(_flat("r1", [PLAIN_PARAGRAPH]), ensure_ascii=False),)])
    result = measure_reports.fetch_reports(conn, version=None)
    assert conn.read_only is True
    assert conn.log == [measure_reports.export_sql()]
    assert [r.report_id for r in result.reports] == ["r1"]


def test_fetch_reports_maps_the_requested_report_version_through_the_history_export() -> None:
    conn = _Conn([(json.dumps(_history("r1"), ensure_ascii=False),)])
    report = measure_reports.fetch_reports(conn, version=1).reports[0]
    assert report.version == 1
    assert _bodies(report)["analysis"] == FIRST_DRAFT
    assert conn.log == [measure_reports.export_sql(history=True)]


def test_quality_aggregation_ignores_none_values() -> None:
    summary = run_eval.aggregate_quality(
        [
            {"opening_similarity_rate": None, "style_mixed": True, "unique_source_count": 4},
            {"opening_similarity_rate": 0.5, "style_mixed": False, "unique_source_count": 6},
        ]
    )
    assert summary["opening_similarity_rate"] == {"n": 1, "median": 0.5, "mean": 0.5, "worst": 0.5}
    assert summary["style_mixed"]["mean"] == pytest.approx(0.5)
    assert summary["unique_source_count"]["worst"] == WORST_SOURCE_COUNT


def test_run_scores_the_body_under_the_requested_section_key(monkeypatch: pytest.MonkeyPatch) -> None:
    seen: list[str] = []
    real = run_eval.report_quality_metrics

    def spy(sections: list[SectionText], request: str) -> ReportQualityMetrics:
        seen.extend(section.key for section in sections)
        return real(sections, request)

    monkeypatch.setattr(run_eval, "report_quality_metrics", spy)
    case = EvalCase(topic=REQUEST, query_lang="ja", gold_source_ids=frozenset(), expected_lang_mix={})
    run_eval.run([case], lambda _c: (PLAIN_PARAGRAPH + FOOTER, {}, {}, {}), section_key="executive_summary")
    assert seen == ["executive_summary"]


def test_run_attaches_quality_metrics_to_each_case() -> None:
    case = EvalCase(topic=REQUEST, query_lang="ja", gold_source_ids=frozenset(), expected_lang_mix={})

    def generate(_case: EvalCase) -> tuple[str, dict, dict, dict]:
        return PLAIN_PARAGRAPH + FOOTER, {}, {}, {}

    results = run_eval.run([case], generate)
    assert results[0]["quality"]["unique_source_count"] == EXPECTED_UNIQUE_SOURCES_PLAIN
    assert results[0]["quality"]["cross_section_sentence_dup_rate"] is None
    assert "quality" in run_eval._aggregate(results)
    assert run_eval._aggregate([])["cases"] == 0


def _write(path: Path, payload: dict) -> str:
    path.write_text(json.dumps(payload), encoding="utf-8")
    return str(path)


def _quality(median: float, worst: float, n: int = SMALL_SAMPLE) -> dict[str, Any]:
    return {"opening_similarity_rate": {"median": median, "worst": worst, "n": n, "mean": median}}


def test_compare_prints_quality_deltas_and_sample_sizes(tmp_path: Path, capsys: pytest.CaptureFixture[str]) -> None:
    before = {"summary": {"quality": _quality(0.5, 0.8)}}
    after = {"summary": {"quality": _quality(0.2, 0.4)}}
    rc = compare.main(["--before", _write(tmp_path / "b.json", before), "--after", _write(tmp_path / "a.json", after)])
    assert rc == 0
    out = capsys.readouterr().out
    assert "median before=0.5 after=0.2" in out
    assert "n before=2 after=2" in out
    assert "WARNING" not in out
    assert "citation_precision_mean" not in out


def test_compare_warns_when_sample_sizes_differ(tmp_path: Path, capsys: pytest.CaptureFixture[str]) -> None:
    before = {"summary": {"quality": _quality(0.5, 0.8, n=SMALL_SAMPLE)}}
    after = {"summary": {"quality": _quality(0.2, 0.4, n=LARGE_SAMPLE)}}
    compare.main(["--before", _write(tmp_path / "b.json", before), "--after", _write(tmp_path / "a.json", after)])
    assert "WARNING: sample sizes differ" in capsys.readouterr().out


def test_compare_prints_min_and_max_for_neutral_metrics(tmp_path: Path, capsys: pytest.CaptureFixture[str]) -> None:
    neutral = {"paragraph_count": {"median": 12, "min": 7, "max": NEUTRAL_PARAGRAPH_MAX, "n": SMALL_SAMPLE, "mean": 12}}
    path = _write(tmp_path / "p.json", {"summary": {"quality": neutral}})
    compare.main(["--before", path, "--after", path])
    out = capsys.readouterr().out
    assert "min before=7" in out
    assert "worst" not in out


def test_compare_keeps_legacy_lines_for_run_eval_outputs(tmp_path: Path, capsys: pytest.CaptureFixture[str]) -> None:
    payload = {
        "metadata": {"dataset_sha256": "x"},
        "summary": {"citation_precision_mean": 1.0, "faithfulness_mean": None, "lang_en_share_mean": 0.5},
    }
    path = _write(tmp_path / "p.json", payload)
    assert compare.main(["--before", path, "--after", path]) == 0
    assert "citation_precision_mean: before=1.0 after=1.0 delta=0.0" in capsys.readouterr().out
