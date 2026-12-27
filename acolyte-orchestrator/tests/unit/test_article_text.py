"""HTML -> text conversion for article bodies read from alt-db."""

from __future__ import annotations

from acolyte.domain.article_text import html_to_text, truncate_at_sentence

MAX_CHARS = 50


def test_strips_tags_and_keeps_text() -> None:
    assert html_to_text("<p>Hello <b>world</b></p>") == "Hello world"


def test_block_elements_become_line_breaks() -> None:
    text = html_to_text("<p>First sentence.</p><p>Second sentence.</p><br>Third.")
    assert text.split("\n") == ["First sentence.", "Second sentence.", "Third."]


def test_script_and_style_content_is_dropped() -> None:
    html = "<style>.a{color:red}</style><p>Body</p><script>var x = '<p>';</script>"
    assert html_to_text(html) == "Body"


def test_entities_are_decoded() -> None:
    assert html_to_text("<p>A &amp; B &lt;ok&gt; &#65;</p>") == "A & B <ok> A"


def test_img_and_unclosed_fragments_leave_no_markup() -> None:
    text = html_to_text('<p>See <img src="https://example.com/a.png" alt="x"> here <a href="https://exa')
    assert "<" not in text
    assert "img" not in text
    assert text.startswith("See")


def test_whitespace_is_collapsed_within_lines() -> None:
    assert html_to_text("<p>a   b\t c</p>") == "a b c"


def test_table_row_is_one_line_with_spaced_cells() -> None:
    html = "<table><tr><th>売上高</th><td>100億円</td><td>120億円</td></tr><tr><td>利益</td><td>5億円</td></tr></table>"
    assert html_to_text(html).split("\n") == ["売上高 100億円 120億円", "利益 5億円"]


def test_definition_and_sectioning_elements_are_separated() -> None:
    html = "<dl><dt>Term</dt><dd>Meaning</dd></dl><nav>Menu</nav><aside>Side</aside><details><summary>Sum</summary>Body</details>"
    assert html_to_text(html).split("\n") == ["Term Meaning", "Menu", "Side", "Sum", "Body"]


def test_body_that_is_entirely_entity_encoded_html_is_unescaped_then_converted() -> None:
    assert html_to_text("&lt;p&gt;Encoded &lt;b&gt;body&lt;/b&gt;&lt;/p&gt;") == "Encoded body"


def test_prose_mentioning_an_escaped_script_tag_keeps_the_rest() -> None:
    html = "<p>Attackers inject a &lt;script&gt; tag. Example Corp patched the flaw in 2026.</p>"
    assert html_to_text(html) == "Attackers inject a <script> tag. Example Corp patched the flaw in 2026."


def test_prose_mentioning_escaped_comment_and_closing_tag_keeps_the_text() -> None:
    assert html_to_text("<p>Use &lt;!-- and --&gt; for comments.</p>") == "Use <!-- and --> for comments."
    assert html_to_text("<p>The &lt;/article&gt; tag closes it.</p>") == "The </article> tag closes it."


def test_code_like_text_in_a_real_html_body_is_not_reparsed() -> None:
    assert html_to_text("<p>x &lt; y and y &gt; z</p>") == "x < y and y > z"
    assert html_to_text("<p>A List&lt;String&gt; is typed.</p>") == "A List<String> is typed."
    assert html_to_text("<p>#include &lt;stdio.h&gt; is a header</p>") == "#include <stdio.h> is a header"


def test_double_encoded_apostrophe_is_decoded() -> None:
    assert html_to_text("<p>It&amp;#39;s fine</p>") == "It's fine"


def test_plain_text_passes_through() -> None:
    assert html_to_text("Plain body.") == "Plain body."


def test_lines_that_are_only_a_link_are_dropped() -> None:
    html = (
        "<p>The council of Exampleville approved the harbour plan on Monday.</p>"
        "<h2>Related</h2>"
        '<ul><li><a href="/a"><span>Example Airport reopens</span><time>18:10</time></a></li>'
        '<li>・<a href="/b">Example Museum extends hours</a> / <a href="/c">Example Zoo closes</a></li></ul>'
    )
    assert html_to_text(html).split("\n") == [
        "The council of Exampleville approved the harbour plan on Monday.",
        "Related",
    ]


def test_a_link_inside_a_sentence_keeps_the_whole_line() -> None:
    html = '<p><a href="/corp">Example Corp</a> opened a plant in <a href="/city">Exampleville</a>.</p>'
    assert html_to_text(html) == "Example Corp opened a plant in Exampleville."


def test_link_text_broken_over_several_lines_is_dropped() -> None:
    assert html_to_text('<p>Body.</p><a href="/a">\n  Example Airport\n  reopens\n</a>') == "Body."


def test_an_anchor_without_a_target_is_not_a_link() -> None:
    assert html_to_text('<p><a id="top">Example Corp opened a plant.</a></p>') == "Example Corp opened a plant."


def test_an_unclosed_link_does_not_swallow_the_text_after_it() -> None:
    html = '<p><a href="/a">Example Corp</p><p>The plan passed.</p><p><a href="/b">Example Zoo closes</a></p>'
    assert html_to_text(html) == "Example Corp\nThe plan passed."


def test_truncate_cuts_at_the_last_sentence_boundary() -> None:
    text = "First sentence here. Second sentence here. Third sentence is long."
    assert truncate_at_sentence(text, max_chars=45) == "First sentence here. Second sentence here."
    assert truncate_at_sentence("一文目です。二文目です。三文目です。", max_chars=14) == "一文目です。二文目です。"


def test_truncate_agrees_with_the_sentence_splitter() -> None:
    quoted = "「値上げは避けられない。」と社長は語った。次の文です。"
    assert truncate_at_sentence(quoted, max_chars=25) == "「値上げは避けられない。」と社長は語った。"
    abbreviation = "The U.S. market grew. Then it fell."
    assert truncate_at_sentence(abbreviation, max_chars=15) == "The U.S. market"


def test_truncate_leaves_short_text_alone() -> None:
    assert truncate_at_sentence("Short.", max_chars=50) == "Short."


def test_truncate_hard_cuts_when_there_is_no_boundary() -> None:
    assert truncate_at_sentence("x" * 100, max_chars=MAX_CHARS) == "x" * MAX_CHARS
