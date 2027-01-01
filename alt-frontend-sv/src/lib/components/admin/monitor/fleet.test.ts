import { fromJson } from "@bufbuild/protobuf";
import { describe, expect, it } from "vitest";
import { WatchResponseSchema } from "#lib/gen/alt/admin_monitor/v1/admin_monitor_pb.js";
import { buildFleetWatchResponse } from "../../../../../tests/e2e/desktop/admin/admin-monitor.fixture";
import { ago, duration } from "./format";
import { buildAttention, buildServiceRows, indexMetrics } from "./model";
import { headline, serviceState } from "./words";

const iso = "2026-11-06T12:00:00.000Z";
const metrics = indexMetrics(
	fromJson(
		WatchResponseSchema,
		buildFleetWatchResponse(iso) as Parameters<typeof fromJson>[1],
	).metrics,
);
const rows = buildServiceRows(metrics);
const items = buildAttention({
	metrics,
	streamState: "live",
	snapshotTime: iso,
	now: Date.parse(iso),
	lastError: null,
	maxAgeSeconds: 300,
});

describe("the monitor at the size of the stack", () => {
	it("has 24 services, one down and one only partly", () => {
		expect(rows).toHaveLength(24);
		const label = (service: string) =>
			serviceState(rows.find((r) => r.service === service) as (typeof rows)[0])
				.label;
		expect(label("recap-evaluator")).toBe("Failed");
		expect(label("news-creator")).toBe("Partly down");
	});

	it("writes seconds, ages and counts as a reader would", () => {
		expect([7_140, 784.5, 59].map(duration)).toEqual([
			"1 h 59 m",
			"13 m 04 s",
			"59 s",
		]);
		expect([300, 7_200].map(ago)).toEqual(["5 min ago", "2 h ago"]);
		const said = items.map((item) => item.text);
		expect(said).toContain("Certificate for mq-hub expired 5 min ago");
		expect(said).toContain("Certificate for auth-hub expires in 1 h 59 m");
		expect(said).toContain(
			"Backlog notification_outbox (pre-processor) oldest age 13 m 04 s",
		);
		expect(said).toContain("Outbox failed events (24h): 3");
	});

	it("puts the worse trouble before the slow service in one sentence", () => {
		const said = headline({
			rows,
			items,
			alertsAvailable: true,
			asOf: null,
			received: true,
		});
		expect(said).toMatch(
			/^1 service is down, 1 is partly down, \d+ more things need attention, some critical$/,
		);
	});
});
