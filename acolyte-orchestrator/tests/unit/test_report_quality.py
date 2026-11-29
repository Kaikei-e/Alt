"""Item-level report quality detectors: behaviour and threshold evidence on synthetic text."""

from __future__ import annotations

import itertools

import pytest

from acolyte.domain import report_quality as rq
from acolyte.domain.meta_patterns import META_PATTERNS

FOOTER = "\n\n---\nSources:\n[S1] Example Source A\n"
SENTENCES_IN_QUOTE_FIXTURE = 2
LARGEST_EXPANDED_RANGE = 50
FIFTH_BLOCK = 4
UNRELATED_CEILING = 0.5

OPENING_A = "半導体業界では、サンプル社が新型チップの量産を開始したと報じられている。需要は堅調である。"
OPENING_B = "半導体業界では、サンプル社が次世代チップの出荷を始めたと伝えられている。供給も増えている。"
UNRELATED = [
    "気候変動への対応として、各国が再生可能エネルギーの導入目標を引き上げている。",
    "新しい物流拠点の稼働により、地方の配送時間は平均で半日短縮される見通しである。",
    "教育現場では、少人数学級の実現に向けて教員の配置が段階的に見直されている。",
    "宇宙探査の分野では、民間企業が月面着陸機の開発を相次いで発表している。",
    "医療機関の再編が進み、地域ごとの病床数の調整が各県で議論されている。",
    "農業の分野では、高齢化に伴う担い手不足を補うために自動化技術の導入が広がった。",
]
SENTENCE_A = "サンプル社は新型チップの量産を開始し、データセンター向けの出荷を大幅に増やした。"
SENTENCE_PARAPHRASE = "データセンター向けの出荷を大幅に増やすため、サンプル社は新型チップの量産に着手した。"
SAME_ENTITY_A = "サンプル社は2026年度の決算発表で、売上高が過去最高を更新したと明らかにした。"
SAME_ENTITY_B = "サンプル社は2026年度の決算発表の場で、役員人事を大幅に刷新すると明らかにした。"

REQUEST = "半導体業界におけるサンプル社の新型チップ戦略について"
ECHO = "半導体業界におけるサンプル社の新型チップ戦略を分析すると、量産の拡大が確認できる。"
SHORT_REQUEST_CHARS = 26
LONG_REQUEST = "半導体業界におけるサンプル社の新型チップ戦略と今後の市場への影響について詳しく分析してください"
LONG_ECHO = (
    "半導体業界におけるサンプル社の新型チップ戦略と今後の市場への影響を詳しく分析すると、量産の拡大が確認できる。"
)

_POOL = [chr(0x4E00 + i) for i in range(4000)]


def uniq(start: int, length: int) -> str:
    """Characters that never repeat, so n-gram overlap is exactly what the fixture builds."""
    return "".join(_POOL[start : start + length])


def prefix_pair(len_a: int, len_b: int, shared: int) -> tuple[str, str]:
    """Strings of ``len_a`` / ``len_b`` chars that share only their first ``shared`` chars."""
    return uniq(0, shared) + uniq(500, len_a - shared), uniq(0, shared) + uniq(1000, len_b - shared)


def scatter_pair(units: int) -> tuple[str, str]:
    """Strings sharing every (x, y, q) bigram pair but no 3-gram beyond one per unit."""
    a = "".join(uniq(i * 4, 3) + uniq(1000 + i, 1) for i in range(units))
    b = "".join(uniq(i * 4, 3) + uniq(2000 + i, 1) for i in range(units))
    return a, b


def _section(key: str, *paragraphs: str) -> rq.SectionText:
    return rq.SectionText(key=key, body="\n\n".join(paragraphs) + FOOTER)


def _paragraphs(*texts: str, section: str = "analysis") -> list[rq.Paragraph]:
    return rq.split_paragraphs([_section(section, *texts)])


def _openings(*texts: str) -> list[rq.OpeningMatch]:
    return rq.find_similar_openings(_paragraphs(*texts))


