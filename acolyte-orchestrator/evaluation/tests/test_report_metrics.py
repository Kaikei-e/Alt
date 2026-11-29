"""Report-level quality metrics on synthetic reports."""

from __future__ import annotations

import pytest

from acolyte.domain.report_quality import SectionText
from evaluation.metrics import ReportQualityMetrics, report_quality_metrics

FOOTER = "\n\n---\nSources:\n[S1] Example Source A\n"
REQUEST = "半導体業界におけるサンプル社の新型チップ戦略について"
LONG_REQUEST = "半導体業界におけるサンプル社の新型チップ戦略と今後の市場への影響について詳しく分析してください"
LONG_ECHO = (
    "半導体業界におけるサンプル社の新型チップ戦略と今後の市場への影響を詳しく分析すると、量産の拡大が確認できる[S1]。"
)
PARAGRAPHS_IN_CLEAN_REPORT = 2
SOURCES_IN_THREE_CITATIONS = 3
SOURCES_IN_TWO_CITATIONS = 2
PARAGRAPHS_WITH_SHORT_BLOCK = 2

P_SHIP_A = "半導体業界では、サンプル社が新型チップの量産を開始したと報じられている[S1]。需要は堅調である。この動向は市場の変化を示唆している。"
P_SHIP_B = "半導体業界では、サンプル社が次世代チップの出荷を始めたと伝えられている[S2][S3]。供給も増えている。"
P_CLIMATE = (
    "気候変動への対応として、各国が再生可能エネルギーの導入目標を引き上げている[S1]。2030年までに倍増する計画である。"
)
P_LOGISTICS = "新しい物流拠点の稼働により、地方の配送時間は平均で半日短縮される見通しである[S4]。"
P_ECHO = "半導体業界におけるサンプル社の新型チップ戦略を分析すると、量産の拡大が確認できる[S1]。"
S_DUP_A = "サンプル社は新型チップの量産を開始し、データセンター向けの出荷を大幅に増やした。"
S_DUP_B = "データセンター向けの出荷を大幅に増やすため、サンプル社は新型チップの量産に着手した。"
UNCITED = "出典のない、三十文字を超える長さの段落であり、引用を持たない文章である。"


def _sec(key: str, *paragraphs: str, count: int | None = None) -> SectionText:
    return SectionText(key=key, body="\n\n".join(paragraphs) + FOOTER, citation_count=count)


def test_clean_report_has_zero_defect_rates() -> None:
    metrics = report_quality_metrics([_sec("analysis", P_CLIMATE, P_LOGISTICS)], LONG_REQUEST)
    assert metrics.opening_similarity_rate == 0.0
    assert metrics.topic_echo_rate == 0.0
    assert metrics.intra_section_sentence_dup_rate == 0.0
    assert metrics.boilerplate_paragraph_rate == 0.0
    assert metrics.repeated_quote_count == 0
    assert metrics.paragraph_count == PARAGRAPHS_IN_CLEAN_REPORT


def test_cross_section_rate_is_undefined_for_a_single_section() -> None:
    metrics = report_quality_metrics([_sec("analysis", P_CLIMATE, P_LOGISTICS)], REQUEST)
    assert metrics.cross_section_sentence_dup_rate is None


def test_opening_similarity_counts_every_paragraph_in_a_matching_pair() -> None:
    metrics = report_quality_metrics([_sec("analysis", P_SHIP_A, P_SHIP_B, P_CLIMATE, P_LOGISTICS)], REQUEST)
    assert metrics.opening_similarity_rate == pytest.approx(0.5)


def test_topic_echo_rate() -> None:
    metrics = report_quality_metrics([_sec("analysis", LONG_ECHO, P_CLIMATE, P_LOGISTICS)], LONG_REQUEST)
    assert metrics.topic_echo_rate == pytest.approx(1 / 3)


def test_topic_echo_is_undefined_for_empty_or_short_requests() -> None:
    sections = [_sec("analysis", P_ECHO, P_CLIMATE)]
    assert report_quality_metrics(sections, "").topic_echo_rate is None
    assert report_quality_metrics(sections, "半導体").topic_echo_rate is None
    assert report_quality_metrics(sections, REQUEST).topic_echo_rate is None


def test_opening_with_the_subject_of_a_short_request_is_not_scored() -> None:
    assert report_quality_metrics([_sec("analysis", P_SHIP_A)], REQUEST).topic_echo_rate is None


