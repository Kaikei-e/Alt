package html_parser

import (
	"fmt"
	"strings"
	"unicode"

	"codeberg.org/readeck/go-readability/v2"
	"github.com/PuerkitoBio/goquery"
	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

const blockSelector = "article, section, div, ul, ol, li, p, h1, h2, h3, h4, h5, h6, " +
	"a[href]:has(div, p, h1, h2, h3, h4, h5, h6)"

// parseMainContent picks the article body out of a page whose non-content elements are already removed.
func parseMainContent(cleanedHTML string) (readability.Article, error) {
	article, err := readability.FromReader(strings.NewReader(cleanedHTML), nil)
	if err != nil {
		return readability.Article{}, fmt.Errorf("parse main content: %w", err)
	}
	if article.Node == nil {
		return article, nil
	}
	if linked, plain := countLinkText(article.Node); linked <= plain {
		return article, nil
	}

	// go-readability scores paragraphs inside a linked card as prose, so a list of other stories can outscore a short lead.
	doc, err := goquery.NewDocumentFromReader(strings.NewReader(cleanedHTML))
	if err != nil {
		return readability.Article{}, fmt.Errorf("parse page for link lists: %w", err)
	}
	doc.Find(blockSelector).FilterFunction(func(_ int, s *goquery.Selection) bool {
		linked, plain := countLinkText(s.Nodes[0])
		return linked > 0 && plain == 0
	}).Remove()

	prose, err := readability.FromDocument(doc.Nodes[0], nil)
	if err != nil {
		return readability.Article{}, fmt.Errorf("parse main content without link lists: %w", err)
	}
	var text strings.Builder
	if prose.Node != nil {
		_ = prose.RenderText(&text)
	}
	if len(strings.TrimSpace(text.String())) < MinArticleLength {
		return article, nil
	}
	return prose, nil
}

// countLinkText splits the non-space characters under n into those inside a link and those outside.
func countLinkText(n *html.Node) (linked, plain int) {
	var walk func(n *html.Node, inLink bool)
	walk = func(n *html.Node, inLink bool) {
		if n.Type == html.TextNode {
			for _, r := range n.Data {
				switch {
				case unicode.IsSpace(r):
				case inLink:
					linked++
				default:
					plain++
				}
			}
			return
		}
		inLink = inLink || n.DataAtom == atom.A
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c, inLink)
		}
	}
	walk(n, false)
	return linked, plain
}
