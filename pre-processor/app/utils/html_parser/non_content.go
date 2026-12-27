package html_parser

import (
	"slices"
	"strings"
	"unicode"

	"github.com/PuerkitoBio/goquery"
	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

// minArticleProse separates a short article with comments from a commentary whose own box is named after comments.
const minArticleProse = 100

var (
	remarkNames     = []string{"comment", "discussion"}
	peripheralNames = []string{"social", "share", "twitter", "facebook", "instagram", "linkedin", "menu", "sidebar", "widget"}

	// Page builders wrap every block of the article itself in widgets, and a commentary is an article.
	articleNames = strings.NewReplacer("elementor-widget", "", "so-panel widget", "", "widget_", "", "commentary", "")
)

// removeNonContentElements removes what surrounds an article: scripts, embeds, navigation, comments, share bars and sidebars.
// A name alone cannot tell a sidebar from a page that has one, so an element that frames the article always stays.
func removeNonContentElements(doc *goquery.Document) {
	doc.Find("head, script, style, noscript, title, nav, [role='navigation']").Remove()
	doc.Find("iframe, embed, object, video, audio, canvas, svg, .skip-link").Remove()
	keepPartsOfTheText(doc)

	body := doc.Find("body")
	if body.Length() == 0 {
		return
	}
	root := body.Nodes[0]

	removeAround(root, isLandmark)

	remarks := 0
	isRemark := func(n *html.Node) bool { return hasName(n, remarkNames) && !holdsMain(n) }
	visitElements(root, func(n *html.Node) bool {
		if isRemark(n) {
			remarks += countProse(n)
			return false
		}
		return true
	})
	if rest := countProse(root) - remarks; rest >= minArticleProse || rest*4 >= remarks {
		removeElements(root, isRemark)
	}

	removeAround(root, func(n *html.Node) bool { return hasName(n, peripheralNames) })
}

// removeAround removes the elements that match, except what frames the article: it holds the page's main part,
// or more than four fifths of the prose. An aside, a footer or anything outside an existing main part frames nothing,
// however short the article beside it is.
func removeAround(root *html.Node, match func(*html.Node) bool) {
	prose := make(map[*html.Node]int)
	total := measureProse(root, prose)
	pageHasMain := holdsMain(root)
	removeElements(root, func(n *html.Node) bool {
		if !match(n) || holdsMain(n) {
			return false
		}
		canFrame := n.DataAtom != atom.Aside && n.DataAtom != atom.Footer && attr(n, "role") != "contentinfo" &&
			(!pageHasMain || insideMain(n))
		return !canFrame || prose[n]*5 <= total*4
	})
}

// keepPartsOfTheText rewrites the parts of an article that a name, or go-readability after it, would mistake for page furniture.
func keepPartsOfTheText(doc *goquery.Document) {
	// "section-header" around a heading and its permalink.
	doc.Find("div[class*='header'] > h2[id], div[class*='header'] > h3[id], div[class*='header'] > h4[id]").Each(func(_ int, heading *goquery.Selection) {
		if box := heading.Parent(); countProse(box.Nodes[0]) == countProse(heading.Nodes[0]) {
			box.ReplaceWithSelection(heading)
		}
	})
	doc.Find("figure:has(blockquote.twitter-tweet), blockquote.twitter-tweet").RemoveAttr("class")
	// Highlighters name a code comment "comment", and a heading's id repeats its words.
	doc.Find("pre *, code *, p span, h1, h2, h3, h4, h5, h6").RemoveAttr("class").RemoveAttr("id")
	// go-readability drops a list with several screenshots, every aside, and every div with many links.
	doc.Find("li img, li picture").Remove()
	doc.Find("aside.msg, aside.note, aside[role='note'], aside[class*='callout'], aside[class*='admonition'], aside[class*='footnote'], div[class*='footnote']").
		Each(func(_ int, s *goquery.Selection) {
			s.Nodes[0].Data, s.Nodes[0].DataAtom = "section", atom.Section
		})
}

func isLandmark(n *html.Node) bool {
	return slices.Contains([]atom.Atom{atom.Aside, atom.Header, atom.Footer, atom.Form}, n.DataAtom) ||
		slices.Contains([]string{"banner", "contentinfo"}, attr(n, "role"))
}

func holdsMain(n *html.Node) bool {
	if n.DataAtom == atom.Article {
		return !slices.Contains(strings.Fields(attr(n, "class")), "comment")
	}
	found := isMain(n)
	visitElements(n, func(c *html.Node) bool {
		found = found || isMain(c)
		return !found
	})
	return found
}

func insideMain(n *html.Node) bool {
	for p := n.Parent; p != nil; p = p.Parent {
		if isMain(p) {
			return true
		}
	}
	return false
}

func isMain(n *html.Node) bool {
	return n.DataAtom == atom.Main || attr(n, "role") == "main"
}

func hasName(n *html.Node, words []string) bool {
	names := articleNames.Replace(attr(n, "class") + " " + attr(n, "id"))
	return slices.ContainsFunc(words, func(w string) bool { return strings.Contains(names, w) })
}

func attr(n *html.Node, key string) string {
	for _, a := range n.Attr {
		if a.Key == key {
			return a.Val
		}
	}
	return ""
}

// visitElements calls visit for each element below n and goes deeper only where visit returns true.
func visitElements(n *html.Node, visit func(*html.Node) bool) {
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if c.Type == html.ElementNode && visit(c) {
			visitElements(c, visit)
		}
	}
}

func removeElements(n *html.Node, drop func(*html.Node) bool) {
	for c := n.FirstChild; c != nil; {
		next := c.NextSibling
		if c.Type == html.ElementNode {
			if drop(c) {
				n.RemoveChild(c)
			} else {
				removeElements(c, drop)
			}
		}
		c = next
	}
}

func countProse(n *html.Node) int {
	return measureProse(n, make(map[*html.Node]int))
}

// measureProse counts the non-space characters outside links, for n and for every element below it.
func measureProse(n *html.Node, counts map[*html.Node]int) int {
	if n.DataAtom == atom.A {
		return 0
	}
	count := 0
	if n.Type == html.TextNode {
		for _, r := range n.Data {
			if !unicode.IsSpace(r) {
				count++
			}
		}
		return count
	}
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		count += measureProse(c, counts)
	}
	counts[n] = count
	return count
}
