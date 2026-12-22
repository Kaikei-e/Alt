import { test, expect } from "../src/fixtures.js";
import { clientCertificates } from "../../_shared/client-auth.js";
import { callUnary, procedurePath } from "../../_shared/connect.js";
import { expectStatus } from "../../_shared/http.js";
import { expectTlsHandshakeRejected } from "../../_shared/net.js";
import { env, Procedure, CanonicalStream } from "../src/env.js";

test.describe("mTLS authentication and peer procedure boundary", () => {
	test("mTLS listener requires a client certificate", { tag: "@authz" }, async ({ playwright, api }) => {
		await expectStatus(await callUnary(api, Procedure.healthCheck, {}), 200);
		const anonymous = await playwright.request.newContext();
		try {
			await expectTlsHandshakeRejected(
				anonymous,
				`${env.baseURL}${procedurePath(Procedure.healthCheck)}`,
				"mq-hub mTLS listener requires a client certificate",
			);
		} finally {
			await anonymous.dispose();
		}
	});

	test("CA-signed cert with unlisted CN is rejected at TLS handshake", { tag: "@authz" }, async ({ playwright, api }) => {
		await expectStatus(await callUnary(api, Procedure.healthCheck, {}), 200);
		const denied = await playwright.request.newContext({
			clientCertificates: clientCertificates(env.baseURL, env.deniedCert, env.deniedKey),
		});
		try {
			await expectTlsHandshakeRejected(
				denied,
				`${env.baseURL}${procedurePath(Procedure.healthCheck)}`,
				"mq-hub mTLS listener rejects unlisted peer CN",
			);
		} finally {
			await denied.dispose();
		}
	});

	test("allow-listed peer serves allowed procedure without Bearer token and rejects out-of-scope procedures", { tag: "@authz" }, async ({ api, backendApi, plain }) => {
		expect((await callUnary(api, Procedure.publishBatch, { stream: CanonicalStream.articles, events: [] })).status()).toBe(200);
		await expectStatus(await callUnary(backendApi, Procedure.publishBatch, { stream: CanonicalStream.articles, events: [] }), 403);
		await expectStatus(await callUnary(api, Procedure.generateTagsForArticle, { articleId: "a", title: "t", content: "c", timeoutMs: 200 }), 403);
		await expectStatus(await callUnary(plain, Procedure.publishBatch, { stream: CanonicalStream.articles, events: [] }), 404);
	});
});
