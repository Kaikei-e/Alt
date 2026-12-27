import { describe, expect, it, vi } from "vitest";
import { page } from "vitest/browser";
import { render } from "vitest-browser-svelte";

import FeedCard from "#lib/components/mobile/FeedCard.svelte";
// Loading the reader is what used to restyle every other screen's buttons.
import "./ArticleReaderActions.svelte";
import { renderFeedFixture } from "../../../tests/fixtures/feeds";

describe("ArticleReaderActions styles", () => {
	it.each([360, 390, 1280])(
		"leaves the list card's buttons wide enough for their labels at %ipx",
		async (width) => {
			await page.viewport(width, 800);
			await render(FeedCard, {
				props: {
					feed: renderFeedFixture,
					isReadStatus: false,
					setIsReadStatus: vi.fn(),
				},
			});

			const buttons = page
				.getByTestId("feed-card-container")
				.getByRole("button")
				.elements();
			expect(buttons).toHaveLength(2);
			for (const button of buttons) {
				const box = button.getBoundingClientRect();
				const label = document.createRange();
				label.selectNodeContents(button);
				const text = label.getBoundingClientRect();
				expect(text.left).toBeGreaterThanOrEqual(box.left);
				expect(text.right).toBeLessThanOrEqual(box.right);
				expect(text.bottom).toBeLessThanOrEqual(box.bottom);
			}
		},
	);
});
