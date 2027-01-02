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
import { buildServiceRows, indexMetrics, type ServiceRow } from "./model";
import ServiceREDTable from "./ServiceREDTable.svelte";
import "../../../../routes/layout.css";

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

describe("ServiceREDTable", () => {
	const t0 = "2026-11-06T12:00:00Z";
	const t1 = "2026-11-06T12:00:30Z";

	const metrics = [
		makeMetric(
			"availability_services",
			[
				makeSeries({ job: "alt-backend" }, [{ time: t1, value: 1 }]),
				makeSeries({ job: "news-creator" }, [{ time: t1, value: 1 }]),
				makeSeries({ job: "news-creator-ops" }, [{ time: t1, value: 0 }]),
				makeSeries({ job: "recap-evaluator" }, [{ time: t1, value: 1 }]),
			],
			"bool",
		),
		makeMetric(
			"http_rps",
			[
				makeSeries({ job: "alt-backend", signal: "http_server" }, [
					{ time: t0, value: 12 },
					{ time: t1, value: 15 },
				]),
				makeSeries({ job: "news-creator", signal: "http_server" }, [
					{ time: t0, value: 1.0 },
					{ time: t1, value: 1.5 },
				]),
			],
			"req/s",
		),
		makeMetric(
			"http_latency_p95",
			[
				makeSeries({ job: "alt-backend", signal: "http_server" }, [
					{ time: t0, value: 0.08 },
					{ time: t1, value: 0.09 },
				]),
				makeSeries({ job: "news-creator", signal: "http_server" }, [
					{ time: t0, value: 0.4 },
					{ time: t1, value: 0.45 },
				]),
			],
			"seconds",
		),
	];

	it("puts the worst first, with merged targets, accessible state reasons, and uninstrumented RED cells", async () => {
		const metricMap = indexMetrics(metrics);
		const screen = await render(ServiceREDTable, {
			props: { metrics: metricMap, rows: buildServiceRows(metricMap) },
		});

		// Worst first, whatever group a service belongs to.
		const order = Array.from(
			screen.container.querySelectorAll("tr[data-service]"),
		).map((el) => el.getAttribute("data-service"));
		expect(order[0]).toBe("news-creator");

		const newsRow = screen.container.querySelector(
			'tr[data-service="news-creator"]',
		);
		expect(newsRow?.textContent).toContain("1/2");
		expect(newsRow?.textContent).toContain("Partly down");
		expect(newsRow?.textContent).toContain("no data");
		expect(newsRow?.textContent).not.toContain("0.00%");

		const toggleBtn = newsRow?.querySelector("button[aria-expanded]");
		expect(toggleBtn).not.toBeNull();
		expect(toggleBtn?.getAttribute("aria-expanded")).toBe("false");
		const controlsId = toggleBtn?.getAttribute("aria-controls");
		expect(controlsId).toBe("drill-news-creator");
		expect(screen.container.querySelector(`#${controlsId}`)).not.toBeNull();

		const stateCell = newsRow?.querySelector(".state-cell");
		expect(stateCell?.getAttribute("aria-label")).toBe(
			"Partly down: 1/2 targets down",
		);

		const recapRow = screen.container.querySelector(
			'tr[data-service="recap-evaluator"]',
		);
		expect(recapRow?.textContent).toContain("–");
		expect(screen.container.textContent).toContain(
			"– means the service reports no request metrics.",
		);
	});

	it("renders 'no data' instead of 'no request metrics' when http_* keys are absent", async () => {
		const onlyUp = [
			makeMetric(
				"availability_services",
				[makeSeries({ job: "recap-evaluator" }, [{ time: t1, value: 1 }])],
				"bool",
			),
		];
		const metricMap = indexMetrics(onlyUp);
		const screen = await render(ServiceREDTable, {
			props: { metrics: metricMap, rows: buildServiceRows(metricMap) },
		});
		const recapRow = screen.container.querySelector(
			'tr[data-service="recap-evaluator"]',
		);
		expect(recapRow?.textContent).toContain("no data");
		expect(recapRow?.textContent).not.toContain("no request metrics");
	});

	it("distinguishes pre-snapshot waiting text from post-snapshot missing target availability", async () => {
		const preSnapshot = await render(ServiceREDTable, {
			props: { metrics: indexMetrics([]), rows: [] },
		});
		expect(preSnapshot.container.textContent).toContain(
			"Waiting for first stream tick",
		);

		const postSnapshotMap = indexMetrics([
			makeMetric("availability_services", [], "bool"),
		]);
		const postSnapshot = await render(ServiceREDTable, {
			props: {
				metrics: postSnapshotMap,
				rows: buildServiceRows(postSnapshotMap),
			},
		});
		expect(postSnapshot.container.textContent).toContain(
			"No data: target availability unavailable",
		);
		expect(postSnapshot.container.textContent).not.toContain(
			"Waiting for first stream tick",
		);
	});

	const fleet = indexMetrics([
		makeMetric(
			"availability_services",
			["news-creator", "a", "b", "c", "d", "e"].map((job) =>
				makeSeries({ job }, [
					{ time: t1, value: job === "news-creator" ? 0 : 1 },
				]),
			),
			"bool",
		),
	]);

	it.each([390, 700])(
		"opens a service above the next row at %ipx",
		async (width) => {
			await page.viewport(width, 900);
			const screen = await render(ServiceREDTable, {
				props: { metrics: fleet, rows: buildServiceRows(fleet) },
			});
			await page.getByRole("button", { name: "news-creator" }).click();

			const drill = screen.container.querySelector(
				'[data-testid="service-drilldown"]',
			);
			const next = screen.container.querySelector('tr[data-service="a"]');
			await expect
				.poll(
					() =>
						(next?.getBoundingClientRect().top ?? 0) -
						(drill?.getBoundingClientRect().bottom ?? 1),
				)
				.toBeGreaterThanOrEqual(0);
		},
	);

	it("shows three healthy services on a phone until all are asked for", async () => {
		await page.viewport(390, 844);
		const screen = await render(ServiceREDTable, {
			props: { metrics: fleet, rows: buildServiceRows(fleet) },
		});
		const shown = () =>
			screen.container.querySelectorAll("tr[data-service]").length;
		expect(shown()).toBe(4);
		await expect.element(page.getByText("Working normally")).toBeVisible();

		const all = page.getByRole("button", { name: "All 6" });
		await expect.element(all).toHaveAttribute("aria-expanded", "false");
		await all.click();
		expect(shown()).toBe(6);
		await expect.element(all).toHaveAttribute("aria-expanded", "true");
	});

	it("keeps the row being read when the order changes", async () => {
		await page.viewport(390, 844);
		const healthy = buildServiceRows(fleet).filter((r) => r.severity === "ok");
		const screen = await render(ServiceREDTable, {
			props: { metrics: fleet, rows: healthy },
		});
		const last = healthy.map((r) => r.service).sort()[2] as string;
		await page.getByRole("button", { name: new RegExp(`^${last}`) }).click();
		const shown = () =>
			[...screen.container.querySelectorAll("tr[data-service]")].map((tr) =>
				tr.getAttribute("data-service"),
			);
		expect(shown()).toContain(last);

		const back = { ...healthy[0], service: "aaa-back-again" } as ServiceRow;
		await screen.rerender({ rows: [back, ...healthy] });
		await expect.poll(shown).toContain("aaa-back-again");
		expect(shown()).toContain(last);
	});
});
