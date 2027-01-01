import { Code, ConnectError } from "@connectrpc/connect";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { page, userEvent } from "vitest/browser";
import { render } from "vitest-browser-svelte";

vi.mock("$app/navigation", () => ({
	goto: vi.fn(),
}));

vi.mock("$app/state", async () => {
	const { SvelteURL } = await import("svelte/reactivity");
	return {
		page: { url: new SvelteURL("http://localhost/recap"), state: {} },
	};
});

vi.mock("#lib/connect/index.js", { spy: true });

import {
	getThreeDayRecap,
	type RecapSearchResultItem,
	searchRecaps,
} from "#lib/connect/index.js";
import { goto } from "$app/navigation";
import { page as appPage } from "$app/state";
import "../../layout.css";
import Page from "./+page.svelte";

const VIEWPORTS = [
	{ name: "desktop", width: 1280, height: 800 },
	{ name: "mobile", width: 393, height: 851 },
];

const RECAP = {
	jobId: "job-1",
	executedAt: "2026-04-07T06:00:00Z",
	windowStart: "2026-04-04T06:00:00Z",
	windowEnd: "2026-04-07T06:00:00Z",
	totalArticles: 12,
	genres: [
		{
			genre: "Technology",
			summary: "Compilers got faster.",
			topTerms: [],
			articleCount: 3,
			clusterCount: 1,
			evidenceLinks: [],
			bullets: [],
			references: [],
		},
	],
};

/** What `goto` moves; the app itself only ever reads it. */
const address = appPage.url as unknown as URL;

