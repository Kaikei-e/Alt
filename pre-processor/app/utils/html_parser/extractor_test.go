package html_parser

import (
	"strings"
	"testing"
)

func TestExtractArticleText_PlainText(t *testing.T) {
	input := "This is plain text without any HTML tags."
	result := string(ExtractArticleText(input))
	if result != input {
		t.Errorf("Expected plain text to be returned as-is, got: %s", result)
	}
}

func TestExtractArticleText_EmptyString(t *testing.T) {
	result := string(ExtractArticleText(""))
	if result != "" {
		t.Errorf("Expected empty string, got: %s", result)
	}
}

func TestExtractArticleText_SimpleHTML(t *testing.T) {
	input := "<html><body><p>This is a paragraph.</p><p>This is another paragraph.</p></body></html>"
	result := string(ExtractArticleText(input))
	if !strings.Contains(result, "This is a paragraph") {
		t.Errorf("Expected to extract paragraph text, got: %s", result)
	}
	if !strings.Contains(result, "This is another paragraph") {
		t.Errorf("Expected to extract second paragraph text, got: %s", result)
	}
}

func TestExtractArticleText_WithScriptAndStyle(t *testing.T) {
	input := `<html><head><script>alert('test');</script><style>body { color: red; }</style></head><body><p>This is content.</p></body></html>`
	result := string(ExtractArticleText(input))
	if strings.Contains(result, "alert") {
		t.Errorf("Script content should be removed, got: %s", result)
	}
	if strings.Contains(result, "color: red") {
		t.Errorf("Style content should be removed, got: %s", result)
	}
	if !strings.Contains(result, "This is content") {
		t.Errorf("Expected to extract paragraph text, got: %s", result)
	}
}

func TestExtractArticleText_WithHeaders(t *testing.T) {
	input := "<html><body><h1>Main Title</h1><p>Paragraph text.</p><h2>Subtitle</h2></body></html>"
	result := string(ExtractArticleText(input))
	if !strings.Contains(result, "Main Title") {
		t.Errorf("Expected to extract h1 text, got: %s", result)
	}
	if !strings.Contains(result, "Subtitle") {
		t.Errorf("Expected to extract h2 text, got: %s", result)
	}
	if !strings.Contains(result, "Paragraph text") {
		t.Errorf("Expected to extract paragraph text, got: %s", result)
	}
}

func TestExtractArticleText_WithListItems(t *testing.T) {
	input := "<html><body><ul><li>First item</li><li>Second item</li></ul></body></html>"
	result := string(ExtractArticleText(input))
	if !strings.Contains(result, "First item") {
		t.Errorf("Expected to extract first list item, got: %s", result)
	}
	if !strings.Contains(result, "Second item") {
		t.Errorf("Expected to extract second list item, got: %s", result)
	}
}

func TestExtractArticleText_NextJSData(t *testing.T) {
	// Note: Next.js extraction depends on the exact JSON structure
	// This test verifies that the function handles Next.js data gracefully
	// Even if extraction fails, it should fall back to regular HTML parsing
	input := `<html><body><script id="__NEXT_DATA__">{"props":{"pageProps":{"article":{"title":"Test Article","bodyHtml":"<p>Article body content</p>"}}}}}</script><p>Fallback content</p></body></html>`
	result := string(ExtractArticleText(input))
	// The result should contain either the extracted Next.js content or fallback content
	if result == "" {
		t.Errorf("Expected to extract some content, got empty string")
	}
	// Verify that we get meaningful content (either from Next.js or fallback)
	if !strings.Contains(result, "Fallback content") && !strings.Contains(result, "Test Article") && !strings.Contains(result, "Article body content") {
		t.Errorf("Expected to extract content from Next.js data or fallback, got: %s", result)
	}
}

func TestStripTags_SimpleHTML(t *testing.T) {
	input := "<p>This is a <strong>test</strong> paragraph.</p>"
	result := StripTags(input)
	expected := "This is a test paragraph."
	if strings.TrimSpace(result) != expected {
		t.Errorf("Expected '%s', got '%s'", expected, result)
	}
}

func TestStripTags_WithScript(t *testing.T) {
	input := "<p>Content</p><script>alert('test');</script><p>More content</p>"
	result := StripTags(input)
	if strings.Contains(result, "alert") {
		t.Errorf("Script content should be removed, got: %s", result)
	}
	if !strings.Contains(result, "Content") {
		t.Errorf("Expected to keep paragraph content, got: %s", result)
	}
}

func TestNormalizeWhitespace(t *testing.T) {
	input := "This   has    multiple     spaces"
	result := normalizeWhitespace(input)
	expected := "This has multiple spaces"
	if result != expected {
		t.Errorf("Expected '%s', got '%s'", expected, result)
	}
}

