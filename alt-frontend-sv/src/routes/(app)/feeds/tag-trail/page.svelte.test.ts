import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { page } from "vitest/browser";
import { render } from "vitest-browser-svelte";
import type { TagTrailArticle, TagTrailTag } from "#lib/connect/index.js";
import { openReaderOverlay } from "#lib/reader/reader-overlay.svelte.js";
import { ReadingSurface } from "#lib/reading/reading-events.js";
import { assertDefined } from "#lib/test-utils/assert.js";

const {
	fetchArticlesByTagMock,
	fetchRandomFeedMock,
	streamArticleTagsMock,
	createClientTransportMock,
} = vi.hoisted(() => ({
	fetchArticlesByTagMock: vi.fn(),
	fetchRandomFeedMock: vi.fn(),
	streamArticleTagsMock: vi.fn(() => new AbortController()),
	createClientTransportMock: vi.fn(() => ({})),
}));

vi.mock("#lib/connect/index.js", () => ({
	createClientTransport: createClientTransportMock,
	fetchArticlesByTag: fetchArticlesByTagMock,
	fetchRandomFeed: fetchRandomFeedMock,
	streamArticleTags: streamArticleTagsMock,
}));

vi.mock("#lib/reader/reader-overlay.svelte.js", () => ({
	openReaderOverlay: vi.fn(),
	replaceReaderOverlayItems: vi.fn(),
	closeReaderOverlay: vi.fn(),
	updateReaderOverlayArticleId: vi.fn(),
	navigateReaderOverlay: vi.fn(),
	getReaderOverlaySession: vi.fn(),
	resetReaderOverlaySessions: vi.fn(),
}));

import Page from "./+page.svelte";

const PORTRAIT = { width: 820, height: 1180 };
const LANDSCAPE = { width: 1180, height: 820 };

const TAGS: TagTrailTag[] = [
	{ id: "tag-1", name: "AI" },
	{ id: "tag-2", name: "Systems" },
];

const INITIAL_FEED = {
	id: "feed-1",
	url: "https://example.com/posts/incremental-linking",
	title: "Incremental linking without a global lock",
	// A "feed" from FetchRandomFeed is one delivered article: its title, body and URL.
	description:
		"The linker keeps one lock around the symbol table, and every worker waits on it. ".repeat(
			15,
		),
	tags: TAGS,
};

const ARTICLES: TagTrailArticle[] = [
	{
		id: "trail-art-1",
		title: "AI Trends in 2026",
		link: "https://example.com/ai-trends",
		publishedAt: "2026-04-01T12:00:00Z",
		feedTitle: "TechBlog",
	},
];

async function settle(ms = 250) {
	await new Promise((resolve) => setTimeout(resolve, ms));
}