def test_opening_that_only_names_the_subject_of_a_long_request_is_not_an_echo() -> None:
    assert report_quality_metrics([_sec("analysis", P_SHIP_A)], LONG_REQUEST).topic_echo_rate == 0.0


@pytest.mark.parametrize(
    ("polite", "mixed"),
    [(0, False), (1, True), (9, True), (10, False)],
)
def test_style_is_mixed_from_ten_to_ninety_percent_polite(polite: int, mixed: bool) -> None:
    sentences = ["需要は堅調です。"] * polite + ["需要は堅調である。"] * (10 - polite)
    metrics = report_quality_metrics([_sec("analysis", "".join(sentences))], REQUEST)
    assert metrics.polite_sentence_share == pytest.approx(polite / 10)
    assert metrics.style_mixed is mixed


def test_sentence_duplicate_rates_split_cross_and_intra_section() -> None:
    cross = report_quality_metrics(
        [_sec("executive_summary", S_DUP_A + P_CLIMATE), _sec("analysis", S_DUP_B + P_LOGISTICS)],
        REQUEST,
    )
    assert (cross.cross_section_sentence_dup_rate or 0) > 0
    assert cross.intra_section_sentence_dup_rate == 0.0
    intra = report_quality_metrics(
        [_sec("analysis", S_DUP_A + P_CLIMATE, S_DUP_B + P_LOGISTICS), _sec("conclusion", P_ECHO)], REQUEST
    )
    assert intra.cross_section_sentence_dup_rate == 0.0
    assert (intra.intra_section_sentence_dup_rate or 0) > 0


def test_sentence_dup_rate_counts_each_sentence_once() -> None:
    metrics = report_quality_metrics(
        [_sec("executive_summary", S_DUP_A), _sec("analysis", S_DUP_B + S_DUP_B.replace("着手した", "着手した模様だ"))],
        REQUEST,
    )
    assert metrics.cross_section_sentence_dup_rate == pytest.approx(1.0)


def test_boilerplate_rates_include_final_sentence_variant() -> None:
    metrics = report_quality_metrics([_sec("analysis", P_SHIP_A, P_CLIMATE)], REQUEST)
    assert metrics.boilerplate_paragraph_rate == pytest.approx(0.5)
    assert metrics.boilerplate_final_sentence_rate == pytest.approx(0.5)


def test_boilerplate_in_a_short_paragraph_is_counted() -> None:
    short = "対応が急務である。"
    metrics = report_quality_metrics([_sec("analysis", P_CLIMATE, short)], REQUEST)
    assert metrics.paragraph_count == PARAGRAPHS_WITH_SHORT_BLOCK
    assert metrics.comparable_paragraph_count == 1
    assert metrics.boilerplate_paragraph_rate == pytest.approx(0.5)


def test_source_metrics() -> None:
    metrics = report_quality_metrics([_sec("analysis", P_SHIP_A, P_SHIP_B, UNCITED)], REQUEST)
    assert metrics.single_source_paragraph_rate == pytest.approx(0.5)
    assert metrics.multi_source_paragraph_rate == pytest.approx(0.5)
    assert metrics.unique_source_count == SOURCES_IN_THREE_CITATIONS


def test_unique_sources_include_sources_cited_in_short_paragraphs() -> None:
    metrics = report_quality_metrics([_sec("analysis", P_CLIMATE, "短い補足[S9]。")], REQUEST)
    assert metrics.unique_source_count == SOURCES_IN_TWO_CITATIONS


def test_source_rates_are_none_without_citations() -> None:
    metrics = report_quality_metrics([_sec("analysis", UNCITED)], REQUEST)
    assert metrics.single_source_paragraph_rate is None
    assert metrics.multi_source_paragraph_rate is None
    assert metrics.unique_source_count == 0


def test_legacy_citations_count_as_sources_and_as_a_format_flag() -> None:
    metrics = report_quality_metrics(
        [_sec("analysis", "旧形式の引用を持つ、三十文字を超える長さの段落であり、記事題を示す[サンプル記事の題名]。")],
        REQUEST,
    )
    assert metrics.legacy_citation_count == 1
    assert metrics.unique_source_count == 1


