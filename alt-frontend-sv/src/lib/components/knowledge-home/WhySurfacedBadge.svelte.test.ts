import { describe, expect, it } from "vitest";
import { page } from "vitest/browser";
import { render } from "vitest-browser-svelte";
import "../../../routes/layout.css";
import WhySurfacedBadge from "./WhySurfacedBadge.svelte";

describe("WhySurfacedBadge", () => {
	it("says the reason in plain words, without a box", async () => {
		await render(WhySurfacedBadge, {
			props: { reason: { code: "tag_hotspot", tag: "AI" } },
		});

		const words = page.getByText("Trending: AI");
		await expect.element(words).toBeVisible();
		const look = getComputedStyle(words.element());
		expect(look.borderTopWidth).toBe("0px");
		expect(look.textTransform).toBe("none");
		expect(look.fontSize).toBe("13px");
	});
});
