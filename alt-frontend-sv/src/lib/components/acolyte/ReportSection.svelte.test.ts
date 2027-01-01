import { beforeEach, describe, expect, it, vi } from "vitest";
import { page } from "vitest/browser";
import { render } from "vitest-browser-svelte";
import "../../../routes/layout.css";

const openReaderOverlay = vi.hoisted(() => vi.fn());
vi.mock("#lib/reader/reader-overlay.svelte.js", () => ({ openReaderOverlay }));

import ReportSection from "./ReportSection.svelte";

const ARTICLE = "01938e82-7c00-7a7b-9b10-200000000001";
const QUOTE = "Line three doubled its output in the spring.";

const section = {
	sectionKey: "executive_summary",
	currentVersion: 2,
	displayOrder: 1,
	body: "Output doubled [S1].\n\n---\nSources:\n- [S1] Factory output report (https://factory.example/output)",
	citationsJson: JSON.stringify([
		{
			claim_id: "c-1",
			source_type: "article",
			source_id: ARTICLE,
			quote: QUOTE,
			short_id: "S1",
			title: "Factory output report",
			url: "https://factory.example/output",
			published_at: "2025-12-03T00:00:00Z",
		},
	]),
};

const props = {
	section,
	rerunning: false,
	locked: false,
	onrerun: vi.fn(),
};

describe("ReportSection", () => {
	beforeEach(() => vi.clearAllMocks());

	it("names the section in words and numbers the text after its sources", async () => {
		await render(ReportSection, { props });

		await expect
			.element(page.getByRole("heading", { level: 2 }).first())
			.toHaveTextContent("Executive summary");
		const cite = page.getByRole("link", { name: "Source 1" });
		await expect.element(cite).toHaveAttribute("href", "#source-1");
		expect(page.getByText("Sources:").elements()).toHaveLength(0);
		await expect
			.element(page.getByRole("listitem"))
			.toMatchTextContent(/factory\.example · Dec 3, 2025/);
		await expect.element(page.getByText(QUOTE)).toBeVisible();
	});

	it("opens a cited article over the report, and the original apart", async () => {
		await render(ReportSection, { props });

		const title = page.getByRole("link", { name: "Factory output report" });
		await expect.element(title).toHaveAttribute("href", `/articles/${ARTICLE}`);
		expect(
			title.element().getBoundingClientRect().height,
		).toBeGreaterThanOrEqual(44);
		await title.click();
		expect(openReaderOverlay).toHaveBeenCalledWith(
			expect.objectContaining({
				items: [
					expect.objectContaining({
						articleId: ARTICLE,
						url: "https://factory.example/output",
					}),
				],
				currentIndex: 0,
			}),
		);
		const original = page.getByRole("link", { name: "Original" });
		await expect.element(original).toHaveAttribute("target", "_blank");
		await expect
			.element(original)
			.toHaveAttribute("rel", "noopener noreferrer");
	});

	it("goes to a source from its number without adding to the history", async () => {
		await render(ReportSection, { props });
		const before = history.length;

		await page.getByRole("link", { name: "Source 1" }).click();

		await expect.element(page.getByRole("listitem")).toHaveFocus();
		expect(history.length).toBe(before);
		expect(location.hash).toBe("");
	});

	it("asks for a rerun, and says so while it runs", async () => {
		const view = await render(ReportSection, { props });
		await page.getByRole("button", { name: "Rerun this section" }).click();
		expect(props.onrerun).toHaveBeenCalledTimes(1);

		await view.rerender({ rerunning: true, locked: true });
		const busy = page.getByRole("button", { name: "Rerunning…" });
		await expect.element(busy).toBeDisabled();
	});

	it("says a section is still to be written", async () => {
		await render(ReportSection, {
			props: { ...props, section: { ...section, body: "" } },
		});
		await expect
			.element(page.getByText("This section has not been written yet."))
			.toBeVisible();
	});

	const OLD = {
		...section,
		body: "Output doubled [S1].",
		citationsJson: JSON.stringify([
			{
				claim_id: "overview-1",
				source_type: "article",
				source_id: ARTICLE,
				quote: QUOTE,
			},
		]),
	};

	it("gives an old report no numbers, and no made-up title to the article it opens", async () => {
		await render(ReportSection, { props: { ...props, section: OLD } });

		const row = page.getByRole("listitem");
		await expect.element(row).toBeVisible();
		expect(row.element().id).toBe("");
		expect(row.element().querySelector(".a-src__n")?.textContent).toBe("");
		await row.getByRole("link", { name: "Open article" }).click();

		const item = openReaderOverlay.mock.calls[0]?.[0].items[0];
		expect(item.articleId).toBe(ARTICLE);
		expect(item.title).toBeUndefined();
	});

	it("sets each number beside its title, with no rule over the section's name", async () => {
		await render(ReportSection, { props });

		const title = page.getByRole("link", { name: "Factory output report" });
		await expect.element(title).toBeVisible();
		const text = document.createRange();
		text.selectNodeContents(title.element());
		const number = page
			.getByRole("listitem")
			.element()
			.querySelector(".a-src__n") as HTMLElement;
		expect(
			Math.abs(
				text.getBoundingClientRect().top - number.getBoundingClientRect().top,
			),
		).toBeLessThan(6);
		const named = page
			.getByRole("region", { name: "Executive summary" })
			.element();
		expect(getComputedStyle(named).borderTopWidth).toBe("0px");
	});

	it("lists two untitled sources that share their stand-in name", async () => {
		const untitled = (n: number) => ({
			claim_id: `c-${n}`,
			source_type: "article",
			source_id: `not-an-id-${n}`,
			quote: `Quote ${n}.`,
		});
		await render(ReportSection, {
			props: {
				...props,
				section: {
					...section,
					body: "Text.",
					citationsJson: JSON.stringify(
						[1, 2].map((n) => ({ ...untitled(n), title: "Same name" })),
					),
				},
			},
		});

		await expect.element(page.getByRole("listitem").nth(1)).toBeVisible();
	});

	it("keeps long unbroken titles and quotes inside the screen", async () => {
		const long = "x".repeat(300);
		await render(ReportSection, {
			props: {
				...props,
				section: {
					...section,
					body: "Text.",
					citationsJson: JSON.stringify([
						{
							claim_id: "c-1",
							source_type: "memo",
							source_id: long,
							quote: long,
						},
					]),
				},
			},
		});
		await expect.element(page.getByRole("listitem")).toBeVisible();
		expect(document.documentElement.scrollWidth).toBeLessThanOrEqual(
			window.innerWidth,
		);
	});
});
