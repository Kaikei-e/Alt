import { error as httpError, redirect } from "@sveltejs/kit";
import type {
	Handle,
	HandleServerError,
	ServerInit,
} from "@sveltejs/kit/hooks";
import {
	isBuildScript,
	missingBuildScriptResponse,
} from "#lib/missing-build-script.js";
import { classifySafari, extractChunkHash } from "#lib/safari-error-utils.js";
import { validateSession } from "#lib/server/auth-middleware.js";
import { classifyOryError } from "#lib/server/error-classifier.js";
import { logOptionalStacks } from "#lib/server/optional-stacks.js";
import { resolveResponsiveRedirect } from "#lib/server/redirect-resolver.js";
import {
	buildApiErrorResponse,
	buildRedirectUrl,
} from "#lib/server/response-builder.js";
import {
	isApiRoute,
	isPublicRoute,
	isStreamEndpoint,
} from "#lib/server/route-guard.js";
import {
	applyApiCacheControl,
	applyHtmlCacheControl,
} from "./hooks.server.cache-control";

const resolveOptions = {
	filterSerializedResponseHeaders: (name: string) => name === "content-type",
};

export const init: ServerInit = logOptionalStacks;

export const handle: Handle = async ({ event, resolve: resolveEvent }) => {
	const { url } = event;
	const pathname = url.pathname;

	if (isBuildScript(pathname)) {
		console.warn("[hooks.server] Missing build script", { pathname });
		return missingBuildScriptResponse();
	}

	// Redirect old path-based routes to unified responsive routes (preserving query params).
	// 303 (See Other) so that iOS Safari does not pin the redirect to its cache
	// the way it does for 301 — old bookmarks must be allowed to follow new
	// mappings on every visit.
	const redirectTarget = resolveResponsiveRedirect(pathname, url.search);
	if (redirectTarget) {
		throw redirect(303, redirectTarget);
	}

	const isPublic = isPublicRoute(pathname);

	// Fast path: public routes without cookies skip auth entirely
	if (isPublic && !event.request.headers.get("cookie")) {
		event.locals.session = null;
		event.locals.user = null;
		event.locals.backendToken = null;
		const response = await resolveEvent(event, resolveOptions);
		applyHtmlCacheControl(response);
		applyApiCacheControl(response, pathname);
		return response;
	}

	event.locals.backendToken = null;

	try {
		const cookie = event.request.headers.get("cookie");
		const result = await validateSession(cookie);
		if (!result.session && !isPublic && isApiRoute(pathname)) {
			throw new Error("No active session");
		}
		if (result.session && !result.backendToken && !isPublic) {
			throw Object.assign(new Error("No backend token for a valid session"), {
				statusCode: 503,
			});
		}
		event.locals.session = result.session;
		event.locals.user = result.user;
		event.locals.backendToken = result.backendToken;
	} catch (error) {
		event.locals.session = null;
		event.locals.user = null;

		const classified = classifyOryError(error);

		console.warn("[hooks.server] Session validation failed", {
			pathname,
			status: classified.status,
			error: classified.message,
			...classified.safeLogInfo,
		});

		// The reader may well be signed in: only a refusal sends them to the login.
		const noVerdict = classified.status === 429 || classified.status >= 500;

		if (isApiRoute(pathname) && !isPublic) {
			return buildApiErrorResponse({
				status: noVerdict ? 503 : classified.status,
				isStreamEndpoint: isStreamEndpoint(pathname),
			});
		}

		if (isPublic) {
			const response = await resolveEvent(event, resolveOptions);
			applyHtmlCacheControl(response);
			applyApiCacheControl(response, pathname);
			return response;
		}

		if (noVerdict) {
			throw httpError(503, "Alt is busy. Please reload in a moment.");
		}

		throw redirect(303, buildRedirectUrl(pathname, url.origin));
	}

	const response = await resolveEvent(event, resolveOptions);
	applyHtmlCacheControl(response);
	applyApiCacheControl(response, pathname);
	return response;
};

// handleError captures every uncaught exception thrown from load functions and
// server hooks, emitting a structured JSON line to stderr so docker logs can be
// tailed and grepped. The production frontend container runs node adapter with
// production NODE_ENV which otherwise swallows raw console.error from load
// functions; this handler restores that visibility.
export const handleError: HandleServerError = (input) => {
	if (input.kind !== "unknown") return;

	const { error, event } = input;
	const status = 500;
	const message = "Internal Error";
	const errInfo =
		error instanceof Error
			? {
					name: error.name,
					message: error.message,
					stack: error.stack,
				}
			: { message: String(error) };
	const cause = (error as { cause?: unknown })?.cause;
	const userAgent = event.request.headers.get("user-agent") || undefined;
	console.error(
		JSON.stringify({
			level: "error",
			source: "sveltekit-handleError",
			ts: new Date().toISOString(),
			path: event.url.pathname,
			query: event.url.search || undefined,
			method: event.request.method,
			status,
			message,
			error: errInfo,
			cause: cause === undefined ? undefined : String(cause),
			userAgent,
			safariBucket: classifySafari(userAgent),
			chunkHash: extractChunkHash(errInfo.message || ""),
			remote: event.getClientAddress?.(),
		}),
	);
	return { message: "Internal error" };
};