func TestExtractTitle_FromTitleTag(t *testing.T) {
	input := "<html><head><title>Test Title</title></head><body></body></html>"
	result := ExtractTitle(input)
	if result != "Test Title" {
		t.Errorf("Expected 'Test Title', got '%s'", result)
	}
}

func TestExtractTitle_FromOGTag(t *testing.T) {
	input := `<html><head><meta property="og:title" content="OG Title"></head><body></body></html>`
	result := ExtractTitle(input)
	if result != "OG Title" {
		t.Errorf("Expected 'OG Title', got '%s'", result)
	}
}

func TestExtractTitle_FromH1(t *testing.T) {
	input := "<html><body><h1>H1 Title</h1></body></html>"
	result := ExtractTitle(input)
	if result != "H1 Title" {
		t.Errorf("Expected 'H1 Title', got '%s'", result)
	}
}

func TestExtractTitle_NoTitle(t *testing.T) {
	input := "<html><body><p>No title here</p></body></html>"
	result := ExtractTitle(input)
	if result != "" {
		t.Errorf("Expected empty string, got '%s'", result)
	}
}

func TestExtractArticleText_RemovesIframeAndEmbed(t *testing.T) {
	input := `<html><body><p>Article content</p><iframe src="http://example.com"></iframe><embed src="video.swf"></embed><p>More content</p></body></html>`
	result := string(ExtractArticleText(input))
	if strings.Contains(result, "iframe") || strings.Contains(result, "embed") {
		t.Errorf("Iframe and embed tags should be removed, got: %s", result)
	}
	if !strings.Contains(result, "Article content") {
		t.Errorf("Expected to keep article content, got: %s", result)
	}
	if !strings.Contains(result, "More content") {
		t.Errorf("Expected to keep more content, got: %s", result)
	}
}

func TestExtractArticleText_RemovesSocialMediaElements(t *testing.T) {
	input := `<html><body><p>Article content</p><div class="social-share">Share buttons</div><div id="twitter-widget">Twitter</div><p>More content</p></body></html>`
	result := string(ExtractArticleText(input))
	if strings.Contains(result, "Share buttons") || strings.Contains(result, "Twitter") {
		t.Errorf("Social media elements should be removed, got: %s", result)
	}
	if !strings.Contains(result, "Article content") {
		t.Errorf("Expected to keep article content, got: %s", result)
	}
}

func TestExtractArticleText_RemovesCommentSections(t *testing.T) {
	input := `<html><body><p>Article content</p><div class="comments">Comment section</div><div id="comment-form">Comment form</div><p>More content</p></body></html>`
	result := string(ExtractArticleText(input))
	if strings.Contains(result, "Comment section") || strings.Contains(result, "Comment form") {
		t.Errorf("Comment sections should be removed, got: %s", result)
	}
	if !strings.Contains(result, "Article content") {
		t.Errorf("Expected to keep article content, got: %s", result)
	}
}

func TestExtractArticleText_RemovesInlineStylesAndEventHandlers(t *testing.T) {
	input := `<html><body><p style="color: red;">Article content</p><button onclick="alert('test')">Click me</button><p>More content</p></body></html>`
	result := string(ExtractArticleText(input))
	// Styles and event handlers should be removed, but content should remain
	if !strings.Contains(result, "Article content") {
		t.Errorf("Expected to keep article content, got: %s", result)
	}
	if !strings.Contains(result, "More content") {
		t.Errorf("Expected to keep more content, got: %s", result)
	}
	// Event handler code should not appear in text
	if strings.Contains(result, "alert") {
		t.Errorf("Event handler code should be removed, got: %s", result)
	}
}

func TestExtractArticleText_ReadabilityFallback(t *testing.T) {
	bodyContent := strings.Repeat("Important content that must be extracted. ", 20)
	input := `<html>
		<head><title>Short Title</title></head>
		<body>
			<h1>Short Title</h1>
			<div class="content" style="font-size: 10px;">
				<p>` + bodyContent + `</p>
			</div>
		</body>
	</html>`

	result := string(ExtractArticleText(input))

	// We expect the result to contain the body content.
	// If the current implementation (readability) returns just the title (which is likely if it penalizes the div or thinks it's boilerplate),
	// this test will fail. If it passes, then `readability` is smarter than I thought, but I'll still implement the safety check.
	if !strings.Contains(result, "Important content") {
		t.Errorf("Expected result to contain body content, but it was missing. Result start: %s...", result[:min(len(result), 50)])
	}

	// Also ensure we didn't just get the title
	if len(result) < 100 {
		t.Errorf("Result too short: %d chars. Expected > 100.", len(result))
	}
}

