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
func ExtractArticleTextOrdered(raw string) ArticleText {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}

	if isExtractedText(trimmed) {
		return ArticleText(normalizeParagraphWhitespace(trimmed))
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
						return ArticleText(extractOrderedBlocks(html))
					}
				}
				return ArticleText(normalizeParagraphWhitespace(text))
			}
		}
	}

	return ArticleText(extractOrderedBlocks(trimmed))
}

const blockBreakSelector = "h1, h2, h3, h4, h5, h6, p, li, blockquote, pre, figcaption, caption, table, div, section, article, main, figure, br, hr"

func extractOrderedBlocks(html string) string {
	blocks, err := extractOrderedBlockList(html, "- ")
	if err != nil {
		return normalizeWhitespace(StripTags(html))
	}
	if len(blocks) == 0 {
		p := bluemonday.StrictPolicy()
		return normalizeParagraphWhitespace(p.Sanitize(html))
	}
	return strings.Join(blocks, "\n\n")
}

func extractOrderedBlockList(html string, listPrefix string) ([]string, error) {
	doc, err := goquery.NewDocumentFromReader(strings.NewReader(html))
	if err != nil {
		return nil, err
	}
	var blocks []string
	walkBlockNodes(doc.Contents(), listPrefix, &blocks)
	return blocks, nil
}

func walkBlockNodes(nodes *goquery.Selection, listPrefix string, blocks *[]string) {
	var inlineBuf strings.Builder
	flushInline := func() {
		if norm := normalizeWhitespace(inlineBuf.String()); norm != "" {
			*blocks = append(*blocks, norm)
		}
		inlineBuf.Reset()
	}

	nodes.Each(func(_ int, s *goquery.Selection) {
		tag := goquery.NodeName(s)
		switch tag {
		case "#comment", "head", "script", "style", "noscript":
			return
		case "#text":
			inlineBuf.WriteString(s.Text())
		case "br", "hr":
			flushInline()
		case "pre":
			flushInline()
			// Emit <pre> once without descending into inner <code>.
			if text := strings.TrimSpace(s.Text()); text != "" {
				*blocks = append(*blocks, text)
			}
		case "h1", "h2", "h3", "h4", "h5", "h6", "p", "li", "blockquote":
			flushInline()
			if s.Find("table, figcaption, caption").Length() > 0 {
				walkBlockNodes(s.Contents(), listPrefix, blocks)
				return
			}
			if norm := normalizeWhitespace(s.Text()); norm != "" {
				if tag == "li" && listPrefix != "" {
					*blocks = append(*blocks, listPrefix+norm)
				} else {
					*blocks = append(*blocks, norm)
				}
			}
		case "figcaption", "caption":
			flushInline()
			if s.Find(blockBreakSelector).Length() > 0 {
				walkBlockNodes(s.Contents(), listPrefix, blocks)
				return
			}
			if norm := normalizeWhitespace(s.Text()); norm != "" {
				*blocks = append(*blocks, norm)
			}
		case "table":
			flushInline()
			walkTable(s, listPrefix, blocks)
		case "div", "section", "article", "main", "figure", "body":
			flushInline()
			if s.Find(blockBreakSelector).Length() > 0 {
				walkBlockNodes(s.Contents(), listPrefix, blocks)
				return
			}
			if norm := normalizeWhitespace(s.Text()); norm != "" {
				*blocks = append(*blocks, norm)
			}
		default:
			if s.Find(blockBreakSelector).Length() > 0 {
				flushInline()
				walkBlockNodes(s.Contents(), listPrefix, blocks)
				return
			}
			inlineBuf.WriteString(s.Text())
		}
	})
	flushInline()
}

func walkTable(table *goquery.Selection, listPrefix string, blocks *[]string) {
	var rows []string
	flushRows := func() {
		if len(rows) > 0 {
			*blocks = append(*blocks, strings.Join(rows, "\n"))
			rows = nil
		}
	}

	var walkChildren func(nodes *goquery.Selection)
	walkChildren = func(nodes *goquery.Selection) {
		nodes.Each(func(_ int, s *goquery.Selection) {
			switch goquery.NodeName(s) {
			case "caption":
				flushRows()
				if s.Find(blockBreakSelector).Length() > 0 {
					walkBlockNodes(s.Contents(), listPrefix, blocks)
				} else if norm := normalizeWhitespace(s.Text()); norm != "" {
					*blocks = append(*blocks, norm)
				}
			case "thead", "tbody", "tfoot":
				walkChildren(s.Contents())
			case "tr":
				walkTableRow(s, listPrefix, &rows, flushRows, blocks)
			case "table":
				flushRows()
				walkTable(s, listPrefix, blocks)
			}
		})
	}

	walkChildren(table.Contents())
	flushRows()
}

func walkTableRow(tr *goquery.Selection, listPrefix string, rows *[]string, flushRows func(), blocks *[]string) {
	var cells []string
	flushCells := func() {
		if len(cells) > 0 {
			*rows = append(*rows, strings.Join(cells, " | "))
			cells = nil
		}
	}

	tr.Contents().Each(func(_ int, cell *goquery.Selection) {
		tag := goquery.NodeName(cell)
		if tag != "td" && tag != "th" {
			return
		}
		if cell.Find("table").Length() == 0 {
			if text := collectCellText(cell); text != "" {
				cells = append(cells, text)
			}
			return
		}
		// Flush outer row content around nested tables so text stays ordered once.
		flushCells()
		flushRows()
		walkBlockNodes(cell.Contents(), listPrefix, blocks)
	})
	flushCells()
}

func collectCellText(cell *goquery.Selection) string {
	var parts []string
	walkBlockNodes(cell.Contents(), "", &parts)
	return strings.Join(parts, " ")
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
