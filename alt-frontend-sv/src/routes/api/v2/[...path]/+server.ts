/**
 * Connect-RPC proxy route for /api/v2/[...path]
 *
 * This route forwards Connect-RPC requests from the browser to the backend.
 * Authentication is handled by hooks.server.ts which caches the token in locals.
 */

import type { RequestHandler } from "@sveltejs/kit";
import { PUBLIC_SERVICES } from "#lib/gen/allowlist.js";
import { parseConnectPath } from "#lib/server/connect-path.js";
import { BACKEND_CONNECT_URL as BACKEND_CONNECT_URL_ENV } from "$app/env/private";

const BACKEND_CONNECT_URL =
	BACKEND_CONNECT_URL_ENV || "http://alt-backend:9101";

/**
 * Connect-RPC services the browser may reach through this proxy.
 *
 * The proxy attaches a valid backend token to whatever path the caller chose,
 * so an unbounded path turns any account into a gateway to every upstream
 * service. The set stays positive-form and structurally closed: anything not
 * listed is refused, so the service-to-service packages and the admin
 * services — which have their own role-checked routes — can never leak in.
 *
 * The membership itself is generated from the `(alt.api.v1.visibility)` option
 * on each proto service (ADR-000955), so a service becomes proxyable only by
 * being annotated public in its proto, never by editing this file.
 */
const PROXYABLE_SERVICES = new Set<string>(PUBLIC_SERVICES);

/**
 * The allowlist only decides *which* service may be reached; it says nothing
 * about the rest of the path. `parseConnectPath` supplies that half, in the
 * positive direction — see its doc comment for why splitting on "/" and
 * counting segments cannot: SvelteKit decodes `%5C` before we see it and the
 * URL parser in `fetch` then reads that backslash as a separator, so
 * `alt.feeds.v2.FeedService/Get\..\..\v1\dashboard` looks like two segments
 * here and resolves to `/v1/dashboard` there.
 */
function isProxyableService(path: string): boolean {
	const parsed = parseConnectPath(path);
	return parsed !== null && PROXYABLE_SERVICES.has(parsed.service);
}

/**
 * Fallback handler for all HTTP methods (GET, POST, etc.)
 * Connect-RPC primarily uses POST requests.
 *
 * Note: Backend token is cached in event.locals by hooks.server.ts (TTFT optimization).
 */