def test_dates_in_brackets_are_not_sources() -> None:
    metrics = report_quality_metrics(
        [_sec("analysis", "三十文字を超える長さを持つ、日付だけが括弧に入る段落である[2026年11月]。")], REQUEST
    )
    assert metrics.unique_source_count == 0
    assert metrics.legacy_citation_count == 0


def test_numeric_sentence_rate() -> None:
    metrics = report_quality_metrics(
        [_sec("analysis", "売上は12%増えた。需要は堅調である。出荷は三倍になった。出荷台数は100万台だった。")], REQUEST
    )
    assert metrics.numeric_sentence_rate == pytest.approx(0.5)


def test_repeated_quote_count_counts_reappearances() -> None:
    quote = '（原文: "Example quote text."）'
    metrics = report_quality_metrics(
        [
            _sec("analysis", f"一つ目の段落であり、三十文字を超える長さの文章である{quote}。"),
            _sec(
                "conclusion",
                f"二つ目の段落であり、三十文字を超える長さの文章である{quote}。",
                '別の段落であり、十分に長い文章を持つ（原文: "Another quote."）。',
            ),
        ],
        REQUEST,
    )
    assert metrics.repeated_quote_count == 1
    assert metrics.truncated_quote_count == 0


def test_quotes_in_short_paragraphs_are_counted() -> None:
    metrics = report_quality_metrics([_sec("analysis", P_CLIMATE, '短い（原文: "cut off')], REQUEST)
    assert metrics.truncated_quote_count == 1


def test_format_flags() -> None:
    body = "## 見出し\n本文であり、三十文字を超える長さを持つ段落である[S1]。\n\n全く無関係のため執筆は不可能です。提供された証拠は不足しています。"
    metrics = report_quality_metrics(
        [
            SectionText(key="analysis", body=body, citation_count=0),
            _sec("conclusion", P_LOGISTICS, count=1),
        ],
        REQUEST,
    )
    assert metrics.markdown_heading_sections == 1
    assert metrics.sections_without_citation_markers == 0
    assert metrics.sections_without_stored_citations == 1
    assert metrics.sections_without_footer == 1
    assert metrics.refusal_sections == 1
    assert metrics.meta_text_sections == 1


def test_citation_marker_and_stored_citation_counts_are_separate() -> None:
    metrics = report_quality_metrics([_sec("analysis", P_CLIMATE), _sec("conclusion", UNCITED)], REQUEST)
    assert metrics.sections_without_citation_markers == 1
    assert metrics.sections_without_stored_citations is None


def test_stored_citation_count_ignores_sections_that_do_not_carry_it() -> None:
    metrics = report_quality_metrics(
        [_sec("analysis", P_CLIMATE, count=0), _sec("conclusion", UNCITED), _sec("summary", P_LOGISTICS, count=2)],
        REQUEST,
    )
    assert metrics.sections_without_stored_citations == 1


def test_style_mixing() -> None:
    mixed = "需要は堅調です。出荷は増えました。供給は安定した。価格は下がった。在庫は減っている。"
    metrics = report_quality_metrics([_sec("analysis", mixed)], REQUEST)
    assert metrics.polite_sentence_share == pytest.approx(0.4)
    assert metrics.style_mixed is True
    uniform = report_quality_metrics(
        [_sec("analysis", "需要は堅調である。出荷は増えている。供給は安定した。価格は下がった。")], REQUEST
    )
    assert uniform.style_mixed is False


def test_empty_report_has_no_rates() -> None:
    metrics = report_quality_metrics([], REQUEST)
    assert metrics.paragraph_count == 0
    assert metrics.opening_similarity_rate is None
    assert metrics.numeric_sentence_rate is None
    assert metrics.sections_without_stored_citations is None


def test_as_dict_contains_every_metric() -> None:
    data = report_quality_metrics([_sec("analysis", P_CLIMATE)], REQUEST).as_dict()
    assert set(data) == set(ReportQualityMetrics.metric_names())
    for name in (
        "opening_similarity_rate",
        "topic_echo_rate",
        "cross_section_sentence_dup_rate",
        "intra_section_sentence_dup_rate",
        "repeated_quote_count",
        "boilerplate_paragraph_rate",
        "boilerplate_final_sentence_rate",
        "single_source_paragraph_rate",
        "multi_source_paragraph_rate",
        "unique_source_count",
        "numeric_sentence_rate",
        "style_mixed",
    ):
        assert name in data
