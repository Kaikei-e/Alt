import { create } from "@bufbuild/protobuf";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { page } from "vitest/browser";
import { render } from "vitest-browser-svelte";

const { pageState } = vi.hoisted(() => ({
	pageState: {
		url: new URL("http://localhost/recap/morning-letter"),
		data: {} as Record<string, unknown>,
	},
}));

vi.mock("$app/state", () => ({ page: pageState }));
vi.mock("$app/navigation", () => ({ goto: vi.fn() }));
vi.mock("#lib/connect/index.js", { spy: true });

import {
	getLatestLetter,
	getLetterByDate,
	getLetterEnrichment,
	getLetterSources,
	regenerateLatestLetter,
} from "#lib/connect/index.js";
import {
	MorningLetterBodySchema,
	MorningLetterBulletEnrichmentSchema,
	MorningLetterDocumentSchema,
} from "#lib/gen/alt/morning_letter/v2/morning_letter_pb.js";
import Page from "./+page.svelte";

const VIEWPORTS = [
	{ name: "desktop", width: 1280, height: 800 },
	{ name: "mobile", width: 393, height: 851 },
];

function letterFor(targetDate: string, lead: string) {
	return create(MorningLetterDocumentSchema, {
		id: `letter-${targetDate}`,
		targetDate,
		body: create(MorningLetterBodySchema, { lead }),
	});
}

const LETTER = letterFor("2026-04-07", "Compilers got faster.");

