import { create } from "@bufbuild/protobuf";
import { describe, expect, it } from "vitest";
import { render } from "vitest-browser-svelte";

import {
	MetricResultSchema,
	PointSchema,
	SeriesKind,
	SeriesSchema,
} from "#lib/gen/alt/admin_monitor/v1/admin_monitor_pb.js";
import CertificatesPanel from "./CertificatesPanel.svelte";
import { buildCertRows, certsAvailability, indexMetrics } from "./model";

function makeSeries(
	labels: Record<string, string>,
	points: Array<{ time: string; value: number }>,
) {
	return create(SeriesSchema, {
		labels,
		points: points.map((p) => create(PointSchema, p)),
	});
}

function makeMetric(
	key: string,
	series: ReturnType<typeof makeSeries>[],
	unit = "",
) {
	return create(MetricResultSchema, {
		key,
		kind: SeriesKind.RANGE,
		unit,
		series,
		degraded: false,
		reason: "",
	});
}

describe("CertificatesPanel", () => {
	it("shows No data reason when certificate metrics are missing and empty text only when healthy", async () => {
		const missingMap = indexMetrics([]);
		const missingScreen = await render(CertificatesPanel, {
			props: {
				rows: buildCertRows(missingMap),
				availability: certsAvailability(missingMap),
			},
		});
		expect(missingScreen.container.textContent).toContain(
			"No data: certificate enrollment unavailable (missing cert_remaining, cert_healthy)",
		);
		expect(missingScreen.container.textContent).not.toContain(
			"No certificate enrollment metrics reported.",
		);

		const healthyEmptyMap = indexMetrics([
			makeMetric("cert_remaining", [], "seconds"),
			makeMetric("cert_healthy", [], "bool"),
		]);
		const healthyEmptyScreen = await render(CertificatesPanel, {
			props: {
				rows: buildCertRows(healthyEmptyMap),
				availability: certsAvailability(healthyEmptyMap),
			},
		});
		expect(healthyEmptyScreen.container.textContent).toContain(
			"No certificate enrollment metrics reported.",
		);
	});

	it("does not call an expired certificate healthy", async () => {
		const screen = await render(CertificatesPanel, {
			props: {
				rows: [
					{
						job: "mq-hub",
						remainingSeconds: -300,
						healthy: true,
						severity: "crit",
					},
				],
				availability: { available: true, reason: null },
			},
		});

		const row = screen.container.querySelector("li")?.textContent;
		expect(row).toContain("expired 5 min ago");
		expect(row).not.toContain("healthy");
	});
});
