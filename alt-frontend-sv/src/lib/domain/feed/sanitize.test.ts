import { describe, expect, it } from "vitest";
import {
	decodeHtmlEntities,
	sanitizeFeed,
	stripHtmlToText,
	toRenderFeed,
} from "./sanitize";

function makeFeed(overrides: Record<string, unknown> = {}) {
	return {
		title: "",
		description: "",
		link: "https://example.com/article",
		published: "2025-01-01T00:00:00Z",
		created_at: "2025-01-01T00:00:00Z",
		...overrides,
	};
}

describe("sanitizeFeed id assignment", () => {
	it("uses article_id as id when present", () => {
		const feed = makeFeed({ article_id: "abc-123" });
		expect(sanitizeFeed(feed).id).toBe("abc-123");
	});

	it("falls back to link when article_id is missing", () => {
		const feed = makeFeed({ link: "https://example.com/article" });
		expect(sanitizeFeed(feed).id).toBe("https://example.com/article");
	});

	it("falls back to empty string when both are missing", () => {
		const feed = makeFeed({ article_id: undefined, link: "" });
		expect(sanitizeFeed(feed).id).toBe("");
	});
});

describe("sanitizeFeed feedId — the id ResolveOgImages matches", () => {
	// `id` and `feedId` name different tables, and the whole point of carrying
	// both is that a card can never reach for the wrong one. `id` is
	// articles.id or, failing that, the link URL — and a URL handed to
	// ResolveOgImages is a `$1::uuid[]` cast error, not a miss, which takes the
	// RPC to 5xx on an endpoint whose circuit breaker is shared with the rest
	// of externalContentEndpoints.
	it("carries feed_id through as feedId, distinct from id", () => {
		const feed = makeFeed({
			feed_id: "11111111-1111-4111-8111-111111111111",
			article_id: "22222222-2222-4222-8222-222222222222",
		});
		const result = sanitizeFeed(feed);
		expect(result.feedId).toBe("11111111-1111-4111-8111-111111111111");
		expect(result.id).toBe("22222222-2222-4222-8222-222222222222");
	});

	it("keeps feedId when the feed has no article at all", () => {
		// The common case for on-demand resolution: no article row, so `id`
		// degrades to the link URL while feeds.id is still perfectly good.
		const feed = makeFeed({
			feed_id: "11111111-1111-4111-8111-111111111111",
			article_id: undefined,
		});
		const result = sanitizeFeed(feed);
		expect(result.feedId).toBe("11111111-1111-4111-8111-111111111111");
		expect(result.id).toBe("https://example.com/article");
	});

	it("leaves feedId undefined rather than falling back to id", () => {
		// Search results come from Meilisearch hits and carry no feeds.id. The
		// card must then resolve nothing — never substitute `id`.
		const feed = makeFeed({ article_id: "abc-123" });
		expect(sanitizeFeed(feed).feedId).toBeUndefined();
	});
});

describe("sanitizeFeed XSS safety — description must NOT be used with {@html}", () => {
	it("entity-decoded description can contain raw angle brackets", () => {
		const feed = makeFeed({
			description: "&lt;img src=x onerror=&quot;alert(1)&quot;&gt;",
		});
		const result = sanitizeFeed(feed);
		// After entity decoding, description contains literal HTML characters.
		// This proves {@html feed.description} would execute XSS.
		// Components MUST use text interpolation {feed.description} instead.
		expect(result.description).toContain("<img");
	});

	it("entity-decoded description can contain script tags", () => {
		const feed = makeFeed({
			description: "&lt;script&gt;alert('XSS')&lt;/script&gt;",
		});
		const result = sanitizeFeed(feed);
		expect(result.description).toContain("<script>");
	});
});

