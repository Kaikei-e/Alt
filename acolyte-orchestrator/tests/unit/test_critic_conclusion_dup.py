"""Unit tests for FM8 conclusion-analysis overlap, recorded as a warning with the synthesis ratio."""

from __future__ import annotations

from acolyte.domain.critic_taxonomy import FailureMode
from acolyte.domain.source_map import SourceMap
from acolyte.usecase.graph.nodes.critic_node import (
    _claim_synthesis_ratio,
    detect_conclusion_analysis_duplication,
)
from acolyte.usecase.graph.state import SectionParagraphDict


def _source_map() -> SourceMap:
    sm = SourceMap()
    for n in range(1, 4):
        sm.register(f"src{n}", f"Title {n}")
    return sm


def test_detect_conclusion_analysis_duplication_high_overlap() -> None:
    """High bigram overlap between analysis and conclusion → FM8 detection, recorded as a warning."""
    analysis_text = (
        "AI市場は急速に成長している。半導体需要が増加し、GPUの供給が不足している。企業はAI投資を拡大している。"
    )
    # Conclusion that mostly repeats analysis
    conclusion_text = (
        "AI市場は急速に成長している。半導体需要が増加している。GPUの供給が不足しており、企業はAI投資を拡大している。"
    )

    sections = {"analysis": analysis_text, "conclusion": conclusion_text}
    outline = [
        {"key": "analysis", "section_role": "analysis"},
        {"key": "conclusion", "section_role": "conclusion"},
    ]

    detections = detect_conclusion_analysis_duplication(sections, outline)
    assert len(detections) >= 1
    assert detections[0].mode == FailureMode.FM8_CONCLUSION_ANALYSIS_DUPLICATION
    assert detections[0].severity == "warning"
    assert detections[0].section_key == "conclusion"


def test_detect_conclusion_analysis_duplication_no_overlap() -> None:
    """Distinct content between analysis and conclusion → no detection."""
    analysis_text = "AI市場は急速に成長している。半導体需要が増加し、GPUの供給が不足している。"
    conclusion_text = "以上の分析を踏まえ、リスク管理と投資優先順位の再評価が必要である。短期的にはサプライチェーンの多角化を推奨する。"

    sections = {"analysis": analysis_text, "conclusion": conclusion_text}
    outline = [
        {"key": "analysis", "section_role": "analysis"},
        {"key": "conclusion", "section_role": "conclusion"},
    ]

    detections = detect_conclusion_analysis_duplication(sections, outline)
    assert len(detections) == 0


def test_detect_conclusion_analysis_duplication_only_when_both_exist() -> None:
    """No crash when analysis or conclusion is missing."""
    # Only analysis, no conclusion
    sections = {"analysis": "Some analysis text."}
    outline = [
        {"key": "analysis", "section_role": "analysis"},
    ]
    detections = detect_conclusion_analysis_duplication(sections, outline)
    assert len(detections) == 0

    # Only conclusion, no analysis
    sections2 = {"conclusion": "Some conclusion text."}
    outline2 = [
        {"key": "conclusion", "section_role": "conclusion"},
    ]
    detections2 = detect_conclusion_analysis_duplication(sections2, outline2)
    assert len(detections2) == 0

    # Both in outline but conclusion body is empty
    sections3 = {"analysis": "Analysis text.", "conclusion": ""}
    outline3 = [
        {"key": "analysis", "section_role": "analysis"},
        {"key": "conclusion", "section_role": "conclusion"},
    ]
    detections3 = detect_conclusion_analysis_duplication(sections3, outline3)
    assert len(detections3) == 0


