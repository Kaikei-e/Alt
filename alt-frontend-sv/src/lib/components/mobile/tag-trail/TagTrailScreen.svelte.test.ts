import { beforeEach, describe, expect, it, vi } from "vitest";
import { page } from "vitest/browser";
import { render } from "vitest-browser-svelte";
import type { TagTrailArticle, TagTrailTag } from "#lib/connect/index.js";
import "../../../../routes/layout.css";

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

import TagTrailScreen from "./TagTrailScreen.svelte";

const TAG_A: TagTrailTag = { id: "tag-a", name: "TagA" };
const TAG_B: TagTrailTag = { id: "tag-b", name: "TagB" };

const INITIAL_FEED = {
	id: "feed-1",
	url: "https://example.com/feed",
	title: "Random Trail Feed",
	description: "Feed description",
	tags: [TAG_A, TAG_B],
};

const ARTICLE_A: TagTrailArticle = {
	id: "art-a",
	title: "Article From Tag A",
	link: "https://example.com/a",
	publishedAt: "2026-04-01T12:00:00Z",
	feedTitle: "Feed A",
};

const ARTICLE_B: TagTrailArticle = {
	id: "art-b",
	title: "Article From Tag B",
	link: "https://example.com/b",
	publishedAt: "2026-04-02T12:00:00Z",
	feedTitle: "Feed B",
};

const ARTICLE_B_PAGE_2: TagTrailArticle = {
	id: "art-b-2",
	title: "Second Article From Tag B",
	link: "https://example.com/b-2",
	publishedAt: "2026-04-03T12:00:00Z",
	feedTitle: "Feed B",
};

interface ArticlesPage {
	articles: TagTrailArticle[];
	nextCursor: string | null;
	hasMore: boolean;
}

function deferred<T>() {
	let resolve!: (value: T) => void;
	let reject!: (reason?: unknown) => void;
	const promise = new Promise<T>((res, rej) => {
		resolve = res;
		reject = rej;
	});
	return { promise, resolve, reject };
}

async function settle(ms = 200) {
	await new Promise((resolve) => setTimeout(resolve, ms));
}