def _sentence_pairs(first: str, second: str, scope: rq.SentenceScope) -> list[rq.SentenceDuplicate]:
    sections = [_section("executive_summary", first), _section("analysis", second)]
    if scope == "intra_section":
        sections = [_section("analysis", first, second)]
    return rq.find_duplicate_sentences(rq.split_report_sentences(rq.split_paragraphs(sections)), scope)


class TestOpeningThreshold:
    def test_exact_threshold_pair_is_flagged(self) -> None:
        a, b = prefix_pair(30, 39, 17)
        grams = [rq.char_ngrams(_paragraphs(t)[0].opening) for t in (a, b)]
        assert rq.jaccard(*grams) == rq.OPENING_SIMILARITY_THRESHOLD
        assert len(_openings(a, b)) == 1

    def test_just_below_threshold_is_not_flagged(self) -> None:
        a, b = prefix_pair(30, 39, 16)
        assert _openings(a, b) == []

    def test_just_above_threshold_is_flagged(self) -> None:
        a, b = prefix_pair(40, 40, 20)
        assert len(_openings(a, b)) == 1

    def test_scattered_bigram_overlap_is_not_a_trigram_match(self) -> None:
        a, b = scatter_pair(10)
        bigrams = rq.jaccard(rq.char_ngrams(a, 2), rq.char_ngrams(b, 2))
        assert bigrams >= rq.OPENING_SIMILARITY_THRESHOLD
        assert _openings(a, b) == []

    def test_paraphrased_opening_is_separated_from_unrelated_openings(self) -> None:
        paragraphs = _paragraphs(OPENING_A, OPENING_B, *UNRELATED)
        pairs = {(m.first.index, m.second.index) for m in rq.find_similar_openings(paragraphs)}
        assert pairs == {(0, 1)}

    def test_unrelated_control_set_has_no_pair_at_the_threshold(self) -> None:
        paragraphs = _paragraphs(*UNRELATED)
        openings = [p.opening for p in paragraphs]
        worst = max(rq.jaccard(rq.char_ngrams(a), rq.char_ngrams(b)) for a, b in itertools.combinations(openings, 2))
        assert worst < rq.OPENING_SIMILARITY_THRESHOLD / 2

    def test_same_entity_openings_are_a_known_false_positive(self) -> None:
        # Two openings about the same company doing different things still share a long
        # subject and phrasing, so character 3-grams flag them. Documented, not hidden.
        matches = _openings(SAME_ENTITY_A, SAME_ENTITY_B)
        assert len(matches) == 1
        assert rq.OPENING_SIMILARITY_THRESHOLD <= matches[0].similarity < UNRELATED_CEILING


class TestSentenceThreshold:
    def test_exact_threshold_pair_is_flagged(self) -> None:
        a, b = prefix_pair(30, 39, 17)
        pairs = _sentence_pairs(a, b, "cross_section")
        assert [p.similarity for p in pairs] == [rq.SENTENCE_DUPLICATE_THRESHOLD]

    def test_just_below_threshold_is_not_flagged(self) -> None:
        a, b = prefix_pair(30, 39, 16)
        assert _sentence_pairs(a, b, "cross_section") == []

    def test_scattered_bigram_overlap_is_not_flagged(self) -> None:
        a, b = scatter_pair(10)
        assert _sentence_pairs(a, b, "cross_section") == []

    def test_paraphrase_is_separated_from_unrelated_sentences(self) -> None:
        assert len(_sentence_pairs(SENTENCE_A, SENTENCE_PARAPHRASE, "cross_section")) == 1
        for other in UNRELATED:
            assert _sentence_pairs(SENTENCE_A, other, "cross_section") == []

    def test_unrelated_control_set_has_no_pair(self) -> None:
        for first, second in itertools.combinations(UNRELATED, 2):
            assert _sentence_pairs(first, second, "cross_section") == []
            assert _sentence_pairs(first, second, "intra_section") == []

    def test_same_entity_sentences_are_a_known_false_positive(self) -> None:
        pairs = _sentence_pairs(SAME_ENTITY_A, SAME_ENTITY_B, "cross_section")
        assert len(pairs) == 1
        assert rq.SENTENCE_DUPLICATE_THRESHOLD <= pairs[0].similarity < UNRELATED_CEILING

    def test_sentence_of_twenty_clean_chars_counts_and_nineteen_does_not(self) -> None:
        filler = uniq(500, 12) + "。"
        twenty = uniq(0, 19) + "。"
        nineteen = uniq(0, 18) + "。"
        assert [s.text for s in rq.split_report_sentences(_paragraphs(twenty + filler))] == [twenty]
        assert rq.split_report_sentences(_paragraphs(nineteen + filler)) == []

    def test_sentences_of_a_short_paragraph_are_not_compared(self) -> None:
        assert rq.split_report_sentences(_paragraphs(uniq(0, 29))) == []
        assert len(rq.split_report_sentences(_paragraphs(uniq(0, 30)))) == 1


