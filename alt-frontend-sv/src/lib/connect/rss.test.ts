import { createRouterTransport } from "@connectrpc/connect";
import { describe, expect, it } from "vitest";
import { RSSService } from "#lib/gen/alt/rss/v2/rss_pb.js";
import { randomSubscription } from "./rss.js";

describe("randomSubscription", () => {
	it("returns text, because this RPC sends the publisher's HTML", async () => {
		const transport = createRouterTransport(({ service }) => {
			service(RSSService, {
				randomSubscription: () => ({
					id: "feed-1",
					title: "Memory<T> &amp; friends",
					description:
						'<p class="lead">Use &lt;b&gt;&#8230;</p><p>It&#8217;s fine</p>',
					link: "https://example.com/post",
					publishedAt: "2026-12-25T16:30:00Z",
				}),
			});
		});

		await expect(randomSubscription(transport)).resolves.toMatchObject({
			title: "Memory<T> & friends",
			description: "Use <b>\u2026 It\u2019s fine",
		});
	});
});
