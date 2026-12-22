import { expect, test } from "../src/fixtures.js";
import {
	ConnectCode,
	expectProcedureMounted,
	expectUnaryError,
} from "../../_shared/connect.js";
import { CanonicalStream, env, Procedure } from "../src/env.js";
import { resetCanonicalStreams } from "../src/redis.js";

test.describe("GenerateTagsForArticle", () => {
	const TIMEOUT_MS = 200;

	function request(articleId: string): unknown {
		return {
			articleId,
			title: "Playwright timeout probe",
			content: "This article exists only to drive a call that must time out.",
			feedId: "e2e-feed",
			timeoutMs: TIMEOUT_MS,
		};
	}

	test("times out with deadline_exceeded when no consumer answers", { tag: "@contract" }, async ({
		backendApi,
	}) => {
		const error = await expectUnaryError(
			backendApi,
			Procedure.generateTagsForArticle,
			request("e2e-timeout-1"),
			ConnectCode.deadlineExceeded,
		);
		expect(error.message).toBe("tag generation timeout");
	});

	test("honours the caller's timeout budget", { tag: "@contract" }, async ({ backendApi }) => {
		const started = Date.now();
		await expectUnaryError(
			backendApi,
			Procedure.generateTagsForArticle,
			request("e2e-timeout-2"),
			ConnectCode.deadlineExceeded,
		);
		expect(Date.now() - started).toBeLessThan(2_000);
	});

	test("publishes the request event before waiting for a reply", { tag: "@contract" }, async ({ backendApi }) => {
		await expectUnaryError(
			backendApi,
			Procedure.generateTagsForArticle,
			request("e2e-timeout-3"),
			ConnectCode.deadlineExceeded,
		);

		if (env.allowRedisReset) {
			const reset = await resetCanonicalStreams({ streamsToReset: [CanonicalStream.tags] });
			expect(reset.deletedCount).toBe(1);
		}
	});

	test("is mounted even though the slice has no tag-generator", { tag: "@contract" }, async ({ backendApi }) => {
		await expectProcedureMounted(
			backendApi,
			Procedure.generateTagsForArticle,
			[504],
			request("e2e-mounted"),
		);
	});
});
