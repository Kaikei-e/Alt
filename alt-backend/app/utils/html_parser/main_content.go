package html_parser

import (
	"fmt"
	"slices"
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
		return rejoinSplitArticle(cleanedHTML, article)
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
	// go-readability may choose a narrower container the second time and lose sentences.
	if countPlainProse(prose.Node) < countPlainProse(article.Node) {
		return article, nil
	}
	return prose, nil
}

// rejoinSplitArticle re-reads a page whose article element wraps every few paragraphs in boxes of their own:
// go-readability takes one box and leaves the rest.
func rejoinSplitArticle(cleanedHTML string, picked readability.Article) (readability.Article, error) {
	doc, err := goquery.NewDocumentFromReader(strings.NewReader(cleanedHTML))
	if err != nil {
		return readability.Article{}, fmt.Errorf("parse page for split article: %w", err)
	}
	var whole *html.Node
	most := 0
	doc.Find("article").Each(func(_ int, s *goquery.Selection) {
		if prose := countPlainProse(s.Nodes[0]); prose > most {
			whole, most = s.Nodes[0], prose
		}
	})
	if whole == nil || countPlainProse(picked.Node)*5 >= most*4 {
		return picked, nil
	}
	goquery.NewDocumentFromNode(whole).Find("div, section, ul, ol").FilterFunction(func(_ int, s *goquery.Selection) bool {
		linked, plain := countLinkText(s.Nodes[0])
		return linked > plain && countPlainProse(s.Nodes[0]) == 0
	}).Remove()
	unwrapBoxes(whole)
	joined, err := readability.FromDocument(doc.Nodes[0], nil)
	if err != nil {
		return readability.Article{}, fmt.Errorf("parse main content of split article: %w", err)
	}
	if joined.Node == nil || countPlainProse(joined.Node) <= countPlainProse(picked.Node) {
		return picked, nil
	}
	return joined, nil
}

// unwrapBoxes replaces each div or section below n that adds no text of its own with its children.
func unwrapBoxes(n *html.Node) {
	for c := n.FirstChild; c != nil; {
		next := c.NextSibling
		unwrapBoxes(c)
		if (c.DataAtom == atom.Div || c.DataAtom == atom.Section) && !hasOwnText(c) {
			for g := c.FirstChild; g != nil; g = c.FirstChild {
				c.RemoveChild(g)
				n.InsertBefore(g, c)
			}
			n.RemoveChild(c)
		}
		c = next
	}
}

func hasOwnText(n *html.Node) bool {
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if c.Type == html.TextNode && strings.TrimSpace(c.Data) != "" {
			return true
		}
	}
	return false
}

// countLinkText splits the non-space characters under n into those inside an a[href] and those outside.
func countLinkText(n *html.Node) (linked, plain int) {
	walkText(n, false, func(text string, inLink bool) {
		if inLink {
			linked += countNonSpace(text)
		} else {
			plain += countNonSpace(text)
		}
	})
	return linked, plain
}

// countPlainProse counts sentences only: a lost date or button label is no loss to the reader.
func countPlainProse(n *html.Node) int {
	prose := 0
	walkText(n, false, func(text string, inLink bool) {
		if !inLink && strings.ContainsAny(text, "。．！？.!?") {
			prose += countNonSpace(text)
		}
	})
	return prose
}

func walkText(n *html.Node, inLink bool, visit func(text string, inLink bool)) {
	if n.Type == html.TextNode {
		visit(n.Data, inLink)
		return
	}
	inLink = inLink || isLinkNode(n)
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		walkText(c, inLink, visit)
	}
}

func countNonSpace(s string) int {
	count := 0
	for _, r := range s {
		if !unicode.IsSpace(r) {
			count++
		}
	}
	return count
}

func isLinkNode(n *html.Node) bool {
	return n.DataAtom == atom.A && slices.ContainsFunc(n.Attr, func(a html.Attribute) bool { return a.Key == "href" })
}