describe("sanitizeFeed HTML entity decoding", () => {
	it("decodes &#39; in title", () => {
		const feed = makeFeed({ title: "Here&#39;s the news" });
		expect(sanitizeFeed(feed).title).toBe("Here's the news");
	});

	it("decodes &amp; in description", () => {
		const feed = makeFeed({ description: "A &amp; B" });
		expect(sanitizeFeed(feed).description).toBe("A & B");
	});

	it("decodes &quot; in title", () => {
		const feed = makeFeed({ title: "&quot;Hello&quot;" });
		expect(sanitizeFeed(feed).title).toBe('"Hello"');
	});

	it("decodes &#039; (with leading zero)", () => {
		const feed = makeFeed({ title: "It&#039;s fine" });
		expect(sanitizeFeed(feed).title).toBe("It's fine");
	});

	it("decodes &apos;", () => {
		const feed = makeFeed({ title: "It&apos;s fine" });
		expect(sanitizeFeed(feed).title).toBe("It's fine");
	});

	it("decodes &#x27;", () => {
		const feed = makeFeed({ title: "It&#x27;s fine" });
		expect(sanitizeFeed(feed).title).toBe("It's fine");
	});

	it("keeps type parameters and element names in the title", () => {
		const feed = makeFeed({ title: "Memory<T> &amp; the <img> cache" });
		expect(sanitizeFeed(feed).title).toBe("Memory<T> & the <img> cache");
	});

	it("keeps the words an article writes between angle brackets", () => {
		const text = "Unstyled <img> tags shift the page, says Result<T, !>.";
		const feed = toRenderFeed(sanitizeFeed(makeFeed({ description: text })));
		expect(feed.description).toBe(text);
		expect(feed.excerpt).toBe(text);
	});
});

describe("decodeHtmlEntities", () => {
	it.each([
		["Wait&#8230;", "Wait\u2026"],
		["R&#038;D", "R&D"],
		["It&#8217;s", "It\u2019s"],
		["Wait&#x2026;", "Wait\u2026"],
		["&#34;Hi&#34;", '"Hi"'],
		["&#128640;", "\u{1F680}"],
		["a&nbsp;b", "a\u00a0b"],
		[
			"&ldquo;It&rsquo;s &lsquo;on&rsquo;&hellip;&rdquo;",
			"\u201cIt\u2019s \u2018on\u2019\u2026\u201d",
		],
	])("shows %s as the characters it stands for", (written, shown) => {
		expect(decodeHtmlEntities(written)).toBe(shown);
	});

	it.each(["-> &str;", "&#0;", "&#xD800;", "&#1114112;", "AT&T; R&D"])(
		"leaves %s as written",
		(written) => {
			expect(decodeHtmlEntities(written)).toBe(written);
		},
	);

	it.each([
		["&amp;lt;script&amp;gt;", "&lt;script&gt;"],
		["&#38;lt;", "&lt;"],
		["&amp;#60;", "&#60;"],
	])("decodes %s once, not twice", (written, shown) => {
		expect(decodeHtmlEntities(written)).toBe(shown);
	});
});

describe("stripHtmlToText", () => {
	it("drops the markup and keeps the markup an article quotes", () => {
		expect(
			stripHtmlToText(
				'<p class="lead">Use &lt;b&gt;&#8230;</p>\n<p>It&#8217;s fine</p>',
			),
		).toBe("Use <b>\u2026 It\u2019s fine");
	});

	it.each([
		['\u2026kishou">Heavy rain tonight', "\u2026 Heavy rain tonight"],
		["\u2026span>Heavy rain tonight", "\u2026 Heavy rain tonight"],
		["\u2026/p><p>Heavy rain tonight</p>", "\u2026 Heavy rain tonight"],
		['\u2026alt="A map" /> Heavy rain tonight', "\u2026 Heavy rain tonight"],
		[
			'Heavy rain tonight <a href="https://example.com/a\u2026',
			"Heavy rain tonight \u2026",
		],
		["Heavy rain tonight <img src\u2026", "Heavy rain tonight \u2026"],
		["Heavy rain tonight </stro\u2026", "Heavy rain tonight \u2026"],
		["Heavy rain tonight <\u2026", "Heavy rain tonight \u2026"],
	])("drops the piece of a tag the search cut through: %s", (cut, text) => {
		expect(stripHtmlToText(cut)).toBe(text);
	});

	it.each([
		"\u2026with 5 > 3 the first wins",
		'\u2026they said "no" and 5 > 3',
		"\u2026when x < 3 the loop ends",
		"\u2026when a <b and the loop goes on",
	])("keeps a comparison: %s", (text) => {
		expect(stripHtmlToText(text)).toBe(text);
	});
});
