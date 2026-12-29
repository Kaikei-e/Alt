package gateway

import (
	"strings"

	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

// inlineElements can sit in the middle of a word; every other tag separates words.
var inlineElements = map[atom.Atom]bool{
	atom.A: true, atom.Abbr: true, atom.B: true, atom.Bdi: true, atom.Bdo: true, atom.Big: true,
	atom.Cite: true, atom.Code: true, atom.Data: true, atom.Del: true, atom.Dfn: true, atom.Em: true,
	atom.Font: true, atom.I: true, atom.Ins: true, atom.Kbd: true, atom.Label: true, atom.Mark: true,
	atom.Q: true, atom.Rp: true, atom.Rt: true, atom.Ruby: true, atom.S: true, atom.Samp: true,
	atom.Small: true, atom.Span: true, atom.Strike: true, atom.Strong: true, atom.Sub: true,
	atom.Sup: true, atom.Time: true, atom.Tt: true, atom.U: true, atom.Var: true, atom.Wbr: true,
}

// indexableText returns the visible text of an HTML body and any other body unchanged.
func indexableText(body string) string {
	if !startsWithMarkup(body) {
		return body
	}
	var text strings.Builder
	hidden := false
	z := html.NewTokenizer(strings.NewReader(body))
	for {
		switch z.Next() {
		case html.ErrorToken:
			return strings.Join(strings.Fields(text.String()), " ")
		case html.TextToken:
			if !hidden {
				text.Write(z.Text())
			}
		case html.StartTagToken:
			name, _ := z.TagName()
			tag := atom.Lookup(name)
			hidden = tag == atom.Script || tag == atom.Style || tag == atom.Noscript || tag == atom.Iframe
			if !inlineElements[tag] {
				text.WriteByte(' ')
			}
		case html.EndTagToken, html.SelfClosingTagToken:
			hidden = false
			name, _ := z.TagName()
			if !inlineElements[atom.Lookup(name)] {
				text.WriteByte(' ')
			}
		case html.CommentToken, html.DoctypeToken:
		}
	}
}

// startsWithMarkup tells an HTML body from prose that only mentions tags, such as "The <script> element".
func startsWithMarkup(body string) bool {
	z := html.NewTokenizer(strings.NewReader(body))
	for {
		switch z.Next() {
		case html.TextToken:
			if strings.TrimSpace(string(z.Text())) != "" {
				return false
			}
		case html.CommentToken:
		case html.DoctypeToken:
			return true
		case html.StartTagToken, html.SelfClosingTagToken:
			name, _ := z.TagName()
			return atom.Lookup(name) != 0
		case html.EndTagToken, html.ErrorToken:
			return false
		}
	}
}
