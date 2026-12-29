package html_parser

import (
	"fmt"
	"strings"
	"testing"

	"golang.org/x/net/html"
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

func TestCountLinkText_CountsOnlyAnchorsWithHref(t *testing.T) {
	cases := []struct {
		name       string
		snippet    string
		wantLinked int
		wantPlain  int
	}{
		{name: "anchor with name", snippet: `<p><a name="top">あいう</a></p>`, wantLinked: 0, wantPlain: 3},
		{name: "anchor with id", snippet: `<p><a id="sec">えおか</a></p>`, wantLinked: 0, wantPlain: 3},
		{name: "control anchor with href", snippet: `<p><a href="/next">きくけ</a></p>`, wantLinked: 3, wantPlain: 0},
		{name: "mixed plain and href link", snippet: `<p><a id="sec">あい</a><a href="/next">うえ</a>お</p>`, wantLinked: 2, wantPlain: 3},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			node, err := html.Parse(strings.NewReader(tc.snippet))
			if err != nil {
				t.Fatalf("parse snippet: %v", err)
			}
			gotLinked, gotPlain := countLinkText(node)
			if gotLinked != tc.wantLinked || gotPlain != tc.wantPlain {
				t.Errorf("countLinkText() = (linked=%d, plain=%d), want (linked=%d, plain=%d)", gotLinked, gotPlain, tc.wantLinked, tc.wantPlain)
			}
		})
	}
}

func TestExtract_KeepsNamedAndIDAnchorsWithoutHref(t *testing.T) {
	heading := "仮設館の案内図"
	prose := "架空町の図書館は駅の東口に仮設館を開いた。閲覧席はこれまでと同じ数を用意し、学習室も利用できる。"
	linkedLine := "関連の案内ページを開く"
	page := `<html><body><main>` +
		`<h2><a id="guide">` + heading + `</a></h2>` +
		`<p><a name="details">` + prose + `</a></p>` +
		`<p><a href="https://news.example.com/guide">` + linkedLine + `</a></p>` +
		`<p>` + digestLead + `</p>` +
		`<ul>` + linkedCards(otherStories) + `</ul>` +
		`</main></body></html>`

	for kind, extract := range extractors {
		t.Run(kind, func(t *testing.T) {
			got := extract(page)

			if !strings.Contains(got, heading) {
				t.Errorf("heading inside an anchor with id was dropped: %q", got)
			}
			if !strings.Contains(got, prose) {
				t.Errorf("prose inside an anchor with name was dropped: %q", got)
			}
			if strings.Contains(got, linkedLine) {
				t.Errorf("control: link with href was kept on a mostly-links page: %q", got)
			}
		})
	}
}

func TestExtract_RejectsSecondPassWhenPlainTextShrinks(t *testing.T) {
	intro := "冒頭の案内文です。駅の東口に仮設館を開きます。"
	bodyFirst := "閲覧は平日も休日も朝九時から夜八時まで可能で、貸し出し手続きには利用カードが必要です。さらに、返却ポストは駅前の東口と西口にも置かれ、図書の予約は窓口でも端末でも申し込めます。"
	bodySecond := "館内の学習室は当日受付で、二時間ごとに区切って案内します。静かな環境を保つため、通話や飲食は所定の休憩室だけで行えます。"
	page := `<html><body><div id="outer">` +
		`<div class="intro"><p>` + intro + `</p></div>` +
		`<div class="list"><ul>` + linkedCards(otherStories) + `</ul></div>` +
		`<div class="body"><p>` + bodyFirst + `</p><p>` + bodySecond + `</p></div>` +
		`</div></body></html>`

	for kind, extract := range extractors {
		t.Run(kind, func(t *testing.T) {
			got := extract(page)
			if !strings.Contains(got, intro) {
				t.Errorf("second pass lost plain text %q: %q", intro, got)
			}
			if !strings.Contains(got, bodyFirst) {
				t.Errorf("second pass lost plain text %q: %q", bodyFirst, got)
			}
		})
	}
}

