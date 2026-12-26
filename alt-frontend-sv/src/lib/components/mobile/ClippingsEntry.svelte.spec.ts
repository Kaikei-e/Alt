import { describe, expect, it, vi } from "vitest";
import { page } from "vitest/browser";
import { render } from "vitest-browser-svelte";

import { formatPublishedDate } from "#lib/utils/feed.js";
import { renderFeedFixture } from "../../../../tests/fixtures/feeds";
import ClippingsEntry from "./ClippingsEntry.svelte";

const readFeed = { ...renderFeedFixture, isRead: true };
const unreadFeed = { ...renderFeedFixture, isRead: false };

describe("ClippingsEntry", () => {
	it("renders feed title, excerpt, and author", async () => {
		await render(ClippingsEntry, { props: { feed: unreadFeed } });

		await expect
			.element(page.getByText(renderFeedFixture.title))
			.toBeInTheDocument();
		await expect
			.element(page.getByText(renderFeedFixture.excerpt))
			.toBeInTheDocument();
		await expect
			.element(
				page.getByText(
					`${formatPublishedDate(renderFeedFixture.created_at)} · ${renderFeedFixture.author}`,
				),
			)
			.toBeInTheDocument();
	});

	it("has data-role clippings-entry attribute", async () => {
		await render(ClippingsEntry, { props: { feed: unreadFeed } });

		await expect
			.element(page.getByRole("article"))
			.toHaveAttribute("data-role", "clippings-entry");
	});

	it("shows Read label when feed.isRead is true", async () => {
		await render(ClippingsEntry, { props: { feed: readFeed } });

		await expect.element(page.getByText("Read")).toBeInTheDocument();
	});

	it("does not show Read label when feed.isRead is false", async () => {
		await render(ClippingsEntry, { props: { feed: unreadFeed } });

		await expect.element(page.getByText("Read")).not.toBeInTheDocument();
	});

	it("has a Details button and calls onSelect when clicked", async () => {
		const onSelect = vi.fn();
		await render(ClippingsEntry, { props: { feed: unreadFeed, onSelect } });

		const detailsBtn = page.getByRole("button", { name: /details/i });
		await expect.element(detailsBtn).toBeInTheDocument();
		await detailsBtn.click();

		expect(onSelect).toHaveBeenCalledWith(unreadFeed);
	});

	it("has an Open link pointing to normalizedUrl", async () => {
		await render(ClippingsEntry, { props: { feed: unreadFeed } });

		const openLink = page.getByRole("link", { name: /open/i });
		await expect.element(openLink).toBeInTheDocument();
		await expect
			.element(openLink)
			.toHaveAttribute("href", renderFeedFixture.normalizedUrl);
		await expect.element(openLink).toHaveAttribute("target", "_blank");
	});

	it("shows Remove button and calls onRemove when clicked", async () => {
		const onRemove = vi.fn();
		await render(ClippingsEntry, {
			props: { feed: unreadFeed, onRemove },
		});

		const removeBtn = page.getByRole("button", { name: /remove/i });
		await expect.element(removeBtn).toBeInTheDocument();
		await removeBtn.click();

		expect(onRemove).toHaveBeenCalledWith(renderFeedFixture.normalizedUrl);
	});

	it("hides Remove button when onRemove is not provided", async () => {
		await render(ClippingsEntry, { props: { feed: unreadFeed } });

		await expect
			.element(page.getByRole("button", { name: /remove/i }))
			.not.toBeInTheDocument();
	});

	it("does not use glassmorphism styling", async () => {
		await render(ClippingsEntry, { props: { feed: unreadFeed } });

		const article = page.getByRole("article");
		await expect.element(article).toBeInTheDocument();
		const el = article.element() as HTMLElement;
		const style = window.getComputedStyle(el);
		expect(style.borderRadius).toBe("0px");
	});
});
