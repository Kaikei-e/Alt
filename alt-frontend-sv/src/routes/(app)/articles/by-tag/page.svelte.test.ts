import { Code, ConnectError } from "@connectrpc/connect";
import { SvelteURL } from "svelte/reactivity";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { page } from "vitest/browser";
import { render } from "vitest-browser-svelte";
import type { TagTrailArticle } from "#lib/connect/index.js";
import { openReaderOverlay } from "#lib/reader/reader-overlay.svelte.js";
import { ReadingSurface } from "#lib/reading/reading-events.js";
import { assertDefined } from "#lib/test-utils/assert.js";

const { pageState } = vi.hoisted(() => {
	const value: { url: URL } = {
		url: new URL("http://localhost/articles/by-tag?tag=AI"),
	};
	return {
		pageState: {
			get url() {
				return value.url;
			},
			set url(next: URL) {
				value.url = next;
			},
		},
	};
});

vi.mock("$app/state", () => ({ page: pageState }));

const { fetchArticlesByTagMock, createClientTransportMock } = vi.hoisted(
	() => ({
		fetchArticlesByTagMock: vi.fn(),
		createClientTransportMock: vi.fn(() => ({})),
	}),
);

vi.mock("#lib/connect/index.js", async (importOriginal) => {
	const actual = await importOriginal<typeof import("#lib/connect/index.js")>();
	return {
		...actual,
		createClientTransport: createClientTransportMock,
		fetchArticlesByTag: fetchArticlesByTagMock,
	};
});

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
import "../../../layout.css";

const PORTRAIT = { width: 820, height: 1180 };
const LANDSCAPE = { width: 1180, height: 820 };

const ARTICLES: TagTrailArticle[] = [
	{
		id: "art-1",
		title: "AI Trends in 2026",
		link: "https://example.com/ai-trends",
		publishedAt: "2026-04-01T12:00:00Z",
		feedTitle: "TechBlog",
	},
	{
		id: "art-2",
		title: "Systems Engineering for LLMs",
		link: "https://example.com/systems-llm",
		publishedAt: "2026-04-02T12:00:00Z",
		feedTitle: "Systems Weekly",
	},
];

async function settle(ms = 250) {
	await new Promise((resolve) => setTimeout(resolve, ms));
}