def test_fm8_high_overlap_low_synthesis_reports_the_ratio() -> None:
    """High overlap + a conclusion that restates one source → warning carrying a zero ratio."""
    analysis_text = (
        "AI市場は急速に成長している。半導体需要が増加し、GPUの供給が不足している。企業はAI投資を拡大している。"
    )
    conclusion_text = (
        "AI市場は急速に成長している。半導体需要が増加している。GPUの供給が不足しており、企業はAI投資を拡大している。"
    )

    sections = {"analysis": analysis_text, "conclusion": conclusion_text}
    outline = [
        {"key": "analysis", "section_role": "analysis"},
        {"key": "conclusion", "section_role": "conclusion"},
    ]
    # Only the one marker in the body counts, whatever the persisted citations say
    section_paragraphs: dict[str, list[SectionParagraphDict]] = {
        "analysis": [{"claim_id": "a-1", "body": "text [S1]", "citations": [{"source_id": "src1"}]}],
        "conclusion": [
            {"claim_id": "c-1", "body": "text [S1]", "citations": [{"source_id": "src1"}, {"source_id": "src2"}]}
        ],
    }

    detections = detect_conclusion_analysis_duplication(
        sections, outline, section_paragraphs=section_paragraphs, source_map=_source_map()
    )
    assert len(detections) >= 1
    assert detections[0].severity == "warning"
    assert "synthesis ratio 0.00" in detections[0].description


def test_fm8_high_overlap_high_synthesis_reports_the_ratio() -> None:
    """High overlap + a conclusion whose body cites several analysis sources → ratio 1.0."""
    analysis_text = (
        "AI市場は急速に成長している。半導体需要が増加し、GPUの供給が不足している。企業はAI投資を拡大している。"
    )
    conclusion_text = (
        "AI市場は急速に成長している。半導体需要が増加している。GPUの供給が不足しており、企業はAI投資を拡大している。"
    )

    sections = {"analysis": analysis_text, "conclusion": conclusion_text}
    outline = [
        {"key": "analysis", "section_role": "analysis"},
        {"key": "conclusion", "section_role": "conclusion"},
    ]
    section_paragraphs: dict[str, list[SectionParagraphDict]] = {
        "analysis": [
            {"claim_id": "a-1", "body": "text [S1]", "citations": [{"source_id": "src1"}]},
            {"claim_id": "a-2", "body": "text [S2]", "citations": [{"source_id": "src2"}]},
        ],
        # the body names both analysis-cited sources although its citations list only one
        "conclusion": [{"claim_id": "c-1", "body": "text [S1][S2]", "citations": [{"source_id": "src1"}]}],
    }

    detections = detect_conclusion_analysis_duplication(
        sections, outline, section_paragraphs=section_paragraphs, source_map=_source_map()
    )
    assert len(detections) >= 1
    assert detections[0].severity == "warning"
    assert "synthesis ratio 1.00" in detections[0].description


def test_claim_synthesis_ratio_single_claim_is_zero() -> None:
    """Bodies naming a single analysis-cited source → synthesis ratio 0."""
    section_paragraphs: dict[str, list[SectionParagraphDict]] = {
        "conclusion": [
            {"claim_id": "c-1", "body": "text [S1]", "citations": [{"source_id": "src1"}]},
            {"claim_id": "c-2", "body": "text [S2]", "citations": [{"source_id": "src2"}]},
        ],
    }
    analysis_source_ids = {"src1", "src2", "src3"}
    ratio = _claim_synthesis_ratio(section_paragraphs, {"conclusion"}, analysis_source_ids, _source_map())
    assert ratio == 0.0


def test_claim_synthesis_ratio_cross_claim_is_high() -> None:
    """Bodies naming several analysis-cited sources → high synthesis ratio."""
    section_paragraphs: dict[str, list[SectionParagraphDict]] = {
        "conclusion": [
            {"claim_id": "c-1", "body": "text [S1][S2]", "citations": [{"source_id": "src1"}]},
            {"claim_id": "c-2", "body": "text [S2, S3]", "citations": [{"source_id": "src2"}]},
        ],
    }
    analysis_source_ids = {"src1", "src2", "src3"}
    ratio = _claim_synthesis_ratio(section_paragraphs, {"conclusion"}, analysis_source_ids, _source_map())
    assert ratio == 1.0
