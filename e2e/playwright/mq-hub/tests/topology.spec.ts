import { expect, test } from "../src/fixtures.js";
import { callUnary } from "../../_shared/connect.js";
import { expectConnectionRefused } from "../../_shared/net.js";
import { expectJsonStatus, expectStatus } from "../../_shared/http.js";
import { env, Procedure } from "../src/env.js";
import { articleCreatedEvent, publishRequest } from "../src/events.js";
import { publishResponseSchema } from "../src/schemas.js";

test.describe("listener topology", () => {
	test("plaintext serves only health and metrics while mTLS serves Connect-RPC", { tag: "@smoke" }, async ({ api, plain }) => {
		await expectStatus(await plain.get("/health"), 200);
		await expectStatus(await plain.get("/metrics"), 200);
		await expectStatus(await callUnary(plain, Procedure.healthCheck, {}), 404);
		await expectStatus(await callUnary(api, Procedure.healthCheck, {}), 200);
	});

	test("operator listener is not reachable over the staging network", { tag: "@contract" }, async ({ plain }) => {
		await expectConnectionRefused(
			plain,
			`${env.opsAbsentURL}/health`,
			"mq-hub binds its PKI ops listener on loopback only unless OPS_LISTEN is widened",
		);
	});

	test("an unregistered path 404s on plaintext", { tag: "@contract" }, async ({ plain }) => {
		await expectStatus(await plain.get("/"), 404);
		await expectStatus(await plain.get("/debug/pprof/"), 404);
		await expectStatus(await plain.get("/admin"), 404);
	});
});

test.describe("access control posture", () => {
	test("spoofed X-Alt-Peer-Identity header cannot override verified peer CN", { tag: "@authz" }, async ({ api, backendApi, stream }) => {
		await expectStatus(
			await callUnary(
				backendApi,
				Procedure.publish,
				publishRequest(stream, articleCreatedEvent()),
				{ headers: { "X-Alt-Peer-Identity": "alt-data-hub" } },
			),
			403,
		);

		const body = await expectJsonStatus(
			await callUnary(
				api,
				Procedure.publish,
				publishRequest(stream, articleCreatedEvent()),
				{ headers: { "X-Alt-Peer-Identity": "pre-processor" } },
			),
			200,
			publishResponseSchema,
		);
		expect(body.messageId).toMatch(/^[0-9]+-[0-9]+$/);
	});
});