class TestTopicEcho:
    def _request_and_paragraph(self, shared: int) -> tuple[str, str]:
        request = uniq(0, shared) + uniq(1500, 40 - shared)
        paragraph = uniq(0, shared) + uniq(500, 22 - shared)
        return request, paragraph

    def test_exact_threshold_is_flagged(self) -> None:
        request, paragraph = self._request_and_paragraph(9)
        found = rq.find_topic_echoes(_paragraphs(paragraph), request)
        assert [e.containment for e in found] == [rq.TOPIC_ECHO_THRESHOLD]

    def test_just_below_threshold_is_not_flagged(self) -> None:
        request, paragraph = self._request_and_paragraph(8)
        assert rq.find_topic_echoes(_paragraphs(paragraph), request) == []

    def test_containment_is_the_share_of_the_openings_grams_found_in_the_request(self) -> None:
        request = uniq(0, 60)
        found = rq.find_topic_echoes(_paragraphs(uniq(0, 40) + uniq(500, 10)), request)
        assert [e.containment for e in found] == [1.0]

    def test_a_request_of_forty_chars_is_defined_and_thirty_nine_is_not(self) -> None:
        assert rq.topic_echo_defined(uniq(0, 40)) is True
        assert rq.topic_echo_defined(uniq(0, 39)) is False
        assert rq.find_topic_echoes(_paragraphs(uniq(0, 39)), uniq(0, 39)) == []

    def test_a_paragraph_that_opens_with_the_subject_of_a_short_request_is_undefined(self) -> None:
        assert len(REQUEST) == SHORT_REQUEST_CHARS
        assert rq.topic_echo_defined(REQUEST) is False
        assert rq.find_topic_echoes(_paragraphs(ECHO), REQUEST) == []

    def test_naming_the_subject_is_not_an_echo_but_paraphrasing_the_request_is(self) -> None:
        assert rq.topic_echo_defined(LONG_REQUEST)
        paragraphs = _paragraphs(OPENING_A, LONG_ECHO, *UNRELATED)
        assert [e.paragraph.index for e in rq.find_topic_echoes(paragraphs, LONG_REQUEST)] == [1]

    def test_empty_request_is_undefined(self) -> None:
        assert rq.topic_echo_defined("") is False
        assert rq.find_topic_echoes(_paragraphs(OPENING_A), "") == []


