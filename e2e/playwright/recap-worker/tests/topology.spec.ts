import { test, expect } from "../src/fixtures.js";
import { clientCertificates } from "../../_shared/client-auth.js";
import { expectNoHeader, expectStatus } from "../../_shared/http.js";
import { expectTlsHandshakeRejected } from "../../_shared/net.js";
import { env } from "../src/env.js";

test.describe("listener topology and mTLS boundary", () => {
	test("plaintext :9005 answers 404 for /v1/* and /admin/* routes @authz @contract", async ({
		api,
		plaintext,
	}) => {
		await expectStatus(await plaintext.get("/health/live"), 200);
		await expectStatus(await api.get("/v1/dashboard/job-stats"), 200);

		await expectStatus(await plaintext.get("/v1/dashboard/job-stats"), 404);
		await expectStatus(await plaintext.get("/v1/recaps/3days"), 404);
		await expectStatus(await plaintext.post("/v1/generate/recaps/3days", { data: {} }), 404);
		await expectStatus(await plaintext.post("/admin/jobs/retry", { data: {} }), 404);
		await expectStatus(
			await plaintext.get("/v1/dashboard/job-stats", {
				headers: { "X-Alt-Peer-Identity": "alt-backend" },
			}),
			404,
		);
	});

	test("mTLS :9443 rejects an uncredentialed TLS client at handshake @authz", async ({
		api,
		bare,
	}) => {
		// Positive control proves :9443 is up and admits an allowlisted peer.
		await expectStatus(await api.get("/v1/dashboard/job-stats"), 200);

		await expectTlsHandshakeRejected(
			bare,
			`${env.baseURL}/v1/dashboard/job-stats`,
			"recap-worker :9443 requires a client certificate signed by MTLS_CA_FILE",
		);
	});

	test("mTLS :9443 rejects a client certificate whose CN is not on MTLS_ALLOWED_PEERS @authz", async ({
		api,
		playwright,
	}) => {
		// Positive control: the allowlisted `alt-backend` leaf succeeds.
		await expectStatus(await api.get("/v1/dashboard/job-stats"), 200);

		const denied = await playwright.request.newContext({
			clientCertificates: clientCertificates(env.baseURL, env.deniedCert, env.deniedKey),
		});
		const deniedWithSpoofedHeader = await playwright.request.newContext({
			clientCertificates: clientCertificates(env.baseURL, env.deniedCert, env.deniedKey),
			extraHTTPHeaders: { "X-Alt-Peer-Identity": "alt-backend" },
		});
		try {
			await expectTlsHandshakeRejected(
				denied,
				`${env.baseURL}/v1/dashboard/job-stats`,
				"recap-worker :9443 must reject a valid CA-signed client cert whose CN is not on MTLS_ALLOWED_PEERS",
			);
			await expectTlsHandshakeRejected(
				deniedWithSpoofedHeader,
				`${env.baseURL}/v1/dashboard/job-stats`,
				"a spoofed X-Alt-Peer-Identity header must not bypass MTLS_ALLOWED_PEERS handshake verification",
			);
		} finally {
			await denied.dispose();
			await deniedWithSpoofedHeader.dispose();
		}
	});

	test("mTLS :9443 ignores a spoofed X-Alt-Peer-Identity header on an allowlisted client @authz", async ({
		api,
	}) => {
		const response = await api.get("/v1/dashboard/job-stats", {
			headers: { "X-Alt-Peer-Identity": "someone-else" },
		});
		await expectStatus(response, 200);
	});

	test("GET /health is a 404 — this is recap-worker, not the stub @contract", async ({
		api,
		plaintext,
	}) => {
		// The stub answers 200 on /health, so 404 proves neither URL drifted onto a stub alias.
		await expectStatus(await plaintext.get("/health"), 404);
		await expectStatus(await api.get("/health"), 404);
	});

	test("an unregistered path answers 404 while a registered one does not @contract", async ({
		api,
		plaintext,
	}) => {
		await expectStatus(await plaintext.get("/definitely-not-a-recap-worker-route"), 404);
		const mountedPlain = await plaintext.get("/health/live");
		expect(mountedPlain.status(), "the :9005 control route must not 404").not.toBe(404);

		await expectStatus(await api.get("/definitely-not-a-recap-worker-route"), 404);
		const mountedMtls = await api.get("/v1/dashboard/job-stats");
		expect(mountedMtls.status(), "the :9443 control route must not 404").not.toBe(404);
	});

	test("retired pulse and 7-day recap routes answer 404 @contract", async ({ api }) => {
		await expectStatus(await api.get("/v1/pulse/latest"), 404);
		await expectStatus(await api.get("/v1/recaps/7days"), 404);
		await expectStatus(await api.post("/v1/generate/recaps/7days", { data: {} }), 404);
	});

	test("responses leak no server-identity headers @contract", async ({ api, plaintext }) => {
		const plainResponse = await plaintext.get("/health/live");
		expectNoHeader(plainResponse, "Server");
		expectNoHeader(plainResponse, "X-Powered-By");

		const mtlsResponse = await api.get("/v1/dashboard/job-stats");
		expectNoHeader(mtlsResponse, "Server");
		expectNoHeader(mtlsResponse, "X-Powered-By");
	});
});