func TestExtractArticleText_Figcaption(t *testing.T) {
	t.Run("photo article with most text in figcaptions stays above 100 runes", func(t *testing.T) {
		input := `<html><body><article>
			<p>A brief note on the exhibit.</p>
			<figure><img src="a.jpg" alt="a"><figcaption>Stone arch bridge standing over a calm river at dawn with mist lifting from the water.</figcaption></figure>
			<figure><img src="b.jpg" alt="b"><figcaption>Narrow wooden walkway following the cliff edge above pine trees in late autumn.</figcaption></figure>
		</article></body></html>`

		result := string(ExtractArticleText(input))
		if !strings.Contains(result, "Stone arch bridge") {
			t.Errorf("Expected first figcaption text, got: %q", result)
		}
		if !strings.Contains(result, "Narrow wooden walkway") {
			t.Errorf("Expected second figcaption text, got: %q", result)
		}
		if len([]rune(result)) < 100 {
			t.Errorf("Expected extracted text >= 100 runes, got %d: %q", len([]rune(result)), result)
		}
	})

	t.Run("figcaption with nested paragraphs does not duplicate or join words", func(t *testing.T) {
		input := `<html><body><figure><img src="c.jpg"><figcaption><p>Harbor cranes at sunset.</p><p>Photographed from the west pier.</p></figcaption></figure></body></html>`

		result := string(ExtractArticleText(input))
		if strings.Count(result, "Harbor cranes at sunset.") != 1 {
			t.Errorf("Expected first caption paragraph once, got: %q", result)
		}
		if strings.Count(result, "Photographed from the west pier.") != 1 {
			t.Errorf("Expected second caption paragraph once, got: %q", result)
		}
		if strings.Contains(result, "sunset.Photographed") {
			t.Errorf("Expected separation between nested caption paragraphs, got: %q", result)
		}
	})

	t.Run("figcaption with direct text and paragraph keeps both once in order", func(t *testing.T) {
		input := `<html><body><figure><figcaption>Lead caption.<p>Detail line.</p></figcaption></figure></body></html>`

		result := string(ExtractArticleText(input))
		lead := strings.Index(result, "Lead caption.")
		detail := strings.Index(result, "Detail line.")
		if lead < 0 || detail < 0 || lead >= detail {
			t.Errorf("Expected both caption parts in order, got: %q", result)
		}
		if strings.Count(result, "Detail line.") != 1 {
			t.Errorf("Expected detail line once, got: %q", result)
		}
	})

	t.Run("long photo article with figcaptions passes through readability", func(t *testing.T) {
		cap1 := "Stone arch bridge standing over a calm river at dawn with mist lifting from the quiet valley water below."
		cap2 := "Narrow wooden walkway following the rocky cliff edge above dark green pine trees in crisp late autumn light."
		cap3 := "Small fishing boats tied along the weathered timber dock before sunrise while lanterns reflect on the harbor."
		input := `<html><head><title>Photo Essay</title></head><body><article>` +
			`<p>A short gallery introduction.</p>` +
			`<figure><img src="a.jpg" alt="a"><figcaption>` + cap1 + `</figcaption></figure>` +
			`<figure><img src="b.jpg" alt="b"><figcaption>` + cap2 + `</figcaption></figure>` +
			`<figure><img src="c.jpg" alt="c"><figcaption>` + cap3 + `</figcaption></figure>` +
			`</article></body></html>`

		result := string(ExtractArticleText(input))
		for _, want := range []string{"A short gallery introduction.", cap1, cap2, cap3} {
			if strings.Count(result, want) != 1 {
				t.Errorf("Expected %q once, got: %q", want, result)
			}
		}
	})
}