class TestNormalisationAndSplitting:
    def test_jaccard_of_empty_sets_is_zero(self) -> None:
        assert rq.jaccard(set(), {"abc"}) == 0.0

    def test_split_sources_footer(self) -> None:
        assert rq.split_sources_footer("本文です。" + FOOTER) == ("本文です。", True)
        assert rq.split_sources_footer("本文だけの段落です。") == ("本文だけの段落です。", False)

    def test_normalisation_removes_citations_quotes_bold_and_whitespace(self) -> None:
        text = 'サンプル **社**は[S1]量産を[S1, S3]開始した（原文: "original text"）。'
        assert rq.normalize_for_comparison(text) == "サンプル社は量産を開始した。"

    def test_split_paragraphs_drops_headings_footer_and_empty_blocks_but_keeps_short_ones(self) -> None:
        long_text = "これは三十文字を超える十分に長い段落であり、比較の対象になる文章である。"
        section = rq.SectionText(key="analysis", body=f"## 見出し\n\n{long_text}\n\n短い。{FOOTER}")
        paragraphs = rq.split_paragraphs([section])
        assert [p.text for p in paragraphs] == [long_text, "短い。"]
        assert [p.comparable for p in paragraphs] == [True, False]
        assert rq.comparable_paragraphs(paragraphs) == paragraphs[:1]

    def test_heading_line_glued_to_body_is_removed_from_the_text_but_kept_in_raw(self) -> None:
        body_text = "見出しの直後に続く本文であり、三十文字を超える長さを持つ段落である。"
        section = rq.SectionText(key="analysis", body=f"## 見出し\n{body_text}{FOOTER}")
        paragraph = rq.split_paragraphs([section])[0]
        assert paragraph.text == body_text
        assert paragraph.raw.startswith("## 見出し")

    @pytest.mark.parametrize("heading", ["##見出し", "## 見出し", "###### 見出し"])
    def test_headings_with_or_without_space_are_headings(self, heading: str) -> None:
        assert rq.has_markdown_heading(heading + "\n本文")
        section = rq.SectionText(
            key="a", body=heading + "\n" + "本文であり、三十文字を超える長さを持つ、比較の対象になる段落である。"
        )
        assert "見出し" not in rq.split_paragraphs([section])[0].text

    def test_single_hash_without_space_is_not_a_heading(self) -> None:
        assert not rq.has_markdown_heading("#タグ付きの行")

    def test_bold_heading_line_is_flagged_and_removed(self) -> None:
        body = "**【見出し】**\n本文であり、三十文字を超える長さを持つ、比較の対象になる段落である。"
        assert rq.has_markdown_heading(body)
        paragraph = rq.split_paragraphs([rq.SectionText(key="a", body=body)])[0]
        assert "見出し" not in paragraph.text

    def test_bold_markers_are_removed(self) -> None:
        text = "**強調された語**を含む、三十文字を超える長さの段落であり、比較の対象になる。"
        assert "**" not in rq.split_paragraphs([rq.SectionText(key="a", body=text + FOOTER)])[0].text

    def test_split_sentences_on_japanese_terminators(self) -> None:
        assert rq.split_sentences("一つ目の文です。二つ目の文ですか？三つ目！") == [
            "一つ目の文です。",
            "二つ目の文ですか？",
            "三つ目！",
        ]

    def test_terminators_inside_japanese_brackets_do_not_split(self) -> None:
        text = "彼は「まだ途中だ。続きがある」と述べた。次の文である。"
        assert rq.split_sentences(text) == ["彼は「まだ途中だ。続きがある」と述べた。", "次の文である。"]

    def test_unbalanced_bracket_does_not_swallow_the_text(self) -> None:
        assert rq.split_sentences("開き括弧だけ「ある。次の文だ。") == ["開き括弧だけ「ある。", "次の文だ。"]

    def test_terminators_inside_quote_annotations_do_not_split(self) -> None:
        text = '数値は増えた（原文: "It rose. It rose again."）。次の文である。'
        assert len(rq.split_sentences(text)) == SENTENCES_IN_QUOTE_FIXTURE


