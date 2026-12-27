import type { RequestHandler } from "@sveltejs/kit";
import { getBackendToken, verifyCsrfToken } from "#lib/api.js";
import { issueBackendCsrfToken } from "#lib/server/backend-csrf.js";
import { getUserRole } from "#lib/server/user-role.js";
import { BACKEND_CONNECT_URL, BACKEND_REST_URL } from "$app/env/private";

const BACKEND_URL =
	BACKEND_REST_URL || BACKEND_CONNECT_URL || "http://alt-butterfly-facade:9250";
const FETCH_TIMEOUT_MS = 10_000;

export const POST: RequestHandler = async ({ request, cookies, locals }) => {
	if (!locals?.session || !locals?.backendToken) {
		return Response.json({ error: "Unauthorized" }, { status: 401 });
	}
	if (!locals?.user?.traits || getUserRole(locals.user) !== "admin") {
		return Response.json({ error: "Forbidden" }, { status: 403 });
	}

	const cookieHeader = request.headers.get("cookie") || "";

	// V-004: CSRF validation for state-changing operations
	const providedCSRF = request.headers.get("X-CSRF-Token");
	if (!verifyCsrfToken(cookies, providedCSRF)) {
		return Response.json({ error: "CSRF validation failed" }, { status: 403 });
	}

	try {
		const token =
			locals.backendToken ||
			(await getBackendToken(cookieHeader).catch((e) => {
				console.error("Error getting backend token:", e);
				return null;
			}));
		if (!token) {
			return Response.json({ error: "Unauthorized" }, { status: 401 });
		}

		const body = await request.json().catch(() => ({}));

		const headers: HeadersInit = {
			"Content-Type": "application/json",
			"X-Alt-Backend-Token": token,
			"X-CSRF-Token": await issueBackendCsrfToken(BACKEND_URL, token),
		};

		const response = await fetch(
			`${BACKEND_URL}/v1/dashboard/generate/topic-cards`,
			{
				method: "POST",
				headers,
				body: JSON.stringify(body),
				signal: AbortSignal.timeout(FETCH_TIMEOUT_MS),
			},
		);

		if (!response.ok) {
			let errorMsg = `Backend API error: ${response.status}`;
			try {
				const errorData = await response.json();
				if (
					errorData &&
					typeof errorData === "object" &&
					"error" in errorData &&
					typeof errorData.error === "string"
				) {
					errorMsg = errorData.error;
				}
			} catch {
				// empty
			}
			console.error("Backend API error:", {
				status: response.status,
				statusText: response.statusText,
				error: errorMsg,
			});
			return Response.json({ error: errorMsg }, { status: response.status });
		}

		const data = await response.json();
		return Response.json(data, { status: response.status });
	} catch (error) {
		console.error("Error in /api/v1/generate/topic-cards:", error);
		return Response.json({ error: "Internal server error" }, { status: 500 });
	}
};
