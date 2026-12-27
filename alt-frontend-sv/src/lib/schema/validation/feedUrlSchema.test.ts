import * as v from "valibot";
import { describe, expect, it } from "vitest";
import { feedUrlSchema } from "./feedUrlSchema";

describe("feedUrlSchema", () => {
	it("should validate a valid RSS URL", () => {
		const validUrl = "https://example.com/rss.xml";
		const result = v.safeParse(feedUrlSchema, { feed_url: validUrl });
		expect(result.success).toBe(true);
	});

	it("should validate a valid URL with trailing space", () => {
		const urlWithSpace = "https://example.com/rss.xml ";
		const result = v.safeParse(feedUrlSchema, { feed_url: urlWithSpace });
		expect(result.success).toBe(true);
	});

	it("should validate a valid URL with leading space", () => {
		const urlWithSpace = " https://example.com/rss.xml";
		const result = v.safeParse(feedUrlSchema, { feed_url: urlWithSpace });
		expect(result.success).toBe(true);
	});

	it("should fail for invalid URL", () => {
		const invalidUrl = "not-a-url";
		const result = v.safeParse(feedUrlSchema, { feed_url: invalidUrl });
		expect(result.success).toBe(false);
	});

	it.each([
		"https://example.com/project/releases.atom",
		"https://example.com/?feed=rss2",
		"https://example.com/feed.json",
		"https://example.com/newest?points=100",
		"https://example.com/some/random/page",
	])("leaves it to the server to find out whether %s is a feed", (url) => {
		const result = v.safeParse(feedUrlSchema, { feed_url: url });
		expect(result.success).toBe(true);
	});

	it.each(["javascript:alert(1)//feed.xml", "file:///etc/feed.xml"])(
		"still refuses %s",
		(url) => {
			const result = v.safeParse(feedUrlSchema, { feed_url: url });
			expect(result.success).toBe(false);
		},
	);
});