class TestParagraphItems:
    def _body(self) -> str:
        first = "最初の段落であり、三十文字を超える長さを持つ、比較の対象になる文章である。"
        second = "二つ目の段落であり、三十文字を超える長さを持つ、別の文章でもある[S1]。"
        return f"## 見出し\n\n{first}\n\n短い。\n\n{second}{FOOTER}"

    def test_raw_text_is_a_substring_at_the_reported_offsets(self) -> None:
        body = self._body()
        paragraphs = rq.split_paragraphs([rq.SectionText(key="analysis", body=body)])
        assert paragraphs
        for paragraph in paragraphs:
            assert paragraph.start is not None
            assert paragraph.end is not None
            assert body[paragraph.start : paragraph.end] == paragraph.raw

    def test_block_index_counts_blocks_before_filtering(self) -> None:
        paragraphs = rq.split_paragraphs([rq.SectionText(key="analysis", body=self._body())])
        assert [p.block_index for p in paragraphs] == [1, 2, 3]
        assert [p.index for p in paragraphs] == [0, 1, 2]

    def test_block_index_restarts_per_section(self) -> None:
        paragraphs = rq.split_paragraphs([_section("a", OPENING_A), _section("b", OPENING_B)])
        assert [(p.section, p.index, p.block_index) for p in paragraphs] == [("a", 0, 0), ("b", 1, 0)]

    def test_make_paragraph_applies_the_same_cleaning_as_split_paragraphs(self) -> None:
        raw = "**" + OPENING_A + "**[S1]"
        built = rq.make_paragraph("analysis", 4, raw, index=0)
        from_body = rq.split_paragraphs([rq.SectionText(key="analysis", body="\n\n\n\n\n\n" + raw)])[0]
        assert built.clean == from_body.clean
        assert built.text == from_body.text
        assert built.block_index == FIFTH_BLOCK
        assert built.start is None
        assert built.end is None

    def test_make_paragraph_with_start_records_the_end(self) -> None:
        built = rq.make_paragraph("a", 0, "abc", index=0, start=10)
        assert (built.start, built.end) == (10, 13)

    def test_sentences_carry_section_block_and_raw_text(self) -> None:
        body = "\n\n".join([OPENING_A, SENTENCE_A + SENTENCE_PARAPHRASE]) + FOOTER
        paragraphs = rq.split_paragraphs([rq.SectionText(key="analysis", body=body)])
        sentences = rq.split_report_sentences(paragraphs)
        assert sentences
        for sentence in sentences:
            assert sentence.section == "analysis"
            assert sentence.text in body
            assert paragraphs[sentence.paragraph_index].block_index == sentence.block_index

    def test_sentence_text_keeps_quote_annotation_raw(self) -> None:
        text = 'サンプル社は新型チップの量産を開始し、データセンター向けの出荷を拡大したと発表した（原文: "Mass production began."）。'
        sentence = rq.split_report_sentences(_paragraphs(text))[0]
        assert "原文" in sentence.text
        assert "原文" not in sentence.clean


class TestOpeningPairs:
    def test_each_matching_pair_is_reported_once_in_document_order(self) -> None:
        paragraphs = _paragraphs(OPENING_A, UNRELATED[0], OPENING_B, OPENING_A)
        matches = rq.find_similar_openings(paragraphs)
        assert {(m.first.index, m.second.index) for m in matches} == {(0, 2), (0, 3), (2, 3)}
        assert all(m.first.index < m.second.index for m in matches)
        assert all(m.similarity >= rq.OPENING_SIMILARITY_THRESHOLD for m in matches)

    def test_paragraphs_under_thirty_clean_chars_are_not_considered(self) -> None:
        assert rq.find_similar_openings(_paragraphs(uniq(0, 29), uniq(0, 29))) == []
        assert len(rq.find_similar_openings(_paragraphs(uniq(0, 30), uniq(0, 30)))) == 1

    def test_the_length_filter_ignores_citation_markers(self) -> None:
        padded = uniq(0, 29) + "[S1][S2][S3]"
        assert _paragraphs(padded)[0].comparable is False
        assert rq.find_similar_openings(_paragraphs(padded, padded)) == []


class TestBoilerplate:
    def test_reports_matched_phrase_and_whether_it_closes_the_paragraph(self) -> None:
        hits = rq.find_boilerplate("サンプル社の出荷は増加した。この動向は市場の変化を示唆している。")
        assert [(h.phrase, h.origin, h.in_final_sentence) for h in hits] == [("示唆", "frequent", True)]

    def test_hit_outside_final_sentence(self) -> None:
        hits = rq.find_boilerplate("この数値は需要を示唆している。サンプル社は出荷を増やした。")
        assert [(h.phrase, h.in_final_sentence) for h in hits] == [("示唆", False)]

    def test_plain_text_has_no_hits(self) -> None:
        assert rq.find_boilerplate("サンプル社は新型チップの出荷を増やした。") == []

    def test_lexicon_is_fixed_and_split_by_origin(self) -> None:
        assert rq.FREQUENT_BOILERPLATE_PHRASES == (
            "示唆",
            "結論付けられ",
            "浮き彫り",
            "読み取れ",
            "不可欠",
            "必要がある",
            "必要があります",
            "指摘されて",
            "主要因となって",
            "明確に示",
            "裏付け",
            "求められ",
        )
        assert rq.REVIEWED_BOILERPLATE_PHRASES == ("多層防御", "抜本的", "急務", "喫緊", "最優先")

    def test_citation_markers_do_not_hide_final_sentence_hit(self) -> None:
        hits = rq.find_boilerplate("出荷が増えた。対応が急務である[S1]。")
        assert (hits[0].phrase, hits[0].in_final_sentence) == ("急務", True)

    def test_paragraph_ending_with_a_quoted_sentence_keeps_the_final_hit(self) -> None:
        hits = rq.find_boilerplate("出荷が増えた。専門家は「この動向は市場の変化を示唆している。」")
        assert hits[0].in_final_sentence is True


