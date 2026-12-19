import { clientCertificates } from "../../_shared/client-auth.js";
import { expectJsonStatus, expectStatus, expectStatusIn } from "../../_shared/http.js";
import { expectTlsHandshakeRejected } from "../../_shared/net.js";
import { env } from "../src/env.js";
import { BACKEND_TOKEN_HEADER, P, TEST_USER_ID, mintBackendToken, test } from "../src/fixtures.js";
import { restHealthSchema } from "../src/schemas.js";

test.describe("verified TLS peer boundary", () => {
	test("TLS :9443 requires a client certificate @authz", async ({ rest, playwright }) => {
		await expectStatus(await rest.get("/health"), 200);
		const anonymous = await playwright.request.newContext();
		try {
			await expectTlsHandshakeRejected(
				anonymous,
				`${env.baseURL}/health`,
				"acolyte-orchestrator :9443 requires a client certificate",
			);
		} finally {
			await anonymous.dispose();
		}
	});

	test("TLS :9443 rejects a valid CA certificate with an unauthorized CN @authz", async ({
		rest,
		playwright,
	}) => {
		await expectStatus(await rest.get("/health"), 200);
		const denied = await playwright.request.newContext({
			clientCertificates: clientCertificates(env.baseURL, env.deniedCert, env.deniedKey),
		});
		try {
			await expectTlsHandshakeRejected(
				denied,
				`${env.baseURL}/health`,
				"acolyte-orchestrator :9443 rejects an unauthorized peer CN",
			);
		} finally {
			await denied.dispose();
		}
	});

	test("plaintext :8090 serves /health but rejects Connect RPCs with 401 @authz", async ({
		plaintext,
	}) => {
		await expectJsonStatus(await plaintext.get("/health"), 200, restHealthSchema);
		const token = mintBackendToken({ userId: TEST_USER_ID });
		const headerVariants: readonly Record<string, string>[] = [
			{},
			{ "X-Alt-Peer-Identity": "alt-butterfly-facade" },
			{ [BACKEND_TOKEN_HEADER]: token },
			{ "X-Alt-Peer-Identity": "alt-butterfly-facade", [BACKEND_TOKEN_HEADER]: token },
		];
		for (const procedure of [P.healthCheck, P.listReports]) {
			for (const extraHeaders of headerVariants) {
				const response = await plaintext.post(`/${procedure}`, {
					headers: {
						"Content-Type": "application/json",
						"Connect-Protocol-Version": "1",
						...extraHeaders,
					},
					data: {},
				});
				await expectStatus(response, 401);
			}
		}
	});
});

const ABSENT_REST_PATHS = [
	"/metrics",
	"/v1/health",
	"/docs",
	"/openapi.json",
	"/",
] as const;

test.describe("the REST surface is /health and nothing else", () => {
	for (const path of ABSENT_REST_PATHS) {
		test(`GET ${path} does not resolve @contract`, async ({ rest }) => {
			await expectStatusIn(await rest.get(path), [404, 405]);
		});
	}
});
