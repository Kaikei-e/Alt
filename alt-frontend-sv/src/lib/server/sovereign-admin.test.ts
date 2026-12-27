import { beforeEach, describe, expect, it, vi } from "vitest";

const { env } = vi.hoisted(() => ({
	env: {} as Record<string, string | undefined>,
}));
vi.mock("$app/env/private", () => ({
	get BACKEND_REST_URL() {
		return env.BACKEND_REST_URL ?? "";
	},
	get BACKEND_CONNECT_URL() {
		return env.BACKEND_CONNECT_URL ?? "";
	},
}));

const SNAPSHOT_LATEST = {
	snapshot_id: "550e8400-e29b-41d4-a716-446655440000",
	snapshot_type: "full",
	projection_version: 3,
	projector_build_ref: "sha-9f2c1ab",
	schema_version: "00042",
	snapshot_at: "2026-08-11T02:15:00Z",
	event_seq_boundary: 918442,
	snapshot_data_path:
		"/var/lib/knowledge-sovereign/snapshots/snapshot_20260811_021500",
	items_row_count: 15234,
	items_checksum: "sha256:6f1d0c9a5b2e4d7f8a3c1b0e9d2f4a6c",
	digest_row_count: 30,
	digest_checksum: "sha256:1a2b3c4d5e6f708192a3b4c5d6e7f809",
	recall_row_count: 512,
	recall_checksum: "sha256:9e8d7c6b5a4f3e2d1c0b9a8f7e6d5c4b",
	created_at: "2026-08-11T02:15:07Z",
	status: "valid",
};

const SNAPSHOT_OLDER = {
	...SNAPSHOT_LATEST,
	snapshot_id: "550e8400-e29b-41d4-a716-4466554400ff",
	projection_version: 2,
	snapshot_at: "2026-08-04T02:15:00Z",
	event_seq_boundary: 871003,
	created_at: "2026-08-04T02:15:06Z",
	status: "archived",
};

const STORAGE_STATS_BODY = {
	tables: [
		{
			name: "knowledge_events",
			row_count: 918442,
			total_size: "760 MB",
			table_size: "612 MB",
			index_size: "148 MB",
			total_bytes: 796917760,
			is_partitioned: true,
		},
		{
			name: "knowledge_home_items",
			row_count: 15234,
			total_size: "12 MB",
			table_size: "9 MB",
			index_size: "3 MB",
			total_bytes: 12582912,
			is_partitioned: false,
		},
	],
};

const RETENTION_STATUS_BODY = {
	logs: [
		{
			log_id: "660e8400-e29b-41d4-a716-446655440001",
			run_at: "2026-08-10T10:00:00Z",
			action: "export",
			target_table: "knowledge_events",
			target_partition: "knowledge_events_y2025m11",
			rows_affected: 42000,
			archive_path:
				"/var/lib/knowledge-sovereign/archives/knowledge_events_y2025m11_20260810.jsonl.gz",
			checksum: "sha256:4c3b2a1908f7e6d5c4b3a29180f7e6d5",
			dry_run: false,
			status: "exported",
		},
		{
			log_id: "660e8400-e29b-41d4-a716-446655440002",
			run_at: "2026-08-09T10:00:00Z",
			action: "export",
			target_table: "knowledge_user_events",
			target_partition: "knowledge_user_events_y2025m11",
			rows_affected: 0,
			dry_run: true,
			status: "dry_run",
		},
	],
};

const ELIGIBLE_BODY = {
	partitions: [
		{
			table_name: "knowledge_events",
			partition_name: "knowledge_events_y2025m11",
			range_start: "2025-11-01T00:00:00Z",
			range_end: "2025-12-01T00:00:00Z",
			row_count: 42000,
			size_bytes: 52428800,
		},
		{
			table_name: "knowledge_events",
			partition_name: "knowledge_events_y2025m12",
			range_start: "2025-12-01T00:00:00Z",
			range_end: "2026-01-01T00:00:00Z",
			row_count: 51120,
			size_bytes: 63963136,
		},
		{
			table_name: "knowledge_user_events",
			partition_name: "knowledge_user_events_y2025m11",
			range_start: "2025-11-01T00:00:00Z",
			range_end: "2025-12-01T00:00:00Z",
			row_count: 8100,
			size_bytes: 10485760,
		},
	],
};

