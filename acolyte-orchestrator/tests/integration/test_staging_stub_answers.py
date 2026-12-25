"""The staging LLM stub answers in time proportional to the prompt, and reads article text as it always has."""

from __future__ import annotations

import json
import re
import time

import pytest

from tests.integration.test_staging_slice_pipeline import _load_stub_answers

_ANSWERS = _load_stub_answers()
_MAX_SECONDS = 1.0


@pytest.mark.parametrize(
    ("opening", "before", "repeated", "times", "after"),
    [
        pytest.param(_ANSWERS._PARAGRAPH_WRITER, "", "<claim>", 20_000, "", id="paragraph-claim"),
        pytest.param(_ANSWERS._PARAGRAPH_WRITER, "", "<supporting_quotes>", 20_000, "", id="supporting-quotes"),
        pytest.param(_ANSWERS._PARAGRAPH_WRITER, "", "<evidence_ids>", 20_000, "", id="evidence-ids"),
        pytest.param(
            _ANSWERS._PARAGRAPH_WRITER,
            "<supporting_quotes>",
            "<quote >",
            20_000,
            "</supporting_quotes>",
            id="quote-without-an-end",
        ),
        pytest.param(
            _ANSWERS._PARAGRAPH_WRITER,
            "<supporting_quotes>",
            "<quote ",
            100_000,
            "</supporting_quotes>",
            id="quote-tag-without-an-end",
        ),
        pytest.param(_ANSWERS._CONCLUSION_WRITER, "", "<claim>", 20_000, "", id="conclusion-claim"),
        pytest.param(_ANSWERS._CONCLUSION_WRITER, "", "<source_claims>", 20_000, "", id="source-claims"),
        pytest.param(_ANSWERS._SUMMARY_WRITER, "", "<accepted_claims>", 20_000, "", id="accepted-claims"),
        pytest.param(_ANSWERS._SUMMARY_WRITER, "", "1", 60_000, "", id="sentence-limit"),
        pytest.param(
            _ANSWERS._SUMMARY_WRITER, "<accepted_claims>- a", "[S1]", 20_000, "b</accepted_claims>", id="source-markers"
        ),
        pytest.param(
            _ANSWERS._SUMMARY_WRITER,
            "<accepted_claims>- a",
            " ",
            150_000,
            "b</accepted_claims>",
            id="spaces-in-a-claim",
        ),
        pytest.param(_ANSWERS._QUOTE_SELECTOR, "Article Body:\n", "<a", 150_000, "", id="tag-without-an-end"),
        pytest.param(_ANSWERS._CLAIM_PLANNER, "", "\n1. [", 80_000, "", id="fact-label-without-an-end"),
        pytest.param(_ANSWERS._SYNTHESIS_PLANNER, "", "\n1. [", 40_000, "", id="claim-label-without-an-end"),
        pytest.param(_ANSWERS._SYNTHESIS_PLANNER, "", "\n1. [", 40_000, "]", id="claim-labels-sharing-one-end"),
    ],
)
def test_a_repetitive_prompt_is_answered_in_linear_time(
    opening: str, before: str, repeated: str, times: int, after: str
) -> None:
    prompt = opening + before + repeated * times + after

    started = time.perf_counter()
    answer = _ANSWERS.acolyte_answer(prompt)
    elapsed = time.perf_counter() - started

    assert answer is not None
    assert elapsed < _MAX_SECONDS


def _paragraph_prompt(quotes: str) -> str:
    return (
        f"{_ANSWERS._PARAGRAPH_WRITER}\n<claim>主張。</claim>\n<supporting_quotes>\n{quotes}\n</supporting_quotes>\n"
        "<evidence_ids>S1, S2</evidence_ids>\n"
    )


