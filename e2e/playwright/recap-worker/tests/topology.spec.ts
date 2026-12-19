import { test, expect } from "../src/fixtures.js";
import { clientCertificates } from "../../_shared/client-auth.js";
import { expectNoHeader, expectStatus } from "../../_shared/http.js";
import { expectTlsHandshakeRejected } from "../../_shared/net.js";
import { env } from "../src/env.js";

/**
 * Listener topology and mTLS peer-allowlist boundary (ADR-001075).
 *
 * recap-worker splits its HTTP surface across two listeners:
 *
 *   1. Plaintext `:9005` (`RECAP_WORKER_HTTP_BIND`) mounts `api::health_router`
 *      only — `/health/ready`, `/health/live`, and `/metrics`. Every `/v1/*`
 *      and `/admin/*` route must answer 404 here.
 *   2. Mutual-TLS `:9443` (`MTLS_PORT`, `MTLS_ENFORCE=true`) mounts the full
 *      `api::router` behind `AllowedNamesVerifier` + `PeerIdentityGuard`, so
 *      only client certificates signed by `MTLS_CA_FILE` whose SAN/CN appears
 *      in `MTLS_ALLOWED_PEERS` can complete the handshake and reach `/v1/*` or
 *      `/admin/*`.
 *   3. The host answering on `BASE_URL` / `PLAINTEXT_URL` is recap-worker, not
 *      the four-aliased `recap-pipeline-stub` sharing its network (whose
 *      catch-all answers 200 to every unmatched path, and which serves `/health`
 *      where recap-worker answers 404).
 */

test.describe("listener topology and mTLS boundary", () => {
	test("plaintext :9005 answers 404 for /v1/* and /admin/* routes @authz @contract", async ({
		api,
		plaintext,
	}) => {
		// Positive controls: both listeners are live and serving their own
		// surfaces, so the 404s below prove router isolation rather than a
		// missing route or a downed process.
		await expectStatus(await plaintext.get("/health/live"), 200);
		await expectStatus(await api.get("/v1/dashboard/job-stats"), 200);

		// ADR-001075: `:9005` mounts `api::health_router` only. Business and
		// admin routes must never be reachable over plaintext, even when a
		// caller supplies a spoofed peer-identity header.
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

		// `denied-peer` is signed by the same staging CA but is not listed in
		// MTLS_ALLOWED_PEERS. `AllowedNamesVerifier` rejects it during the TLS
		// handshake before any HTTP route or header is evaluated.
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
		// `PeerCertExtensionService` (tls.rs) and `require_peer_identity`
		// (api/auth.rs) strip any client-sent `x-alt-peer-identity` header and
		// authorize exclusively from the verified peer certificate.
		const response = await api.get("/v1/dashboard/job-stats", {
			headers: { "X-Alt-Peer-Identity": "someone-else" },
		});
		await expectStatus(response, 200);
	});

	test("GET /health is a 404 — this is recap-worker, not the stub @contract", async ({
		api,
		plaintext,
	}) => {
		// `api::health_router` and `api::router` register `/health/live` and
		// `/health/ready`, and no bare `/health` (api.rs). The
		// recap-pipeline-stub, which shares this network under four aliases on
		// :9443, registers exactly `/health` and answers `{"status":"ok"}` —
		// and its catch-all answers 200 to everything else besides.
		//
		// So this 404 on both listeners is the control for the whole suite: if
		// BASE_URL or PLAINTEXT_URL ever drifts onto a `rw-stub-*` alias, this
		// fails first and names why.
		await expectStatus(await plaintext.get("/health"), 404);
		await expectStatus(await api.get("/health"), 404);
	});

	test("an unregistered path answers 404 while a registered one does not @contract", async ({
		api,
		plaintext,
	}) => {
		// The control that gives every 404 in this suite its meaning. axum's
		// fallback answers 404 for an unmatched route on both listeners while
		// `/health/live` (:9005) and `/v1/dashboard/job-stats` (:9443) match.
		await expectStatus(await plaintext.get("/definitely-not-a-recap-worker-route"), 404);
		const mountedPlain = await plaintext.get("/health/live");
		expect(mountedPlain.status(), "the :9005 control route must not 404").not.toBe(404);

		await expectStatus(await api.get("/definitely-not-a-recap-worker-route"), 404);
		const mountedMtls = await api.get("/v1/dashboard/job-stats");
		expect(mountedMtls.status(), "the :9443 control route must not 404").not.toBe(404);
	});

	test("retired pulse and 7-day recap routes answer 404 @contract", async ({ api }) => {
		// Mirror the router negative test in recap-worker/src/api.rs so
		// reintroducing any of these routes on the :9443 router fails loudly.
		await expectStatus(await api.get("/v1/pulse/latest"), 404);
		await expectStatus(await api.get("/v1/recaps/7days"), 404);
		await expectStatus(await api.post("/v1/generate/recaps/7days", { data: {} }), 404);
	});

	test("responses leak no server-identity headers @contract", async ({ api, plaintext }) => {
		// axum adds neither `Server` nor `X-Powered-By`, and neither router
		// installs a tower layer that would. Asserting the absence on both
		// listeners fences accidental version banners.
		const plainResponse = await plaintext.get("/health/live");
		expectNoHeader(plainResponse, "Server");
		expectNoHeader(plainResponse, "X-Powered-By");

		const mtlsResponse = await api.get("/v1/dashboard/job-stats");
		expectNoHeader(mtlsResponse, "Server");
		expectNoHeader(mtlsResponse, "X-Powered-By");
	});
});
