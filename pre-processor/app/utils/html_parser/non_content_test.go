package html_parser

import (
	"fmt"
	"strings"
	"testing"
)

var extractors = map[string]func(string) string{
	"summary":     func(raw string) string { return string(ExtractArticleText(raw)) },
	"translation": func(raw string) string { return string(ExtractArticleTextOrdered(raw)) },
}

// paragraphs writes n paragraphs that all name their topic, so a test can tell the article from what surrounds it.
func paragraphs(topic string, n, sentences int) string {
	var b strings.Builder
	for i := range n {
		b.WriteString("<p>")
		for j := range sentences {
			fmt.Fprintf(&b, "%sの第%d段落の%d文目では、手順と例を順に並べて説明する。", topic, i+1, j+1)
		}
		b.WriteString("</p>")
	}
	return b.String()
}

func shortArticle(after string) string {
	return `<article class="post"><h1>題名の見出し</h1>` + paragraphs("本文", 2, 5) + after + `</article>`
}

const (
	pageSidebar = `<div class="sidebar widget-area"><div class="widget"><h3>側欄の題</h3><p>側欄の案内を短く載せる。</p></div></div>`
	pageShare   = `<div class="share-buttons"><p>共有の帯の案内です。</p></div>`
)

func pageComments(n int) string {
	return `<div id="comments" class="comments-area"><h2>返信の一覧</h2><ol class="comment-list"><li class="comment even"><article class="comment-body">` + paragraphs("返信", n, 5) + `</article></li></ol></div>`
}

func pageCards(n int) string {
	var b strings.Builder
	for i := range n {
		fmt.Fprintf(&b, `<article class="card"><h3><a href="/%d">推薦の題名%d</a></h3>%s</article>`, i, i, paragraphs("推薦", 1, 4))
	}
	return `<div class="widget related-posts">` + b.String() + `</div>`
}

func builderBlocks(class string) string {
	var b strings.Builder
	for p := range strings.SplitAfterSeq(paragraphs("本文", 4, 5), "</p>") {
		if p != "" {
			b.WriteString(`<div class="` + class + `"><div class="elementor-widget-container">` + p + `</div></div>`)
		}
	}
	return b.String()
}

func assertArticleOnly(t *testing.T, page string, wantParagraphs int, unwanted ...string) {
	t.Helper()
	for name, extract := range extractors {
		t.Run(name, func(t *testing.T) {
			got := extract("<html><head><title>題名の見出し</title></head>" + page + "</html>")
			for i := range wantParagraphs {
				if want := fmt.Sprintf("本文の第%d段落の5文目", i+1); !strings.Contains(got, want) {
					t.Errorf("lost paragraph %d of the article, got: %q", i+1, got)
				}
			}
			for _, u := range unwanted {
				if strings.Contains(got, u) {
					t.Errorf("kept %q, got: %q", u, got)
				}
			}
		})
	}
}

func TestExtract_KeepsAnArticleInsideANamedFrame(t *testing.T) {
	body := paragraphs("本文", 4, 5)
	post := `<main><article class="post"><h1>題名の見出し</h1>` + body + pageShare + `</article>` + pageComments(2) + `</main>`

	pages := map[string]string{
		"body says there is no sidebar":     `<body class="no-sidebar comments-open">` + post + `</body>`,
		"body says where the sidebar is":    `<body class="right-sidebar has-share-buttons">` + post + pageSidebar + `</body>`,
		"wrapper holds main and a sidebar":  `<body><div class="content-sidebar-wrap">` + post + pageSidebar + `</div></body>`,
		"wrapper without a main element":    `<body><div class="content-sidebar-wrap"><div class="content"><div class="post">` + body + pageShare + `</div></div>` + pageSidebar + `</div></body>`,
		"long comments beside the wrapper":  `<body><div class="has-sidebar"><div class="post">` + body + `</div>` + pageComments(12) + pageSidebar + `</div></body>`,
		"article filed under social media":  `<body><main><article class="post category-social-media tag-share">` + body + pageShare + `</article></main>` + pageSidebar + `</body>`,
		"page builder with a block each":    `<body><main><article>` + builderBlocks("elementor-element elementor-widget elementor-widget-text-editor") + `</article></main>` + pageSidebar + `</body>`,
		"panel builder with a block each":   `<body><main><article>` + builderBlocks("so-panel widget widget_sow-editor") + `</article></main>` + pageSidebar + `</body>`,
		"article box is a widget":           `<body><div class="main section"><div class="widget Blog"><div class="post-body">` + body + `</div></div></div>` + pageSidebar + `</body>`,
		"article box named as a commentary": `<body><section class="commentary-section">` + body + `</section>` + pageSidebar + `</body>`,
		"article box named as a discussion": `<body><div id="discussion-article">` + body + `</div>` + pageSidebar + `</body>`,
		"article box named as a summary":    `<body><div class="article-share-summary">` + body + `</div>` + pageSidebar + `</body>`,
		"article inside a header element":   `<body><article><header class="intro">` + body + `</header></article>` + pageSidebar + `</body>`,
		"page wrapped in a form":            `<body><form id="form1"><div class="content">` + body + `</div>` + pageSidebar + `</form></body>`,
	}
	for name, page := range pages {
		t.Run(name, func(t *testing.T) { assertArticleOnly(t, page, 4, "側欄の", "共有の帯", "返信の") })
	}
}

