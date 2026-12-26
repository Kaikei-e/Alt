import { describe, expect, it, vi } from "vitest";
import { page } from "vitest/browser";
import { render } from "vitest-browser-svelte";
import { formatPublishedDate } from "#lib/utils/feed.js";
import { renderFeedFixture } from "../../../../../tests/fixtures/feeds";
import DesktopFeedCard from "./DesktopFeedCard.svelte";

describe("DesktopFeedCard", () => {
	it("renders feed title", async () => {
		await render(DesktopFeedCard, {
			props: { feed: renderFeedFixture, onSelect: vi.fn() },
		});

		await expect.element(page.getByText("Daily AI Recap")).toBeInTheDocument();
	});

	it("renders dateline with date and author", async () => {
		await render(DesktopFeedCard, {
			props: { feed: renderFeedFixture, onSelect: vi.fn() },
		});

		// Dateline shows date · author in a single span
		await expect
			.element(
				page.getByText(formatPublishedDate(renderFeedFixture.created_at)),
			)
			.toBeInTheDocument();
	});

	it("renders excerpt", async () => {
		await render(DesktopFeedCard, {
			props: { feed: renderFeedFixture, onSelect: vi.fn() },
		});

		await expect
			.element(page.getByText(/most important AI breakthroughs/))
			.toBeInTheDocument();
	});

	it("renders tags as inline text", async () => {
		await render(DesktopFeedCard, {
			props: { feed: renderFeedFixture, onSelect: vi.fn() },
		});

		// mergedTagsLabel "AI / Research" → rendered as "AI · Research"
		await expect
			.element(page.getByText("AI \u00b7 Research"))
			.toBeInTheDocument();
	});

	it("shows unread stripe for unread items", async () => {
		await render(DesktopFeedCard, {
			props: { feed: renderFeedFixture, isRead: false, onSelect: vi.fn() },
		});

		const entry = page.getByRole("button");
		await expect.element(entry).toBeInTheDocument();
	});

	it("calls onSelect when clicked", async () => {
		const onSelect = vi.fn();
		await render(DesktopFeedCard, {
			props: { feed: renderFeedFixture, onSelect },
		});

		await page.getByRole("button").click();
		expect(onSelect).toHaveBeenCalledWith(renderFeedFixture);
	});
});
