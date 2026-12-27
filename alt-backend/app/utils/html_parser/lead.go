package html_parser

import (
	"strings"
	"unicode"

	"github.com/PuerkitoBio/goquery"
	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

const (
	leadKeyLength    = 60
	minLeadKeyLength = 20
	leafBlocks       = "p, h2, h3, h4, h5, h6, div, dd, li, blockquote, section"
)

// articleLead is the opening line a page shows under its title and repeats as its own description.
type articleLead struct {
	key  string
	node *html.Node
}

// findLead looks the page's description up in the visible page, because many descriptions are written for sharing only.
func findLead(doc *goquery.Document) articleLead {
	description := ""
	doc.Find("meta[property='og:description'], meta[name='og:description'], meta[name='description']").EachWithBreak(func(_ int, s *goquery.Selection) bool {
		description = s.AttrOr("content", "")
		return description == ""
	})
	key := []rune(lettersOnly(description))
	lead := articleLead{key: string(key[:min(len(key), leadKeyLength)])}
	if len(key) < minLeadKeyLength || strings.Contains(lettersOnly(doc.Find("title").First().Text()), lead.key) {
		return articleLead{}
	}
	doc.Find("main, [role='main'], article").Find(leafBlocks).EachWithBreak(func(_ int, s *goquery.Selection) bool {
		if s.Closest("nav, aside, footer, form").Length() > 0 || s.Find(leafBlocks).Length() > 0 || !strings.Contains(lettersOnly(s.Text()), lead.key) {
			return true
		}
		lead.node = s.Clone().Nodes[0]
		lead.node.Data, lead.node.DataAtom, lead.node.Attr = "p", atom.P, nil
		return false
	})
	return lead
}

// addTo puts the lead in front of a body that lacks it: go-readability keeps only what sits beside the body.
func (l articleLead) addTo(body *html.Node) {
	if l.node == nil || strings.Contains(lettersOnly(goquery.NewDocumentFromNode(body).Text()), l.key) {
		return
	}
	body.InsertBefore(l.node, body.FirstChild)
}

func lettersOnly(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsNumber(r) {
			return unicode.ToLower(r)
		}
		return -1
	}, s)
}