func TestExtract_StillDropsWhatSurroundsAShortArticle(t *testing.T) {
	pages := map[string]struct{ page, unwanted string }{
		"comments marked up as articles": {`<body><main>` + shortArticle("") + strings.Repeat(`<article class="comment">`+paragraphs("返信", 1, 6)+`</article>`, 6) + `</main></body>`, "返信の"},
		"comments longer than the text":  {`<body><main>` + shortArticle(pageShare) + `<div class="comments"><h1>返信</h1>` + paragraphs("返信", 8, 6) + `</div></main></body>`, "返信の"},
		"recommended cards":              {`<body><main>` + shortArticle("") + pageCards(6) + `</main></body>`, "推薦の"},
		"share bar inside the article":   {`<body><main>` + shortArticle(`<div class="sharebar"><p>共有の帯の案内その1です。</p><p>共有の帯の案内その2です。</p></div>`) + `</main></body>`, "共有の帯"},
		"author box inside the article":  {`<body><main>` + shortArticle(`<div class="author-widget">`+paragraphs("著者", 2, 3)+`</div>`) + `</main></body>`, "著者の"},
	}
	for name, p := range pages {
		t.Run(name, func(t *testing.T) { assertArticleOnly(t, p.page, 2, p.unwanted) })
	}
}

func TestExtract_DoesNotTakeASiteBlurbForAShortPost(t *testing.T) {
	post := `<div class="post"><h1>題名の見出し</h1><p>短い投稿です。</p></div>`
	blurb := paragraphs("運営", 2, 4)
	pages := map[string]string{
		"footer element":                 `<body><main>` + post + `</main><footer>` + blurb + `</footer></body>`,
		"footer without a main element":  `<body>` + post + `<footer>` + blurb + `</footer></body>`,
		"aside without a main element":   `<body>` + post + `<aside>` + blurb + `</aside></body>`,
		"header above the main element":  `<body><header>` + blurb + `</header><main>` + post + `</main></body>`,
		"widget beside the main element": `<body><main>` + post + `</main><div class="footer-widget">` + blurb + `</div></body>`,
	}
	for name, page := range pages {
		t.Run(name, func(t *testing.T) { assertArticleOnly(t, page, 0, "運営の") })
	}
}

func TestExtract_DoesNotJudgeThePartsOfTheTextByName(t *testing.T) {
	quote := func(s string) string {
		return `<blockquote class="twitter-tweet"><p>` + s + `</p></blockquote>`
	}
	page := `<html><head><title>題名</title></head><body><article class="post">` + paragraphs("本文", 3, 5) + `
<div class="section-header"><h2 id="share-memory">共有メモリの節</h2><a class="anchor" href="#share-memory">#</a></div>
<p>前置き。<span class="comment-marker" id="comment-1">校正の印が付いた文。</span></p>
<pre class="code"><span class="synComment"># 色付けされた注釈</span>
<span class="comment">// 注釈その2</span>
run()</pre>` + quote("引用した投稿の文。") + `
<figure class="wp-block-embed is-provider-twitter"><div class="wp-block-embed__wrapper">` + quote("枠つきで引用した投稿の文。") + `</div></figure>
<aside class="msg message"><span class="msg-symbol">!</span><div class="msg-content"><p>枠で囲んだ注意の文。</p></div></aside>
<aside class="a-callout"><div class="a-callout__content">枠で囲んだ補足の文。</div></aside>
<ul><li>画面を開く<ul><li><img src="/1.png">設定の手順その1</li><li><img src="/2.png">設定の手順その2</li></ul></li></ul>` + paragraphs("続き", 2, 5) + `
<div class="footnote"><p class="footnote"><a href="#fn-1" id="f-1">*1</a><span class="footnote-text"><a href="https://example.com/a">架空の手引き</a>の注釈</span></p></div>
</article><aside class="sidebar"><p>側欄の案内を短く載せる。</p></aside></body></html>`

	for name, extract := range extractors {
		t.Run(name, func(t *testing.T) {
			got := extract(page)
			for _, want := range []string{
				"共有メモリの節", "校正の印が付いた文", "# 色付けされた注釈", "// 注釈その2",
				"引用した投稿の文", "枠つきで引用した投稿の文", "枠で囲んだ注意の文", "枠で囲んだ補足の文",
				"設定の手順その1", "設定の手順その2", "の注釈",
			} {
				if !strings.Contains(got, want) {
					t.Errorf("lost %q, got: %q", want, got)
				}
			}
			if strings.Contains(got, "側欄の") {
				t.Errorf("kept the sidebar, got: %q", got)
			}
		})
	}
}