describe("TagTrailScreen article loading", () => {
	beforeEach(() => {
		fetchArticlesByTagMock.mockReset();
		fetchRandomFeedMock.mockReset();
		streamArticleTagsMock.mockReset();
		streamArticleTagsMock.mockImplementation(() => new AbortController());
	});

	it("displays fetched articles when tag loading succeeds", async () => {
		fetchArticlesByTagMock.mockResolvedValueOnce({
			articles: [ARTICLE_B],
			nextCursor: null,
			hasMore: false,
		});

		await page.viewport(393, 851);
		await render(TagTrailScreen, {
			props: { initialFeed: INITIAL_FEED },
		});
		await settle();

		await page.getByRole("button", { name: "TagB" }).click();
		await settle();

		await expect
			.element(page.getByText("Article From Tag B"))
			.toBeInTheDocument();
		expect(fetchArticlesByTagMock).toHaveBeenCalledTimes(1);
	});

	it("shows an error and retries instead of the empty state when loading fails", async () => {
		fetchArticlesByTagMock
			.mockRejectedValueOnce(new Error("RPC failure"))
			.mockResolvedValueOnce({
				articles: [ARTICLE_A],
				nextCursor: null,
				hasMore: false,
			});

		await page.viewport(393, 851);
		await render(TagTrailScreen, {
			props: { initialFeed: INITIAL_FEED },
		});
		await settle();

		await page.getByRole("button", { name: "TagA" }).click();
		await settle();

		await expect
			.element(page.getByText("No articles have this tag."))
			.not.toBeInTheDocument();
		await expect
			.element(page.getByText("Could not load articles."))
			.toBeInTheDocument();

		await page.getByRole("button", { name: "Retry" }).click();
		await settle();

		await expect
			.element(page.getByText("Article From Tag A"))
			.toBeInTheDocument();
		await expect
			.element(page.getByText("Could not load articles."))
			.not.toBeInTheDocument();
		expect(fetchArticlesByTagMock).toHaveBeenCalledTimes(2);
	});

	it.each([
		{
			failure: "the articles",
			fail: async () => {
				fetchArticlesByTagMock.mockRejectedValueOnce(new Error("RPC failure"));
				await page.getByRole("button", { name: "TagA" }).click();
			},
			says: "Could not load articles.",
		},
		{
			failure: "the tags of an article",
			fail: async () => {
				fetchArticlesByTagMock.mockResolvedValueOnce({
					articles: [ARTICLE_A],
					nextCursor: null,
					hasMore: false,
				});
				streamArticleTagsMock.mockImplementation(((
					_transport: unknown,
					_articleId: string,
					_onEvent: unknown,
					onError: (error: Error) => void,
				) => {
					onError(new Error("RPC failure"));
					return new AbortController();
				}) as unknown as () => AbortController);
				await page.getByRole("button", { name: "TagA" }).click();
			},
			says: "Could not load tags.",
		},
		{
			failure: "another feed",
			fail: async () => {
				fetchRandomFeedMock.mockRejectedValueOnce(new Error("RPC failure"));
				await page.getByRole("button", { name: "Another feed" }).click();
			},
			says: "Could not load another feed.",
		},
	])(
		"announces a failure to load $failure, with a Retry a thumb can hit",
		async ({ fail, says }) => {
			await page.viewport(393, 851);
			await render(TagTrailScreen, { props: { initialFeed: INITIAL_FEED } });
			await fail();

			const alert = page.getByRole("alert");
			await expect.element(alert).toMatchTextContent(says);
			const { height } = alert
				.getByRole("button", { name: "Retry" })
				.element()
				.getBoundingClientRect();
			expect(height).toBeGreaterThanOrEqual(44);
		},
	);

	it("shows an error and retries the same cursor when loading more articles fails", async () => {
		fetchArticlesByTagMock
			.mockResolvedValueOnce({
				articles: [ARTICLE_B],
				nextCursor: "cursor-1",
				hasMore: true,
			})
			.mockRejectedValueOnce(new Error("Pagination failure"))
			.mockResolvedValueOnce({
				articles: [ARTICLE_B_PAGE_2],
				nextCursor: null,
				hasMore: false,
			});

		await page.viewport(393, 851);
		await render(TagTrailScreen, {
			props: { initialFeed: INITIAL_FEED },
		});
		await settle();

		await page.getByRole("button", { name: "TagB" }).click();
		await settle();
		await expect
			.element(page.getByText("Article From Tag B"))
			.toBeInTheDocument();

		await page.getByRole("button", { name: "Load more" }).click();
		await settle();

		await expect
			.element(page.getByText("Article From Tag B"))
			.toBeInTheDocument();
		await expect
			.element(page.getByText("Could not load articles."))
			.toBeInTheDocument();

		await page.getByRole("button", { name: "Retry" }).click();
		await settle();

		await expect
			.element(page.getByText("Article From Tag B", { exact: true }))
			.toBeInTheDocument();
		await expect
			.element(page.getByText("Second Article From Tag B", { exact: true }))
			.toBeInTheDocument();
		await expect
			.element(page.getByText("Could not load articles."))
			.not.toBeInTheDocument();
		expect(fetchArticlesByTagMock).toHaveBeenNthCalledWith(
			3,
			expect.anything(),
			"TagB",
			undefined,
			"cursor-1",
		);
	});

	it("does not append a slow TagA response under TagB after the reader moves to TagB", async () => {
		const tagADeferred = deferred<ArticlesPage>();
		const tagBDeferred = deferred<ArticlesPage>();

		fetchArticlesByTagMock.mockImplementation((_transport, tagName: string) => {
			if (tagName === "TagA") return tagADeferred.promise;
			if (tagName === "TagB") return tagBDeferred.promise;
			return Promise.resolve({
				articles: [],
				nextCursor: null,
				hasMore: false,
			});
		});

		await page.viewport(393, 851);
		await render(TagTrailScreen, {
			props: { initialFeed: INITIAL_FEED },
		});
		await settle();

		await page.getByRole("button", { name: "TagA" }).click();
		await settle(100);

		await page.getByRole("button", { name: "Random Trail Feed" }).click();
		await settle(100);
		await page.getByRole("button", { name: "TagB" }).click();
		await settle(100);

		tagBDeferred.resolve({
			articles: [ARTICLE_B],
			nextCursor: null,
			hasMore: false,
		});
		await settle(150);
		await expect
			.element(page.getByText("Article From Tag B"))
			.toBeInTheDocument();

		tagADeferred.resolve({
			articles: [ARTICLE_A],
			nextCursor: null,
			hasMore: false,
		});
		await settle(150);

		await expect
			.element(page.getByText("Article From Tag A"))
			.not.toBeInTheDocument();
		await expect
			.element(page.getByText("Article From Tag B"))
			.toBeInTheDocument();
	});

	it("keeps loading TagB when a stale TagA request resolves late", async () => {
		const tagADeferred = deferred<ArticlesPage>();
		const tagBDeferred = deferred<ArticlesPage>();

		fetchArticlesByTagMock.mockImplementation((_transport, tagName: string) => {
			if (tagName === "TagA") return tagADeferred.promise;
			if (tagName === "TagB") return tagBDeferred.promise;
			return Promise.resolve({
				articles: [],
				nextCursor: null,
				hasMore: false,
			});
		});

		await page.viewport(393, 851);
		await render(TagTrailScreen, {
			props: { initialFeed: INITIAL_FEED },
		});
		await settle();

		await page.getByRole("button", { name: "TagA" }).click();
		await settle(100);
		await page.getByRole("button", { name: "Random Trail Feed" }).click();
		await settle(100);
		await page.getByRole("button", { name: "TagB" }).click();
		await settle(100);

		tagADeferred.resolve({
			articles: [ARTICLE_A],
			nextCursor: null,
			hasMore: false,
		});
		await settle(150);

		await expect
			.element(page.getByText("Article From Tag A"))
			.not.toBeInTheDocument();
		await expect
			.element(page.getByText("Loading articles"))
			.toBeInTheDocument();

		tagBDeferred.resolve({
			articles: [ARTICLE_B],
			nextCursor: null,
			hasMore: false,
		});
		await settle(150);

		await expect
			.element(page.getByText("Article From Tag B"))
			.toBeInTheDocument();
		await expect
			.element(page.getByText("Loading articles"))
			.not.toBeInTheDocument();
	});

	it("ignores a stale TagA failure while TagB is still loading", async () => {
		const tagADeferred = deferred<ArticlesPage>();
		const tagBDeferred = deferred<ArticlesPage>();

		fetchArticlesByTagMock.mockImplementation((_transport, tagName: string) => {
			if (tagName === "TagA") return tagADeferred.promise;
			if (tagName === "TagB") return tagBDeferred.promise;
			return Promise.resolve({
				articles: [],
				nextCursor: null,
				hasMore: false,
			});
		});

		await page.viewport(393, 851);
		await render(TagTrailScreen, {
			props: { initialFeed: INITIAL_FEED },
		});
		await settle();

		await page.getByRole("button", { name: "TagA" }).click();
		await settle(100);
		await page.getByRole("button", { name: "Random Trail Feed" }).click();
		await settle(100);
		await page.getByRole("button", { name: "TagB" }).click();
		await settle(100);

		tagADeferred.reject(new Error("Stale TagA failure"));
		await settle(150);

		await expect
			.element(page.getByText("Could not load articles."))
			.not.toBeInTheDocument();
		await expect
			.element(page.getByText("No articles have this tag."))
			.not.toBeInTheDocument();
		await expect
			.element(page.getByText("Loading articles"))
			.toBeInTheDocument();

		tagBDeferred.resolve({
			articles: [ARTICLE_B],
			nextCursor: null,
			hasMore: false,
		});
		await settle(150);

		await expect
			.element(page.getByText("Article From Tag B"))
			.toBeInTheDocument();
		await expect
			.element(page.getByText("Loading articles"))
			.not.toBeInTheDocument();
	});
});

