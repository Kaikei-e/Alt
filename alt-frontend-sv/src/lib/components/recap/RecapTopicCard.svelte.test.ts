import { beforeEach, describe, expect, it, vi } from "vitest";
import { page } from "vitest/browser";
import { render } from "vitest-browser-svelte";
import type { RecapCard } from "#lib/connect/recap.js";
import "../../../routes/layout.css";
import RecapTopicCard from "./RecapTopicCard.svelte";

const { openReaderOverlay } = vi.hoisted(() => ({
	openReaderOverlay: vi.fn(),
}));
vi.mock("#lib/reader/reader-overlay.svelte.js", () => ({ openReaderOverlay }));

function makeCard(overrides: Partial<RecapCard> = {}): RecapCard {
	return {
		id: "card-123",
		rank: 1,
		storyId: "story-456",
		continuesCardId: undefined,
		headlineJa: "大規模推論モデルの国内展開が加速",
		whatJa:
			"最新の推論モデルが国内クラウドで提供開始された。[1]多くの開発者が即座にテストを開始した。[2]",
		whyJa: "機密データ保護と低遅延運用の両立が期待される。[1]",
		genre: "Technology",
		sources: [
			{
				n: 1,
				feedId: "feed-1",
				url: "https://example.com/topic-1/1",
				host: "example.com",
				title: "国内オープンソースAIの動向 1",
				pubDate: "2026-09-22T08:00:00Z",
			},
			{
				n: 2,
				feedId: "feed-2",
				url: "https://example.jp/articles/1-2",
				host: "example.jp",
				title: "研究機関による評価基準の策定 1",
				pubDate: "2026-09-22T09:00:00Z",
			},
		],
		createdAt: "2026-09-22T17:05:00Z",
		...overrides,
	};
}

