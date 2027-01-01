import {
	buildResolveOgImagesResponse,
	CONNECT_READ_FEEDS_EMPTY_RESPONSE,
	CONNECT_RPC_PATHS,
} from "../../fixtures/mockData";
import { expect, test } from "../../fixtures/pomFixtures";
import { fulfillJson } from "../../utils/mockHelpers";

const LIST_SUBSCRIPTIONS =
	"**/api/v2/alt.feeds.v2.FeedService/ListSubscriptions";
const BATCH_PREFETCH_IMAGES =
	"**/api/v2/alt.articles.v2.ArticleService/BatchPrefetchImages";
const GET_READ_TODAY_QUEUE =
	"**/api/v2/alt.reading.v1.ReadingService/GetReadTodayQueue";

const UUID_1 = "01938e82-7c00-7a7b-9b10-000000001001";
const UUID_2 = "01938e82-7c00-7a7b-9b10-000000001002";
const UUID_3 = "01938e82-7c00-7a7b-9b10-000000001003";

function makeConnectFeed(overrides: {
	id: string;
	feedId: string;
	articleId?: string;
	title: string;
	link: string;
	createdAt: string;
	isRead?: boolean;
}) {
	return {
		id: overrides.id,
		feedId: overrides.feedId,
		articleId: overrides.articleId ?? "",
		title: overrides.title,
		description: `Description for ${overrides.title}`,
		link: overrides.link,
		published: "2 hours ago",
		createdAt: overrides.createdAt,
		author: "Alice",
		isRead: overrides.isRead ?? false,
		ogImageProxyUrl: "",
	};
}

const UNREAD_FEEDS_RESPONSE = {
	data: [
		makeConnectFeed({
			id: UUID_1,
			feedId: "feed-u1",
			articleId: UUID_1,
			title: "Unread First",
			link: "https://example.com/unread-1",
			createdAt: "2026-01-01T11:00:00Z",
		}),
		makeConnectFeed({
			id: "render-u2",
			feedId: "feed-u2",
			articleId: "",
			title: "Unread Prefetched Second",
			link: "https://example.com/unread-2",
			createdAt: "2026-01-01T10:00:00Z",
		}),
		makeConnectFeed({
			id: "render-u3",
			feedId: "feed-u3",
			articleId: "",
			title: "Unread Third",
			link: "https://example.com/unread-3",
			createdAt: "2026-01-01T09:00:00Z",
		}),
	],
	nextCursor: "",
	hasMore: false,
};

const ALL_FEEDS_RESPONSE = {
	data: [
		makeConnectFeed({
			id: "render-r1",
			feedId: "feed-r1",
			articleId: "01938e82-7c00-7a7b-9b10-000000009001",
			title: "Already Read Alpha",
			link: "https://example.com/read-alpha",
			createdAt: "2026-01-01T12:00:00Z",
			isRead: true,
		}),
		...UNREAD_FEEDS_RESPONSE.data,
	],
	nextCursor: "",
	hasMore: false,
};

const ARTICLE_BODIES: Record<string, { articleId: string; content: string }> = {
	"https://example.com/unread-1": {
		articleId: UUID_1,
		content: "<p>Full body of Unread First.</p>",
	},
	"https://example.com/unread-2": {
		articleId: UUID_2,
		content: "<p>Full body of Unread Prefetched Second.</p>",
	},
	"https://example.com/unread-3": {
		articleId: UUID_3,
		content: "<p>Full body of Unread Third.</p>",
	},
};

