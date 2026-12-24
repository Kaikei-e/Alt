import { test as base, expect } from "@playwright/test";
import type { APIRequestContext } from "@playwright/test";
import { clientCertificates } from "../../_shared/client-auth.js";
import { env, CanonicalStream, CanonicalGroup } from "./env.js";
import { assertCanonicalStreamsReset } from "./redis.js";

export type WorkerFixtures = {
	api: APIRequestContext;
	backendApi: APIRequestContext;
	bare: APIRequestContext;
	plain: APIRequestContext;
};

export type TestFixtures = {
	resetIsolation: void;
	stream: string;
	group: string;
};

export const test = base.extend<TestFixtures, WorkerFixtures>({
	api: [
		async ({ playwright }, use) => {
			const context = await playwright.request.newContext({
				baseURL: env.baseURL,
				clientCertificates: clientCertificates(env.baseURL, env.clientCert, env.clientKey),
				extraHTTPHeaders: { "Connect-Protocol-Version": "1" },
			});
			await use(context);
			await context.dispose();
		},
		{ scope: "worker" },
	],

	backendApi: [
		async ({ playwright }, use) => {
			const context = await playwright.request.newContext({
				baseURL: env.baseURL,
				clientCertificates: clientCertificates(env.baseURL, env.backendCert, env.backendKey),
				extraHTTPHeaders: { "Connect-Protocol-Version": "1" },
			});
			await use(context);
			await context.dispose();
		},
		{ scope: "worker" },
	],

	bare: [
		async ({ playwright }, use) => {
			const context = await playwright.request.newContext({
				baseURL: env.baseURL,
				clientCertificates: clientCertificates(env.baseURL, env.clientCert, env.clientKey),
			});
			await use(context);
			await context.dispose();
		},
		{ scope: "worker" },
	],

	plain: [
		async ({ playwright }, use) => {
			const context = await playwright.request.newContext({
				baseURL: env.plaintextURL,
			});
			await use(context);
			await context.dispose();
		},
		{ scope: "worker" },
	],

	resetIsolation: [
		async ({}, use) => {
			await assertCanonicalStreamsReset();
			try {
				await use();
			} finally {
				await assertCanonicalStreamsReset();
			}
		},
		{ auto: true },
	],

	stream: async ({}, use) => {
		await use(CanonicalStream.articles);
	},

	group: async ({}, use) => {
		await use(CanonicalGroup.preProcessor);
	},
});

export { expect };

export function compareEntryIds(a: string, b: string): number {
	const [aMs = "0", aSeq = "0"] = a.split("-");
	const [bMs = "0", bSeq = "0"] = b.split("-");
	if (aMs !== bMs) return BigInt(aMs) < BigInt(bMs) ? -1 : 1;
	if (aSeq !== bSeq) return BigInt(aSeq) < BigInt(bSeq) ? -1 : 1;
	return 0;
}
