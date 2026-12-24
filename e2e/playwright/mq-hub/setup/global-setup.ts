import { clientCertificates } from "../../_shared/client-auth.js";
import { connectListening, httpBody, waitForReady } from "../../_shared/readiness.js";
import { env, Procedure } from "../src/env.js";

export default async function globalSetup(): Promise<void> {
	await waitForReady(
		[
			httpBody(
				`${env.plaintextURL}/health`,
				(body) =>
					typeof body === "object" &&
					body !== null &&
					(body as Record<string, unknown>)["healthy"] === true &&
					(body as Record<string, unknown>)["redis_status"] === "connected",
				`mq-hub ${env.plaintextURL}/health reports healthy + redis connected`,
			),
			connectListening(env.baseURL, Procedure.healthCheck),
		],
		{
			context: {
				clientCertificates: clientCertificates(env.baseURL, env.clientCert, env.clientKey),
			},
		},
	);
}