test.describe("Desktop Gallery — Unread Only + reader overlay close", () => {
	test.beforeEach(async ({ page }) => {
		await page.setViewportSize({ width: 1280, height: 800 });

		await page.route(CONNECT_RPC_PATHS.getReadFeeds, (route) =>
			fulfillJson(route, CONNECT_READ_FEEDS_EMPTY_RESPONSE),
		);
		await page.route(LIST_SUBSCRIPTIONS, (route) =>
			fulfillJson(route, { subscriptions: [] }),
		);
		await page.route(BATCH_PREFETCH_IMAGES, (route) =>
			fulfillJson(route, { results: [] }),
		);
		await page.route(GET_READ_TODAY_QUEUE, (route) =>
			fulfillJson(route, { items: [], cap: 7, readCountSince: 0 }),
		);
		await page.route(CONNECT_RPC_PATHS.resolveOgImages, async (route) => {
			const body = route.request().postDataJSON() as { feedIds?: string[] };
			await fulfillJson(
				route,
				buildResolveOgImagesResponse({ settled: body?.feedIds ?? [] }),
			);
		});
		await page.route(CONNECT_RPC_PATHS.fetchArticleContent, async (route) => {
			const body = route.request().postDataJSON() as { url?: string };
			const url = body?.url ?? "";
			const entry = ARTICLE_BODIES[url];
			await fulfillJson(route, {
				url,
				content: entry?.content ?? "<p>Fallback body.</p>",
				articleId: entry?.articleId ?? "",
			});
		});
	});

	test("hides prefetched cards read via Next when closing the overlay under Unread Only", async ({
		page,
	}) => {
		const prefetchedUrls: string[] = [];
		await page.route(CONNECT_RPC_PATHS.getAllFeeds, (route) =>
			fulfillJson(route, ALL_FEEDS_RESPONSE),
		);
		await page.route(CONNECT_RPC_PATHS.getUnreadFeeds, (route) =>
			fulfillJson(route, UNREAD_FEEDS_RESPONSE),
		);
		await page.route(CONNECT_RPC_PATHS.fetchArticleContent, async (route) => {
			const body = route.request().postDataJSON() as { url?: string };
			const url = body?.url ?? "";
			prefetchedUrls.push(url);
			const entry = ARTICLE_BODIES[url];
			await fulfillJson(route, {
				url,
				content: entry?.content ?? "<p>Fallback body.</p>",
				articleId: entry?.articleId ?? "",
			});
		});
		await page.route(CONNECT_RPC_PATHS.recordReadingEvents, async (route) => {
			const body = route.request().postDataJSON() as {
				events?: Array<{ sessionEnded?: { articleId?: string } }>;
			};
			const readArticleIds = (body.events ?? [])
				.map((e) => e.sessionEnded?.articleId)
				.filter((id): id is string => Boolean(id));
			await fulfillJson(route, {
				accepted: body.events?.length ?? 0,
				duplicates: 0,
				readArticleIds,
			});
		});

		await page.goto("./feeds/visual-preview");
		await expect(
			page.getByRole("button", { name: "Open Already Read Alpha" }),
		).toBeVisible();

		await page.getByRole("button", { name: "Unread", exact: true }).click();
		await expect(
			page.getByRole("button", { name: "Open Already Read Alpha" }),
		).toHaveCount(0);
		await expect(
			page.getByRole("button", { name: "Open Unread First" }),
		).toBeVisible();
		await expect(
			page.getByRole("button", { name: "Open Unread Prefetched Second" }),
		).toBeVisible();

		// Open Card 0 and wait for Card 1 (no initial articleId) to be prefetched.
		await page.getByRole("button", { name: "Open Unread First" }).click();
		const overlay = page.getByTestId("reader-overlay");
		await expect(overlay).toBeVisible();
		await expect(overlay.getByText("Full body of Unread First.")).toBeVisible();
		await expect
			.poll(() => prefetchedUrls.includes("https://example.com/unread-2"), {
				timeout: 5000,
			})
			.toBe(true);

		// Step Next into the prefetched card, then close the overlay.
		await overlay.getByTestId("reader-next-button").click();
		await expect(
			overlay.getByText("Full body of Unread Prefetched Second."),
		).toBeVisible();
		await overlay.getByTestId("reader-overlay-close").click();
		await expect(overlay).toBeHidden();

		await expect(
			page.getByRole("button", { name: "Unread", exact: true }),
		).toHaveAttribute("aria-pressed", "true");
		await expect(
			page.getByRole("button", { name: "Open Unread First" }),
		).toHaveCount(0);
		await expect(
			page.getByRole("button", { name: "Open Unread Prefetched Second" }),
		).toHaveCount(0);
		await expect(
			page.getByRole("button", { name: "Open Unread Third" }),
		).toBeVisible();
	});

	test("does not overwrite Unread Only grid when a slower initial GetAllFeeds resolves late", async ({
		page,
	}) => {
		const allFeedsGate = Promise.withResolvers<void>();

		await page.route(CONNECT_RPC_PATHS.getAllFeeds, async (route) => {
			await allFeedsGate.promise;
			await fulfillJson(route, ALL_FEEDS_RESPONSE);
		});
		await page.route(CONNECT_RPC_PATHS.getUnreadFeeds, (route) =>
			fulfillJson(route, UNREAD_FEEDS_RESPONSE),
		);

		const allFeedsResponse = page.waitForResponse((response) =>
			response.url().includes("GetAllFeeds"),
		);
		await page.goto("./feeds/visual-preview");
		await page.getByRole("button", { name: "Unread", exact: true }).click();
		await expect(
			page.getByRole("button", { name: "Open Unread First" }),
		).toBeVisible();

		allFeedsGate.resolve();
		const response = await allFeedsResponse;
		await response.finished();
		await page.evaluate(
			() =>
				new Promise<void>((resolve) => {
					requestAnimationFrame(() => requestAnimationFrame(() => resolve()));
				}),
		);

		await expect(
			page.getByRole("button", { name: "Unread", exact: true }),
		).toHaveAttribute("aria-pressed", "true");
		await expect(
			page.getByRole("button", { name: "Open Already Read Alpha" }),
		).toHaveCount(0);
		await expect(
			page.getByRole("button", { name: "Open Unread First" }),
		).toBeVisible();
	});
});
