import { describe, expect, it, vi } from "vitest";

vi.mock("#lib/api/client/core.js", () => ({
	getClientCSRFToken: vi.fn().mockResolvedValue("test-csrf-token"),
}));

import {
	type KnowledgeHomeAdminActionRequest,
	type KnowledgeHomeAdminSnapshot,
	useKnowledgeHomeAdmin,
} from "./useKnowledgeHomeAdmin.svelte";

const initialSnapshot: KnowledgeHomeAdminSnapshot = {
	health: {
		activeVersion: 1,
		checkpointSeq: 42,
		lastUpdated: "2026-03-18T00:00:00Z",
		backfillJobs: [],
	},
	flags: {
		enableHomePage: true,
		enableTracking: true,
		enableProjectionV2: false,
		rolloutPercentage: 10,
		enableRecallRail: true,
		enableLens: true,
		enableStreamUpdates: true,
		enableSupersedeUx: true,
	},
	sloStatus: null,
	reprojectRuns: [],
	systemMetrics: null,
};

describe("useKnowledgeHomeAdmin", () => {
	it("keeps stale data when refresh fails", async () => {
		const fetcher = vi
			.fn()
			.mockResolvedValueOnce(initialSnapshot)
			.mockRejectedValueOnce(new Error("network failed"));

		const admin = useKnowledgeHomeAdmin(fetcher);

		await admin.fetchData();
		expect(admin.health?.checkpointSeq).toBe(42);

		await admin.fetchData();
		expect(admin.health?.checkpointSeq).toBe(42);
		expect(admin.error?.message).toBe("network failed");
	});

	it("is stale only while the last load failed", async () => {
		const fetcher = vi
			.fn()
			.mockRejectedValueOnce(new Error("network failed"))
			.mockResolvedValueOnce(initialSnapshot);
		const admin = useKnowledgeHomeAdmin(fetcher);

		admin.seed(initialSnapshot, new Error("Could not load admin data."));
		expect(admin.stale).toBe(true);
		expect(admin.lastUpdatedAt).toBeNull();

		await admin.fetchData();
		expect(admin.stale).toBe(true);

		await admin.fetchData();
		expect(admin.stale).toBe(false);
		expect(admin.lastUpdatedAt).toBeInstanceOf(Date);
	});

	it("sets refreshing state without clearing existing data", async () => {
		let resolveFetch!: (
			value:
				| KnowledgeHomeAdminSnapshot
				| PromiseLike<KnowledgeHomeAdminSnapshot>,
		) => void;
		const fetcherImpl = () =>
			new Promise<KnowledgeHomeAdminSnapshot>((resolve) => {
				resolveFetch = resolve;
			});
		const fetcher = vi.fn(fetcherImpl);

		const admin = useKnowledgeHomeAdmin(fetcher);
		admin.seed({
			health: {
				activeVersion: 1,
				checkpointSeq: 5,
				lastUpdated: "2026-03-18T00:00:00Z",
				backfillJobs: [],
			},
			flags: {
				enableHomePage: true,
				enableTracking: false,
				enableProjectionV2: false,
				rolloutPercentage: 0,
				enableRecallRail: false,
				enableLens: false,
				enableStreamUpdates: false,
				enableSupersedeUx: false,
			},
			sloStatus: null,
			reprojectRuns: [],
			systemMetrics: null,
		});

		const pending = admin.fetchData();
		expect(admin.refreshing).toBe(true);
		expect(admin.health?.checkpointSeq).toBe(5);

		resolveFetch({
			health: {
				activeVersion: 2,
				checkpointSeq: 6,
				lastUpdated: "2026-03-18T00:00:10Z",
				backfillJobs: [],
			},
			flags: {
				enableHomePage: true,
				enableTracking: true,
				enableProjectionV2: true,
				rolloutPercentage: 100,
				enableRecallRail: true,
				enableLens: true,
				enableStreamUpdates: true,
				enableSupersedeUx: true,
			},
			sloStatus: null,
			reprojectRuns: [],
			systemMetrics: null,
		});
		await pending;

		expect(admin.refreshing).toBe(false);
		expect(admin.health?.checkpointSeq).toBe(6);
	});

	it("runs backfill actions and refreshes the snapshot", async () => {
		const refreshedSnapshot: KnowledgeHomeAdminSnapshot = {
			health: {
				activeVersion: 2,
				checkpointSeq: 99,
				lastUpdated: "2026-03-18T00:01:00Z",
				backfillJobs: [
					{
						jobId: "job-1",
						status: "running",
						projectionVersion: 2,
						totalEvents: 100,
						processedEvents: 1,
						errorMessage: "",
						createdAt: "2026-03-18T00:00:55Z",
						startedAt: "2026-03-18T00:00:56Z",
						completedAt: "",
					},
				],
			},
			flags: initialSnapshot.flags,
			sloStatus: null,
			reprojectRuns: [],
			systemMetrics: null,
		};
		const fetcher = vi.fn().mockResolvedValue(refreshedSnapshot);
		const actionRunner = vi
			.fn<(action: KnowledgeHomeAdminActionRequest) => Promise<void>>()
			.mockResolvedValue(undefined);

		const admin = useKnowledgeHomeAdmin(fetcher, actionRunner);
		admin.seed(initialSnapshot);

		await admin.triggerBackfill(2);

		expect(actionRunner).toHaveBeenCalledWith({
			action: "trigger",
			projectionVersion: 2,
		});
		expect(fetcher).toHaveBeenCalledTimes(1);
		expect(admin.health?.checkpointSeq).toBe(99);
		expect(admin.acting).toBe(false);
	});

	it("surfaces emit_article_url_backfill counters via urlBackfillResult", async () => {
		const fetcher = vi.fn().mockResolvedValue(initialSnapshot);
		const actionRunner = vi
			.fn<(action: KnowledgeHomeAdminActionRequest) => Promise<void>>()
			.mockResolvedValue(undefined);

		const fetchMock = vi.fn().mockResolvedValue({
			ok: true,
			json: async () => ({
				ok: true,
				result: {
					articlesScanned: 12252,
					eventsAppended: 12000,
					skippedBlockedScheme: 252,
					skippedDuplicate: 0,
					moreRemaining: false,
				},
			}),
		});
		vi.stubGlobal("fetch", fetchMock);

		const admin = useKnowledgeHomeAdmin(fetcher, actionRunner);
		admin.seed(initialSnapshot);

		await admin.emitArticleUrlBackfill(0, false);

		expect(fetchMock).toHaveBeenCalledWith(
			"/api/admin/knowledge-home",
			expect.objectContaining({
				method: "POST",
				body: JSON.stringify({
					action: "emit_article_url_backfill",
					maxArticles: 0,
					dryRun: false,
				}),
			}),
		);
		expect(admin.urlBackfillResult).toEqual({
			articlesScanned: 12252,
			eventsAppended: 12000,
			skippedBlockedScheme: 252,
			skippedDuplicate: 0,
			moreRemaining: false,
		});
		expect(admin.error).toBe(null);
		expect(admin.acting).toBe(false);

		vi.unstubAllGlobals();
	});

	it("captures the error and leaves prior urlBackfillResult untouched on failure", async () => {
		const fetcher = vi.fn().mockResolvedValue(initialSnapshot);
		const actionRunner = vi
			.fn<(action: KnowledgeHomeAdminActionRequest) => Promise<void>>()
			.mockResolvedValue(undefined);

		const fetchMock = vi.fn().mockResolvedValue({
			ok: false,
			json: async () => ({ error: "Failed to run admin action." }),
		});
		vi.stubGlobal("fetch", fetchMock);

		const admin = useKnowledgeHomeAdmin(fetcher, actionRunner);
		admin.seed(initialSnapshot);

		await admin.emitArticleUrlBackfill(50, true);

		expect(admin.actionError).toMatchObject({
			what: "fix the empty links",
			reason: "Failed to run admin action.",
		});
		expect(admin.error).toBeNull();
		expect(admin.urlBackfillResult).toBe(null);
		expect(admin.acting).toBe(false);

		vi.unstubAllGlobals();
	});

	it("keeps stale data when a backfill action fails", async () => {
		const fetcher = vi.fn().mockResolvedValue(initialSnapshot);
		const actionRunner = vi
			.fn<(action: KnowledgeHomeAdminActionRequest) => Promise<void>>()
			.mockRejectedValue(new Error("trigger failed"));

		const admin = useKnowledgeHomeAdmin(fetcher, actionRunner);
		admin.seed(initialSnapshot);

		await admin.pauseBackfill("job-1");

		expect(admin.health?.checkpointSeq).toBe(42);
		expect(admin.actionError?.reason).toBe("trigger failed");
		expect(admin.error).toBeNull();
		expect(admin.acting).toBe(false);
		expect(admin.activeJobId).toBe(null);
	});

	it("keeps a failure through refreshes, until the next action or a dismissal", async () => {
		const runner = vi.fn().mockRejectedValueOnce(new Error("refused"));
		const admin = useKnowledgeHomeAdmin(
			vi.fn().mockResolvedValue({
				...initialSnapshot,
				reprojectRuns: [
					{ reprojectRunId: "r1", fromVersion: "v2", toVersion: "v3" },
				],
			}),
			runner,
		);
		await admin.fetchData();

		await admin.swapReproject("r1");
		await admin.fetchData();
		expect(admin.actionError).toEqual({
			kind: "swap",
			what: "swap to v3",
			reason: "refused",
		});

		runner.mockResolvedValue(undefined);
		const next = admin.pauseBackfill("job-1");
		expect(admin.actionError).toBeNull();
		expect(admin.running).toBe("pause");
		expect(admin.activeJobId).toBe("job-1");
		await next;
		expect(admin.running).toBeNull();

		runner.mockRejectedValueOnce(new Error("again"));
		await admin.triggerBackfill(1);
		admin.dismissActionError();
		expect(admin.actionError).toBeNull();
	});

	it("names the run an action is working on", async () => {
		const admin = useKnowledgeHomeAdmin(
			vi.fn().mockResolvedValue(initialSnapshot),
			vi.fn().mockResolvedValue(undefined),
		);

		for (const act of [admin.swapReproject, admin.rollbackReproject]) {
			const pending = act("r1");
			expect(admin.activeJobId).toBe("r1");
			await pending;
			expect(admin.activeJobId).toBeNull();
		}
	});

	it("executes startReproject, swapReproject, and rollbackReproject via actionRunner and refreshes", async () => {
		const fetcher = vi.fn().mockResolvedValue(initialSnapshot);
		const actionRunner = vi
			.fn<(action: KnowledgeHomeAdminActionRequest) => Promise<void>>()
			.mockResolvedValue(undefined);

		const admin = useKnowledgeHomeAdmin(fetcher, actionRunner);
		admin.seed(initialSnapshot);

		await admin.startReproject(
			"range",
			"v1",
			"v2",
			"2026-03-01T00:00:00Z",
			"2026-03-18T00:00:00Z",
		);
		expect(actionRunner).toHaveBeenCalledWith({
			action: "start_reproject",
			mode: "range",
			fromVersion: "v1",
			toVersion: "v2",
			rangeStart: "2026-03-01T00:00:00Z",
			rangeEnd: "2026-03-18T00:00:00Z",
		});

		await admin.swapReproject("run-123");
		expect(actionRunner).toHaveBeenCalledWith({
			action: "swap_reproject",
			reprojectRunId: "run-123",
		});

		await admin.rollbackReproject("run-123");
		expect(actionRunner).toHaveBeenCalledWith({
			action: "rollback_reproject",
			reprojectRunId: "run-123",
		});

		expect(fetcher).toHaveBeenCalledTimes(3);
	});

	it("populates reprojectDiff via compareReproject and auditResult via runAudit", async () => {
		const fetcher = vi.fn().mockResolvedValue(initialSnapshot);
		const actionRunner = vi
			.fn<(action: KnowledgeHomeAdminActionRequest) => Promise<void>>()
			.mockResolvedValue(undefined);

		const sampleDiff = {
			fromItemCount: 100,
			toItemCount: 102,
			fromEmptyCount: 2,
			toEmptyCount: 1,
			fromAvgScore: 0.65,
			toAvgScore: 0.72,
			fromWhyDistribution: { new_unread: 80 },
			toWhyDistribution: { new_unread: 82 },
		};
		const sampleAudit = {
			auditId: "audit-1",
			projectionName: "knowledge_home",
			projectionVersion: "2",
			checkedAt: "2026-03-20T00:00:00Z",
			sampleSize: 50,
			mismatchCount: 0,
			detailsJson: "{}",
		};

		const fetchMock = vi
			.fn()
			.mockResolvedValueOnce({
				ok: true,
				json: async () => ({ diff: sampleDiff }),
			})
			.mockResolvedValueOnce({
				ok: true,
				json: async () => ({ audit: sampleAudit }),
			});
		vi.stubGlobal("fetch", fetchMock);

		const admin = useKnowledgeHomeAdmin(fetcher, actionRunner);
		admin.seed(initialSnapshot);

		await admin.compareReproject("run-99");
		expect(fetchMock).toHaveBeenNthCalledWith(
			1,
			"/api/admin/knowledge-home",
			expect.objectContaining({
				method: "POST",
				body: JSON.stringify({
					action: "compare_reproject",
					reprojectRunId: "run-99",
				}),
			}),
		);
		expect(admin.reprojectDiff).toEqual(sampleDiff);

		await admin.runAudit("knowledge_home", "2", 50);
		expect(fetchMock).toHaveBeenNthCalledWith(
			2,
			"/api/admin/knowledge-home",
			expect.objectContaining({
				method: "POST",
				body: JSON.stringify({
					action: "run_audit",
					projectionName: "knowledge_home",
					projectionVersion: "2",
					sampleSize: 50,
				}),
			}),
		);
		expect(admin.auditResult).toEqual(sampleAudit);

		vi.unstubAllGlobals();
	});
});
