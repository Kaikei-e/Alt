import { createServer } from "node:http";
import type { AddressInfo } from "node:net";
import { afterAll, beforeAll, describe, expect, it, vi } from "vitest";
import { classifyOryError } from "./error-classifier";

const { env } = vi.hoisted(() => ({ env: { KRATOS_INTERNAL_URL: "" } }));
vi.mock("$app/env/private", () => env);

describe("Kratos client", () => {
	const silent = createServer(() => {});

	beforeAll(async () => {
		await new Promise<void>((resolve) => {
			silent.listen(0, "127.0.0.1", resolve);
		});
		const { port } = silent.address() as AddressInfo;
		env.KRATOS_INTERNAL_URL = `http://127.0.0.1:${port}`;
	});

	afterAll(() => {
		silent.closeAllConnections();
		silent.close();
	});

	it("gives up on a Kratos that accepts the connection and never answers", async () => {
		const { ory } = await import("./ory");

		const error = await ory
			.toSession({ cookie: "ory_kratos_session=reader" })
			.catch((reason: unknown) => reason);

		expect(classifyOryError(error).status).toBe(503);
	}, 6_000);
});
