import { expect, test } from "../src/fixtures.js";
import {
	callUnary,
	expectProcedureMounted,
	procedurePath,
} from "../../_shared/connect.js";
import { expectJson, expectMethodNotAllowed, expectStatus } from "../../_shared/http.js";
import { MQHUB_SERVICE, Procedure } from "../src/env.js";
import { connectErrorSchema } from "../src/schemas.js";

const MOUNTED = [
	{
		name: "Publish",
		procedure: Procedure.publish,
		expected: [400],
	},
	{
		name: "PublishBatch",
		procedure: Procedure.publishBatch,
		expected: [400],
	},
	{
		name: "HealthCheck",
		procedure: Procedure.healthCheck,
		expected: [200],
	},
] as const;

test.describe("Connect-RPC procedure registration", () => {
	for (const { name, procedure, expected } of MOUNTED) {
		test(`${name} is mounted`, { tag: "@smoke" }, async ({ api }) => {
			await expectProcedureMounted(api, procedure, expected);
		});
	}

	test("CreateConsumerGroup and GetStreamInfo are forbidden by peer procedure policy", { tag: "@authz" }, async ({ api, backendApi }) => {
		await expectStatus(await callUnary(api, Procedure.createConsumerGroup, {}), 403);
		await expectStatus(await callUnary(api, Procedure.getStreamInfo, {}), 403);
		await expectStatus(await callUnary(backendApi, Procedure.createConsumerGroup, {}), 403);
		await expectStatus(await callUnary(backendApi, Procedure.getStreamInfo, {}), 403);
	});
});

test.describe("Connect-RPC protocol contract", () => {
	test("an unknown procedure is rejected with 403 by RequirePeerProcedure", { tag: "@contract" }, async ({
		api,
	}) => {
		await expectStatus(await callUnary(api, `${MQHUB_SERVICE}/NoSuchProcedure`), 403);
	});

	test("an unknown service is rejected with 403 by RequirePeerProcedure", { tag: "@contract" }, async ({ api }) => {
		await expectStatus(await callUnary(api, "services.mqhub.v2.MQHubService/Publish"), 403);
	});

	test("a unary procedure refuses GET", { tag: "@contract" }, async ({ bare }) => {
		expectMethodNotAllowed(await bare.get(procedurePath(Procedure.publish)), ["POST"]);
	});

	test("a malformed JSON body is invalid_argument, not a 500", { tag: "@contract" }, async ({ api }) => {
		const response = await api.post(procedurePath(Procedure.publish), {
			headers: { "Content-Type": "application/json" },
			data: "{ this is not json",
		});
		await expectStatus(response, 400);
		const body = await expectJson(response, connectErrorSchema);
		expect(body.code).toBe("invalid_argument");
	});

	test("an unsupported Content-Type is rejected", { tag: "@contract" }, async ({ bare }) => {
		const response = await bare.post(procedurePath(Procedure.healthCheck), {
			headers: { "Content-Type": "text/plain" },
			data: "{}",
		});
		await expectStatus(response, 415);
	});

	test("the Connect-Protocol-Version header is not required", { tag: "@contract" }, async ({ bare }) => {
		const response = await bare.post(procedurePath(Procedure.healthCheck), {
			headers: { "Content-Type": "application/json" },
			data: {},
		});
		await expectStatus(response, 200);
	});
});