class TestCitations:
    def test_extracts_single_and_grouped_short_ids_with_any_separator(self) -> None:
        cites = rq.extract_citations("A[S1]。B[S2, S3]。C[S4,5]。D[S6、S7]。E[S8，9]。")
        assert [c.key for c in cites] == ["S1", "S2", "S3", "S4", "S5", "S6", "S7", "S8", "S9"]
        assert {c.kind for c in cites} == {"short_id"}

    def test_fullwidth_digits_are_normalised(self) -> None:
        assert [c.key for c in rq.extract_citations("A[S１]。B［Ｓ２］。")] == ["S1"]

    def test_ranges_expand_and_are_not_legacy_titles(self) -> None:
        cites = rq.extract_citations("A[S1-S3]。B[S5-7]。")
        assert [(c.kind, c.key) for c in cites] == [
            ("short_id", "S1"),
            ("short_id", "S2"),
            ("short_id", "S3"),
            ("short_id", "S5"),
            ("short_id", "S6"),
            ("short_id", "S7"),
        ]

    def test_legacy_forms_are_classified(self) -> None:
        cites = rq.extract_citations("A[1]。B[サンプル記事の題名]。C[S1]。")
        assert [(c.kind, c.key) for c in cites] == [
            ("legacy", "1"),
            ("legacy", "サンプル記事の題名"),
            ("short_id", "S1"),
        ]

    @pytest.mark.parametrize(
        "bracket", ["[2026年11月]", "[2026]", "[11/29]", "[ab]", "[注]", "[12.5%]", "[ 2026-11-29 ]"]
    )
    def test_dates_numbers_and_short_text_are_not_sources(self, bracket: str) -> None:
        assert rq.extract_citations(f"本文{bracket}の説明。") == []

    def test_markdown_links_are_not_citations(self) -> None:
        assert rq.extract_citations("詳細は[サンプルの公式ページ](https://example.com)を参照。") == []

    def test_citations_inside_quote_annotations_are_ignored(self) -> None:
        text = 'A[S1]（原文: "see [S9] and [Example Source Title]"）B[S2]'
        assert [c.key for c in rq.extract_citations(text)] == ["S1", "S2"]


class TestQuotes:
    def test_complete_and_truncated_quotes(self) -> None:
        text = 'A（原文: "complete quote."）。B（原文: "cut off here'
        assert [(q.text, q.complete) for q in rq.extract_quotes(text)] == [
            ("complete quote.", True),
            ("cut off here", False),
        ]

    def test_truncated_quote_does_not_borrow_the_next_lines_closing_mark(self) -> None:
        text = 'A（原文: "cut off here\n次の行の本文である。（原文: "full."）'
        quotes = rq.extract_quotes(text)
        assert [(q.text, q.complete) for q in quotes] == [("cut off here", False), ("full.", True)]
        assert "次の行の本文である。" in rq.strip_quotes(text)

    def test_truncated_quote_ends_at_the_next_opener(self) -> None:
        text = 'A（原文: "cut off B（原文: "full."）続き'
        quotes = rq.extract_quotes(text)
        assert [(q.text, q.complete) for q in quotes] == [("cut off B", False), ("full.", True)]
        assert rq.strip_quotes(text) == "A続き"

    def test_normalisation_removes_only_the_bounded_quote(self) -> None:
        text = '量産を開始した（原文: "cut off in the mid\n次の行です。'
        assert rq.normalize_for_comparison(text) == "量産を開始した次の行です。"

    def test_truncation_rule(self) -> None:
        assert rq.is_truncated_quote(rq.Quote(text="x", complete=False)) is True
        assert rq.is_truncated_quote(rq.Quote(text="short complete", complete=True)) is False
        assert rq.is_truncated_quote(rq.Quote(text="a" * rq.TRUNCATED_QUOTE_MIN_CHARS, complete=True)) is True
        assert rq.is_truncated_quote(rq.Quote(text="a" * rq.TRUNCATED_QUOTE_MIN_CHARS + ".", complete=True)) is False

    def test_quote_key_ignores_case_and_punctuation(self) -> None:
        assert rq.quote_key("Hello, World!") == rq.quote_key("hello world")


