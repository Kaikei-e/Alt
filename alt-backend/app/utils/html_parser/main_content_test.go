package html_parser

import (
	"fmt"
	"strings"
	"testing"
)

const digestLead = "架空町の図書館は老朽化した本館を来年4月から改修すると発表した。工事の間は駅前の仮設館で貸し出しを続ける。開館時間は今と変わらない。"

var otherStories = []string{
	"港の倉庫で古い羅針盤が見つかり、地元の資料館が来月から公開へ",
	"山あいの村で新しい吊り橋が完成、渡り初めに住民およそ二百人",
	"市民マラソンの参加申し込みが過去最多、給水所を三か所増やす",
	"老舗の和菓子店が閉店を撤回、常連客の声を受けて営業を継続へ",
	"高校生が作った気象観測装置、全国の発表会で最優秀賞に選ばれる",
	"路面電車の始発を繰り上げ、早朝に働く人の要望を受けて試験運行",
}

// linkedCards renders each story as a block of paragraphs wrapped in one link.
func linkedCards(stories []string) string {
	var b strings.Builder
	for i, s := range stories {
		fmt.Fprintf(&b, `<li><a href="https://news.example.com/articles/%d"><div><p><span>%d</span></p><div><div><p>%s</p><p><span>架空新聞</span><span>1/12(月)</span><span>8:4%d</span></p></div><div></div></div></div></a></li>`, i, i+1, s, i)
	}
	return b.String()
}

func digestPage(lead string) string {
	return `<!DOCTYPE html><html lang="ja"><head><title>図書館の本館 来春から改修 - 架空ニュース</title></head><body><div id="wrapper"><div>
<div><article><div>
<div><div><h1>図書館の本館 来春から改修</h1><p>1/12(月) 9:30</p></div></div>
<div><a href="https://news.example.com/articles/full"><p>図書館の本館を改修へ 仮設館で貸し出し継続</p><span>架空通信</span></a><p>` + lead + `</p><div><p><a href="https://news.example.com/articles/full">記事全文を読む</a></p></div></div>
</div></article></div>
<div><section><h2><a href="/topics">トピックス（地域）</a></h2><ul>` + linkedCards(otherStories) + `</ul></section>
<div><h2><a href="/ranking">アクセスランキング</a></h2><ol>` + linkedCards(otherStories) + `</ol></div></div>
</div></div></body></html>`
}

// storyPage puts the lead and the lists in the same container, so the lead survives but the lists come with it.
func storyPage(lead string) string {
	return `<!DOCTYPE html><html lang="ja"><head><title>図書館の本館 来春から改修</title></head><body><main><div><div>
<div><h1>図書館の本館 来春から改修</h1><p>2026年1月12日 9:30</p></div>
<div><p>` + lead + `</p></div></div>
<div><h2>あわせて読みたい</h2><ul>` + linkedCards(otherStories) + `</ul></div>
<div><h2>新着ニュース</h2><ul>` + linkedCards(otherStories) + `</ul></div>
</div></main></body></html>`
}

var extractors = map[string]func(string) string{
	"html": ExtractArticleHTML,
	"text": ExtractArticleText,
}

func TestExtract_KeepsTheLeadAndDropsOtherStories(t *testing.T) {
	pages := map[string]string{
		"lead beside a column of linked cards":       digestPage(digestLead),
		"lead in the same container as linked cards": storyPage(digestLead),
	}
	for pageName, page := range pages {
		for kind, extract := range extractors {
			t.Run(pageName+"/"+kind, func(t *testing.T) {
				got := extract(page)

				if !strings.Contains(got, digestLead) {
					t.Errorf("the page's own lead is missing from the extracted body: %q", got)
				}
				for _, story := range otherStories {
					if strings.Contains(got, story) {
						t.Errorf("another story's headline is in the extracted body: %q", story)
					}
				}
			})
		}
	}
}

func TestExtract_KeepsLinksOfAnArticleThatIsMostlyProse(t *testing.T) {
	paragraph := "<p>図書館の改修は三年前から検討されてきた。本館は築五十年を超え、雨漏りや空調の故障が続いている。町は利用者への聞き取りを重ね、閲覧席を増やす案をまとめた。</p>"
	page := `<html><body><main><article><h1>図書館の本館 来春から改修</h1>` + strings.Repeat(paragraph, 5) +
		`<p>経緯は次の資料にまとまっている。</p><ul><li><a href="https://town.example.com/plan">改修計画の概要</a></li><li><a href="https://town.example.com/survey">利用者への聞き取り結果</a></li></ul>` +
		paragraph + `</article></main></body></html>`

	for kind, extract := range extractors {
		t.Run(kind, func(t *testing.T) {
			got := extract(page)

			for _, want := range []string{"改修計画の概要", "利用者への聞き取り結果"} {
				if !strings.Contains(got, want) {
					t.Errorf("the article's own link %q was dropped: %q", want, got)
				}
			}
			if n := strings.Count(got, "三年前から検討"); n != 6 {
				t.Errorf("expected all 6 paragraphs, got %d", n)
			}
		})
	}
}

func TestExtract_KeepsAPageThatIsOnlyLinks(t *testing.T) {
	page := `<html><body><main><h1>今週の一覧</h1><ul>` + linkedCards(otherStories) + `</ul></main></body></html>`

	for kind, extract := range extractors {
		t.Run(kind, func(t *testing.T) {
			got := extract(page)

			for _, story := range otherStories {
				if !strings.Contains(got, story) {
					t.Errorf("a page with no prose must keep its links, missing %q in %q", story, got)
				}
			}
		})
	}
}
