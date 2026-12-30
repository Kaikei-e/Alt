import type { ServerLoad } from "@sveltejs/kit";
import type { FeedContentOnTheFlyResponse } from "#lib/api/client/articles.js";
import { fetchArticleContent } from "#lib/connect/articles.js";
import {
	createServerTransport,
	createServerTransportWithToken,
} from "#lib/connect/transport-server.js";
import { sanitizeFeed, toRenderFeed } from "#lib/schema/feed.js";
import { getFeedsWithCursor } from "#lib/server/feed-api.js";

export const load: ServerLoad = async ({
	request,
	locals,
	fetch,
	isDataRequest,
}) => {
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

		const first = feedsData.data[0];
		// A document must not stream, because its tail breaks iOS Safari, so only a move between screens may.
		const textFollows =
			isDataRequest &&
			first !== undefined &&
			!first.og_image_proxy_url &&
			request.headers.get("sec-ch-ua-mobile") !== "?0";

		return {
			firstText: textFollows
				? fetchFirstText(first.link, cookie, backendToken, fetch)
				: undefined,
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

async function fetchFirstText(
	url: string,
	cookie: string,
	backendToken: string | null,
	fetchFn: typeof fetch,
): Promise<FeedContentOnTheFlyResponse | null> {
	try {
		const transport = backendToken
			? createServerTransportWithToken(backendToken, fetchFn)
			: await createServerTransport(cookie, fetchFn);
		const article = await fetchArticleContent(transport, url);
		return {
			content: article.content,
			article_id: article.articleId,
			og_image_url: "",
			og_image_proxy_url: article.ogImageProxyUrl,
			summary_unavailable: Boolean(article.summaryUnavailable),
		};
	} catch {
		return null;
	}
}