export const fallback: RequestHandler = async ({ request, params, locals }) => {
	const path = params.path || "";

	if (!isProxyableService(path)) {
		console.warn(
			JSON.stringify({
				level: "warn",
				source: "connect-proxy",
				msg: "rejected non-proxyable Connect-RPC path",
				path,
			}),
		);
		return new Response(
			JSON.stringify({ code: "not_found", message: "Unknown endpoint" }),
			{ status: 404, headers: { "Content-Type": "application/json" } },
		);
	}

	// Use cached token from hooks.server.ts (request-scoped caching)
	const token = locals.backendToken;

	if (!token) {
		console.error(
			"[Connect-RPC Proxy] Authentication failed: no backend token",
		);
		return new Response(
			JSON.stringify({
				code: "unauthenticated",
				message: "Authentication required",
			}),
			{
				status: 401,
				headers: {
					"Content-Type": "application/json",
				},
			},
		);
	}

	// Reject cross-site fetches even when Origin is absent (e.g. GET or CORS-less requests)
	const secFetchSite = request.headers.get("sec-fetch-site");
	if (secFetchSite?.toLowerCase() === "cross-site") {
		return new Response(
			JSON.stringify({
				code: "permission_denied",
				message: "Cross-site request rejected",
			}),
			{ status: 403, headers: { "Content-Type": "application/json" } },
		);
	}

	// Validate Origin when present to prevent cross-site Connect-RPC calls
	const origin = request.headers.get("origin");
	if (origin) {
		try {
			const reqOrigin = new URL(request.url).origin;
			if (origin !== reqOrigin) {
				return new Response(
					JSON.stringify({
						code: "permission_denied",
						message: "Origin mismatch",
					}),
					{ status: 403, headers: { "Content-Type": "application/json" } },
				);
			}
		} catch {
			return new Response(
				JSON.stringify({
					code: "permission_denied",
					message: "Invalid origin",
				}),
				{ status: 403, headers: { "Content-Type": "application/json" } },
			);
		}
	}

	const contentLength = Number(request.headers.get("content-length") || "0");
	if (contentLength > 2 * 1024 * 1024) {
		return new Response(
			JSON.stringify({
				code: "resource_exhausted",
				message: "Request body too large",
			}),
			{ status: 413, headers: { "Content-Type": "application/json" } },
		);
	}

	// Construct the backend URL
	const backendUrl = `${BACKEND_CONNECT_URL}/${path}`;

	// Forward only allowlisted headers and add authentication
	const ALLOWED_FORWARD_HEADERS = [
		"content-type",
		"connect-protocol-version",
		"connect-timeout-ms",
		"connect-accept-encoding",
		"connect-content-encoding",
		"accept",
		"user-agent",
		"x-request-id",
	];
	const headers = new Headers();
	for (const name of ALLOWED_FORWARD_HEADERS) {
		const value = request.headers.get(name);
		if (value !== null) {
			headers.set(name, value);
		}
	}
	headers.set("X-Alt-Backend-Token", token);

	try {
		// Forward the request to the backend
		const response = await fetch(backendUrl, {
			method: request.method,
			headers,
			body: request.body,
			// @ts-expect-error - duplex is needed for streaming request bodies
			duplex: "half",
			signal: request.signal,
			// Bun drops an upstream that is silent for 5 to 6 minutes; the BFF and the edge own the limits here.
			timeout: false,
		});

		// Create response headers, preserving content-type for Connect-RPC
		const responseHeaders = new Headers();
		const contentType = response.headers.get("content-type");
		if (contentType) {
			responseHeaders.set("content-type", contentType);
		}

		// Copy other relevant headers
		for (const [key, value] of response.headers.entries()) {
			// Skip headers that shouldn't be forwarded
			// content-encoding must be excluded because Node.js fetch auto-decompresses
			// but the header remains, causing browser to attempt double decompression
			if (
				!["content-encoding", "transfer-encoding", "content-length"].includes(
					key.toLowerCase(),
				)
			) {
				responseHeaders.set(key, value);
			}
		}

		// Disable buffering for streaming responses (Connect-RPC server streams)
		const ct = responseHeaders.get("content-type") || "";
		if (
			ct.includes("application/connect+") ||
			ct.includes("application/grpc")
		) {
			responseHeaders.set("X-Accel-Buffering", "no");
			responseHeaders.set("Cache-Control", "no-cache, no-transform");
		}

		return new Response(response.body, {
			status: response.status,
			statusText: response.statusText,
			headers: responseHeaders,
		});
	} catch (error) {
		// Structured log so docker logs / rask-log-aggregator can correlate
		// per-path proxy failures (notably the iPhone Safari intermittent 500s
		// that surface here when the backend fetch fails).
		const errCause = (error as { cause?: { code?: unknown } })?.cause;
		console.error(
			JSON.stringify({
				level: "error",
				source: "connect-proxy",
				ts: new Date().toISOString(),
				path,
				method: request.method,
				error:
					error instanceof Error
						? { name: error.name, message: error.message }
						: { message: String(error) },
				cause:
					errCause && typeof errCause === "object" && "code" in errCause
						? String((errCause as { code: unknown }).code)
						: undefined,
				userAgent: request.headers.get("user-agent") || undefined,
			}),
		);
		return new Response(
			JSON.stringify({
				code: "internal",
				message: "Failed to connect to backend",
			}),
			{
				status: 500,
				headers: {
					"Content-Type": "application/json",
				},
			},
		);
	}
};
