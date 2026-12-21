import { clientCertificates } from "../../_shared/client-auth.js";
import { httpBody, httpOk, waitForReady } from "../../_shared/readiness.js";
import { env } from "../src/env.js";

/**
 * Readiness gate — the direct replacement for `00-setup.hurl`.
 *
 * The Hurl suite opened with a 30×500ms retry on `/health/live` and nothing
 * else, because `/health/live` was the probe it was about to validate in
 * scenario 01 and gating on the thing under test felt circular. That reasoning
 * does not survive the move: a readiness check that lives *inside* the suite is
 * order-dependent by construction, and `fullyParallel` has no notion of "run
 * this one first". Here it runs once, before any worker starts, and a stack
 * that never comes up fails with one legible message naming the probe that
 * never passed — instead of failing thirty tests with a connection error and
 * leaving the reader to work out which one was the cause.
 *
 * Gating on more than liveness is the other half. `run.sh` waits on compose
 * healthchecks, but recap-worker's healthcheck is
 * `["CMD", "/usr/local/bin/recap-worker", "healthcheck"]` — a self-probe that
 * proves the listener bound, and nothing about the four upstreams or the
 * database. Three things can still be settling at that moment, and each has
 * its own probe below.
 */
export default async function globalSetup(): Promise<void> {
	await waitForReady([
		/**
		 * 1. Plaintext health listener (:9005) answers with the health router mounted.
		 *
		 * Dependency-free by construction: `health::live` touches nothing but a
		 * tracing call (api/health.rs:55-61). If this never passes, the process
		 * is not serving — look at the container, not at the stack.
		 */
		httpBody(
			`${env.plaintextURL}/health/live`,
			(body) =>
				typeof body === "object" &&
				body !== null &&
				(body as Record<string, unknown>)["status"] === "live",
			`GET ${env.plaintextURL}/health/live reports status=live`,
		),

		/**
		 * 2. Both HTTP upstreams answer over outbound mTLS.
		 *
		 * `health::ready` calls `subworker_client.ping()` and
		 * `news_creator_client.health_check()` in sequence and turns either
		 * failure into a 503 with `{"status":"degraded", …}`
		 * (api/health.rs:31-53); waiting here lets the uvicorn stub finish cold imports.
		 *
		 * Checking `status === "ready"` rather than `response.ok()` matters: the
		 * degraded answer is a 503, but a future "report degraded but keep
		 * serving" change would make it a 200 and `httpOk` would sail past it.
		 */
		httpBody(
			`${env.plaintextURL}/health/ready`,
			(body) =>
				typeof body === "object" &&
				body !== null &&
				(body as Record<string, unknown>)["status"] === "ready",
			`GET ${env.plaintextURL}/health/ready reports status=ready (stubbed subworker + news-creator both answer)`,
		),
	]);

	await waitForReady(
		[
			// Probes mTLS :9443 and lazy Postgres/migration readiness before DB-backed specs run.
			httpOk(
				`${env.baseURL}/v1/dashboard/job-stats`,
				`GET ${env.baseURL}/v1/dashboard/job-stats answers 200 (mTLS :9443 ready, recap_db pool connected, Atlas migrations applied)`,
			),
		],
		{
			context: {
				clientCertificates: clientCertificates(env.baseURL, env.clientCert, env.clientKey),
			},
		},
	);
}