describe("Morning Letter page when a request fails", () => {
	beforeEach(async () => {
		await page.viewport(1280, 800);
		pageState.data = { letter: null, requestedDate: null };
		for (const rpc of [
			getLatestLetter,
			getLetterByDate,
			getLetterEnrichment,
			getLetterSources,
			regenerateLatestLetter,
		]) {
			vi.mocked(rpc).mockReset();
		}
		vi.mocked(getLetterSources).mockResolvedValue([]);
		vi.mocked(getLetterEnrichment).mockResolvedValue([]);
	});

	it.each(VIEWPORTS)(
		"says the letter could not be loaded and loads it again on $name",
		async ({ width, height }) => {
			await page.viewport(width, height);
			pageState.data = { letter: null, requestedDate: null, error: true };
			vi.mocked(getLatestLetter).mockResolvedValueOnce(LETTER);

			await render(Page);

			await expect
				.element(page.getByText("Could not load the Morning Letter."))
				.toBeInTheDocument();
			expect(
				page.getByText("Today's letter is not written yet.").elements(),
			).toHaveLength(0);
			expect(getLatestLetter).not.toHaveBeenCalled();

			await page.getByRole("button", { name: "Retry" }).click();

			await expect
				.element(page.getByText("Compilers got faster."))
				.toBeInTheDocument();
		},
	);

	it("keeps the empty screen when there is no letter yet", async () => {
		await render(Page);

		await expect
			.element(page.getByText("Today's letter is not written yet."))
			.toBeInTheDocument();
		expect(getLatestLetter).not.toHaveBeenCalled();
	});

	it("loads the requested date again instead of the latest letter", async () => {
		pageState.data = {
			letter: null,
			requestedDate: "2026-04-03",
			error: true,
		};
		vi.mocked(getLatestLetter).mockResolvedValue(LETTER);
		vi.mocked(getLetterByDate).mockResolvedValue(
			letterFor("2026-04-03", "Databases got smaller."),
		);

		await render(Page);
		await page.getByRole("button", { name: "Retry" }).click();

		await expect
			.element(page.getByText("Databases got smaller."))
			.toBeInTheDocument();
	});

	it("says the letter could not be generated", async () => {
		vi.mocked(regenerateLatestLetter).mockRejectedValueOnce(
			new Error("upstream"),
		);

		await render(Page);
		await page.getByRole("button", { name: "Write it now" }).click();

		await expect
			.element(page.getByRole("alert"))
			.toHaveTextContent("Could not generate the letter. Please try again.");
	});

	it("says sources could not be loaded and loads them again", async () => {
		pageState.data = { letter: LETTER, requestedDate: null };
		vi.mocked(getLetterSources)
			.mockRejectedValueOnce(new Error("upstream"))
			.mockResolvedValueOnce([]);

		await render(Page);

		const notice = page
			.getByRole("alert")
			.filter({ hasText: "Could not load sources." });
		await expect.element(notice).toBeInTheDocument();

		await notice.getByRole("button", { name: "Retry" }).click();

		await expect.element(notice).not.toBeInTheDocument();
		expect(getLetterSources).toHaveBeenCalledTimes(2);
	});

	it("says related stories could not be loaded and loads them again", async () => {
		pageState.data = { letter: LETTER, requestedDate: null };
		vi.mocked(getLetterEnrichment)
			.mockRejectedValueOnce(new Error("upstream"))
			.mockResolvedValueOnce([
				create(MorningLetterBulletEnrichmentSchema, {
					articleId: "article-1",
					articleTitle: "How the linker works",
				}),
			]);

		await render(Page);

		const notice = page
			.getByRole("alert")
			.filter({ hasText: "Could not load related stories." });
		await expect.element(notice).toBeInTheDocument();

		await notice.getByRole("button", { name: "Retry" }).click();

		await expect
			.element(page.getByText("How the linker works").first())
			.toBeInTheDocument();
		await expect.element(notice).not.toBeInTheDocument();
	});

	it("stays quiet when the letter has no sources and no related stories", async () => {
		pageState.data = { letter: LETTER, requestedDate: null };

		await render(Page);

		await expect
			.element(page.getByText("Compilers got faster."))
			.toBeInTheDocument();
		await vi.waitFor(() => expect(getLetterEnrichment).toHaveBeenCalled());
		expect(page.getByRole("alert").elements()).toHaveLength(0);
	});

	it("offers the other ways in while there is no letter", async () => {
		await render(Page);

		await expect
			.element(page.getByRole("link", { name: "3-Day Recap" }))
			.toHaveAttribute("href", "/recap");
		await expect
			.element(page.getByRole("link", { name: "Today" }))
			.toHaveAttribute("href", "/today");
	});

	it("keeps the focus in reach when a retry brings the letter", async () => {
		pageState.data = { letter: null, requestedDate: null, error: true };
		vi.mocked(getLatestLetter).mockResolvedValueOnce(LETTER);

		await render(Page);
		await page.getByRole("button", { name: "Retry" }).click();

		await expect
			.element(page.getByText("Compilers got faster."))
			.toBeInTheDocument();
		await expect.poll(() => document.activeElement?.tagName).toBe("H1");
	});

	it("keeps the focus in the sources when they are asked for again", async () => {
		pageState.data = { letter: LETTER, requestedDate: null };
		vi.mocked(getLetterSources)
			.mockRejectedValueOnce(new Error("upstream"))
			.mockResolvedValueOnce([]);

		await render(Page);
		await page.getByRole("button", { name: "Retry" }).click();

		await expect
			.poll(() => document.activeElement?.textContent)
			.toBe("Sources");
	});

	it("offers today's letter, and nothing else, under a date that has none", async () => {
		pageState.data = { letter: null, requestedDate: "2026-04-03" };

		await render(Page);

		await expect
			.element(page.getByRole("button", { name: "Write today's letter" }))
			.toBeVisible();
		expect(page.getByText("While you wait").elements()).toEqual([]);
		expect(page.getByRole("textbox").elements()).toEqual([]);
	});

	it("asks about a letter only where there is one", async () => {
		await render(Page);

		await expect
			.element(page.getByText("Today's letter is not written yet."))
			.toBeInTheDocument();
		expect(page.getByRole("textbox").elements()).toEqual([]);
	});
});
