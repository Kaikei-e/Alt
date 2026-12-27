import type { RequestHandler } from "@sveltejs/kit";
import { getBackendToken } from "#lib/server/auth.js";
import { BACKEND_CONNECT_URL, BACKEND_REST_URL } from "$app/env/private";

const BACKEND_URL =
	BACKEND_REST_URL || BACKEND_CONNECT_URL || "http://alt-butterfly-facade:9250";
const FETCH_TIMEOUT_MS = 10_000;

export const GET: RequestHandler = async ({ request, locals }) => {
	const cookieHeader = request.headers.get("cookie") || "";

	try {
		const token = locals?.backendToken ?? (await getBackendToken(cookieHeader));

		const headers: HeadersInit = {};
		if (token) {
			headers["X-Alt-Backend-Token"] = token;
		}

		const response = await fetch(
			`${BACKEND_URL}/v1/rss-feed-link/export/opml`,
			{
				headers,
				cache: "no-store",
				signal: AbortSignal.timeout(FETCH_TIMEOUT_MS),
			},
		);

		if (!response.ok) {
			console.error(
				"OPML export backend returned non-OK",
				response.status,
				await response.text().catch(() => ""),
			);
			return new Response(JSON.stringify({ error: "Export failed" }), {
				status: response.status,
				headers: { "Content-Type": "application/json" },
			});
		}

		const xmlData = await response.arrayBuffer();

		return new Response(xmlData, {
			status: 200,
			headers: {
				"Content-Type": "application/xml",
				"Cache-Control": "private, no-store",
				"Content-Disposition": 'attachment; filename="alt-feeds.opml"',
			},
		});
	} catch (error) {
		console.error("Error in /api/v1/rss-feed-link/export/opml:", error);
		return new Response(JSON.stringify({ error: "Export failed" }), {
			status: 500,
			headers: { "Content-Type": "application/json" },
		});
	}
};