describe("/feeds/tag-trail page", () => {
	beforeEach(() => {
		vi.mocked(openReaderOverlay).mockReset();
		fetchArticlesByTagMock.mockReset();
		fetchArticlesByTagMock.mockResolvedValue({
			articles: ARTICLES,
			nextCursor: null,
			hasMore: false,
		});
		fetchRandomFeedMock.mockReset();
		fetchRandomFeedMock.mockResolvedValue(INITIAL_FEED);
		streamArticleTagsMock.mockReset();
		streamArticleTagsMock.mockImplementation(() => new AbortController());
	});

	afterEach(() => {
		vi.useRealTimers();
	});

	it("rejects unsafe javascript: and data: URLs in feed and article links on desktop", async () => {
		fetchArticlesByTagMock.mockResolvedValueOnce({
			articles: [
				{
					id: "unsafe-art",
					title: "Unsafe Article Link",
					link: "javascript:alert(1)",
					publishedAt: "2026-04-01T12:00:00Z",
					feedTitle: "Untrusted Feed",
				},
				{
					id: "safe-art",
					title: "Safe Article Link",
					link: "https://example.com/safe-article",
					publishedAt: "2026-04-01T12:00:00Z",
					feedTitle: "Trusted Feed",
				},
			],
			nextCursor: null,
			hasMore: false,
		});

		await page.viewport(LANDSCAPE.width, LANDSCAPE.height);
		const { container } = await render(Page, {
			props: {
				data: {
					initialFeed: {
						...INITIAL_FEED,
						url: "javascript:alert(1)",
					},
				},
			},
		});
		await settle(250);

		expect(container.querySelector('a[href^="javascript:"]')).toBeNull();

		await page.getByRole("button", { name: "AI" }).click();
		await settle(250);

		expect(container.querySelector('a[href^="javascript:"]')).toBeNull();
		expect(
			container.querySelector('a[href="https://example.com/safe-article"]'),
		).not.toBeNull();
	});

	it("preserves trail hops and loaded articles across 820x1180 <-> 1180x820 viewport rotation", async () => {
		await page.viewport(PORTRAIT.width, PORTRAIT.height);
		await render(Page, { props: { data: { initialFeed: INITIAL_FEED } } });
		await settle(300);

		await page.getByRole("button", { name: "AI" }).click();
		await settle(300);

		await expect
			.element(page.getByText("AI Trends in 2026"))
			.toBeInTheDocument();
		await expect
			.element(page.getByTestId("trail-breadcrumb"))
			.toBeInTheDocument();
		expect(fetchArticlesByTagMock).toHaveBeenCalledTimes(1);

		await page.viewport(LANDSCAPE.width, LANDSCAPE.height);
		await settle(300);

		await expect
			.element(page.getByText("AI Trends in 2026"))
			.toBeInTheDocument();
		await expect
			.element(page.getByTestId("trail-breadcrumb"))
			.toBeInTheDocument();
		expect(fetchArticlesByTagMock).toHaveBeenCalledTimes(1);

		await page.viewport(PORTRAIT.width, PORTRAIT.height);
		await settle(300);

		await expect
			.element(page.getByText("AI Trends in 2026"))
			.toBeInTheDocument();
		await expect
			.element(page.getByTestId("trail-breadcrumb"))
			.toBeInTheDocument();
		expect(fetchArticlesByTagMock).toHaveBeenCalledTimes(1);
	});

	it("displays refreshError on mobile when fetching a random feed fails", async () => {
		fetchRandomFeedMock.mockRejectedValueOnce(new Error("RPC error"));

		await page.viewport(PORTRAIT.width, PORTRAIT.height);
		await render(Page, { props: { data: { initialFeed: INITIAL_FEED } } });
		await settle(250);

		await page.getByRole("button", { name: "Another article" }).click();
		await settle(250);

		await expect
			.element(page.getByText("Could not load another article."))
			.toBeInTheDocument();
	});

	it("displays 45-second tag generation timeout error on mobile", async () => {
		vi.useFakeTimers();

		await page.viewport(PORTRAIT.width, PORTRAIT.height);
		await render(Page, {
			props: {
				data: {
					initialFeed: {
						id: "feed-stream",
						url: "https://example.com/stream",
						title: "Streaming Feed",
						tags: [],
						latestArticleId: "art-stream-1",
					},
				},
			},
		});

		await vi.advanceTimersByTimeAsync(45000);

		await expect
			.element(page.getByText("Could not load tags: generation timed out."))
			.toBeInTheDocument();
	});

	it("opens the unified reader overlay from desktop and mobile tag-trail article cards", async () => {
		await page.viewport(1280, 800);
		await render(Page, { props: { data: { initialFeed: INITIAL_FEED } } });
		await settle(250);

		await page.getByRole("button", { name: "AI" }).click();
		await settle(250);

		const firstArticle = assertDefined(ARTICLES[0]);

		await page
			.getByRole("link", { name: new RegExp(firstArticle.title) })
			.click();

		expect(openReaderOverlay).toHaveBeenCalledTimes(1);
		const desktopCtx = vi.mocked(openReaderOverlay).mock.calls[0]?.[0];
		expect(desktopCtx?.surface).toBe(ReadingSurface.OTHER);
		expect(desktopCtx?.currentIndex).toBe(0);
		expect(desktopCtx?.items?.[0]?.url).toBe(firstArticle.link);

		vi.mocked(openReaderOverlay).mockReset();
		await page.viewport(PORTRAIT.width, PORTRAIT.height);
		await settle(250);

		await page
			.getByRole("link", { name: new RegExp(firstArticle.title) })
			.click();

		expect(openReaderOverlay).toHaveBeenCalledTimes(1);
		const mobileCtx = vi.mocked(openReaderOverlay).mock.calls[0]?.[0];
		expect(mobileCtx?.surface).toBe(ReadingSurface.OTHER);
		expect(mobileCtx?.currentIndex).toBe(0);
		expect(mobileCtx?.items?.[0]?.url).toBe(firstArticle.link);
	});
});

