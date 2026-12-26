import { describe, expect, it, vi } from "vitest";
import {
	buildClientErrorPayload,
	handleError,
	isChunkLoadError,
} from "./hooks.client";

describe("isChunkLoadError", () => {
	it("matches SvelteKit dynamic import failure", () => {
		expect(
			isChunkLoadError(
				"Failed to fetch dynamically imported module: /_app/immutable/chunks/abc.js",
			),
		).toBe(true);
	});

	it("matches Vite ChunkLoadError", () => {
		expect(isChunkLoadError("ChunkLoadError: Loading chunk 42 failed")).toBe(
			true,
		);
	});

	it("matches webpack-style Loading chunk failed", () => {
		expect(isChunkLoadError("Loading chunk 7 failed")).toBe(true);
	});

	it("matches module script load failure (Safari)", () => {
		expect(isChunkLoadError("Importing a module script failed")).toBe(true);
		expect(isChunkLoadError("Failed to load module script: foo")).toBe(true);
	});

	it("does not match unrelated errors", () => {
		expect(isChunkLoadError("TypeError: x is undefined")).toBe(false);
		expect(
			isChunkLoadError("NetworkError when attempting to fetch resource."),
		).toBe(false);
		expect(isChunkLoadError("")).toBe(false);
	});
});

describe("buildClientErrorPayload", () => {
	it("classifies iOS Safari UA", () => {
		const ua =
			"Mozilla/5.0 (iPhone; CPU iPhone OS 18_7 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/18.7 Mobile/15E148 Safari/604.1";
		const p = buildClientErrorPayload({
			error: new Error(
				"Failed to fetch dynamically imported module: /_app/immutable/chunks/abc-def123.js",
			),
			path: "/feeds",
			status: 500,
			message: "fail",
			userAgent: ua,
		});
		expect(p.safariBucket).toBe("ios-safari");
		expect(p.chunkHash).toBe("abc-def123");
	});

	it("classifies macOS Safari UA", () => {
		const ua =
			"Mozilla/5.0 (Macintosh; Intel Mac OS X 13_5) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/16.6 Safari/605.1.15";
		const p = buildClientErrorPayload({
			error: new Error("noop"),
			path: "/",
			status: 500,
			message: "fail",
			userAgent: ua,
		});
		expect(p.safariBucket).toBe("macos-safari");
		expect(p.chunkHash).toBeUndefined();
	});

	it("classifies non-Safari UA as other", () => {
		const ua =
			"Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/127.0 Safari/537.36";
		const p = buildClientErrorPayload({
			error: new Error("noop"),
			path: "/",
			status: 500,
			message: "fail",
			userAgent: ua,
		});
		expect(p.safariBucket).toBe("other");
	});

	it("handles missing user agent", () => {
		const p = buildClientErrorPayload({
			error: new Error("noop"),
			path: "/",
			status: 500,
			message: "fail",
			userAgent: undefined,
		});
		expect(p.safariBucket).toBe("other");
	});
});

describe("client handleError", () => {
	const makeNavEvent = () =>
		({
			url: new URL("http://localhost:4173/test"),
			from: null,
			to: null,
			type: "link",
			willUnload: false,
		}) as unknown as Parameters<typeof handleError>[0]["event"];

	it("does not log or report crashes for expected framework errors", () => {
		const consoleSpy = vi.spyOn(console, "error").mockImplementation(() => {});

		const res = handleError({
			error: { status: 404, message: "Not Found" },
			event: makeNavEvent(),
			kind: "framework",
		});

		expect(consoleSpy).not.toHaveBeenCalled();
		expect(res).toBeUndefined();
		consoleSpy.mockRestore();
	});

	it("does not log or report crashes for expected app errors", () => {
		const consoleSpy = vi.spyOn(console, "error").mockImplementation(() => {});

		const res = handleError({
			error: { status: 400, message: "App error" },
			event: makeNavEvent(),
			kind: "app",
		});

		expect(consoleSpy).not.toHaveBeenCalled();
		expect(res).toBeUndefined();
		consoleSpy.mockRestore();
	});

	it("logs unexpected unknown errors and returns internal error message", () => {
		const consoleSpy = vi.spyOn(console, "error").mockImplementation(() => {});

		const res = handleError({
			error: new Error("client crash"),
			event: makeNavEvent(),
			kind: "unknown",
		});

		expect(consoleSpy).toHaveBeenCalledTimes(1);
		const firstCall = consoleSpy.mock.calls[0];
		if (!firstCall) throw new Error("expected console.error call");
		const logged = JSON.parse(firstCall[0] as string);
		expect(logged).toMatchObject({
			level: "error",
			source: "sveltekit-handleClientError",
			status: 500,
			message: "Internal Error",
			path: "/test",
		});
		expect(logged.error.message).toBe("client crash");
		expect(res).toEqual({ message: "Internal error (client)" });
		consoleSpy.mockRestore();
	});
});