class TestFormat:
    def test_markdown_heading_detection(self) -> None:
        assert rq.has_markdown_heading("## 見出し\n本文")
        assert rq.has_markdown_heading("**【見出し】**\n本文")
        assert not rq.has_markdown_heading("本文のみ。#タグ")

    @pytest.mark.parametrize(
        ("sentence", "polite"),
        [
            ("出荷が増えました。", True),
            ("出荷が増えた。", False),
            ("需要は堅調です", True),
            ("需要は堅調である。", False),
            ("出荷が増えました[S1]。", True),
            ("出荷が増えた[S1]。", False),
            ('出荷が増えました（原文: "It rose."）。', True),
            ('出荷が増えた（原文: "It rose, sir."）。', False),
        ],
    )
    def test_polite_style_on_raw_sentences(self, sentence: str, polite: bool) -> None:
        assert rq.is_polite(sentence) is polite

    def test_refusal_markers(self) -> None:
        assert rq.find_refusal_markers("全く無関係のため執筆は不可能です。")
        assert not rq.find_refusal_markers("通常の本文である。")

    def test_meta_markers_combine_the_shared_patterns_with_measurement_only_markers(self) -> None:
        for pattern in ("情報が不足", "As an AI"):
            assert pattern in META_PATTERNS
            assert rq.find_meta_markers(f"本文に{pattern}が混ざる。") == [pattern]
        for marker in ("ご提示", "supporting_quotes", "提供された証拠", "分析ポイント", "提供された情報"):
            assert marker in rq.MEASUREMENT_META_MARKERS
            assert rq.find_meta_markers(f"本文に{marker}が混ざる。") == [marker]
        assert rq.find_meta_markers("通常の本文である。") == []

    def test_the_runtime_critic_pattern_list_is_not_widened_by_measurement_markers(self) -> None:
        assert not set(rq.MEASUREMENT_META_MARKERS) & set(META_PATTERNS)


class TestCrossCallerParagraphs:
    CLAIMS = (SENTENCE_A, UNRELATED[0], SENTENCE_PARAPHRASE)

    def test_paragraphs_built_per_claim_find_an_intra_section_duplicate(self) -> None:
        paragraphs = [rq.make_paragraph("analysis", i, text, index=i) for i, text in enumerate(self.CLAIMS)]
        pairs = rq.find_duplicate_sentences(rq.split_report_sentences(paragraphs), "intra_section")
        assert [(p.first.block_index, p.second.block_index) for p in pairs] == [(0, 2)]

    def test_same_paragraph_is_decided_by_section_and_block_not_by_the_report_wide_index(self) -> None:
        paragraphs = [rq.make_paragraph("analysis", i, text, index=0) for i, text in enumerate(self.CLAIMS)]
        pairs = rq.find_duplicate_sentences(rq.split_report_sentences(paragraphs), "intra_section")
        assert len(pairs) == 1

    def test_sentences_of_one_block_are_not_a_duplicate_of_each_other(self) -> None:
        paragraph = rq.make_paragraph("analysis", 0, SENTENCE_A + SENTENCE_PARAPHRASE, index=0)
        sentences = rq.split_report_sentences([paragraph])
        assert len(sentences) == SENTENCES_IN_QUOTE_FIXTURE
        assert rq.find_duplicate_sentences(sentences, "intra_section") == []

    def test_index_is_required(self) -> None:
        with pytest.raises(TypeError):
            rq.make_paragraph("analysis", 0, SENTENCE_A)  # type: ignore[call-arg]