describe("RecapTopicCard", () => {
	beforeEach(() => {
		openReaderOverlay.mockReset();
	});

	it("renders rank, headline, what, why, genre, and sources", async () => {
		const card = makeCard();
		await render(RecapTopicCard, { props: { card } });

		await expect
			.element(page.getByText("大規模推論モデルの国内展開が加速"))
			.toBeInTheDocument();
		await expect
			.element(
				page.getByText("最新の推論モデルが国内クラウドで提供開始された。"),
			)
			.toBeInTheDocument();
		await expect
			.element(page.getByText("機密データ保護と低遅延運用の両立が期待される。"))
			.toBeInTheDocument();
		await expect
			.element(page.getByTestId("card-genre"))
			.toHaveTextContent("Technology");
		await expect.element(page.getByText("1 · Technology")).toBeVisible();

		await page
			.getByRole("button", { name: "国内オープンソースAIの動向 1" })
			.click();
		expect(openReaderOverlay).toHaveBeenCalledWith(
			expect.objectContaining({
				currentIndex: 0,
				items: [
					expect.objectContaining({ url: "https://example.com/topic-1/1" }),
					expect.objectContaining({
						url: "https://example.jp/articles/1-2",
					}),
				],
			}),
		);
	});

	it("omits why when whyJa is undefined or null", async () => {
		const card = makeCard({ whyJa: undefined });
		const { container } = await render(RecapTopicCard, { props: { card } });

		expect(container.querySelector('[data-testid="card-why"]')).toBeNull();
	});

	it("omits genre badge when genre is undefined or null", async () => {
		const card = makeCard({ genre: undefined });
		const { container } = await render(RecapTopicCard, { props: { card } });

		expect(container.querySelector('[data-testid="card-genre"]')).toBeNull();
	});

	it("renders Continues marker when continuesCardId is set", async () => {
		const card = makeCard({ continuesCardId: "card-prev-999" });
		await render(RecapTopicCard, { props: { card } });

		await expect.element(page.getByText("Continues")).toBeInTheDocument();
	});

	it("omits Continues marker when continuesCardId is not set", async () => {
		const card = makeCard({ continuesCardId: undefined });
		const { container } = await render(RecapTopicCard, { props: { card } });

		expect(
			container.querySelector('[data-testid="card-continues"]'),
		).toBeNull();
	});

	it("renders sources with accessible list semantics and host name", async () => {
		const card = makeCard();
		await render(RecapTopicCard, { props: { card } });

		await expect.element(page.getByText("example.com")).toBeInTheDocument();
		await expect.element(page.getByText("example.jp")).toBeInTheDocument();
	});

	it("keeps only the row the reader cannot take as an outside link", async () => {
		const card = makeCard({
			sources: [
				{
					n: 1,
					feedId: "feed-1",
					url: "https://example.com/safe-link",
					host: "example.com",
					title: "Safe Article Link",
				},
				{
					n: 2,
					feedId: "feed-2",
					url: "http://localhost/notes",
					host: "localhost",
					title: "Notes On This Machine",
				},
			],
		});
		await render(RecapTopicCard, { props: { card } });

		await expect
			.element(page.getByRole("button", { name: "Safe Article Link" }))
			.toBeVisible();
		const link = page.getByRole("link", { name: "Notes On This Machine" });
		expect(link.element().getAttribute("target")).toBe("_blank");
		expect(link.element().getAttribute("rel")).toContain("noopener");
		await page.getByRole("button", { name: "Safe Article Link" }).click();
		expect(openReaderOverlay).toHaveBeenCalledWith(
			expect.objectContaining({
				currentIndex: 0,
				items: [
					expect.objectContaining({ url: "https://example.com/safe-link" }),
				],
			}),
		);
	});

	it("rejects javascript: URL and renders source as plain text without anchor", async () => {
		const card = makeCard({
			sources: [
				{
					n: 1,
					feedId: "feed-1",
					url: "javascript:alert(1)",
					host: "example.com",
					title: "Malicious XSS Link",
				},
			],
		});
		const { container } = await render(RecapTopicCard, { props: { card } });

		// The only links left are the numbers that point within the card.
		expect(container.querySelector('a[href*="javascript"]')).toBeNull();
		expect(container.querySelector(".a-src a")).toBeNull();

		// But the source text is still visible as plain text
		await expect
			.element(page.getByText("Malicious XSS Link"))
			.toBeInTheDocument();
	});

	it("sorts sources in ascending order of n", async () => {
		const card = makeCard({
			sources: [
				{
					n: 3,
					feedId: "feed-3",
					url: "https://example.com/3",
					host: "example.com",
					title: "Third Source",
				},
				{
					n: 1,
					feedId: "feed-1",
					url: "https://example.com/1",
					host: "example.com",
					title: "First Source",
				},
				{
					n: 2,
					feedId: "feed-2",
					url: "https://example.com/2",
					host: "example.com",
					title: "Second Source",
				},
			],
		});
		const { container } = await render(RecapTopicCard, { props: { card } });

		const rows = [...container.querySelectorAll(".a-src > li")];
		expect(rows.map((row) => row.textContent?.replace(/\s+/g, " "))).toEqual([
			expect.stringContaining("First Source"),
			expect.stringContaining("Second Source"),
			expect.stringContaining("Third Source"),
		]);
	});

	it("turns the markers into numbers that go to their source", async () => {
		await render(RecapTopicCard, { props: { card: makeCard() } });

		await page.getByRole("link", { name: "Source 2" }).click();

		await expect
			.poll(() => document.activeElement?.textContent)
			.toBe("研究機関による評価基準の策定 1");
		expect(location.hash).toBe("");
	});

	it("is set apart by space and rules, with no box of its own", async () => {
		await render(RecapTopicCard, { props: { card: makeCard() } });

		const look = getComputedStyle(
			page.getByTestId("recap-topic-card").element(),
		);
		expect(look.borderLeftWidth).toBe("0px");
		expect(look.boxShadow).toBe("none");
		expect(look.borderRadius).toBe("0px");
	});
});
