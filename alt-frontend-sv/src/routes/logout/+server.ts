import { type RequestHandler, redirect } from "@sveltejs/kit";
import { ory } from "#lib/ory.js";
import { invalidateSessionCache } from "#lib/server/auth-middleware.js";

export const POST: RequestHandler = async ({ request, cookies }) => {
	const cookieHeader = request.headers.get("cookie");
	if (!cookieHeader) {
		throw redirect(303, "/login");
	}

	cookies?.delete("csrf_token", { path: "/" });

	// Kratos before auth-hub: a made-up cookie must not spend the limit all readers share.
	let logoutUrl: string;
	try {
		const { data } = await ory.createBrowserLogoutFlow({
			cookie: cookieHeader,
		});
		logoutUrl = data.logout_url;
	} catch (error) {
		const refusal = error as { response?: { status?: number } };
		if (refusal.response?.status === 401) {
			throw redirect(303, "/login");
		}

		console.error("kratos browser logout flow creation failed", {
			error: error instanceof Error ? error.message : "Unknown error",
		});
		return new Response("Internal Server Error: Failed to create logout flow", {
			status: 500,
		});
	}

	try {
		await invalidateSessionCache(cookieHeader);
	} catch (error) {
		// Stopping here would leave the reader with a live Kratos session.
		console.error("auth-hub session cache invalidation failed during logout", {
			error: error instanceof Error ? error.message : "Unknown error",
		});
	}

	throw redirect(303, logoutUrl, { external: true });
};
