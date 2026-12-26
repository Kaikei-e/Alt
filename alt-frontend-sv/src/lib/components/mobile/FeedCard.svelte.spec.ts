import { describe, expect, it, vi } from "vitest";
import { page } from "vitest/browser";
import { render } from "vitest-browser-svelte";

import { formatPublishedDate } from "#lib/utils/feed.js";
import { renderFeedFixture } from "../../../../tests/fixtures/feeds";
import FeedCard from "./FeedCard.svelte";

describe("FeedCard", () => {
	it("renders feed metadata and button when unread", async () => {
		await render(FeedCard, {
			props: {
				feed: renderFeedFixture,
				isReadStatus: false,
				setIsReadStatus: vi.fn(),
			},
		});

		await expect
			.element(page.getByText(renderFeedFixture.title))
			.toBeInTheDocument();
		await expect
			.element(page.getByText(renderFeedFixture.excerpt))
			.toBeInTheDocument();
		await expect
			.element(page.getByRole("button", { name: /^mark as read:/i }))
			.toBeInTheDocument();
	});

	it("shows when the article arrived", async () => {
		await render(FeedCard, {
			props: {
				feed: renderFeedFixture,
				isReadStatus: false,
				setIsReadStatus: vi.fn(),
			},
		});

		await expect
			.element(
				page.getByText(formatPublishedDate(renderFeedFixture.created_at)),
			)
			.toBeInTheDocument();
	});

	it("calls setIsReadStatus with normalized URL when Mark as read is clicked", async () => {
		const setIsReadStatus = vi.fn();
		await render(FeedCard, {
			props: {
				feed: renderFeedFixture,
				isReadStatus: false,
				setIsReadStatus,
			},
		});

		const actionButton = page.getByRole("button", {
			name: /^mark as read:/i,
		});
		await actionButton.click();

		expect(setIsReadStatus).toHaveBeenCalledWith(
			renderFeedFixture.normalizedUrl,
		);
	});

	it("calls onSelect with the feed when Show Details is clicked", async () => {
		const onSelect = vi.fn();
		await render(FeedCard, {
			props: {
				feed: renderFeedFixture,
				isReadStatus: false,
				setIsReadStatus: vi.fn(),
				onSelect,
			},
		});

		const detailsButton = page.getByRole("button", {
			name: /show details/i,
		});
		await detailsButton.click();

		expect(onSelect).toHaveBeenCalledWith(renderFeedFixture);
	});

	it("renders nothing when feed is already read", async () => {
		await render(FeedCard, {
			props: {
				feed: renderFeedFixture,
				isReadStatus: true,
				setIsReadStatus: vi.fn(),
			},
		});

		await expect.element(page.getByTestId("feed-card")).not.toBeInTheDocument();
	});
});