@pytest.mark.parametrize(
    ("quotes", "answer"),
    [
        pytest.param("なし", "主張。[S1][S2]", id="no-quote"),
        pytest.param(
            '<quote source="S1">5 < 6 と 7 > 3</quote>', "主張。5 < 6 と 7 > 3。[S1][S2]", id="angle-brackets"
        ),
        pytest.param(
            '<quote source="S1">一行目\n二行目</quote>\n<quote source="S2" lang="en">b。</quote>',
            "主張。b。[S1][S2]",
            id="a-quote-over-two-lines-is-left-out",
        ),
        pytest.param("<quote>出典なし</quote>", "主張。[S1][S2]", id="a-quote-without-a-source-is-left-out"),
        pytest.param('<quote source="S1">a', "主張。[S1][S2]", id="unclosed-quote"),
    ],
)
def test_a_paragraph_repeats_the_quotes_as_they_are_written(quotes: str, answer: str) -> None:
    assert _ANSWERS.acolyte_answer(_paragraph_prompt(quotes)) == answer


def test_a_paragraph_prompt_without_closing_tags_reads_as_empty() -> None:
    assert (
        _ANSWERS.acolyte_answer(f"{_ANSWERS._PARAGRAPH_WRITER}<claim>a<supporting_quotes>b<evidence_ids>S1") == "。[]"
    )


@pytest.mark.parametrize(
    ("claims", "answer"),
    [
        pytest.param("- a。 [S1][S2]\n- b [S1] [S3]", "a。b。", id="trailing-markers"),
        pytest.param("- a [S1] b。 [S2]", "a [S1] b。", id="a-marker-inside-the-claim-stays"),
        pytest.param("- 1文以内で\n- b", "1文以内で。", id="the-first-limit-in-the-prompt-wins"),
        pytest.param("- 10000文以内で\n- b", "10000文以内で。b。", id="a-limit-of-five-digits"),
        pytest.param("- a\n- b\n- c\n- d", "a。b。", id="limit-from-the-template"),
    ],
)
def test_a_summary_lists_the_claims_without_their_markers(claims: str, answer: str) -> None:
    prompt = f"{_ANSWERS._SUMMARY_WRITER}<accepted_claims>\n{claims}\n</accepted_claims>\n- 1段落のみ、2文以内で出力"

    assert _ANSWERS.acolyte_answer(prompt) == answer


@pytest.mark.parametrize(
    ("body", "texts"),
    [
        pytest.param("<p>一。</p><p>二<b>三</b></p>", ["一。", "二三。"], id="markup"),
        pytest.param("容量 < 5 の <b>場合</b>。二", ["容量 場合。", "二。"], id="a-bare-bracket-opens-the-next-tag"),
        pytest.param("a <> b < c", ["a <> b < c。"], id="brackets-that-are-no-tag"),
    ],
)
def test_quotes_are_the_first_two_sentences_without_markup(body: str, texts: list[str]) -> None:
    prompt = f"{_ANSWERS._QUOTE_SELECTOR}\nArticle ID: x\nArticle Title: t\nArticle Body:\n{body}\n\nReturn JSON: {{}}"

    assert [quote["text"] for quote in json.loads(_ANSWERS.acolyte_answer(prompt))["quotes"]] == texts


def test_a_list_marker_inside_a_fact_does_not_hide_the_next_fact() -> None:
    prompt = (
        f"{_ANSWERS._CLAIM_PLANNER}\n"
        '1. [quote] a\n1. [b\n   Quote: "a\n1. [b"\n   Source: s1\n   Confidence: low\n'
        '2. [trend] c\n   Quote: "d"\n   Source: s2\n   Confidence: high\n'
    )

    answer = _ANSWERS.acolyte_answer(prompt)

    assert "<text>c</text>" in answer
    assert "<evidence_id>s2</evidence_id><supporting_quote>d</supporting_quote>" in answer
    assert "s1" not in answer


def test_synthesis_claims_name_the_listed_finding_ids() -> None:
    prompt = (
        f"{_ANSWERS._SYNTHESIS_PLANNER}\n"
        '1. [analysis-1] [factual] a [b]\n   Quote: "a"\n   Evidence: s1\n2. [analysis-2] [factual] c\n3. [] [factual] d\n'
    )

    answer = _ANSWERS.acolyte_answer(prompt)

    assert re.findall(r"<source_claim>(.*?)</source_claim>", answer) == ["analysis-1", "analysis-2"]