func TestExtract_AcceptsSecondPassWhenPlainTextDoesNotShrink(t *testing.T) {
	firstNote := "この記録は架空町の調査結果をもとにまとめた一覧の冒頭案内です。"
	secondNote := "閲覧は平日も休日も朝九時から夜八時まで可能で、貸し出し手続きには利用カードが必要です。返却ポストは駅前にも置かれています。"
	bodyFirst := "閲覧は平日も休日も朝九時から夜八時まで可能で、貸し出し手続きには利用カードが必要です。さらに、返却ポストは駅前の東口と西口にも置かれ、図書の予約は窓口でも端末でも申し込めます。"
	bodySecond := "館内の学習室は当日受付で、二時間ごとに区切って案内します。静かな環境を保つため、通話や飲食は所定の休憩室だけで行えます。"

	cases := []struct {
		name string
		page string
		want []string
	}{
		{
			name: "plain text unchanged",
			page: `<html><body><div id="outer">` +
				`<div><p>` + firstNote + `</p></div>` +
				`<div><ul>` + linkedCards(otherStories) + `</ul></div>` +
				`<div><p>` + secondNote + `</p></div>` +
				`</div></body></html>`,
			want: []string{firstNote, secondNote},
		},
		{
			name: "plain text grows in another container",
			page: `<html><body><div id="outer">` +
				`<aside class="x"><p>冒頭の案内文です。駅の東口に仮設館を開きます。</p></aside>` +
				`<section><div class="intro"><p>架空町の調査記録の冒頭案内です。仮設館の受付は駅の東口にあります。</p></div>` +
				`<div class="list"><ul>` + linkedCards(otherStories) + `</ul></div></section>` +
				`<article><p>` + bodyFirst + `</p><p>` + bodySecond + `</p></article>` +
				`</div></body></html>`,
			want: []string{bodyFirst, bodySecond},
		},
	}

	for _, tc := range cases {
		for kind, extract := range extractors {
			t.Run(tc.name+"/"+kind, func(t *testing.T) {
				got := extract(tc.page)
				for _, w := range tc.want {
					if !strings.Contains(got, w) {
						t.Errorf("control: expected plain text %q in %q", w, got)
					}
				}
				for _, story := range otherStories {
					if strings.Contains(got, story) {
						t.Errorf("control: linked card %q should be dropped: %q", story, got)
					}
				}
			})
		}
	}
}

// splitPage wraps every block of the article in boxes of its own, so no box holds more than a few paragraphs.
func splitPage() string {
	box := func(inner string) string { return `<div><div><div class="box">` + inner + `</div></div></div>` }
	var b strings.Builder
	for i, n := range []int{2, 4, 1, 2} {
		topic := string(rune('甲' + i))
		b.WriteString(box(`<h2>` + topic + `の小見出し</h2>`))
		b.WriteString(box(paragraphs("区切り"+strings.Repeat("ア", i+1), n, 3)))
	}
	return `<html><head><title>図書館の本館 来春から改修</title></head><body><main><article>` +
		box(`<h1>図書館の本館 来春から改修</h1>`) + b.String() +
		box(`<h2>関連の話題</h2><ul><li><a href="/t/1">図書館の話題</a></li><li><a href="/t/2">町の話題</a></li></ul>`) +
		box(`<ul>`+linkedCards(otherStories)+`</ul>`) +
		`</article></main></body></html>`
}

func TestExtract_JoinsAnArticleSplitIntoBoxes(t *testing.T) {
	for kind, extract := range extractors {
		t.Run(kind, func(t *testing.T) {
			got := extract(splitPage())

			for i, n := range []int{2, 4, 1, 2} {
				for j := range n {
					want := fmt.Sprintf("区切り%sの第%d段落の3文目", strings.Repeat("ア", i+1), j+1)
					if strings.Count(got, want) != 1 {
						t.Errorf("want %q once, got: %q", want, got)
					}
				}
			}
			for _, unwanted := range append([]string{"関連の話題", "町の話題"}, otherStories...) {
				if strings.Contains(got, unwanted) {
					t.Errorf("kept %q, got: %q", unwanted, got)
				}
			}
		})
	}
}

func BenchmarkParseMainContent_2MB(b *testing.B) {
	var sb strings.Builder
	sb.WriteString(`<html><body><main><div><p>`)
	sb.WriteString(digestLead)
	sb.WriteString(`</p></div><div><ul>`)
	const targetBytes = 2 * 1024 * 1024
	for i := 0; sb.Len() < targetBytes; i++ {
		fmt.Fprintf(&sb, `<li><a href="https://news.example.com/articles/%d"><div><p>架空町のニュース見出しその%d番、駅前の改修や催しの予定を知らせる項目</p></div></a></li>`, i, i)
	}
	sb.WriteString(`</ul></div></main></body></html>`)
	page := sb.String()

	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		if _, err := parseMainContent(page); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkParseMainContent_500NestedDivs(b *testing.B) {
	var sb strings.Builder
	sb.WriteString(`<html><body><article><p>`)
	sb.WriteString(digestLead)
	sb.WriteString(`</p></article>`)
	const depth = 500
	for range depth {
		sb.WriteString(`<div>`)
	}
	sb.WriteString(`<ul>`)
	sb.WriteString(linkedCards(otherStories))
	sb.WriteString(`</ul>`)
	for range depth {
		sb.WriteString(`</div>`)
	}
	sb.WriteString(`</body></html>`)
	page := sb.String()

	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		if _, err := parseMainContent(page); err != nil {
			b.Fatal(err)
		}
	}
}