describe("TagTrailScreen layout", () => {
	beforeEach(() => {
		fetchArticlesByTagMock.mockReset().mockResolvedValue({
			articles: [ARTICLE_A],
			nextCursor: null,
			hasMore: false,
		});
		fetchRandomFeedMock.mockReset();
		streamArticleTagsMock.mockReset();
		streamArticleTagsMock.mockImplementation(() => new AbortController());
	});

	const open = async () => {
		await page.viewport(393, 851);
		await render(TagTrailScreen, { props: { initialFeed: INITIAL_FEED } });
	};
	const tag = () => page.getByRole("button", { name: "TagA", exact: true });

	it("puts the trail above where it started, and moves focus to the articles", async () => {
		await open();
		await tag().click();

		const heading = page.getByRole("heading", {
			level: 2,
			name: "1 article tagged TagA",
		});
		await expect.element(heading).toHaveFocus();
		const origin = page.getByRole("heading", { name: "You started from" });
		expect(origin.element().getBoundingClientRect().top).toBeGreaterThan(
			heading.element().getBoundingClientRect().top,
		);
		await expect
			.element(page.getByRole("link", { name: "Open feed" }))
			.toHaveAttribute("href", "https://example.com/feed");
	});

	it("returns to the feed's tags from All its tags", async () => {
		await open();
		await tag().click();
		await page.getByRole("button", { name: "All its tags" }).click();

		await expect.element(tag()).toBeVisible();
		await expect
			.element(page.getByRole("heading", { name: "You started from" }))
			.toHaveFocus();
		expect(page.getByText("Article From Tag A").elements()).toHaveLength(0);
	});

	it("keeps the feed on screen when another one cannot be loaded", async () => {
		fetchRandomFeedMock.mockRejectedValueOnce(new Error("upstream"));
		await open();
		await page.getByRole("button", { name: "Another feed" }).click();

		await expect
			.element(page.getByRole("alert"))
			.toMatchTextContent("Could not load another feed.");
		await expect.element(tag()).toBeVisible();
		await expect
			.element(page.getByRole("heading", { level: 1, name: "Tag Trail" }))
			.toBeVisible();
	});

	it("claims no total while more articles are still to be read", async () => {
		fetchArticlesByTagMock.mockResolvedValue({
			articles: [ARTICLE_A],
			nextCursor: "cursor-1",
			hasMore: true,
		});
		await open();
		await tag().click();

		await expect
			.element(page.getByRole("heading", { name: "Articles tagged TagA" }))
			.toBeVisible();
	});

	it("moves focus to the first added article when the last page takes Load more away", async () => {
		fetchArticlesByTagMock
			.mockResolvedValueOnce({
				articles: [ARTICLE_A],
				nextCursor: "cursor-1",
				hasMore: true,
			})
			.mockResolvedValueOnce({
				articles: [ARTICLE_B],
				nextCursor: null,
				hasMore: false,
			});
		await open();
		await tag().click();
		await page.getByRole("button", { name: "Load more" }).click();

		await expect
			.element(page.getByRole("link", { name: /Article From Tag B/ }))
			.toHaveFocus();
	});
});
