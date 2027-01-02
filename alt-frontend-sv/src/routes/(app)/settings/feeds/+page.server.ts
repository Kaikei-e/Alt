import type { ServerLoad } from "@sveltejs/kit";
import { getFeedLinks } from "#lib/api.js";
import type { FeedLink } from "#lib/schema/feedLink.js";

interface PageData {
	feedLinks: FeedLink[];
	error?: string;
}

export const load: ServerLoad = async ({ request, fetch, locals }) => {
	const cookieHeader = request.headers.get("cookie") || "";

	try {
		const feedLinks = await getFeedLinks(
			cookieHeader,
			fetch,
			locals.backendToken,
		);

		return {
			feedLinks,
		} satisfies PageData;
	} catch (error) {
		const errorMessage = error instanceof Error ? error.message : String(error);
		console.error("[SettingsFeeds] Failed to load feed links:", {
			message: errorMessage,
			cookieHeader: cookieHeader ? "present" : "missing",
		});

		return {
			feedLinks: [],
			error: "Could not load your feeds.",
		} satisfies PageData;
	}
};
