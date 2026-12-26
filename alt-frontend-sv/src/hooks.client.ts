import type { ClientInit, HandleClientError } from "@sveltejs/kit/hooks";
import {
	classifySafari,
	extractChunkHash,
	isChunkLoadError,
	type SafariBucket,
} from "#lib/safari-error-utils.js";
import { watchSession } from "#lib/stores/session.svelte.js";

export type { SafariBucket };
export { classifySafari, extractChunkHash, isChunkLoadError };

export interface ClientErrorPayloadInput {
	error: unknown;
	path: string;
	status: number;
	message: string;
	userAgent: string | undefined;
}

export interface ClientErrorPayload {
	level: "error";
	source: "sveltekit-handleClientError";
	ts: string;
	path: string;
	status: number;
	message: string;
	error: { name?: string; message: string; stack?: string };
	safariBucket: SafariBucket;
	chunkHash?: string;
	isChunkLoad: boolean;
}

export function buildClientErrorPayload(
	input: ClientErrorPayloadInput,
): ClientErrorPayload {
	const errInfo =
		input.error instanceof Error
			? {
					name: input.error.name,
					message: input.error.message,
					stack: input.error.stack,
				}
			: { message: String(input.error) };
	const msg = errInfo.message ?? "";
	const isChunkLoad = isChunkLoadError(msg);
	return {
		level: "error",
		source: "sveltekit-handleClientError",
		ts: new Date().toISOString(),
		path: input.path,
		status: input.status,
		message: input.message,
		error: errInfo,
		safariBucket: classifySafari(input.userAgent),
		chunkHash: extractChunkHash(msg),
		isChunkLoad,
	};
}

export const init: ClientInit = () => watchSession(window);

export const handleError: HandleClientError = (input) => {
	if (input.kind !== "unknown") return;

	const { error, event } = input;
	const payload = buildClientErrorPayload({
		error,
		path: event.url.pathname,
		status: 500,
		message: "Internal Error",
		userAgent:
			typeof navigator !== "undefined" ? navigator.userAgent : undefined,
	});
	console.error(JSON.stringify(payload));
	return { message: "Internal error (client)" };
};
