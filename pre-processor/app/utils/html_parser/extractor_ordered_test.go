package html_parser

import (
	"strings"
	"testing"
)

func TestExtractArticleTextOrdered_PreservesDocumentOrder(t *testing.T) {
	input := `<html><body>
		<nav>Skip navigation</nav>
		<script>alert('xss');</script>
		<h2>First Section</h2>
		<p>First paragraph text.</p>
		<ul><li>Bullet one</li><li>Bullet two</li></ul>
		<h2>Second Section</h2>
		<p>Second paragraph text.</p>
		<footer>Skip footer</footer>
	</body></html>`

	got := string(ExtractArticleTextOrdered(input))

	firstHeading := strings.Index(got, "First Section")
	firstPara := strings.Index(got, "First paragraph text.")
	bulletOne := strings.Index(got, "Bullet one")
	secondHeading := strings.Index(got, "Second Section")
	secondPara := strings.Index(got, "Second paragraph text.")

	if firstHeading < 0 || firstPara < 0 || bulletOne < 0 || secondHeading < 0 || secondPara < 0 {
		t.Fatalf("missing expected segments in extracted output:\n%s", got)
	}
	if firstHeading >= firstPara || firstPara >= bulletOne || bulletOne >= secondHeading || secondHeading >= secondPara {
		t.Fatalf("segments out of document order:\n%s", got)
	}
	if strings.Contains(got, "Skip navigation") || strings.Contains(got, "alert") || strings.Contains(got, "Skip footer") {
		t.Fatalf("non-content elements leaked into extracted output:\n%s", got)
	}
}

func TestExtractArticleTextOrdered_PreservesPlainTextParagraphBreaks(t *testing.T) {
	input := "Paragraph one.\n\nParagraph two.\n\nParagraph three."
	got := string(ExtractArticleTextOrdered(input))
	if got != input {
		t.Fatalf("expected plain text paragraphs preserved, got %q", got)
	}
}

func TestExtractArticleTextOrdered_AvoidsNestedParagraphDuplication(t *testing.T) {
	input := `<div><ul><li><p>Nested list paragraph</p></li></ul><pre><code>fmt.Println("hi")</code></pre></div>`
	got := string(ExtractArticleTextOrdered(input))
	if strings.Count(got, "Nested list paragraph") != 1 {
		t.Fatalf("expected nested paragraph once, got %q", got)
	}
	if strings.Count(got, `fmt.Println("hi")`) != 1 {
		t.Fatalf("expected pre code once, got %q", got)
	}
}

func TestExtractArticleTextOrdered_FigcaptionAndTable(t *testing.T) {
	input := `<html><body>
		<nav>Skip nav</nav>
		<p>Intro text.</p>
		<figure><figcaption>Bare caption.</figcaption></figure>
		<figure><figcaption><p>Caption one.</p><p>Caption two.</p></figcaption></figure>
		<table>
			<caption>Sample table</caption>
			<tr><th>Name</th><th>Count</th></tr>
			<tr><td>Row A</td><td>5</td></tr>
		</table>
		<p>Outro text.</p>
	</body></html>`

	got := string(ExtractArticleTextOrdered(input))
	if strings.Contains(got, "Skip nav") {
		t.Fatalf("expected nav dropped, got %q", got)
	}
	ordered := []string{
		"Intro text.",
		"Bare caption.",
		"Caption one.",
		"Caption two.",
		"Sample table",
		"Name | Count",
		"Row A | 5",
		"Outro text.",
	}
	last := -1
	for _, want := range ordered {
		if strings.Count(got, want) != 1 {
			t.Fatalf("expected %q once, got %q", want, got)
		}
		idx := strings.Index(got, want)
		if idx <= last {
			t.Fatalf("expected %q in document order, got %q", want, got)
		}
		last = idx
	}
}
