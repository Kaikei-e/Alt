import { describe, expect, it } from "vitest";
import { previewText } from "./preview-text.js";

describe("previewText", () => {
	it("drops the Markdown marks and citation numbers of a cut-off answer", () => {
		expect(
			previewText(
				"## Summary\n- **Fuel** stops at `one` place [1][2, 3].\n> See [the paper](https://example.com/a) **and [4",
			),
		).toBe("Summary\nFuel stops at one place.\nSee the paper and");
	});

	it("keeps a link's words when the cut falls inside its address", () => {
		expect(previewText("Read [the notes](https://exam")).toBe("Read the notes");
	});

	it("leaves plain text and the article marker as they are", () => {
		const text = "Regarding the article: C# 12 [articleId: abc] snake_case";
		expect(previewText(text)).toBe(text);
	});
});
