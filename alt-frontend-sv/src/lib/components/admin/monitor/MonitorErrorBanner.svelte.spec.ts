import { create } from "@bufbuild/protobuf";
import { describe, expect, it } from "vitest";
import { render } from "vitest-browser-svelte";

import {
	MetricResultSchema,
	SeriesKind,
} from "#lib/gen/alt/admin_monitor/v1/admin_monitor_pb.js";
import MonitorErrorBanner from "./MonitorErrorBanner.svelte";

function makeMetric(degraded: boolean, reason = "") {
	return create(MetricResultSchema, {
		key: "k",
		kind: SeriesKind.INSTANT,
		unit: "bool",
		degraded,
		reason,
		series: [],
	});
}

describe("MonitorErrorBanner", () => {
	it("stays hidden while the stream is live and no metric is degraded", async () => {
		const screen = await render(MonitorErrorBanner, {
			props: { metrics: [makeMetric(false)], streamState: "live" },
		});
		expect(
			screen.container.querySelector('[data-testid="monitor-error-banner"]'),
		).toBeNull();
	});

	it("appears when any metric reports degraded=true", async () => {
		const screen = await render(MonitorErrorBanner, {
			props: {
				metrics: [makeMetric(false), makeMetric(true, "prometheus timeout")],
				streamState: "live",
			},
		});
		const banner = screen.container.querySelector(
			'[data-testid="monitor-error-banner"]',
		);
		expect(banner).not.toBeNull();
		expect(banner?.textContent).toContain("prometheus timeout");
	});

	it("appears while the stream is connecting (no first frame yet) with the word 'Connecting'", async () => {
		const screen = await render(MonitorErrorBanner, {
			props: { metrics: [], streamState: "connecting" },
		});
		const banner = screen.container.querySelector(
			'[data-testid="monitor-error-banner"]',
		);
		expect(banner?.textContent).toContain("Connecting");
		expect(banner?.classList.contains("is-warn")).toBe(true);
		expect(banner?.textContent?.toLowerCase()).not.toContain("degraded");
	});

	it("encodes the state with text 'degraded' and a shape, not color alone", async () => {
		const screen = await render(MonitorErrorBanner, {
			props: {
				metrics: [makeMetric(true, "prometheus unreachable")],
				streamState: "live",
			},
		});
		const banner = screen.container.querySelector(
			'[data-testid="monitor-error-banner"]',
		);
		expect(banner?.querySelector("svg.a-mark")).not.toBeNull();
		expect(banner?.textContent?.toLowerCase()).toContain("degraded");
	});
});
