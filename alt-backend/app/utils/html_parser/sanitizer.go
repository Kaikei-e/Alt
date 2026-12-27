package html_parser

import (
	"regexp"
	"strings"

	"github.com/PuerkitoBio/goquery"
	"github.com/microcosm-cc/bluemonday"
)

var footnoteID = regexp.MustCompile(`^[\p{L}\p{N}_:.-]+$`)

// ExtractArticleHTML extracts main article content and returns sanitized HTML.
// Unlike ExtractArticleText which returns plain text, this preserves structural HTML
// (headers, lists, code blocks, images, links) while removing unsafe elements.
// It uses go-readability for content extraction and bluemonday for sanitization.
func ExtractArticleHTML(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}

	// Short-circuit if the payload is already plain text (no HTML tags).
	if !strings.Contains(trimmed, "<") {
		if len(trimmed) < MinArticleLength {
			return ""
		}
		return trimmed
	}

	// Pre-process: Remove non-content elements before go-readability
	doc, err := goquery.NewDocumentFromReader(strings.NewReader(trimmed))
	var lead articleLead
	if err == nil {
		lead = findLead(doc)
		removeNonContentElements(doc)
		doc.Find("math").Remove()

		cleanedHTML, _ := doc.Html()
		if cleanedHTML != "" {
			trimmed = cleanedHTML
		}
	}

	// Use go-readability to extract main content
	article, err := parseMainContent(trimmed)
	if err == nil && article.Node != nil {
		lead.addTo(article.Node)
		var htmlBuf strings.Builder
		if err := article.RenderHTML(&htmlBuf); err == nil {
			html := strings.TrimSpace(htmlBuf.String())
			if html != "" {
				sanitized := sanitizeArticleHTML(html)
				if len(strings.TrimSpace(StripTags(sanitized))) >= MinArticleLength {
					return sanitized
				}
			}
		}
	}

	// Fallback: Sanitize the original HTML directly
	sanitized := sanitizeArticleHTML(trimmed)
	if len(strings.TrimSpace(StripTags(sanitized))) < MinArticleLength {
		return ""
	}
	return sanitized
}

// sanitizeArticleHTML sanitizes HTML using bluemonday while preserving rich content.
// It allows structural elements, text formatting, links, images, and tables
// while removing scripts, event handlers, and other potentially dangerous content.
func sanitizeArticleHTML(raw string) string {
	p := bluemonday.NewPolicy()

	// Structural elements
	p.AllowElements("article", "section", "div", "p", "span", "br")

	// Headers
	p.AllowElements("h1", "h2", "h3", "h4", "h5", "h6")

	// Lists
	p.AllowElements("ul", "ol", "li")

	// Quotes and code
	p.AllowElements("blockquote", "pre", "code")

	// Text formatting
	p.AllowElements("b", "strong", "i", "em", "u", "s", "del", "ins", "mark", "sub", "sup")

	// Links - allow http/https URLs and relative URLs
	p.AllowStandardURLs()
	p.AllowRelativeURLs(true)
	p.AllowAttrs("href").OnElements("a")
	p.RequireNoFollowOnLinks(false)
	p.RequireNoReferrerOnLinks(false)

	// NOTE: img tags are intentionally NOT allowed
	// - Alt doesn't fetch/display images anyway
	// - img tags are a major XSS vector (onerror, onload events)

	// Tables
	p.AllowElements("table", "thead", "tbody", "tfoot", "tr", "th", "td", "caption", "colgroup", "col")

	p.AllowAttrs("colspan", "rowspan").Matching(bluemonday.Integer).OnElements("th", "td")
	p.AllowAttrs("start").Matching(bluemonday.Integer).OnElements("ol")
	p.AllowAttrs("value").Matching(bluemonday.Integer).OnElements("li")
	// Targets of the links between a footnote and its number
	p.AllowAttrs("id").Matching(footnoteID).OnElements("a", "li", "p", "sup")

	// Horizontal rule
	p.AllowElements("hr")

	// Figure and figcaption for images with captions
	p.AllowElements("figure", "figcaption")

	// Definition lists
	p.AllowElements("dl", "dt", "dd")

	// Only allow safe URL schemes (http, https, mailto) - blocks javascript: and data:
	p.AllowURLSchemes("http", "https", "mailto")

	return p.Sanitize(raw)
}
