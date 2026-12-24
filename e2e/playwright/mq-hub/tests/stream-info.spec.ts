import { test } from "../src/fixtures.js";
import { callUnary } from "../../_shared/connect.js";
import { expectStatus } from "../../_shared/http.js";
import { Procedure } from "../src/env.js";

test.describe("GetStreamInfo", () => {
	test("is forbidden for production peers over mTLS and 404 on plaintext", { tag: "@authz" }, async ({
		api,
		backendApi,
		plain,
		stream,
	}) => {
		await expectStatus(await callUnary(api, Procedure.getStreamInfo, { stream }), 403);
		await expectStatus(await callUnary(backendApi, Procedure.getStreamInfo, { stream }), 403);
		await expectStatus(await callUnary(plain, Procedure.getStreamInfo, { stream }), 404);
	});
});
