package html_parser

import (
	"strings"
	"testing"
)

const standfirst = "架空町の図書館が来春から改修に入る。工事の間も貸し出しは駅前の仮設館で続き、学習室も同じ数だけ用意される。"

func leadPage(description, underTitle, body string) string {
	return `<html><head><title>` + leadPageTitle + `</title><meta property="og:description" content="` + description + `"></head><body>
<div class="top"><p>` + siteTagline + `</p></div>
<main><article><h1>図書館の本館 来春から改修</h1><div class="col">` + underTitle + `</div>
<div class="grid"><div class="text">` + body + `</div></div></article></main></body></html>`
}

const leadPageTitle = "架空町の図書館の本館 来春から改修へ 仮設館で貸し出し継続 - 架空ニュース"

const siteTagline = "架空ニュースは架空町とその周りの出来事を毎日三回に分けて配る、町の人のための小さな通信社です。"

func TestExtract_PutsTheLeadBeforeTheBody(t *testing.T) {
	body := paragraphs("本文", 4, 5)
	pages := map[string]struct {
		page string
		want int
	}{
		"lead outside the body container":       {leadPage(standfirst, `<div><p>`+standfirst+`</p></div>`, body), 1},
		"lead in the article's own header":      {leadPage(standfirst, `<header><p>`+standfirst+`</p></header>`, body), 1},
		"lead written as a subtitle":            {leadPage(standfirst, `<h2>`+standfirst+`</h2>`, body), 1},
		"body already opens with the lead":      {leadPage(standfirst, "", `<p>`+standfirst+`</p>`+body), 1},
		"description that the page never shows": {leadPage(standfirst, "", body), 0},
	}
	for name, p := range pages {
		for kind, extract := range extractors {
			t.Run(name+"/"+kind, func(t *testing.T) {
				got := extract(p.page)

				if n := strings.Count(got, standfirst); n != p.want {
					t.Fatalf("want the lead %d times, got %d in %q", p.want, n, got)
				}
				if p.want == 1 && strings.Index(got, standfirst) > strings.Index(got, "本文の第1段落") {
					t.Errorf("the lead must come first, got %q", got)
				}
				if !strings.Contains(got, "本文の第4段落の5文目") {
					t.Errorf("lost the body, got %q", got)
				}
			})
		}
	}
}

func TestExtract_DoesNotTakeOtherLinesForTheLead(t *testing.T) {
	body := paragraphs("本文", 4, 5)
	title := strings.TrimSuffix(leadPageTitle, " - 架空ニュース")
	pages := map[string]struct{ page, unwanted string }{
		"description of the whole site":  {leadPage(siteTagline, "", body), siteTagline},
		"description in a sidebar":       {leadPage(standfirst, `<aside><p>`+standfirst+`</p></aside>`, body), standfirst},
		"description equal to the title": {leadPage(title, `<div><p>`+title+`</p></div>`, body), title},
	}
	for name, p := range pages {
		for kind, extract := range extractors {
			t.Run(name+"/"+kind, func(t *testing.T) {
				if got := extract(p.page); strings.Contains(got, p.unwanted) {
					t.Errorf("kept %q, got %q", p.unwanted, got)
				}
			})
		}
	}
}