const RETENTION_RUN_BODY = {
	dry_run: true,
	actions: [
		{
			action: "export",
			table: "knowledge_events",
			partition: "knowledge_events_y2025m11",
			rows: 0,
			status: "dry_run",
		},
	],
};

const GET_BODIES: Record<string, unknown> = {
	"/v1/dashboard/sovereign/storage/stats": STORAGE_STATS_BODY,
	"/v1/dashboard/sovereign/snapshots/list": {
		snapshots: [SNAPSHOT_LATEST, SNAPSHOT_OLDER],
	},
	"/v1/dashboard/sovereign/snapshots/latest": SNAPSHOT_LATEST,
	"/v1/dashboard/sovereign/retention/status": RETENTION_STATUS_BODY,
	"/v1/dashboard/sovereign/retention/eligible": ELIGIBLE_BODY,
};

const TEST_BACKEND_TOKEN = "admin-jwt-token";

function jsonResponse(body: unknown) {
	return {
		ok: true,
		status: 200,
		json: () => Promise.resolve(body),
	};
}

function mockGets(overrides: Record<string, unknown> = {}) {
	const bodies = { ...GET_BODIES, ...overrides };
	const fetchMock = vi.fn((url: string) => {
		const path = new URL(url).pathname;
		if (!(path in bodies)) {
			throw new Error(`unexpected fetch: ${url}`);
		}
		return Promise.resolve(jsonResponse(bodies[path]));
	});
	vi.stubGlobal("fetch", fetchMock);
	return fetchMock;
}

function headerOf(call: unknown[], name: string): string | undefined {
	const init = call[1] as { headers?: Record<string, string> } | undefined;
	return init?.headers?.[name];
}

describe("sovereign admin client BFF routing", () => {
	beforeEach(() => {
		vi.resetModules();
		vi.unstubAllGlobals();
		for (const key of Object.keys(env)) delete env[key];
		env.BACKEND_REST_URL = "http://alt-butterfly-facade:9250";
	});

	it("sends X-Alt-Backend-Token without Authorization on every GET", async () => {
		const fetchMock = mockGets();

		const { fetchSovereignAdminSnapshot } = await import("./sovereign-admin");
		await fetchSovereignAdminSnapshot(TEST_BACKEND_TOKEN);

		expect(fetchMock).toHaveBeenCalledTimes(5);
		for (const call of fetchMock.mock.calls) {
			expect(headerOf(call, "X-Alt-Backend-Token")).toBe(TEST_BACKEND_TOKEN);
			expect(headerOf(call, "Authorization")).toBeUndefined();
		}
	});

	it("sends X-Alt-Backend-Token without Authorization on state-changing POSTs", async () => {
		const fetchMock = vi.fn((url: string) =>
			Promise.resolve(
				jsonResponse(
					new URL(url).pathname === "/v1/dashboard/sovereign/snapshots/create"
						? SNAPSHOT_LATEST
						: RETENTION_RUN_BODY,
				),
			),
		);
		vi.stubGlobal("fetch", fetchMock);

		const { createSovereignSnapshot, runSovereignRetention } = await import(
			"./sovereign-admin"
		);
		await createSovereignSnapshot(TEST_BACKEND_TOKEN);
		await runSovereignRetention(true, TEST_BACKEND_TOKEN);

		expect(fetchMock).toHaveBeenCalledTimes(2);
		for (const call of fetchMock.mock.calls) {
			expect(headerOf(call, "X-Alt-Backend-Token")).toBe(TEST_BACKEND_TOKEN);
			expect(headerOf(call, "Authorization")).toBeUndefined();
		}
	});

	it("puts a time limit on every call", async () => {
		const fetchMock = mockGets();
		const { fetchSovereignAdminSnapshot } = await import("./sovereign-admin");
		await fetchSovereignAdminSnapshot(TEST_BACKEND_TOKEN);

		const postMock = vi.fn(async (url: string, _init?: RequestInit) =>
			jsonResponse(
				url.endsWith("/snapshots/create")
					? SNAPSHOT_LATEST
					: RETENTION_RUN_BODY,
			),
		);
		vi.stubGlobal("fetch", postMock);
		const { createSovereignSnapshot, runSovereignRetention } = await import(
			"./sovereign-admin"
		);
		await createSovereignSnapshot(TEST_BACKEND_TOKEN);
		await runSovereignRetention(true, TEST_BACKEND_TOKEN);

		const limits = [...fetchMock.mock.calls, ...postMock.mock.calls].map(
			(call) => (call as [string, RequestInit?])[1]?.signal,
		);
		expect(limits).toHaveLength(7);
		for (const limit of limits) expect(limit).toBeInstanceOf(AbortSignal);
	});

	it("rejects when the BFF returns 401", async () => {
		vi.stubGlobal(
			"fetch",
			vi.fn().mockResolvedValue({
				ok: false,
				status: 401,
				json: () => Promise.resolve({}),
			}),
		);

		const { fetchSovereignAdminSnapshot } = await import("./sovereign-admin");

		await expect(
			fetchSovereignAdminSnapshot(TEST_BACKEND_TOKEN),
		).rejects.toThrow("401");
	});

	it("rejects empty backend tokens before calling fetch", async () => {
		const fetchMock = mockGets();
		const { fetchSovereignAdminSnapshot } = await import("./sovereign-admin");

		await expect(fetchSovereignAdminSnapshot("")).rejects.toThrow(
			/Backend token/,
		);
		expect(fetchMock).not.toHaveBeenCalled();
	});
});

