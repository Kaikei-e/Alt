// @vitest-environment jsdom
import { describe, expect, it } from "vitest";
import { sanitizeHtml } from "./sanitizeHtml";

describe("sanitizeHtml", () => {
	it("returns empty string for empty input", () => {
		expect(sanitizeHtml("")).toBe("");
	});

	it("returns empty string for null/undefined", () => {
		expect(sanitizeHtml(null as unknown as string)).toBe("");
		expect(sanitizeHtml(undefined as unknown as string)).toBe("");
	});

	it("preserves paragraph tags", () => {
		const html = "<p>Hello world</p>";
		const result = sanitizeHtml(html);
		expect(result).toContain("<p>");
		expect(result).toContain("Hello world");
	});

	it("preserves header tags (h1-h6)", () => {
		const html = "<h1>Title</h1><h2>Subtitle</h2><h3>Section</h3>";
		const result = sanitizeHtml(html);
		expect(result).toContain("<h1>");
		expect(result).toContain("<h2>");
		expect(result).toContain("<h3>");
	});

	it("preserves list tags (ul, ol, li)", () => {
		const html =
			"<ul><li>Item 1</li><li>Item 2</li></ul><ol><li>Num 1</li></ol>";
		const result = sanitizeHtml(html);
		expect(result).toContain("<ul>");
		expect(result).toContain("<ol>");
		expect(result).toContain("<li>");
	});

	it("preserves code blocks (pre, code)", () => {
		const html = "<pre><code>const x = 1;</code></pre>";
		const result = sanitizeHtml(html);
		expect(result).toContain("<pre>");
		expect(result).toContain("<code>");
		expect(result).toContain("const x = 1;");
	});

	it("preserves links with href attribute", () => {
		const html = '<a href="https://example.com">Link</a>';
		const result = sanitizeHtml(html);
		expect(result).toContain("<a");
		expect(result).toContain('href="https://example.com"');
		expect(result).toContain("Link");
	});

	it("adds target=_blank and rel=noopener noreferrer nofollow ugc to links", () => {
		const html = '<a href="https://example.com">Link</a>';
		const result = sanitizeHtml(html);
		expect(result).toContain('target="_blank"');
		expect(result).toContain('rel="noopener noreferrer nofollow ugc"');
		expect(result).toContain('class="external-link"');
	});

	it("overwrites existing target and rel attributes on links", () => {
		const html =
			'<a href="https://example.com" target="_self" rel="author">Link</a>';
		const result = sanitizeHtml(html);
		expect(result).toContain('target="_blank"');
		expect(result).toContain('rel="noopener noreferrer nofollow ugc"');
		expect(result).not.toContain('target="_self"');
		expect(result).not.toContain('rel="author"');
	});

	it("allows mailto: scheme links", () => {
		const html = '<a href="mailto:editor@example.com">Contact</a>';
		const result = sanitizeHtml(html);
		expect(result).toContain('href="mailto:editor@example.com"');
	});

	it("removes img tags for security (XSS via onerror/onload)", () => {
		// img tags are removed because:
		// 1. Alt doesn't fetch/display images anyway
		// 2. img tags are a major XSS vector (onerror, onload events)
		const html =
			'<img src="https://example.com/img.jpg" alt="Test image" onerror="alert(1)">';
		const result = sanitizeHtml(html);
		expect(result).not.toContain("<img");
		expect(result).not.toContain("onerror");
	});

	it("preserves text formatting (strong, em, b, i, u)", () => {
		const html =
			"<strong>bold</strong><em>italic</em><b>b</b><i>i</i><u>underline</u>";
		const result = sanitizeHtml(html);
		expect(result).toContain("<strong>");
		expect(result).toContain("<em>");
		expect(result).toContain("<b>");
		expect(result).toContain("<i>");
		expect(result).toContain("<u>");
	});

	it("preserves blockquote tags", () => {
		const html = "<blockquote>Quoted text</blockquote>";
		const result = sanitizeHtml(html);
		expect(result).toContain("<blockquote>");
		expect(result).toContain("Quoted text");
	});

	it("preserves table tags", () => {
		const html =
			"<table><thead><tr><th>Header</th></tr></thead><tbody><tr><td>Cell</td></tr></tbody></table>";
		const result = sanitizeHtml(html);
		expect(result).toContain("<table>");
		expect(result).toContain("<th>");
		expect(result).toContain("<td>");
	});

	it("preserves structural elements (div, span, article, section)", () => {
		const html =
			"<div><article><section><span>Content</span></section></article></div>";
		const result = sanitizeHtml(html);
		expect(result).toContain("<div>");
		expect(result).toContain("<article>");
		expect(result).toContain("<section>");
		expect(result).toContain("<span>");
	});

	it("removes script tags", () => {
		const html = "<p>Safe</p><script>alert('XSS')</script>";
		const result = sanitizeHtml(html);
		expect(result).not.toContain("<script");
		expect(result).not.toContain("alert");
		expect(result).toContain("Safe");
	});

	it("removes onclick and other event handlers", () => {
		const html = "<p onclick=\"alert('XSS')\">Text</p>";
		const result = sanitizeHtml(html);
		expect(result).not.toContain("onclick");
		expect(result).toContain("Text");
	});

	it("removes javascript: URLs", () => {
		const html = "<a href=\"javascript:alert('XSS')\">Click</a>";
		const result = sanitizeHtml(html);
		expect(result).not.toContain("javascript:");
	});

	it("removes style tags", () => {
		const html = "<style>.evil { display: none; }</style><p>Content</p>";
		const result = sanitizeHtml(html);
		expect(result).not.toContain("<style");
		expect(result).not.toContain(".evil");
	});

	it("removes iframe tags", () => {
		const html = '<iframe src="https://evil.com"></iframe><p>Safe</p>';
		const result = sanitizeHtml(html);
		expect(result).not.toContain("<iframe");
		expect(result).toContain("Safe");
	});

	it("removes form tags", () => {
		const html = '<form action="https://evil.com"><input type="submit"></form>';
		const result = sanitizeHtml(html);
		expect(result).not.toContain("<form");
		expect(result).not.toContain("<input");
	});

	it("removes inline SVG with scripts (XSS vector)", () => {
		// Inline SVG with onload IS dangerous and should be removed
		const html = '<svg onload="alert(1)"><circle r="50"/></svg><p>Safe</p>';
		const result = sanitizeHtml(html);
		// SVG tags should be removed entirely
		expect(result).not.toContain("<svg");
		expect(result).toContain("Safe");
	});

	// C-4 defense: sanitizeHtml must neutralize XSS in externally scraped article content
	// used by fullContent rendering in swipe feed cards
	it("neutralizes mixed XSS vectors in scraped article content", () => {
		const raw =
			'<p>Article</p><script>document.cookie</script><img src=x onerror="alert(1)"><a href="javascript:void(0)">link</a>';
		const result = sanitizeHtml(raw);
		expect(result).toContain("<p>Article</p>");
		expect(result).not.toContain("<script");
		expect(result).not.toContain("document.cookie");
		expect(result).not.toContain("<img");
		expect(result).not.toContain("javascript:");
	});

	it("preserves article structure after sanitization of scraped content", () => {
		const raw =
			'<h2>Title</h2><p>Text with <strong>bold</strong> and <a href="https://example.com">link</a>.</p><ul><li>Item</li></ul>';
		const result = sanitizeHtml(raw);
		expect(result).toContain("<h2>Title</h2>");
		expect(result).toContain("<strong>bold</strong>");
		expect(result).toContain('href="https://example.com"');
		expect(result).toContain("<li>Item</li>");
	});

	it("removes all img tags including those with data: URLs", () => {
		// All img tags are removed for security - onerror/onload are XSS vectors
		const html =
			'<img src="data:image/png;base64,iVBOR..." alt="test"><p>Text</p>';
		const result = sanitizeHtml(html);
		expect(result).not.toContain("<img");
		expect(result).toContain("Text");
	});

	it("keeps the number an ordered list continues from", () => {
		const result = sanitizeHtml(
			'<ol start="4"><li>Four</li><li value="9">Nine</li></ol>',
		);
		expect(result).toContain('<ol start="4">');
		expect(result).toContain('<li value="9">');
	});

	describe("with the URL the content came from", () => {
		const BASE = "https://example.com/posts/1?ref=feed";
		const hrefOf = (href: string, base?: string) => {
			const holder = document.createElement("div");
			holder.innerHTML = sanitizeHtml(`<a href="${href}">Link</a>`, base);
			return holder.querySelector("a")?.getAttribute("href") ?? null;
		};

		it.each([
			["/about", "https://example.com/about"],
			["next", "https://example.com/posts/next"],
			["#notes", "https://example.com/posts/1?ref=feed#notes"],
			["//cdn.example.org/x", "https://cdn.example.org/x"],
			["https://example.org/x", "https://example.org/x"],
			["mailto:desk@example.com", "mailto:desk@example.com"],
		])("resolves %s to %s", (href, resolved) => {
			expect(hrefOf(href, BASE)).toBe(resolved);
		});

		it.each([
			"javascript:alert(1)",
			"&#1;javascript:alert(1)",
			"java&#10;script:alert(1)",
			"data:text/html,x",
			"ftp://example.com/x",
			"https://",
		])("drops the target of %s", (href) => {
			expect(hrefOf(href, BASE)).toBeNull();
		});

		it("does not carry the URL over to the next call", () => {
			hrefOf("/about", BASE);
			expect(hrefOf("/about")).toBe("/about");
		});

		it("marks a link as external only when it has text to mark", () => {
			const result = sanitizeHtml(
				'<h2><a href="#setup"></a>Setup</h2><p><a href="/about">About</a></p>',
				BASE,
			);
			expect(result.match(/external-link/g)).toHaveLength(1);
			expect(result).toMatch(/class="external-link"[^>]*>About</);
		});
	});

	it("keeps how many columns and rows a cell spans", () => {
		const result = sanitizeHtml(
			'<table><tr><th colspan="2">Season</th><td rowspan="3">Total</td></tr></table>',
		);
		expect(result).toContain('<th colspan="2">');
		expect(result).toContain('<td rowspan="3">');
	});

	it.each(["x", "2x", "-1", "1e3", "2;color:red", "", "&quot;onclick=&quot;x"])(
		"drops a span of %j",
		(span) => {
			const result = sanitizeHtml(
				`<table><tr><td colspan="${span}" rowspan="${span}">Cell</td></tr></table>`,
			);
			expect(result).toContain("<td>Cell</td>");
		},
	);

	describe("with a footnote", () => {
		const BASE = "https://example.com/posts/1?ref=feed";
		const bodyOf = (html: string, base?: string) => {
			const holder = document.createElement("div");
			holder.innerHTML = sanitizeHtml(html, base);
			return holder;
		};
		const note = (id: string, href = `#${id}`) =>
			`<p>Text<sup><a href="${href}">1</a></sup></p><ol><li id="${id}">Note</li></ol>`;

		it.each([
			["written as a fragment", "fn1", "#fn1"],
			["written with the article's URL", "fn1", BASE.concat("#fn1")],
			["with a colon", "fn:1", "#fn:1"],
			["in Japanese", "注1", "#注1"],
			["in Japanese, encoded", "注1", "#%E6%B3%A81"],
			["prefixed by its own site", "user-content-fn1", "#user-content-fn1"],
		])("points a link %s at the note in the text", (_, id, href) => {
			const body = bodyOf(note(id, href), BASE);
			const link = body.querySelector("a");
			const target = body.querySelector("li")?.id;

			expect(target).toBe(`user-content-${id.replace("user-content-", "")}`);
			expect(decodeURIComponent(link?.getAttribute("href") ?? "")).toBe(
				`#${target}`,
			);
			expect(link?.hasAttribute("target")).toBe(false);
			expect(link?.classList.contains("external-link")).toBe(false);
		});

		it.each(["https://example.com", "https://example.com/記事/1#top"])(
			"knows the article's own address when it is %s",
			(base) => {
				const body = bodyOf(note("fn1"), base);
				expect(body.querySelector("a")?.getAttribute("href")).toBe(
					"#user-content-fn1",
				);
			},
		);

		it("works without the article's URL", () => {
			const body = bodyOf(note("fn1"));
			expect(body.querySelector("a")?.getAttribute("href")).toBe(
				"#user-content-fn1",
			);
		});

		it("opens the original when the note is not in the text", () => {
			const link = bodyOf('<p><a href="#fn1">1</a></p>', BASE).querySelector(
				"a",
			);
			expect(link?.getAttribute("href")).toBe(BASE.concat("#fn1"));
			expect(link?.getAttribute("target")).toBe("_blank");
		});

		it("leaves a link to the same fragment of another page alone", () => {
			const other = "https://example.com/posts/2#fn1";
			const body = bodyOf(
				`<p><a href="${other}">2</a></p><p id="fn1">Note</p>`,
				BASE,
			);
			expect(body.querySelector("a")?.getAttribute("href")).toBe(other);
			expect(body.querySelector("[id]")).toBeNull();
		});

		it("drops an id that no link in the text points at", () => {
			const body = bodyOf(
				`${note("fn1")}<p id="app">One</p><p id="cookie">Two</p>`,
				BASE,
			);
			expect([...body.querySelectorAll("[id]")].map((el) => el.id)).toEqual([
				"user-content-fn1",
			]);
		});

		it.each(["splash", "location", "cookie", "getElementById", "__proto__"])(
			"never lets the id %s through as it is",
			(id) => {
				const body = bodyOf(note(id), BASE);
				expect(body.querySelector(`[id="${id}"]`)).toBeNull();
			},
		);

		it("keeps only the first of two elements with one id", () => {
			const body = bodyOf(`${note("fn1")}<p id="fn1">Copy</p>`, BASE);
			expect(
				[...body.querySelectorAll("[id]")].map((el) => el.textContent),
			).toEqual(["Note"]);
		});

		it("lets nothing dangerous in beside the new attributes", () => {
			const body = bodyOf(
				`<table><tr><td colspan="2" onclick="x()" style="position:fixed" name="fn1">Cell</td></tr></table>
				<p><a href="#fn1" onclick="x()" style="color:red">1</a><a href="javascript:x()#fn1">2</a></p>
				<p id="fn1" onfocus="x()" tabindex="0" autofocus style="position:fixed">Note</p>
				<p id="&quot;><img src=x onerror=x()>">Broken</p><a href="#&quot;><img src=x onerror=x()>">3</a>`,
				BASE,
			);
			const names = new Set(
				[...body.querySelectorAll("*")].flatMap((el) => el.getAttributeNames()),
			);
			expect([...names].sort()).toEqual([
				"class",
				"colspan",
				"href",
				"id",
				"rel",
				"target",
			]);
			expect(body.querySelector("img")).toBeNull();
			expect(body.innerHTML).not.toContain("javascript:");
		});
	});
});
