import "../../../../routes/layout.css";
import { create } from "@bufbuild/protobuf";
import { describe, expect, it } from "vitest";
import { page } from "vitest/browser";
import { render } from "vitest-browser-svelte";
import {
	MetricResultSchema,
	PointSchema,
	SeriesKind,
	SeriesSchema,
} from "#lib/gen/alt/admin_monitor/v1/admin_monitor_pb.js";
import MetricRow from "./MetricRow.svelte";
import ServiceHealthTable from "./ServiceHealthTable.svelte";

const series = (job: string, value: number) =>
	create(SeriesSchema, {
		labels: { job },
		points: [create(PointSchema, { time: "2026-11-27T12:34:56Z", value })],
	});

describe("service availability", () => {
	it("puts what is down first and says it in words", async () => {
		const { container } = await render(ServiceHealthTable, {
			props: {
				availability: create(MetricResultSchema, {
					key: "availability_services",
					kind: SeriesKind.INSTANT,
					unit: "bool",
					series: [series("a-service", 1), series("z-service", 0)],
				}),
			},
		});

		const first = container.querySelector("tbody tr");
		expect(first?.textContent).toContain("z-service");
		expect(first?.textContent).toContain("Down");
		await expect
			.element(page.getByText("Not instrumented").first())
			.toBeVisible();
	});
});

describe("a disconnected Redis", () => {
	it("is not described as being over a minimum", async () => {
		await render(MetricRow, {
			props: {
				label: "Redis connection",
				threshold: {
					warn: (v: number) => v < 1,
					text: "Minimum 1",
					over: "Disconnected",
				},
				metric: create(MetricResultSchema, {
					key: "mqhub_redis",
					kind: SeriesKind.INSTANT,
					unit: "bool",
					series: [series("mq-hub", 0)],
				}),
			},
		});

		await expect.element(page.getByText("Disconnected")).toBeVisible();
		await expect
			.element(page.getByText(/Over minimum/))
			.not.toBeInTheDocument();
	});
});

describe("a metric over its limit", () => {
	it("names the limit instead of only changing color, and shows the link without a hover", async () => {
		const { container } = await render(MetricRow, {
			props: {
				label: "HTTP 5xx ratio",
				threshold: {
					warn: (v: number) => v > 0.01,
					text: "Limit 1%",
					over: "Over limit 1%",
				},
				metric: create(MetricResultSchema, {
					key: "http_error_ratio",
					kind: SeriesKind.RANGE,
					unit: "ratio",
					grafanaUrl: "https://grafana.example.com/d/test",
					series: [series("alt-backend", 0.04)],
				}),
			},
		});

		await expect.element(page.getByText("Over limit 1%")).toBeVisible();
		const link = container.querySelector(".grafana");
		expect(link && getComputedStyle(link).opacity).toBe("1");
	});
});