class TestQuoteBoundsAndRanges:
    def test_an_unclosed_quote_ends_at_the_next_citation_marker(self) -> None:
        text = 'A（原文: "cut off here[S3]。続きの文[S4]'
        quotes = rq.extract_quotes(text)
        assert [(q.text, q.complete) for q in quotes] == [("cut off here", False)]
        assert [c.key for c in rq.extract_citations(text)] == ["S3", "S4"]
        assert rq.strip_quotes(text) == "A[S3]。続きの文[S4]"

    def test_a_closed_quote_may_contain_a_citation_like_marker(self) -> None:
        text = 'A（原文: "see [S9] here"）B[S2]'
        assert [(q.text, q.complete) for q in rq.extract_quotes(text)] == [("see [S9] here", True)]
        assert [c.key for c in rq.extract_citations(text)] == ["S2"]

    @pytest.mark.parametrize("dash", ["〜", "～", "~", "-", "－"])
    def test_ranges_with_any_dash_expand(self, dash: str) -> None:
        assert [c.key for c in rq.extract_citations(f"A[S1{dash}S3]。")] == ["S1", "S2", "S3"]


class TestLiteralBoundaries:
    """Inputs are written out so a changed constant cannot move the test with it."""

    def test_opening_is_the_first_forty_clean_chars(self) -> None:
        assert _paragraphs(uniq(0, 60))[0].opening == uniq(0, 40)

    def test_paragraph_comparable_from_thirty_clean_chars(self) -> None:
        assert _paragraphs(uniq(0, 30))[0].comparable is True
        assert _paragraphs(uniq(0, 29))[0].comparable is False

    def test_request_defined_from_forty_chars(self) -> None:
        assert rq.topic_echo_defined(uniq(0, 40)) is True
        assert rq.topic_echo_defined(uniq(0, 39)) is False

    def test_legacy_title_from_four_chars(self) -> None:
        assert [c.key for c in rq.extract_citations("本文[サンプル]の説明")] == ["サンプル"]
        assert rq.extract_citations("本文[サンプ]の説明") == []

    def test_legacy_number_up_to_three_digits(self) -> None:
        assert [c.key for c in rq.extract_citations("本文[123]の説明")] == ["123"]
        assert rq.extract_citations("本文[1234]の説明") == []

    def test_citation_range_expands_up_to_fifty_sources(self) -> None:
        assert len(rq.extract_citations("本文[S1-S50]の説明")) == LARGEST_EXPANDED_RANGE
        assert [c.key for c in rq.extract_citations("本文[S1-S51]の説明")] == ["S1", "S51"]
        assert [c.key for c in rq.extract_citations("本文[S1-S60]の説明")] == ["S1", "S60"]

    def test_complete_quote_is_truncated_from_one_hundred_chars_without_closing_punctuation(self) -> None:
        assert rq.is_truncated_quote(rq.Quote(text="a" * 100, complete=True)) is True
        assert rq.is_truncated_quote(rq.Quote(text="a" * 99, complete=True)) is False

    def test_quote_key_keeps_forty_chars(self) -> None:
        assert rq.quote_key("a" * 40 + "x") == rq.quote_key("a" * 40 + "y")
        assert rq.quote_key("a" * 39 + "x") != rq.quote_key("a" * 39 + "y")

    def test_english_dominance_at_half_the_characters(self) -> None:
        def kept(text: str) -> list[str]:
            return rq.prose_sentences([rq.make_paragraph("a", 0, text, index=0)])

        assert kept("abcdeあいうえお") == []
        assert kept("abcdあいうえおか") == ["abcdあいうえおか"]


class TestKnownCitationLimitations:
    @pytest.mark.parametrize("bracket", ["[第1四半期]", "[FY2026]"])
    def test_known_limitation_bracketed_labels_outside_quotes_count_as_legacy_sources(self, bracket: str) -> None:
        # The legacy form is "any bracket of at least four characters"; no further rule is added,
        # so period labels and fiscal-year tags are indistinguishable from article titles.
        assert [c.kind for c in rq.extract_citations(f"本文{bracket}の説明。")] == ["legacy"]
