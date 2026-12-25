import { waitForReady, httpBody } from "../../_shared/readiness.js";
import type { Probe } from "../../_shared/readiness.js";
import { clientCertificates } from "../../_shared/client-auth.js";
import { env, procedure } from "../src/env.js";

/** Probes operator :9501, plaintext :9500, then mTLS :9443 with the alt-backend leaf. */

function isHealthy(body: unknown): boolean {
	if (typeof body !== "object" || body === null) return false;
	const record = body as Record<string, unknown>;
	return record["status"] === "ok" && record["service"] === "knowledge-sovereign";
}

/**
 * `GetActiveProjectionVersion` must answer with the row migration
 * `00001_initial_schema.sql` seeds (`version 1`, `status 'active'`).
 *
 * Anything else means the migrator has not finished, so keep polling: a
 * 500 here would otherwise fail the whole suite while the stack was simply
 * still coming up.
 */
const projectionVersionSeeded: Probe = {
	label: `Connect ${env.baseURL}${procedure("GetActiveProjectionVersion")} returns the seeded active version`,
	run: async (api) => {
		const response = await api.post(`${env.baseURL}${procedure("GetActiveProjectionVersion")}`, {
			headers: { "Content-Type": "application/json", "Connect-Protocol-Version": "1" },
			data: {},
			timeout: 10_000,
		});
		if (!response.ok()) {
			throw new Error(`status ${response.status()}: ${(await response.text()).slice(0, 300)}`);
		}
		const body: unknown = await response.json();
		const version =
			typeof body === "object" && body !== null
				? (body as Record<string, unknown>)["version"]
				: undefined;
		const status =
			typeof version === "object" && version !== null
				? (version as Record<string, unknown>)["status"]
				: undefined;
		if (status !== "active") {
			throw new Error(`no active projection version yet: ${JSON.stringify(body).slice(0, 300)}`);
		}
	},
};

export default async function globalSetup(): Promise<void> {
	await waitForReady([
		httpBody(`${env.metricsURL}/health`, isHealthy, `operator ${env.metricsURL}/health`),
		httpBody(`${env.plaintextURL}/health`, isHealthy, `plaintext ${env.plaintextURL}/health`),
	]);

	await waitForReady([projectionVersionSeeded], {
		context: {
			clientCertificates: clientCertificates(env.baseURL, env.clientCert, env.clientKey),
		},
	});
}
