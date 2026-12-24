import { callUnary } from "../../_shared/connect.js";
import { expectHeaderContains, expectJsonStatus, expectStatus } from "../../_shared/http.js";
import { P, test } from "../src/fixtures.js";
import { healthCheckResponseSchema, restHealthSchema } from "../src/schemas.js";

/**
 * Liveness on both surfaces — the port of `00-setup.hurl` and `01-health-rpc.hurl`.
 *
 * The two are not redundant. `GET /health` is a plain Starlette `Route` in
 * `main.py`; `HealthCheck` is a procedure inside the mounted
 * `AcolyteServiceASGIApplication`. They fail independently: a broken
 * `AcolyteConnectService` construction leaves the REST route answering 200
 * while the entire RPC surface is gone, and that is exactly the state the
 * container healthcheck (`curl -fsS http://127.0.0.1:8090/health`) would
 * report as healthy.
 *
 * The readiness *gate* for both lives in setup/global-setup.ts. These are the
 * assertions — the gate waits, the tests judge.
 */

test.describe("liveness", () => {
	test("GET /health names the service, not just a status @smoke", async ({ rest }) => {
		// `00-setup.hurl` asserted both `$.status` and `$.service`, and the
		// second one matters more than it looks: several Alt services answer
		// `{"status":"ok"}` on :8090-ish ports, so a suite pointed at the wrong
		// container by a stale BASE_URL would otherwise report green. The schema
		// pins both to literals.
		const response = await rest.get("/health");
		await expectJsonStatus(response, 200, restHealthSchema);
		expectHeaderContains(response, "Content-Type", "application/json");
	});

	test("GET /health needs no credential of any kind @smoke @authz", async ({ plaintext }) => {
		const response = await plaintext.get("/health");
		await expectJsonStatus(response, 200, restHealthSchema);
		await expectStatus(
			await plaintext.get("/health", {
				headers: { "X-Alt-Peer-Identity": "alt-butterfly-facade" },
			}),
			200,
		);
	});

	test("HealthCheck RPC round-trips proto3 JSON @smoke", async ({ acolyte }) => {
		// HealthCheckRequest has no fields, so `{}` is the whole request. A 200
		// with `{"status":"ok"}` proves three separate things at once: the
		// fully-qualified service name resolves in the endpoint table, the
		// request decoder accepts an empty message, and the response encoder
		// emits camelCase proto3 JSON rather than the binary codec.
		const response = await callUnary(acolyte, P.healthCheck, {});
		await expectJsonStatus(response, 200, healthCheckResponseSchema);
		expectHeaderContains(response, "Content-Type", "application/json");
	});
});

test.describe("peer identity", () => {
	test("a forged X-Alt-Peer-Identity header does not override the verified TLS peer @authz", async ({
		acolyte,
	}) => {
		const spoofed = await acolyte.post(`/${P.healthCheck}`, {
			headers: {
				"Content-Type": "application/json",
				"X-Alt-Peer-Identity": "definitely-not-a-real-peer",
			},
			data: {},
		});
		await expectJsonStatus(spoofed, 200, healthCheckResponseSchema);
	});
});