describe("/articles/by-tag page", () => {
	beforeEach(() => {
		vi.mocked(openReaderOverlay).mockReset();
		pageState.url = new URL("http://localhost/articles/by-tag?tag=AI");
		fetchArticlesByTagMock.mockReset();
		fetchArticlesByTagMock.mockResolvedValue({
			articles: ARTICLES,
			nextCursor: null,
			hasMore: false,
		});
	});

	it("shows no-tag guidance when ?tag= query param is missing", async () => {
		pageState.url = new URL("http://localhost/articles/by-tag");
		await page.viewport(LANDSCAPE.width, LANDSCAPE.height);
		await render(Page);
		await settle(150);

		await expect
			.element(page.getByText(/no tag specified/i))
			.toBeInTheDocument();
		expect(fetchArticlesByTagMock).not.toHaveBeenCalled();
	});

	it("heads the list with the tag, a way back and a count", async () => {
		await render(Page);

		await expect
			.element(page.getByRole("heading", { level: 1, name: "AI" }))
			.toBeVisible();
		await expect
			.element(page.getByRole("link", { name: "Tag Trail" }))
			.toHaveAttribute("href", "/feeds/tag-trail");
		await expect.element(page.getByText("2 articles")).toBeVisible();
		await expect.element(page.getByText("TechBlog")).toBeVisible();
	});

	it("rules off the list under the tag, and names where a tag comes from", async () => {
		await render(Page);

		await expect.element(page.getByTestId("article-list")).toBeVisible();
		const list = document.querySelector('[data-testid="article-list"]');
		expect(getComputedStyle(list as Element).borderTopStyle).toBe("solid");

		pageState.url = new URL("http://localhost/articles/by-tag");
		await render(Page);
		await expect
			.element(page.getByText("Pick a tag in Search to see its articles."))
			.toBeInTheDocument();
	});

	it("never hands an unsafe address to a link or to the reader", async () => {
		fetchArticlesByTagMock.mockResolvedValueOnce({
			articles: [
				{ ...ARTICLES[0], id: "js", link: "javascript:alert(1)" },
				{ ...ARTICLES[1], id: "data", link: "data:text/html,x" },
			],
			nextCursor: null,
			hasMore: false,
		});
		const { container } = await render(Page);

		await page.getByTestId("tag-article-js").click();

		expect(container.querySelector('a[href^="javascript:"]')).toBeNull();
		expect(container.querySelector('a[href^="data:"]')).toBeNull();
		const items = vi.mocked(openReaderOverlay).mock.calls[0]?.[0].items;
		expect(items?.map((item) => item.url)).toEqual(["", ""]);
	});

	it("preserves loaded articles without re-fetching across 820x1180 <-> 1180x820 viewport rotation", async () => {
		await page.viewport(PORTRAIT.width, PORTRAIT.height);
		await render(Page);
		await settle(350);

		await expect
			.element(page.getByTestId("tag-article-art-1"))
			.toBeInTheDocument();
		await expect
			.element(page.getByTestId("tag-article-art-2"))
			.toBeInTheDocument();
		expect(fetchArticlesByTagMock).toHaveBeenCalledTimes(1);

		await page.viewport(LANDSCAPE.width, LANDSCAPE.height);
		await settle(350);

		await expect
			.element(page.getByTestId("tag-article-art-1"))
			.toBeInTheDocument();
		await expect
			.element(page.getByTestId("tag-article-art-2"))
			.toBeInTheDocument();
		expect(fetchArticlesByTagMock).toHaveBeenCalledTimes(1);

		await page.viewport(PORTRAIT.width, PORTRAIT.height);
		await settle(350);

		await expect
			.element(page.getByTestId("tag-article-art-1"))
			.toBeInTheDocument();
		await expect
			.element(page.getByTestId("tag-article-art-2"))
			.toBeInTheDocument();
		expect(fetchArticlesByTagMock).toHaveBeenCalledTimes(1);
	});

	it("opens the reader over the list when a row is pressed", async () => {
		await page.viewport(PORTRAIT.width, PORTRAIT.height);
		await render(Page);

		await page.getByTestId("tag-article-art-2").click();

		expect(openReaderOverlay).toHaveBeenCalledTimes(1);
		const ctx = vi.mocked(openReaderOverlay).mock.calls[0]?.[0];
		expect(ctx?.surface).toBe(ReadingSurface.OTHER);
		expect(ctx?.currentIndex).toBe(1);
		expect(ctx?.items).toHaveLength(ARTICLES.length);
		expect(ctx?.items?.[1]?.url).toBe(assertDefined(ARTICLES[1]).link);
	});

	it("keeps the focus in the list when the last page takes Load more away", async () => {
		fetchArticlesByTagMock
			.mockReset()
			.mockResolvedValueOnce(answer("First page", "cursor-2"))
			.mockResolvedValueOnce(answer("Second page"));
		await render(Page);

		await page.getByRole("button", { name: "Load more" }).click();

		await expect
			.poll(() => document.activeElement?.textContent)
			.toContain("Second page");
	});

	const answer = (title: string, nextCursor: string | null = null) => ({
		articles: [
			{ ...assertDefined(ARTICLES[0]), id: `art-${title}`, title },
		] satisfies TagTrailArticle[],
		nextCursor,
		hasMore: nextCursor !== null,
	});

	for (const viewport of [PORTRAIT, { width: 1280, height: 800 }]) {
		it(`keeps the articles on screen when the next page fails, at ${viewport.width}px`, async () => {
			fetchArticlesByTagMock
				.mockReset()
				.mockResolvedValueOnce(answer("First page", "cursor-2"))
				.mockRejectedValueOnce(new Error("The line dropped"))
				.mockResolvedValueOnce(answer("Second page"));
			await page.viewport(viewport.width, viewport.height);
			await render(Page);

			await page.getByRole("button", { name: "Load more" }).click();

			await expect
				.element(page.getByRole("alert"))
				.toMatchTextContent("Could not load more.");
			await expect.element(page.getByText("First page")).toBeVisible();

			await page.getByRole("button", { name: "Retry" }).click();
			await expect.element(page.getByText("Second page")).toBeVisible();
			await expect.element(page.getByText("First page")).toBeVisible();
			expect(fetchArticlesByTagMock.mock.calls[2]?.[3]).toBe("cursor-2");
			await expect.element(page.getByRole("alert")).not.toBeInTheDocument();
		});

		it(`asks again for the first page on Retry, at ${viewport.width}px`, async () => {
			fetchArticlesByTagMock
				.mockReset()
				.mockRejectedValueOnce(
					new ConnectError("The line dropped", Code.Unavailable),
				)
				.mockResolvedValueOnce(answer("First page"));
			await page.viewport(viewport.width, viewport.height);
			await render(Page);

			await expect
				.element(page.getByRole("alert"))
				.toMatchTextContent(/Could not load articles\.\s*The line dropped/);
			await page.getByRole("button", { name: "Retry" }).click();
			await expect.element(page.getByText("First page")).toBeVisible();
		});
	}

	it("drops an answer about the tag the reader has left", async () => {
		const url = new SvelteURL("http://localhost/articles/by-tag?tag=slow");
		pageState.url = url;
		const slow = Promise.withResolvers<ReturnType<typeof answer>>();
		fetchArticlesByTagMock
			.mockReset()
			.mockReturnValueOnce(slow.promise)
			.mockResolvedValueOnce(answer("About quick"));
		await page.viewport(PORTRAIT.width, PORTRAIT.height);
		await render(Page);
		await expect.poll(() => fetchArticlesByTagMock.mock.calls.length).toBe(1);

		url.searchParams.set("tag", "quick");
		await expect.element(page.getByText("About quick")).toBeVisible();

		slow.resolve(answer("About slow"));
		await settle();
		await expect.element(page.getByText("About quick")).toBeVisible();
		await expect.element(page.getByText("About slow")).not.toBeInTheDocument();
	});
});