describe("Recap page", () => {
	beforeEach(() => {
		vi.mocked(getThreeDayRecap).mockReset();
		vi.mocked(searchRecaps).mockReset();
		address.href = "http://localhost/recap";
		vi.mocked(goto).mockImplementation(async (to) => {
			address.href = new URL(to, address).href;
		});
	});

	it.each(VIEWPORTS)(
		"says the request failed and loads the recap again on $name",
		async ({ width, height }) => {
			vi.mocked(getThreeDayRecap)
				.mockRejectedValueOnce(new ConnectError("upstream", Code.Internal))
				.mockResolvedValueOnce(RECAP);

			await page.viewport(width, height);
			await render(Page);

			await expect
				.element(page.getByText("Could not load the recap."))
				.toBeInTheDocument();
			expect(page.getByText("No recap yet.").elements()).toHaveLength(0);

			await page.getByRole("button", { name: "Retry" }).click();

			await expect
				.element(page.getByText("Compilers got faster.").first())
				.toBeInTheDocument();
			expect(
				page.getByText("Could not load the recap.").elements(),
			).toHaveLength(0);
		},
	);

	it("keeps the empty message when no recap job has finished yet", async () => {
		vi.mocked(getThreeDayRecap).mockRejectedValueOnce(
			new ConnectError("no recap", Code.NotFound),
		);

		await page.viewport(1280, 800);
		await render(Page);

		await expect.element(page.getByText("No recap yet.")).toBeInTheDocument();
		expect(page.getByText("Could not load the recap.").elements()).toHaveLength(
			0,
		);
		// This screen is the only way to the topic cards.
		await expect
			.element(page.getByRole("link", { name: "Topic Cards" }))
			.toHaveAttribute("href", "/recap/cards");
	});

	const found = (genre: string): RecapSearchResultItem => ({
		jobId: "job-1",
		genre,
		executedAt: "2026-04-07T06:00:00Z",
		windowDays: 3,
		summary: `What happened in ${genre}.`,
		topTerms: ["example"],
		bullets: [],
	});

	it.each(VIEWPORTS)(
		"shows what a link to a recap search found on $name",
		async ({ width, height }) => {
			address.href = "http://localhost/recap?q=compilers";
			vi.mocked(searchRecaps).mockResolvedValue([found("Technology")]);

			await page.viewport(width, height);
			await render(Page);

			await expect
				.element(page.getByText("What happened in Technology."))
				.toBeVisible();
			await expect.element(page.getByRole("textbox")).toHaveValue("compilers");
			expect(page.getByTestId("recap-skeleton-container").elements()).toEqual(
				[],
			);
			expect(getThreeDayRecap).not.toHaveBeenCalled();
		},
	);

	it.each(VIEWPORTS)(
		"keeps the search box while its words are deleted, and searches again, on $name",
		async ({ width, height }) => {
			address.href = "http://localhost/recap?q=compilers";
			vi.mocked(searchRecaps)
				.mockResolvedValueOnce([found("Technology")])
				.mockResolvedValueOnce([found("Science")]);
			await page.viewport(width, height);
			await render(Page);

			const box = page.getByRole("textbox");
			await box.fill("");
			await expect.element(box).toBeVisible();
			await box.fill("telescopes");
			await userEvent.keyboard("{Enter}");

			await expect
				.element(page.getByText("What happened in Science."))
				.toBeVisible();
			expect(
				vi.mocked(searchRecaps).mock.calls.map(([, words]) => words),
			).toEqual(["compilers", "telescopes"]);
			expect(address.search).toBe("?q=telescopes");
		},
	);

	it("asks again when the same words are sent after a failure", async () => {
		address.href = "http://localhost/recap?q=compilers";
		vi.mocked(searchRecaps)
			.mockRejectedValueOnce(new Error("The line dropped"))
			.mockResolvedValueOnce([found("Technology")]);
		await page.viewport(393, 851);
		await render(Page);
		await expect
			.element(page.getByText("Could not search recaps."))
			.toBeVisible();

		await page.getByRole("textbox").click();
		await userEvent.keyboard("{Enter}");
		await expect
			.element(page.getByText("What happened in Technology."))
			.toBeVisible();
	});

	it("keeps the latest recap search when an older answer arrives last", async () => {
		address.href = "http://localhost/recap?q=older";
		const older = Promise.withResolvers<RecapSearchResultItem[]>();
		vi.mocked(searchRecaps)
			.mockReturnValueOnce(older.promise)
			.mockResolvedValueOnce([found("Newer")]);
		await page.viewport(1280, 800);
		await render(Page);

		await page.getByRole("textbox").fill("newer");
		await userEvent.keyboard("{Enter}");
		await expect
			.element(page.getByText("What happened in Newer."))
			.toBeVisible();

		older.resolve([found("Older")]);
		await new Promise((resolve) => setTimeout(resolve, 200));
		await expect
			.element(page.getByText("What happened in Newer."))
			.toBeVisible();
		expect(page.getByText("What happened in Older.").elements()).toEqual([]);
	});

	it.each(VIEWPORTS)(
		"goes back to the latest recap from a search on $name",
		async ({ width, height }) => {
			address.href = "http://localhost/recap?q=compilers";
			vi.mocked(searchRecaps).mockResolvedValue([found("Technology")]);
			vi.mocked(getThreeDayRecap).mockResolvedValue(RECAP);
			await page.viewport(width, height);
			await render(Page);

			await page.getByRole("button", { name: "Back to latest" }).click();
			await expect
				.element(page.getByText("Compilers got faster.").first())
				.toBeVisible();
			expect(getThreeDayRecap).toHaveBeenCalledTimes(1);
			expect(address.search).toBe("");
		},
	);

	const TWO = {
		...RECAP,
		genres: [
			{
				...RECAP.genres[0],
				genre: "software_dev",
				summary: "コンパイラが速くなった\n要点のひとつ目。\n要点のふたつ目。",
				bullets: ["要点のひとつ目。", "要点のふたつ目。"],
			},
			{
				...RECAP.genres[0],
				genre: "science",
				summary: "高さの差を測り直した\n時計を二つ使った。",
				bullets: ["時計を二つ使った。"],
			},
		],
	} as typeof RECAP;

	const lead = () => page.getByRole("heading", { level: 2 }).first();

	it.each(VIEWPORTS)(
		"names the window and offers the ways onward on $name",
		async ({ width, height }) => {
			vi.mocked(getThreeDayRecap).mockResolvedValue(TWO);
			await page.viewport(width, height);
			await render(Page);

			await expect.element(lead()).toHaveTextContent("コンパイラが速くなった");
			await expect
				.element(page.getByRole("heading", { level: 1 }))
				.toHaveTextContent("3-Day Recap");
			await expect.element(page.getByText(/Apr 4.* – Apr 7/)).toBeVisible();
			await expect.element(page.getByText(/12 articles/)).toBeVisible();
			for (const [name, href] of [
				["Topic Cards", "/recap/cards"],
				["Search recaps", "/search"],
			] as const)
				await expect
					.element(page.getByRole("link", { name }))
					.toHaveAttribute("href", href);
		},
	);

	it("lists the other topics on a phone and leads with the one pressed", async () => {
		vi.mocked(getThreeDayRecap).mockResolvedValue(TWO);
		await page.viewport(393, 851);
		await render(Page);

		await page.getByRole("button", { name: /高さの差を測り直した/ }).click();

		await expect.element(lead()).toHaveTextContent("高さの差を測り直した");
		await expect.poll(() => document.activeElement?.tagName).toBe("H2");
		await expect
			.element(page.getByRole("button", { name: /コンパイラが速くなった/ }))
			.toBeVisible();
	});

	it("keeps the chosen topic when the screen is turned", async () => {
		vi.mocked(getThreeDayRecap).mockResolvedValue(TWO);
		await page.viewport(1280, 800);
		await render(Page);

		const chosen = page.getByRole("button", { name: /^Science/ });
		await chosen.click();
		await expect.element(chosen).toHaveAttribute("aria-current", "true");
		await expect.element(lead()).toHaveTextContent("高さの差を測り直した");

		await page.viewport(393, 851);
		await expect.element(lead()).toHaveTextContent("高さの差を測り直した");
		expect(getThreeDayRecap).toHaveBeenCalledTimes(1);
	});

	it.each(VIEWPORTS)(
		"opens on the genre the address names on $name",
		async ({ width, height }) => {
			address.href = "http://localhost/recap?genre=science";
			vi.mocked(getThreeDayRecap).mockResolvedValue(TWO);
			await page.viewport(width, height);
			await render(Page);

			await expect.element(lead()).toHaveTextContent("高さの差を測り直した");
		},
	);

	it("moves the focus to the recap when a retry brings it back", async () => {
		vi.mocked(getThreeDayRecap)
			.mockRejectedValueOnce(new ConnectError("upstream", Code.Internal))
			.mockResolvedValueOnce(TWO);
		await page.viewport(393, 851);
		await render(Page);

		await page.getByRole("button", { name: "Retry" }).click();

		await expect.poll(() => document.activeElement?.tagName).toBe("H2");
	});

	it("shows the recap when the phone is turned upright while it loads", async () => {
		const answer = Promise.withResolvers<typeof RECAP>();
		vi.mocked(getThreeDayRecap).mockReturnValueOnce(answer.promise);
		await page.viewport(1180, 820);
		await render(Page);
		await expect.element(page.getByRole("status")).toBeVisible();

		await page.viewport(393, 851);
		answer.resolve(RECAP);
		await expect
			.element(page.getByText("Compilers got faster.").first())
			.toBeVisible();
		expect(page.getByRole("status").elements()).toEqual([]);
	});

	it("tells apart the topics that share a name", async () => {
		const first = RECAP.genres[0] as (typeof RECAP.genres)[number];
		vi.mocked(getThreeDayRecap).mockResolvedValue({
			...RECAP,
			genres: [
				{
					...first,
					genre: "software_dev_001",
					summary: `${"A very long headline about compilers ".repeat(3)}\nA.`,
					articleCount: 12,
				},
				{ ...first, genre: "software_dev_002", summary: "Databases\nB." },
				{ ...first, genre: "science", summary: "Towers\nC." },
			],
		});
		await page.viewport(1280, 800);
		await render(Page);

		await expect
			.element(
				page.getByRole("button", {
					name: /^Software dev A very long headline/,
				}),
			)
			.toBeVisible();
		await expect
			.element(page.getByRole("button", { name: /^Software dev Databases/ }))
			.toBeVisible();
		await expect
			.element(page.getByRole("button", { name: /^Science/ }))
			.not.toHaveTextContent("Towers");
		for (const row of page
			.getByRole("button", { name: /article/ })
			.elements()) {
			const count = row.lastElementChild as HTMLElement;
			const line = Number.parseFloat(getComputedStyle(count).lineHeight);
			expect(count.getBoundingClientRect().height).toBeLessThan(line * 1.5);
		}
	});

	it("leaves the focus ring room inside the topic list", async () => {
		vi.mocked(getThreeDayRecap).mockResolvedValue(TWO);
		await page.viewport(1280, 800);
		await render(Page);

		const row = page.getByRole("button", { name: /^Science/ });
		await expect.element(row).toBeVisible();
		const button = row.element().getBoundingClientRect();
		const column = row.element().closest(".index")?.getBoundingClientRect();

		expect(button.left - (column?.left ?? 0)).toBeGreaterThanOrEqual(4);
		expect((column?.right ?? 0) - button.right).toBeGreaterThanOrEqual(4);
	});

	it.each(VIEWPORTS)(
		"moves the focus to the screen's name when a retry finds nothing on $name",
		async ({ width, height }) => {
			vi.mocked(getThreeDayRecap)
				.mockRejectedValueOnce(new ConnectError("upstream", Code.Internal))
				.mockRejectedValueOnce(new ConnectError("none", Code.NotFound));
			await page.viewport(width, height);
			await render(Page);

			await page.getByRole("button", { name: "Retry" }).click();

			await expect.element(page.getByText("No recap yet.")).toBeVisible();
			await expect.poll(() => document.activeElement?.tagName).toBe("H1");
		},
	);
});
