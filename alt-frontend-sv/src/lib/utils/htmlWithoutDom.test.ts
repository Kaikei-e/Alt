import { describe, expect, it } from "vitest";
import { sanitizeHtml } from "./sanitizeHtml";
import { parseMarkdown } from "./simpleMarkdown";

describe("HTML on a server, where there is no DOM to clean it with", () => {
	it("is refused instead of being returned", () => {
		expect(() => sanitizeHtml("<p>Body.</p>")).toThrow(/browser/);
		expect(() => parseMarkdown("Body.")).toThrow(/browser/);
	});

	it("is not needed for empty input", () => {
		expect(sanitizeHtml("")).toBe("");
		expect(parseMarkdown("")).toBe("");
	});
});
