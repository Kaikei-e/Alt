package gateway

import (
	"context"
	"testing"

	"search-indexer/domain"
)

func TestSearchEngineGateway_IndexesTheTextOfAnHTMLBody(t *testing.T) {
	for _, tc := range []struct {
		name, body, want string
	}{
		{
			name: "markup, attributes and URLs are dropped",
			body: `<p>架空の都市で<strong>新しい図書館</strong>が開いた。<a href="https://example.com/library" title="案内">詳細</a></p>`,
			want: "架空の都市で新しい図書館が開いた。詳細",
		},
		{
			name: "block boundaries separate words",
			body: "<h2>見出し</h2><p>一段落目</p><ul><li>one</li><li>two</li></ul>line<br>break",
			want: "見出し 一段落目 one two line break",
		},
		{
			name: "entities become characters once",
			body: `<p>List&lt;String&gt; &amp;amp; a &lt; b&nbsp;c</p>`,
			want: "List<String> &amp; a < b c",
		},
		{
			name: "script, style and embedded frames are not text",
			body: `<div><style>.a{color:red}</style>本文<script>var a = "<p>x</p>";</script><iframe src="https://example.com/v">frame</iframe><noscript><img src="x.png"></noscript>続き</div>`,
			want: "本文 続き",
		},
		{
			name: "leading whitespace, comment and doctype still mean HTML",
			body: "\n <!-- saved copy --><!DOCTYPE html><html><body><p>本文</p></body></html>",
			want: "本文",
		},
		{
			name: "a tag cut off at the end is dropped",
			body: `<p>本文</p><a href="https://example.com/very/long`,
			want: "本文",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := indexedContent(t, tc.body); got != tc.want {
				t.Errorf("Content = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestSearchEngineGateway_LeavesAPlainTextBodyUntouched(t *testing.T) {
	for _, body := range []string{
		"",
		"一段落目\n\n二段落目  空白 2 つ",
		"The <script> element runs code, and </script> ends it. Everything after stays.",
		"<T> is a type parameter; List<String> uses one.",
		"a < b && c > d",
		"R&D and AT&amp;T",
		"<3 this release",
	} {
		if got := indexedContent(t, body); got != body {
			t.Errorf("Content = %q, want the body unchanged %q", got, body)
		}
	}
}

func indexedContent(t *testing.T, body string) string {
	t.Helper()
	engine := &mockSearchDriver{}
	doc := domain.SearchDocument{ID: "a1", Title: "List<String> の使い方", Content: body, Tags: []string{"C<T>"}}
	if err := NewSearchEngineGateway(engine).IndexDocuments(context.Background(), []domain.SearchDocument{doc}); err != nil {
		t.Fatalf("IndexDocuments: %v", err)
	}
	got := engine.indexedDocs[0]
	if got.Title != doc.Title || got.Tags[0] != doc.Tags[0] {
		t.Errorf("title and tags changed: %q %q", got.Title, got.Tags)
	}
	return got.Content
}
