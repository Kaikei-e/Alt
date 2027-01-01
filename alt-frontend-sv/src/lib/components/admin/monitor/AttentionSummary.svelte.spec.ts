import { describe, expect, it } from "vitest";
import { render } from "vitest-browser-svelte";

import AttentionSummary from "./AttentionSummary.svelte";

describe("AttentionSummary", () => {
	it("renders No data target availability message when serviceRows is empty after snapshot", async () => {
		const screen = await render(AttentionSummary, {
			props: {
				items: [],
				serviceRows: [],
				alertRows: [],
				alertsAvailable: true,
			},
		});
		expect(screen.container.textContent).toContain(
			"No data: target availability unavailable",
		);
		expect(screen.container.textContent).not.toContain(
			"No snapshot received yet",
		);
	});
});
