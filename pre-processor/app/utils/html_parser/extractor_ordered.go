package html_parser

import (
	"strings"

	"codeberg.org/readeck/go-readability/v2"
	"github.com/PuerkitoBio/goquery"
	"github.com/microcosm-cc/bluemonday"
)

// ExtractArticleTextOrdered converts raw article HTML into plain-text paragraphs
// while strictly preserving DOM document order (unlike ExtractArticleText which
// groups all headings before all paragraphs). Plain-text inputs preserve existing
// paragraph breaks (\n\n).
func ExtractArticleTextOrdered(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}

	// Short-circuit if the payload is already plain text, preserving paragraph breaks.
	if !strings.Contains(trimmed, "<") {
		return normalizeParagraphWhitespace(trimmed)
	}

	doc, err := goquery.NewDocumentFromReader(strings.NewReader(trimmed))
	if err == nil {
		doc.Find("head, script, style, noscript, title, aside, nav, header, footer").Remove()
		doc.Find("iframe, embed, object, video, audio, canvas").Remove()
		doc.Find("[class*='social'], [class*='share'], [class*='twitter'], [class*='facebook'], [class*='instagram'], [class*='linkedin']").Remove()
		doc.Find("[id*='social'], [id*='share'], [id*='twitter'], [id*='facebook']").Remove()
		doc.Find("[class*='comment'], [id*='comment'], [class*='discussion'], [id*='discussion']").Remove()
		doc.Find("meta, link[rel='stylesheet'], link[rel='preload'], link[rel='prefetch'], link[rel='dns-prefetch']").Remove()

		if cleanedHTML, htmlErr := doc.Html(); htmlErr == nil && cleanedHTML != "" {
			trimmed = cleanedHTML
		}
	}

	article, err := readability.FromReader(strings.NewReader(trimmed), nil)
	if err == nil {
		var textBuf strings.Builder
		if renderErr := article.RenderText(&textBuf); renderErr == nil {
			text := strings.TrimSpace(textBuf.String())
			if len(text) >= 200 {
				var htmlBuf strings.Builder
				if htmlErr := article.RenderHTML(&htmlBuf); htmlErr == nil {
					html := strings.TrimSpace(htmlBuf.String())
					if html != "" {
						return extractOrderedBlocks(html)
					}
				}
				return normalizeParagraphWhitespace(text)
			}
		}
	}

	return extractOrderedBlocks(trimmed)
}

func extractOrderedBlocks(html string) string {
	doc, err := goquery.NewDocumentFromReader(strings.NewReader(html))
	if err != nil {
		return normalizeWhitespace(StripTags(html))
	}

	const blockSelector = "h1, h2, h3, h4, h5, h6, p, li, blockquote, pre"
	var blocks []string

	doc.Find(blockSelector).Each(func(_ int, s *goquery.Selection) {
		// Skip nested block elements (e.g. <p> inside <li> or <blockquote>) so text is not duplicated.
		if s.ParentsFiltered(blockSelector).Length() > 0 {
			return
		}
		tag := goquery.NodeName(s)
		text := strings.TrimSpace(s.Text())
		if text == "" {
			return
		}
		if tag == "pre" {
			blocks = append(blocks, text)
			return
		}
		normalized := normalizeWhitespace(text)
		if normalized == "" {
			return
		}
		if tag == "li" {
			blocks = append(blocks, "- "+normalized)
			return
		}
		blocks = append(blocks, normalized)
	})

	if len(blocks) == 0 {
		p := bluemonday.StrictPolicy()
		return normalizeParagraphWhitespace(p.Sanitize(html))
	}

	return strings.Join(blocks, "\n\n")
}

func normalizeParagraphWhitespace(s string) string {
	rawParagraphs := strings.Split(strings.ReplaceAll(s, "\r\n", "\n"), "\n\n")
	cleaned := make([]string, 0, len(rawParagraphs))
	for _, p := range rawParagraphs {
		norm := normalizeWhitespace(p)
		if norm != "" {
			cleaned = append(cleaned, norm)
		}
	}
	return strings.Join(cleaned, "\n\n")
}
