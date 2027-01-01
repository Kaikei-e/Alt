import type { Page } from "@playwright/test";

/** Brings the nth row to the top, and lets the page hear that it scrolled, as it would for a reader. */
export async function scrollToRow(page: Page, index: number) {
	await page
		.getByTestId("feed-card-container")
		.nth(index)
		.evaluate(
			(row) =>
				new Promise((seen) => {
					window.addEventListener("scroll", () => requestAnimationFrame(seen), {
						once: true,
					});
					row.scrollIntoView();
				}),
		);
}

/** Scrolls and waits until the page has heard of it. */
export function scrollPage(page: Page, y: number) {
	return page.evaluate(
		(to) =>
			new Promise((seen) => {
				window.addEventListener("scroll", () => requestAnimationFrame(seen), {
					once: true,
				});
				window.scrollTo(0, to);
			}),
		y,
	);
}

/** The first Library row still in view, and where its top edge is. */
export function topRow(page: Page) {
	return page.getByTestId("feed-card-container").evaluateAll((rows) => {
		const row = rows.find((r) => r.getBoundingClientRect().bottom > 1);
		return (
			row && {
				name: row.getAttribute("aria-label"),
				top: Math.round(row.getBoundingClientRect().top),
			}
		);
	});
}

export const LONG_LIBRARY = {
	data: Array.from({ length: 40 }, (_, i) => ({
		id: `feed-${i + 1}`,
		articleId: `article-${i + 1}`,
		title: `Row ${i + 1}`,
		description: `An excerpt long enough to wrap on a narrow screen. `.repeat(
			3,
		),
		link: `https://example.com/row-${i + 1}`,
		published: "2 hours ago",
		createdAt: "2026-01-20T09:00:00Z",
		author: "Alice",
	})),
	nextCursor: "",
	hasMore: false,
};
