import { describe, expect, it, vi } from "vitest";
import { page } from "vitest/browser";
import { render } from "vitest-browser-svelte";
import type { AcolyteSection } from "#lib/connect/acolyte.js";
import { MOCK_REPORT, MOCK_SECTIONS, MOCK_VERSIONS } from "./acolyte-fixtures";
import MobileAcolyteDetail from "./MobileAcolyteDetail.svelte";

describe("MobileAcolyteDetail", () => {
	const baseProps = {
		report: MOCK_REPORT,
		sections: MOCK_SECTIONS,
		versions: MOCK_VERSIONS,
		loading: false,
		error: null,
		generating: false,
		rerunningKey: null,
		pendingUpdate: false,
		runStatus: null,
		confirmingDelete: false,
		deleting: false,
		onGenerate: vi.fn(),
		onRerun: vi.fn(),
		onRefresh: vi.fn(),
		onDismissUpdate: vi.fn(),
		onRequestDelete: vi.fn(),
		onConfirmDelete: vi.fn(),
		onCancelDelete: vi.fn(),
	};

	it("renders report title", async () => {
		await render(MobileAcolyteDetail, { props: baseProps });

		await expect
			.element(page.getByText("AI Semiconductor Supply Chain Analysis"))
			.toBeInTheDocument();
	});

	it("renders report type and date", async () => {
		await render(MobileAcolyteDetail, { props: baseProps });

		await expect
			.element(page.getByText(/weekly briefing/i))
			.toBeInTheDocument();
	});

	it("renders edition badge", async () => {
		await render(MobileAcolyteDetail, { props: baseProps });

		await expect.element(page.getByText("Edition 2")).toBeInTheDocument();
	});

	it("renders back link to /acolyte", async () => {
		await render(MobileAcolyteDetail, { props: baseProps });

		const link = page.getByRole("link", { name: /all reports/i });
		await expect.element(link).toHaveAttribute("href", "/acolyte");
	});

	it("renders section tabs", async () => {
		await render(MobileAcolyteDetail, { props: baseProps });

		// Scope to the tab itself. An unscoped getByText("overview") resolves to
		// three elements — the tab label, the active section's <h2>, and the
		// markdown body's own "## Overview" heading — so it is both a strict
		// mode violation and a weak assertion: it would pass with no tabs
		// rendered at all.
		await expect
			.element(page.getByTestId("section-tab-overview").getByText("overview"))
			.toBeInTheDocument();
		await expect
			.element(
				page
					.getByTestId("section-tab-market_trends")
					.getByText("market trends"),
			)
			.toBeInTheDocument();
	});

	it("renders Generate button", async () => {
		await render(MobileAcolyteDetail, { props: baseProps });

		await expect
			.element(page.getByRole("button", { name: /generate/i }))
			.toBeInTheDocument();
	});

	it("renders History button", async () => {
		await render(MobileAcolyteDetail, { props: baseProps });

		await expect
			.element(page.getByRole("button", { name: /history/i }))
			.toBeInTheDocument();
	});

	it("shows loading state", async () => {
		await render(MobileAcolyteDetail, {
			props: { ...baseProps, report: null, loading: true },
		});

		await expect
			.element(page.getByTestId("detail-loading"))
			.toBeInTheDocument();
	});

	it("shows error state", async () => {
		await render(MobileAcolyteDetail, {
			props: { ...baseProps, report: null, error: "Not found" },
		});

		await expect.element(page.getByText("Not found")).toBeInTheDocument();
	});

	it("shows empty body when no sections", async () => {
		await render(MobileAcolyteDetail, {
			props: { ...baseProps, sections: [] },
		});

		await expect.element(page.getByText(/no content yet/i)).toBeInTheDocument();
	});

	it("renders Rerun button for active section", async () => {
		await render(MobileAcolyteDetail, { props: baseProps });

		await expect
			.element(page.getByRole("button", { name: /rerun/i }))
			.toBeInTheDocument();
	});

	it("Generate button is disabled when generating is true", async () => {
		await render(MobileAcolyteDetail, {
			props: { ...baseProps, generating: true },
		});

		const btn = page.getByRole("button", { name: /generat/i });
		await expect.element(btn).toBeDisabled();
	});

	it("Generate button is enabled when generating is false", async () => {
		await render(MobileAcolyteDetail, {
			props: { ...baseProps, generating: false },
		});

		const btn = page.getByRole("button", { name: /generate/i });
		await expect.element(btn).not.toBeDisabled();
	});

	it("Generate button shows 'Generating…' text when generating", async () => {
		await render(MobileAcolyteDetail, {
			props: { ...baseProps, generating: true },
		});

		await expect
			.element(page.getByText("Generating\u2026"))
			.toBeInTheDocument();
	});

	describe("citation overflow on narrow viewports", () => {
		const LONG_TITLE = "example.com/".padEnd(200, "x");
		const LONG_CITATION_SECTIONS: AcolyteSection[] = [
			{
				sectionKey: "executive_summary",
				currentVersion: 1,
				displayOrder: 1,
				body: "Body text.",
				citationsJson: JSON.stringify([
					{
						claim_id: "executive_summary-accepted-1",
						source_type: "article",
						source_id: "936a9156-a70b-48ee-9efa-a8c6f4d4a538",
						title: LONG_TITLE,
						quote:
							'<p><img src="https://imgu.web.nhk/news/u/news/html/20260317/K10015077511_2603170417_0317045358_01_02.jpg" alt="K10015077">',
					},
				]),
			},
		];

		it("wraps a long title without breaks instead of overflowing horizontally", async () => {
			await render(MobileAcolyteDetail, {
				props: { ...baseProps, sections: LONG_CITATION_SECTIONS },
			});

			const locator = page.getByText(LONG_TITLE);
			await expect.element(locator).toBeInTheDocument();
			const el = locator.element() as HTMLElement;
			const styles = window.getComputedStyle(el);
			const allowsBreak =
				styles.overflowWrap === "anywhere" ||
				styles.wordBreak === "break-all" ||
				styles.wordBreak === "break-word";
			expect(allowsBreak).toBe(true);
		});

		it("wraps long quote strings that contain raw URLs without breaks", async () => {
			await render(MobileAcolyteDetail, {
				props: { ...baseProps, sections: LONG_CITATION_SECTIONS },
			});

			const locator = page.getByText(/imgu\.web\.nhk/);
			await expect.element(locator).toBeInTheDocument();
			const el = locator.element() as HTMLElement;
			const styles = window.getComputedStyle(el);
			const allowsBreak =
				styles.overflowWrap === "anywhere" ||
				styles.wordBreak === "break-all" ||
				styles.wordBreak === "break-word";
			expect(allowsBreak).toBe(true);
		});

		it("constrains each source list item to the viewport width", async () => {
			await render(MobileAcolyteDetail, {
				props: { ...baseProps, sections: LONG_CITATION_SECTIONS },
			});

			const locator = page.getByText(LONG_TITLE);
			const span = locator.element() as HTMLElement;
			const li = span.closest("li") as HTMLElement;
			expect(li).not.toBeNull();
			// min-width: 0 is the escape hatch that lets a flex child shrink
			// below its content; without it long tokens blow out the parent.
			expect(window.getComputedStyle(li).minWidth).toBe("0px");
		});
	});

	it("renders multiple citations sharing the same claim_id and source_id", async () => {
		const duplicateKeySections: AcolyteSection[] = [
			{
				sectionKey: "executive_summary",
				currentVersion: 1,
				displayOrder: 1,
				body: "Body text.",
				citationsJson: JSON.stringify([
					{
						claim_id: "executive_summary-1",
						source_type: "article",
						source_id: "936a9156-a70b-48ee-9efa-a8c6f4d4a538",
						quote: "First supporting quote from the same article.",
						offset_start: -1,
						offset_end: -1,
					},
					{
						claim_id: "executive_summary-1",
						source_type: "article",
						source_id: "936a9156-a70b-48ee-9efa-a8c6f4d4a538",
						quote: "Second supporting quote from the same article.",
						offset_start: -1,
						offset_end: -1,
					},
				]),
			},
		];

		await render(MobileAcolyteDetail, {
			props: { ...baseProps, sections: duplicateKeySections },
		});

		await expect
			.element(page.getByText(/First supporting quote from the same article\./))
			.toBeInTheDocument();
		await expect
			.element(
				page.getByText(/Second supporting quote from the same article\./),
			)
			.toBeInTheDocument();
	});
});
