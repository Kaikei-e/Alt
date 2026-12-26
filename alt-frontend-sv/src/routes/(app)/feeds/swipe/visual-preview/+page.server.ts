import type { ServerLoad } from "@sveltejs/kit";
import { sanitizeFeed, toRenderFeed } from "#lib/schema/feed.js";
import { getFeedsWithCursor } from "#lib/server/feed-api.js";

export const load: ServerLoad = async ({ request, locals, fetch }) => {
	const backendToken = locals.backendToken;
	const cookie = request.headers.get("cookie") || "";

	try {
		const feedsData = await getFeedsWithCursor(
			cookie,
			undefined,
			3,
			backendToken,
			fetch,
		);

		// No article text, awaited or streamed: awaiting it delays the first card, and a streamed tail breaks iOS Safari.
		return {
			initialFeeds: feedsData.data.map((item) => ({
				...toRenderFeed(sanitizeFeed(item), item.tags),
				ogImageProxyUrl: item.og_image_proxy_url,
			})),
			nextCursor: feedsData.next_cursor ?? null,
		};
	} catch (error) {
		console.error("[visual-preview] Server load error:", error);
		return {
			initialFeeds: [],
			nextCursor: null,
		};
	}
};