func TestExtractArticleText_Table(t *testing.T) {
	t.Run("data table preserves caption, rows, and cell separation", func(t *testing.T) {
		input := `<html><body><p>Summary below.</p><table>
			<caption>Quarterly counts</caption>
			<thead><tr><th>Quarter</th><th>Items</th></tr></thead>
			<tbody><tr><td>Q1</td><td>12</td></tr><tr><td>Q2</td><td>18</td></tr></tbody>
		</table><p>End note.</p></body></html>`

		result := string(ExtractArticleText(input))
		wantParts := []string{
			"Summary below.",
			"Quarterly counts",
			"Quarter | Items",
			"Q1 | 12",
			"Q2 | 18",
			"End note.",
		}
		last := -1
		for _, part := range wantParts {
			idx := strings.Index(result, part)
			if idx < 0 {
				t.Fatalf("Missing %q in extracted output: %q", part, result)
			}
			if idx <= last {
				t.Fatalf("Out of document order at %q in extracted output: %q", part, result)
			}
			last = idx
		}
	})

	t.Run("layout table with paragraphs inside cells emits text once", func(t *testing.T) {
		input := `<html><body><table><tr>
			<td></td>
			<td><p>First cell line.</p><p>Second cell line.</p></td>
			<td>Side note.</td>
		</tr></table></body></html>`

		result := string(ExtractArticleText(input))
		for _, want := range []string{"First cell line.", "Second cell line.", "Side note."} {
			if strings.Count(result, want) != 1 {
				t.Errorf("Expected %q exactly once, got: %q", want, result)
			}
		}
		if strings.Contains(result, "line.Second") {
			t.Errorf("Expected whitespace between cell paragraphs, got: %q", result)
		}
		if strings.HasPrefix(result, "|") {
			t.Errorf("Expected empty leading cell omitted, got: %q", result)
		}
	})

	t.Run("nested table does not duplicate text and keeps document order", func(t *testing.T) {
		input := `<html><body><table>
			<tr><td>Outer before</td></tr>
			<tr><td><table><tr><th>Key</th><th>Val</th></tr><tr><td>Alpha</td><td>1</td></tr></table></td></tr>
			<tr><td>Outer after</td></tr>
		</table></body></html>`

		result := string(ExtractArticleText(input))
		for _, want := range []string{"Outer before", "Key | Val", "Alpha | 1", "Outer after"} {
			if strings.Count(result, want) != 1 {
				t.Fatalf("Expected %q exactly once, got: %q", want, result)
			}
		}
		before := strings.Index(result, "Outer before")
		inner := strings.Index(result, "Alpha | 1")
		after := strings.Index(result, "Outer after")
		if before >= inner || inner >= after {
			t.Fatalf("Expected document order across nested table, got: %q", result)
		}
	})

	t.Run("table inside readability-sized article stays intact", func(t *testing.T) {
		intro := strings.Repeat("This article summarizes the measured results from the trial run. ", 4)
		input := `<html><head><title>Trial Report</title></head><body><article>` +
			`<p>` + intro + `</p>` +
			`<table><caption>Trial summary</caption><thead><tr><th>Metric</th><th>Value</th></tr></thead>` +
			`<tbody><tr><td>Latency</td><td>12ms</td></tr><tr><td>Errors</td><td>0</td></tr></tbody></table>` +
			`<p>Conclusion follows the table.</p></article></body></html>`

		result := string(ExtractArticleText(input))
		for _, want := range []string{"Trial summary", "Metric | Value", "Latency | 12ms", "Errors | 0", "Conclusion follows the table."} {
			if strings.Count(result, want) != 1 {
				t.Fatalf("Expected %q once, got: %q", want, result)
			}
		}
	})
}

func TestExtractArticleText_PreCodeAppearsOnce(t *testing.T) {
	input := `<html><body><p>Example code follows.</p><pre><code>func add(a, b int) int {
	return a + b
}</code></pre><p>Done.</p></body></html>`

	result := string(ExtractArticleText(input))
	snippet := "func add(a, b int) int"
	if count := strings.Count(result, snippet); count != 1 {
		t.Fatalf("Expected code block once, got %d times in: %q", count, result)
	}
}

func TestExtractArticleText_PreservesDocumentOrderAndDropsChrome(t *testing.T) {
	input := `<html><body>
		<nav>Menu links</nav>
		<div class="social-share">Share now</div>
		<h2>Part One</h2>
		<p>Opening paragraph.</p>
		<figure><figcaption>Diagram note.</figcaption></figure>
		<pre><code>x := 1</code></pre>
		<table><tr><td>Col A</td><td>Col B</td></tr></table>
		<h2>Part Two</h2>
		<ul><li><p>Item text.</p></li></ul>
		<p>Closing paragraph.</p>
		<footer>Footer links</footer>
	</body></html>`

	result := string(ExtractArticleText(input))
	for _, dropped := range []string{"Menu links", "Share now", "Footer links"} {
		if strings.Contains(result, dropped) {
			t.Errorf("Expected %q dropped, got: %q", dropped, result)
		}
	}
	ordered := []string{
		"Part One",
		"Opening paragraph.",
		"Diagram note.",
		"x := 1",
		"Col A | Col B",
		"Part Two",
		"Item text.",
		"Closing paragraph.",
	}
	last := -1
	for _, want := range ordered {
		if strings.Count(result, want) != 1 {
			t.Fatalf("Expected %q once, got: %q", want, result)
		}
		idx := strings.Index(result, want)
		if idx <= last {
			t.Fatalf("Expected %q in document order, got: %q", want, result)
		}
		last = idx
	}
}
