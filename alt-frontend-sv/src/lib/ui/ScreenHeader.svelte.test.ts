import { describe, expect, it, vi } from "vitest";
import { page } from "vitest/browser";
import { render } from "vitest-browser-svelte";
import "../../routes/layout.css";
import BackHeader from "./BackHeader.svelte";
import ScreenHeader from "./ScreenHeader.svelte";
import Section from "./Section.svelte";
import { html } from "./test-snippet";

describe("ScreenHeader", () => {
	it("can take the focus when what was focused is gone", async () => {
		await render(ScreenHeader, { props: { title: "Library" } });
		const heading = page.getByRole("heading").element() as HTMLElement;
		heading.focus();
		expect(document.activeElement).toBe(heading);
	});

	it("is the screen's one first-level heading, with its summary beside it", async () => {
		await render(ScreenHeader, {
			props: { title: "Today", summary: "Tue, Jan 5" },
		});
		const heading = page.getByRole("heading", { level: 1, name: "Today" });
		await expect.element(heading).toBeVisible();
		await expect.element(page.getByText("Tue, Jan 5")).toBeVisible();
		const style = getComputedStyle(heading.element());
		expect(style.fontFamily).toContain("Playfair Display");
		expect(style.fontSize).toBe("22px");
	});

	it("sets the name of a screen without reading matter in the plain face", async () => {
		await render(ScreenHeader, { props: { title: "Statistics", plain: true } });
		expect(
			getComputedStyle(page.getByRole("heading").element()).fontFamily,
		).toMatch(/^"?Source Sans 3/);
	});
});

describe("BackHeader", () => {
	it("says where it goes back to", async () => {
		await render(BackHeader, { props: { label: "Library", href: "/feeds" } });
		await expect
			.element(page.getByRole("link", { name: "Library" }))
			.toHaveAttribute("href", "/feeds");
	});

	it("carries the name a screen gives it", async () => {
		await render(BackHeader, {
			props: { label: "Library", "data-testid": "reader-header" },
		});
		await expect.element(page.getByTestId("reader-header")).toBeVisible();
	});

	it("can close instead of leading somewhere", async () => {
		const onback = vi.fn();
		await render(BackHeader, { props: { label: "Back", onback } });
		await page.getByRole("button", { name: "Back" }).click();
		expect(onback).toHaveBeenCalledOnce();
	});
});

describe("Section", () => {
	it("is a region named by its heading", async () => {
		await render(Section, {
			props: {
				title: "Related reading",
				children: html("<p>Two articles</p>"),
				action: html('<a href="/feeds">See all</a>'),
			},
		});
		const region = page.getByRole("region", { name: "Related reading" });
		await expect.element(region.getByText("Two articles")).toBeVisible();
		await expect
			.element(region.getByRole("link", { name: "See all" }))
			.toBeVisible();
		await expect
			.element(page.getByRole("heading", { level: 2 }))
			.toHaveTextContent("Related reading");
	});
});

describe("Section heading", () => {
	it("can take the focus when what was focused is gone", async () => {
		await render(Section, {
			props: { title: "From what you kept", children: html("<p>x</p>") },
		});
		const heading = page.getByRole("heading").element() as HTMLElement;
		heading.focus();
		expect(document.activeElement).toBe(heading);
	});

	it("keeps its action on one line in a narrow column", async () => {
		const { container } = await render(Section, {
			props: {
				title: "Revisit your takeaways",
				action: html(
					'<a class="a-btn a-btn--quiet" href="/knowledge/takeaways">All 23</a>',
				),
				children: html("<p>x</p>"),
			},
		});
		(container as HTMLElement).style.width = "216px";
		const action = page.getByRole("link", { name: "All 23" }).element();
		const range = document.createRange();
		range.selectNodeContents(action);
		expect(range.getClientRects()).toHaveLength(1);
	});
});
