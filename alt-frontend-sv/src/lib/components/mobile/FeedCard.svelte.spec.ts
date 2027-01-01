import { describe, expect, it, vi } from "vitest";
import { page } from "vitest/browser";
import { render } from "vitest-browser-svelte";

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

	it("names the source by the host of the link", async () => {
		await render(FeedCard, {
			props: { feed: renderFeedFixture, setIsReadStatus: vi.fn() },
		});

		await expect.element(page.getByText(/^alt\.ai/)).toBeInTheDocument();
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

	it("calls onSelect with the feed when the row is pressed", async () => {
		const onSelect = vi.fn();
		await render(FeedCard, {
			props: {
				feed: renderFeedFixture,
				isReadStatus: false,
				setIsReadStatus: vi.fn(),
				onSelect,
			},
		});

		await page
			.getByRole("button", { name: `Open ${renderFeedFixture.title}` })
			.click();

		expect(onSelect).toHaveBeenCalledWith(renderFeedFixture);
	});

	it("offers nothing to mark on a row that is already read", async () => {
		await render(FeedCard, {
			props: {
				feed: renderFeedFixture,
				isRead: true,
				setIsReadStatus: vi.fn(),
			},
		});

		await expect
			.element(page.getByTestId("feed-card-container"))
			.toBeInTheDocument();
		expect(
			page.getByRole("button", { name: /mark as read/i }).query(),
		).toBeNull();
	});

	it("renders nothing when feed is already read", async () => {
		await render(FeedCard, {
			props: {
				feed: renderFeedFixture,
				isReadStatus: true,
				setIsReadStatus: vi.fn(),
			},
		});

		await expect
			.element(page.getByTestId("feed-card-container"))
			.not.toBeInTheDocument();
	});
});