describe("/feeds/tag-trail page when a request fails", () => {
	const DESKTOP = { name: "desktop", width: 1280, height: 800 };
	const MOBILE = { name: "mobile", width: 393, height: 851 };
	const VIEWPORTS = [DESKTOP, MOBILE];

	const FEED_WITHOUT_TAGS = {
		id: "feed-a",
		url: "https://example.com/a",
		title: "Feed Without Tags",
		tags: [],
		latestArticleId: "art-a",
	};
	const NEXT_FEED = {
		id: "feed-b",
		url: "https://example.com/b",
		title: "Next Feed",
		tags: [{ id: "tag-b", name: "Databases" }],
	};
	const SECOND_ARTICLE: TagTrailArticle = {
		id: "trail-art-2",
		title: "Storage Engines",
		link: "https://example.com/storage-engines",
		publishedAt: "2026-04-02T12:00:00Z",
		feedTitle: "TechBlog",
	};

	type TagEvent = {
		articleId: string;
		tags: TagTrailTag[];
		eventType: string;
		message?: string;
	};
	type TagStream = {
		send: (event: Omit<TagEvent, "articleId">) => void;
		fail: () => void;
	};
	/** Open streams by article; like the client, an aborted one stays silent. */
	let tagStreams: Map<string, TagStream>;

	beforeEach(() => {
		tagStreams = new Map();
		fetchArticlesByTagMock.mockReset();
		fetchRandomFeedMock.mockReset();
		streamArticleTagsMock.mockReset();
		streamArticleTagsMock.mockImplementation(((
			_transport: unknown,
			articleId: string,
			onEvent: (event: TagEvent) => void,
			onError: (error: Error) => void,
		) => {
			const controller = new AbortController();
			tagStreams.set(articleId, {
				send: (event) => {
					if (!controller.signal.aborted) onEvent({ articleId, ...event });
				},
				fail: () => {
					if (!controller.signal.aborted) onError(new Error("stream failed"));
				},
			});
			return controller;
		}) as never);
	});

	const streamFor = (articleId: string) =>
		assertDefined(tagStreams.get(articleId), `no tag stream for ${articleId}`);

	it.each(VIEWPORTS)(
		"shows the next feed's tags when the previous feed's tags failed on the way on $name",
		async ({ width, height }) => {
			let deliverNext: (feed: typeof NEXT_FEED) => void = () => {};
			fetchRandomFeedMock.mockImplementationOnce(
				() => new Promise((resolve) => (deliverNext = resolve)),
			);

			await page.viewport(width, height);
			await render(Page, {
				props: { data: { initialFeed: FEED_WITHOUT_TAGS } },
			});
			await settle(50);

			await page.getByRole("button", { name: "Another article" }).click();
			streamFor("art-a").fail();
			deliverNext(NEXT_FEED);

			await expect
				.element(page.getByRole("button", { name: "Databases" }))
				.toBeInTheDocument();
			expect(page.getByText("Could not load tags.").elements()).toHaveLength(0);
		},
	);

	it.each(VIEWPORTS)(
		"does not say a feed has no tags when loading them failed on $name",
		async ({ width, height }) => {
			await page.viewport(width, height);
			await render(Page, {
				props: { data: { initialFeed: FEED_WITHOUT_TAGS } },
			});
			await settle(50);
			streamFor("art-a").fail();

			await expect
				.element(page.getByText("Could not load tags."))
				.toBeInTheDocument();
			expect(page.getByText("No tags available").elements()).toHaveLength(0);
		},
	);

	it.each(VIEWPORTS)(
		"says a feed has no tags when the server found none on $name",
		async ({ width, height }) => {
			await page.viewport(width, height);
			await render(Page, {
				props: { data: { initialFeed: FEED_WITHOUT_TAGS } },
			});
			await settle(50);
			streamFor("art-a").send({ tags: [], eventType: "completed" });

			await expect
				.element(page.getByText("No tags available"))
				.toBeInTheDocument();
		},
	);

	it("keeps the tag failure on the phone when the next feed cannot be loaded", async () => {
		fetchRandomFeedMock.mockRejectedValueOnce(new Error("upstream"));

		await page.viewport(MOBILE.width, MOBILE.height);
		await render(Page, { props: { data: { initialFeed: FEED_WITHOUT_TAGS } } });
		await settle(50);
		streamFor("art-a").fail();
		await page.getByRole("button", { name: "Try another" }).click();

		await expect
			.element(page.getByText("Could not load another article."))
			.toBeInTheDocument();
		await expect
			.element(page.getByText("Could not load tags."))
			.toBeInTheDocument();
		expect(page.getByText("No tags available").elements()).toHaveLength(0);
	});

	it.each(
		VIEWPORTS.flatMap((viewport) => [
			{ ...viewport, how: "an error event" },
			{ ...viewport, how: "a broken stream" },
		]),
	)(
		"offers to load an article's tags again after $how on $name",
		async ({ width, height, how }) => {
			fetchArticlesByTagMock.mockResolvedValue({
				articles: ARTICLES,
				nextCursor: null,
				hasMore: false,
			});

			await page.viewport(width, height);
			await render(Page, { props: { data: { initialFeed: INITIAL_FEED } } });
			await page.getByRole("button", { name: "AI" }).click();
			await expect
				.element(page.getByText("AI Trends in 2026"))
				.toBeInTheDocument();
			if (how === "an error event") {
				streamFor("trail-art-1").send({ tags: [], eventType: "error" });
			} else {
				streamFor("trail-art-1").fail();
			}

			await expect
				.element(page.getByText("Could not load tags."))
				.toBeInTheDocument();
			expect(
				page.getByText("No tags", { exact: true }).elements(),
			).toHaveLength(0);
			expect(streamArticleTagsMock).toHaveBeenCalledTimes(1);

			await page.getByRole("button", { name: "Retry" }).click();
			streamFor("trail-art-1").send({
				tags: [{ id: "tag-c", name: "Compilers" }],
				eventType: "completed",
			});

			await expect
				.element(page.getByRole("button", { name: "Compilers" }))
				.toBeInTheDocument();
			expect(page.getByText("Could not load tags.").elements()).toHaveLength(0);
		},
	);

	it("says an article has no tags on the desktop when the server found none", async () => {
		fetchArticlesByTagMock.mockResolvedValue({
			articles: ARTICLES,
			nextCursor: null,
			hasMore: false,
		});

		await page.viewport(DESKTOP.width, DESKTOP.height);
		await render(Page, { props: { data: { initialFeed: INITIAL_FEED } } });
		await page.getByRole("button", { name: "AI" }).click();
		await expect
			.element(page.getByText("AI Trends in 2026"))
			.toBeInTheDocument();
		streamFor("trail-art-1").send({ tags: [], eventType: "completed" });

		await expect
			.element(page.getByText("No tags", { exact: true }))
			.toBeInTheDocument();
	});

	it("shows an error on the desktop and loads the articles again", async () => {
		fetchArticlesByTagMock
			.mockRejectedValueOnce(new Error("upstream"))
			.mockResolvedValueOnce({
				articles: ARTICLES,
				nextCursor: null,
				hasMore: false,
			});

		await page.viewport(DESKTOP.width, DESKTOP.height);
		await render(Page, { props: { data: { initialFeed: INITIAL_FEED } } });
		await page.getByRole("button", { name: "AI" }).click();

		await expect
			.element(page.getByText("Could not load articles."))
			.toBeInTheDocument();
		expect(
			page.getByText("No articles have this tag.").elements(),
		).toHaveLength(0);

		await page.getByRole("button", { name: "Retry" }).click();

		await expect
			.element(page.getByText("AI Trends in 2026"))
			.toBeInTheDocument();
		expect(page.getByText("Could not load articles.").elements()).toHaveLength(
			0,
		);
	});

	it("keeps the desktop articles and loads the same page again when loading more fails", async () => {
		fetchArticlesByTagMock
			.mockResolvedValueOnce({
				articles: ARTICLES,
				nextCursor: "cursor-1",
				hasMore: true,
			})
			.mockRejectedValueOnce(new Error("upstream"))
			.mockResolvedValueOnce({
				articles: [SECOND_ARTICLE],
				nextCursor: null,
				hasMore: false,
			});

		await page.viewport(DESKTOP.width, DESKTOP.height);
		await render(Page, { props: { data: { initialFeed: INITIAL_FEED } } });
		await page.getByRole("button", { name: "AI" }).click();
		await page.getByRole("button", { name: "Load more" }).click();

		await expect
			.element(page.getByText("Could not load articles."))
			.toBeInTheDocument();
		await expect
			.element(page.getByText("AI Trends in 2026"))
			.toBeInTheDocument();

		await page.getByRole("button", { name: "Retry" }).click();

		await expect.element(page.getByText("Storage Engines")).toBeInTheDocument();
		expect(fetchArticlesByTagMock).toHaveBeenLastCalledWith(
			expect.anything(),
			"AI",
			undefined,
			"cursor-1",
		);
	});

	it.each(["an answer", "a failure"])(
		"does not mix %s for the previous tag into the desktop list",
		async (late) => {
			let resolveFirst: (value: unknown) => void = () => {};
			let rejectFirst: (reason: Error) => void = () => {};
			fetchArticlesByTagMock
				.mockImplementationOnce(
					() =>
						new Promise((resolve, reject) => {
							resolveFirst = resolve;
							rejectFirst = reject;
						}),
				)
				.mockResolvedValueOnce({
					articles: [SECOND_ARTICLE],
					nextCursor: null,
					hasMore: false,
				});

			await page.viewport(DESKTOP.width, DESKTOP.height);
			await render(Page, { props: { data: { initialFeed: INITIAL_FEED } } });
			await page.getByRole("button", { name: "AI" }).click();
			await page.getByRole("button", { name: "Systems" }).click();
			await expect
				.element(page.getByText("Storage Engines"))
				.toBeInTheDocument();

			if (late === "an answer") {
				resolveFirst({ articles: ARTICLES, nextCursor: null, hasMore: false });
			} else {
				rejectFirst(new Error("upstream"));
			}
			await settle(100);

			expect(page.getByText("AI Trends in 2026").elements()).toHaveLength(0);
			expect(
				page.getByText("Could not load articles.").elements(),
			).toHaveLength(0);
			await expect
				.element(page.getByText("Storage Engines"))
				.toBeInTheDocument();
		},
	);
});

describe("/feeds/tag-trail page when the first article could not be loaded", () => {
	it("says so and offers another try", async () => {
		fetchRandomFeedMock.mockReset().mockResolvedValue(INITIAL_FEED);
		await render(Page, {
			props: { data: { initialFeed: null, error: "Failed to load" } },
		});

		await expect
			.element(page.getByRole("alert"))
			.toMatchTextContent("Could not load an article to start from.");
		await page.getByRole("button", { name: "Retry" }).click();
		await expect
			.element(page.getByRole("button", { name: "AI", exact: true }))
			.toBeVisible();
	});
});
