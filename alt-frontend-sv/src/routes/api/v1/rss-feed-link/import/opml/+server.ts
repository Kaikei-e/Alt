import type { RequestHandler } from "@sveltejs/kit";
import { getBackendToken, verifyCsrfToken } from "#lib/server/auth.js";
import { issueBackendCsrfToken } from "#lib/server/backend-csrf.js";
import { BACKEND_CONNECT_URL, BACKEND_REST_URL } from "$app/env/private";

const BACKEND_URL =
	BACKEND_REST_URL || BACKEND_CONNECT_URL || "http://alt-butterfly-facade:9250";
// Longer than the 30 s the BFF allows itself, so that its own answer arrives.
const IMPORT_TIMEOUT_MS = 35_000;

export const POST: RequestHandler = async ({ request, cookies, locals }) => {
	const cookieHeader = request.headers.get("cookie") || "";

	// V-004: CSRF validation for state-changing operations
	const providedCSRF = request.headers.get("X-CSRF-Token");

	if (!verifyCsrfToken(cookies, providedCSRF)) {
		return Response.json({ error: "CSRF validation failed" }, { status: 403 });
	}

	try {
		const token = locals?.backendToken ?? (await getBackendToken(cookieHeader));

		// Read the multipart form data from the client request
		const formData = await request.formData();
		const file = formData.get("file");

		if (!file || !(file instanceof File)) {
			return Response.json({ error: "OPML file is required" }, { status: 400 });
		}

		// Rebuild FormData for the backend request
		const backendFormData = new FormData();
		backendFormData.append("file", file);

		const headers: HeadersInit = {
			"X-CSRF-Token": await issueBackendCsrfToken(BACKEND_URL, token),
		};
		if (token) {
			headers["X-Alt-Backend-Token"] = token;
		}

		const response = await fetch(
			`${BACKEND_URL}/v1/rss-feed-link/import/opml`,
			{
				method: "POST",
				headers,
				body: backendFormData,
				signal: AbortSignal.timeout(IMPORT_TIMEOUT_MS),
			},
		);

		if (!response.ok) {
			const errorText = await response.text().catch(() => "");
			console.error(
				`Backend import failed: ${response.status}`,
				errorText.substring(0, 200),
			);
			return Response.json(
				{ error: `Import failed: ${response.status}` },
				{ status: response.status },
			);
		}

		const result = await response.json();
		return Response.json(result);
	} catch (error) {
		const errorMessage = error instanceof Error ? error.message : String(error);
		console.error("Error in /api/v1/rss-feed-link/import/opml:", errorMessage);
		return Response.json({ error: "Failed to import OPML" }, { status: 500 });
	}
};
