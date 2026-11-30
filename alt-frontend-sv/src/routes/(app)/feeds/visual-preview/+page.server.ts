import type { ServerLoad } from "@sveltejs/kit";
import type { RenderFeed } from "#lib/schema/feed.js";

// `/feeds/visual-preview` mounts FeedGrid client-side in All mode (`unreadOnly: false`)
// and does not consume server-seeded unread rows. Avoiding an unused `GetUnreadFeeds`
// RPC here prevents unnecessary backend load and avoids priming the BFF's 10s unread
// response cache before the reader switches to Unread Only (ADR-001056).
export const load: ServerLoad = async () => {
	return { initialFeeds: [] as RenderFeed[] };
};
