/**
 * Auth middleware - session validation and backend token retrieval
 * with short-term cache to avoid per-request Kratos round-trips.
 */
import { createHash } from "node:crypto";
import type { Identity, Session } from "@ory/client";
import { ory } from "#lib/server/ory.js";
import { AUTH_HUB_INTERNAL_URL } from "$app/env/private";

// A04: Default to HTTPS. auth-hub's frontend listener (:8443) uses
// server-authenticated TLS. NODE_EXTRA_CA_CERTS provides the CA file for
// hostname verification (CN/SAN = "auth-hub").
const AUTH_HUB_URL = AUTH_HUB_INTERNAL_URL || "https://auth-hub:8443";
const AUTH_HUB_TIMEOUT_MS = 3000;

// Name of the Kratos session cookie (see kratos/kratos.yml `session.cookie`).
const SESSION_COOKIE_NAME = "ory_kratos_session";

export interface SessionResult {
	session: Session | null;
	user: Identity | null;
	backendToken: string | null;
}

// Short-term session cache (30 seconds TTL)
// Key: SHA-256 hash of the session cookie value, Value: { result, expiresAt }
const SESSION_CACHE_TTL_MS = 30_000;
const sessionCache = new Map<
	string,
	{ result: SessionResult; expiresAt: number }
>();
const runningChecks = new Map<string, Promise<SessionResult>>();

// Extracts the session cookie's value from a raw `Cookie` header by parsing
// individual cookie pairs, not by taking a positional substring — another
// cookie sorting before it must not shift or truncate the value we key on.
function extractSessionCookieValue(cookieHeader: string): string | null {
	for (const pair of cookieHeader.split(";")) {
		const eqIndex = pair.indexOf("=");
		if (eqIndex === -1) continue;
		const name = pair.slice(0, eqIndex).trim();
		if (name === SESSION_COOKIE_NAME) {
			return pair.slice(eqIndex + 1).trim();
		}
	}
	return null;
}

// Cache key is a hash of the actual session cookie value, never a raw header
// substring: two different users' cookie headers must never collide just
// because an unrelated cookie happens to sort first in the header.
function getCacheKey(cookieHeader: string): string | null {
	const sessionValue = extractSessionCookieValue(cookieHeader);
	if (!sessionValue) {
		return null;
	}
	return createHash("sha256").update(sessionValue).digest("hex");
}

// Called on logout so a session cookie still held by the client (or an
// attacker who captured it earlier) cannot keep authenticating against the
// stale cache for up to SESSION_CACHE_TTL_MS after Kratos has invalidated it.
// Also notifies auth-hub to immediately invalidate its in-memory session cache.
export async function invalidateSessionCache(
	cookieHeader: string,
): Promise<void> {
	const cacheKey = getCacheKey(cookieHeader);
	if (cacheKey) {
		sessionCache.delete(cacheKey);
		runningChecks.delete(cacheKey);
	}

	try {
		const response = await fetch(`${AUTH_HUB_URL}/session/invalidate`, {
			method: "POST",
			headers: { cookie: cookieHeader },
			signal: AbortSignal.timeout(AUTH_HUB_TIMEOUT_MS),
		});
		void response.body?.cancel();

		if (!response.ok) {
			const msg = `[auth-middleware] auth-hub session invalidation returned ${response.status}`;
			console.error(msg);
			throw new Error(msg);
		}
	} catch (error) {
		console.error(
			"[auth-middleware] auth-hub session invalidation failed:",
			error,
		);
		throw error;
	}
}

function pruneExpiredEntries(): void {
	const now = Date.now();
	for (const [key, entry] of sessionCache) {
		if (entry.expiresAt <= now) {
			sessionCache.delete(key);
		}
	}
}

export async function validateSession(
	cookie: string | null,
): Promise<SessionResult> {
	if (!cookie) {
		return { session: null, user: null, backendToken: null };
	}

	// Requests without an actual session cookie (e.g. only unrelated cookies)
	// are never cached — there is nothing safe to key them on.
	const cacheKey = getCacheKey(cookie);
	if (!cacheKey) {
		return checkSession(cookie);
	}

	const now = Date.now();
	const cached = sessionCache.get(cacheKey);
	if (cached && cached.expiresAt > now) {
		return cached.result;
	}

	const running = runningChecks.get(cacheKey);
	if (running !== undefined) {
		return running;
	}

	const check = checkSession(cookie);
	runningChecks.set(cacheKey, check);
	try {
		const result = await check;

		// Caching a tokenless or logged-out result would outlive its cause by the whole TTL.
		if (result.backendToken && runningChecks.get(cacheKey) === check) {
			sessionCache.set(cacheKey, {
				result,
				expiresAt: now + SESSION_CACHE_TTL_MS,
			});

			// Periodically prune expired entries (keep cache size bounded)
			if (sessionCache.size > 100) {
				pruneExpiredEntries();
			}
		}

		return result;
	} finally {
		if (runningChecks.get(cacheKey) === check) {
			runningChecks.delete(cacheKey);
		}
	}
}

// Kratos first: auth-hub charges unproven cookies to this server, which all readers share.
async function checkSession(cookie: string): Promise<SessionResult> {
	const { data: session } = await ory.toSession({ cookie });
	return {
		session,
		user: session.identity ?? null,
		backendToken: await fetchBackendToken(cookie),
	};
}

async function fetchBackendToken(cookie: string): Promise<string | null> {
	try {
		const response = await fetch(`${AUTH_HUB_URL}/session`, {
			headers: { cookie },
			signal: AbortSignal.timeout(AUTH_HUB_TIMEOUT_MS),
		});
		void response.body?.cancel();
		if (!response.ok) {
			console.error(
				`[auth-middleware] auth-hub token fetch returned ${response.status}`,
			);
			return null;
		}
		return response.headers.get("X-Alt-Backend-Token");
	} catch (error) {
		console.error("[auth-middleware] auth-hub token fetch failed:", error);
		return null;
	}
}
