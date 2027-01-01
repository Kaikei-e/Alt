import { beforeEach, describe, expect, it, vi } from "vitest";
import { page } from "vitest/browser";
import { render } from "vitest-browser-svelte";

const { pageState } = vi.hoisted(() => ({
	pageState: { data: {} as { absentStacks?: string[] } },
}));
vi.mock("$app/state", () => ({ page: pageState }));
vi.mock("$app/navigation", () => ({ goto: vi.fn(), refreshAll: vi.fn() }));

vi.mock("#lib/connect/reading-transport.js", async (importOriginal) => ({
	...(await importOriginal<
		typeof import("#lib/connect/reading-transport.js")
	>()),
	getReadingTransport: (keepalive = false) =>
		keepalive ? "keepalive-transport" : "client-transport",
}));

vi.mock("#lib/connect/reading.js", async (importOriginal) => {
	const actual =
		await importOriginal<typeof import("#lib/connect/reading.js")>();
	return {
		...actual,
		listThemes: vi.fn(),
	};
});

import { listThemes } from "#lib/connect/reading.js";
import { formatDate } from "#lib/ui/format.js";
import Page from "./+page.svelte";

async function settle(ms = 80) {
	await new Promise((resolve) => setTimeout(resolve, ms));
}

describe("/knowledge Themes list page", () => {
	beforeEach(() => {
		vi.clearAllMocks();
		pageState.data = {};
	});

	it("renders loading state initially", async () => {
		vi.mocked(listThemes).mockImplementation(() => new Promise(() => {}));

		await render(Page);

		await expect
			.element(page.getByTestId("themes-loading"))
			.toBeInTheDocument();
		await expect
			.element(page.getByRole("heading", { level: 1, name: "Themes" }))
			.toBeInTheDocument();
		await expect
			.element(page.getByText("Pages built only from articles you have read."))
			.toBeInTheDocument();
	});

	it("renders theme rows with links, meta line, status suffixes, and Knowledge Trail link", async () => {
		const date1 = new Date("2026-11-18T10:00:00.000Z");
		const date2 = new Date("2026-11-17T08:00:00.000Z");
		const date3 = new Date("2026-11-16T08:00:00.000Z");

		vi.mocked(listThemes).mockResolvedValueOnce([
			{
				themeId: "01938e82-7c00-7a7b-9b10-100000000001",
				title: "Compiler Toolchains",
				latestVersion: 2,
				articleCount: 3,
				updatedAt: date1,
				lastOpenedAt: null,
				lastOpenedVersion: 0,
			},
			{
				themeId: "01938e82-7c00-7a7b-9b10-100000000002",
				title: "Query Planners",
				latestVersion: 3,
				articleCount: 5,
				updatedAt: date2,
				lastOpenedAt: new Date("2026-11-16T12:00:00.000Z"),
				lastOpenedVersion: 1,
			},
			{
				themeId: "01938e82-7c00-7a7b-9b10-100000000003",
				title: "Storage Engines",
				latestVersion: 1,
				articleCount: 2,
				updatedAt: date3,
				lastOpenedAt: new Date("2026-11-16T09:00:00.000Z"),
				lastOpenedVersion: 1,
			},
		]);

		await render(Page);
		await settle();

		const rows = page.getByTestId("theme-row");
		expect(rows.elements()).toHaveLength(3);

		const firstLink = page.getByRole("link", { name: /Compiler Toolchains/i });
		await expect
			.element(firstLink)
			.toHaveAttribute(
				"href",
				"/knowledge/themes/01938e82-7c00-7a7b-9b10-100000000001",
			);
		await expect
			.element(firstLink)
			.toMatchTextContent(`3 articles · updated ${formatDate(date1)} · New`);

		const secondLink = page.getByRole("link", { name: /Query Planners/i });
		await expect
			.element(secondLink)
			.toHaveAttribute(
				"href",
				"/knowledge/themes/01938e82-7c00-7a7b-9b10-100000000002",
			);
		await expect
			.element(secondLink)
			.toMatchTextContent(
				`5 articles · updated ${formatDate(date2)} · Updated since you read it`,
			);

		const thirdLink = page.getByRole("link", { name: /Storage Engines/i });
		await expect
			.element(thirdLink)
			.toMatchTextContent(`2 articles · updated ${formatDate(date3)}`);
		await expect.element(thirdLink).not.toMatchTextContent("New");
		await expect
			.element(thirdLink)
			.not.toMatchTextContent("Updated since you read it");

		await expect
			.element(page.getByRole("link", { name: "Knowledge Trail" }))
			.not.toBeInTheDocument();
	});

	it("lists what changed first and marks it with a bold word", async () => {
		const theme = (n: number, latestVersion: number, opened: number) => ({
			themeId: `theme-${n}`,
			title: `分散システムのテーマ ${n}`,
			latestVersion,
			articleCount: 2,
			updatedAt: new Date(2026, 10, 20 - n),
			lastOpenedAt: null,
			lastOpenedVersion: opened,
		});
		vi.mocked(listThemes).mockResolvedValueOnce([
			theme(1, 1, 1),
			theme(2, 3, 1),
			theme(3, 1, 1),
			theme(4, 1, 0),
		]);
		const { container } = await render(Page);
		await settle();

		const titles = [
			...container.querySelectorAll('[data-testid="theme-row"] .t-row'),
		];
		expect(titles.map((el) => el.textContent?.trim())).toEqual([
			"分散システムのテーマ 2",
			"分散システムのテーマ 4",
			"分散システムのテーマ 1",
			"分散システムのテーマ 3",
		]);
		expect(titles[0]?.getAttribute("lang")).toBe("ja");
		expect(
			[...container.querySelectorAll('[data-testid="theme-row"] b')].map(
				(el) => el.textContent,
			),
		).toEqual(["Updated since you read it", "New"]);
	});

	it("links to the takeaway index from the page header", async () => {
		vi.mocked(listThemes).mockResolvedValue([]);
		await render(Page);
		await expect
			.element(page.getByRole("link", { name: "All takeaways" }))
			.toHaveAttribute("href", "/knowledge/takeaways");
	});

	it("renders empty state when no themes exist", async () => {
		vi.mocked(listThemes).mockResolvedValueOnce([]);

		await render(Page);
		await settle();

		expect(listThemes).toHaveBeenCalledWith("client-transport");
		await expect.element(page.getByTestId("themes-empty")).toBeInTheDocument();
		await expect
			.element(
				page.getByText(
					"No themes yet. A theme appears once you have read a few articles on the same subject.",
				),
			)
			.toBeInTheDocument();
	});

	it("renders error state and retries when Retry is clicked", async () => {
		vi.mocked(listThemes)
			.mockRejectedValueOnce(new Error("Service unavailable"))
			.mockResolvedValueOnce([
				{
					themeId: "01938e82-7c00-7a7b-9b10-100000000001",
					title: "Recovered Theme",
					latestVersion: 1,
					articleCount: 2,
					updatedAt: new Date("2026-11-18T10:00:00.000Z"),
					lastOpenedAt: null,
					lastOpenedVersion: 0,
				},
			]);

		await render(Page);
		await settle();

		await expect.element(page.getByTestId("themes-error")).toBeInTheDocument();
		const retryBtn = page.getByRole("button", { name: "Retry" });
		await retryBtn.click();
		await settle();

		await expect
			.element(page.getByRole("link", { name: /Recovered Theme/i }))
			.toBeInTheDocument();
	});

	it("does not promise themes from reading when the stack that builds them is absent", async () => {
		pageState.data = { absentStacks: ["recap"] };
		vi.mocked(listThemes).mockResolvedValueOnce([]);
		await render(Page);

		await expect.element(page.getByText("./bin/altctl up recap")).toBeVisible();
		expect(page.getByTestId("themes-empty").elements()).toHaveLength(0);
	});

	it("names Themes when the stack behind them is not set up", async () => {
		pageState.data = { absentStacks: ["recap"] };
		vi.mocked(listThemes).mockResolvedValueOnce([]);

		await render(Page);

		await expect
			.element(page.getByText("Themes are not set up on this server."))
			.toBeVisible();
	});
});
