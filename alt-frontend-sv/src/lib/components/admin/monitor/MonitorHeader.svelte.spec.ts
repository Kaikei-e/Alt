import { describe, expect, it } from "vitest";
import { page } from "vitest/browser";
import { render } from "vitest-browser-svelte";
import {
	RangeWindow,
	Step,
} from "#lib/gen/alt/admin_monitor/v1/admin_monitor_pb.js";
import MonitorHeader from "./MonitorHeader.svelte";

describe("MonitorHeader", () => {
	it("says which range is shown when another was chosen while paused", async () => {
		const shown = {
			window: RangeWindow.RANGE_WINDOW_1H,
			step: Step.STEP_30S,
		};
		const screen = await render(MonitorHeader, {
			props: {
				...shown,
				shown,
				streamState: "live",
				snapshotTime: "",
				paused: true,
			},
		});
		const line = page.getByTestId("header-timezone");
		await expect.element(line).not.toMatchTextContent(/Resume/);

		await screen.rerender({
			window: RangeWindow.RANGE_WINDOW_24H,
			step: Step.STEP_5M,
		});
		await expect
			.element(line)
			.toMatchTextContent(
				"Showing 1h every 30s · 24h every 5m loads on Resume",
			);
	});
});