describe("sovereign admin response parsing", () => {
	beforeEach(() => {
		vi.resetModules();
		vi.unstubAllGlobals();
		for (const key of Object.keys(env)) delete env[key];
		env.BACKEND_REST_URL = "http://alt-butterfly-facade:9250";
	});

	it("unwraps the snapshots envelope and reads the snake_case snapshot fields", async () => {
		mockGets();
		const { fetchSovereignAdminSnapshot } = await import("./sovereign-admin");

		const snapshot = await fetchSovereignAdminSnapshot(TEST_BACKEND_TOKEN);

		expect(snapshot.snapshots).toHaveLength(2);
		expect(snapshot.snapshots[0]).toEqual({
			snapshotId: "550e8400-e29b-41d4-a716-446655440000",
			snapshotType: "full",
			projectionVersion: 3,
			projectorBuildRef: "sha-9f2c1ab",
			schemaVersion: "00042",
			snapshotAt: "2026-08-11T02:15:00Z",
			eventSeqBoundary: 918442,
			snapshotDataPath:
				"/var/lib/knowledge-sovereign/snapshots/snapshot_20260811_021500",
			itemsRowCount: 15234,
			itemsChecksum: "sha256:6f1d0c9a5b2e4d7f8a3c1b0e9d2f4a6c",
			digestRowCount: 30,
			digestChecksum: "sha256:1a2b3c4d5e6f708192a3b4c5d6e7f809",
			recallRowCount: 512,
			recallChecksum: "sha256:9e8d7c6b5a4f3e2d1c0b9a8f7e6d5c4b",
			createdAt: "2026-08-11T02:15:07Z",
			status: "valid",
		});
		expect(snapshot.snapshots[1]?.status).toBe("archived");
	});

	it("reads the un-enveloped latest snapshot and keeps null when none exists", async () => {
		mockGets();
		const mod = await import("./sovereign-admin");

		const withLatest =
			await mod.fetchSovereignAdminSnapshot(TEST_BACKEND_TOKEN);
		expect(withLatest.latestSnapshot?.snapshotId).toBe(
			"550e8400-e29b-41d4-a716-446655440000",
		);
		expect(withLatest.latestSnapshot?.eventSeqBoundary).toBe(918442);

		mockGets({ "/v1/dashboard/sovereign/snapshots/latest": null });
		const withoutLatest =
			await mod.fetchSovereignAdminSnapshot(TEST_BACKEND_TOKEN);
		expect(withoutLatest.latestSnapshot).toBeNull();
	});

	it("unwraps the tables envelope and exposes the table name the panel keys on", async () => {
		mockGets();
		const { fetchSovereignAdminSnapshot } = await import("./sovereign-admin");

		const snapshot = await fetchSovereignAdminSnapshot(TEST_BACKEND_TOKEN);

		expect(snapshot.storageStats).toHaveLength(2);
		expect(snapshot.storageStats[0]).toEqual({
			table_name: "knowledge_events",
			row_count: 918442,
			total_size: "760 MB",
			total_bytes: 796917760,
			is_partitioned: true,
		});
		expect(snapshot.storageStats[1]?.table_name).toBe("knowledge_home_items");
	});

	it("unwraps the logs envelope and reads the snake_case retention log fields", async () => {
		mockGets();
		const { fetchSovereignAdminSnapshot } = await import("./sovereign-admin");

		const snapshot = await fetchSovereignAdminSnapshot(TEST_BACKEND_TOKEN);

		expect(snapshot.retentionLogs).toHaveLength(2);
		expect(snapshot.retentionLogs[0]).toEqual({
			logId: "660e8400-e29b-41d4-a716-446655440001",
			runAt: "2026-08-10T10:00:00Z",
			action: "export",
			targetTable: "knowledge_events",
			targetPartition: "knowledge_events_y2025m11",
			rowsAffected: 42000,
			archivePath:
				"/var/lib/knowledge-sovereign/archives/knowledge_events_y2025m11_20260810.jsonl.gz",
			checksum: "sha256:4c3b2a1908f7e6d5c4b3a29180f7e6d5",
			dryRun: false,
			status: "exported",
			errorMessage: "",
		});
		expect(snapshot.retentionLogs[1]?.archivePath).toBe("");
		expect(snapshot.retentionLogs[1]?.dryRun).toBe(true);
	});

	it("groups the flat eligible-partition rows by table", async () => {
		mockGets();
		const { fetchSovereignAdminSnapshot } = await import("./sovereign-admin");

		const snapshot = await fetchSovereignAdminSnapshot(TEST_BACKEND_TOKEN);

		expect(snapshot.eligiblePartitions).toEqual([
			{
				table: "knowledge_events",
				eligible: [
					{
						name: "knowledge_events_y2025m11",
						rangeStart: "2025-11-01T00:00:00Z",
						rangeEnd: "2025-12-01T00:00:00Z",
						rowCount: 42000,
						sizeBytes: 52428800,
					},
					{
						name: "knowledge_events_y2025m12",
						rangeStart: "2025-12-01T00:00:00Z",
						rangeEnd: "2026-01-01T00:00:00Z",
						rowCount: 51120,
						sizeBytes: 63963136,
					},
				],
			},
			{
				table: "knowledge_user_events",
				eligible: [
					{
						name: "knowledge_user_events_y2025m11",
						rangeStart: "2025-11-01T00:00:00Z",
						rangeEnd: "2025-12-01T00:00:00Z",
						rowCount: 8100,
						sizeBytes: 10485760,
					},
				],
			},
		]);
	});

	it("reads the created snapshot from the un-enveloped POST response", async () => {
		vi.stubGlobal(
			"fetch",
			vi.fn().mockResolvedValue(jsonResponse(SNAPSHOT_LATEST)),
		);
		const { createSovereignSnapshot } = await import("./sovereign-admin");

		const created = await createSovereignSnapshot(TEST_BACKEND_TOKEN);

		expect(created.snapshotId).toBe("550e8400-e29b-41d4-a716-446655440000");
		expect(created.itemsRowCount).toBe(15234);
		expect(created.status).toBe("valid");
	});

	it("sends dry_run and returns the retention run result as-is", async () => {
		const fetchMock = vi
			.fn()
			.mockResolvedValue(jsonResponse(RETENTION_RUN_BODY));
		vi.stubGlobal("fetch", fetchMock);
		const { runSovereignRetention } = await import("./sovereign-admin");

		const result = await runSovereignRetention(true, TEST_BACKEND_TOKEN);

		const init = fetchMock.mock.calls[0]?.[1] as { body: string };
		expect(JSON.parse(init.body)).toEqual({ dry_run: true });
		expect(result.dry_run).toBe(true);
		expect(result.actions[0]?.partition).toBe("knowledge_events_y2025m11");
	});
});
