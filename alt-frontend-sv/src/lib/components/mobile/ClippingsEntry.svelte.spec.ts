import { describe, expect, it, vi } from "vitest";
import { page } from "vitest/browser";
import { render } from "vitest-browser-svelte";

import { formatDate } from "#lib/ui/format.js";
import { renderFeedFixture } from "../../../../tests/fixtures/feeds";
import ClippingsEntry from "./ClippingsEntry.svelte";

const readFeed = { ...renderFeedFixture, isRead: true };
const unreadFeed = { ...renderFeedFixture, isRead: false };

describe("ClippingsEntry", () => {
	it("shows the title, source, author and date", async () => {
		await render(ClippingsEntry, { props: { feed: unreadFeed } });

		await expect
			.element(page.getByText(renderFeedFixture.title))
			.toBeInTheDocument();
		const host = new URL(renderFeedFixture.link).hostname.replace(/^www\./, "");
		await expect
			.element(page.getByText(`${host} · ${renderFeedFixture.author}`))
			.toBeInTheDocument();
		await expect
			.element(
				page.getByText(
					formatDate(
						renderFeedFixture.created_at || renderFeedFixture.published,
					),
				),
			)
			.toBeInTheDocument();
	});

	it("says Read only for a read article", async () => {
		const view = await render(ClippingsEntry, {
			props: { feed: unreadFeed },
		});
		expect(page.getByText("Read", { exact: true }).query()).toBeNull();

		await view.rerender({ feed: readFeed });
		await expect
			.element(page.getByText("Read", { exact: true }))
			.toBeInTheDocument();
	});

	it("opens the article when the row is pressed", async () => {
		const onSelect = vi.fn();
		await render(ClippingsEntry, { props: { feed: unreadFeed, onSelect } });

		await page
			.getByRole("button", { name: `Open ${unreadFeed.title}` })
			.click();

		expect(onSelect).toHaveBeenCalledWith(unreadFeed);
	});

	it("removes the article by its URL", async () => {
		const onRemove = vi.fn();
		await render(ClippingsEntry, { props: { feed: unreadFeed, onRemove } });

		await page
			.getByRole("button", {
				name: `Remove from Favorites: ${unreadFeed.title}`,
			})
			.click();

		expect(onRemove).toHaveBeenCalledWith(renderFeedFixture.normalizedUrl);
	});

	it("offers no Remove without onRemove", async () => {
		await render(ClippingsEntry, { props: { feed: unreadFeed } });

		expect(page.getByRole("button", { name: /remove/i }).query()).toBeNull();
	});

	it("says a refused removal on the row and retries it", async () => {
		const onRetry = vi.fn();
		await render(ClippingsEntry, {
			props: { feed: unreadFeed, failed: true, onRetry },
		});

		await expect
			.element(page.getByRole("alert"))
			.toMatchTextContent(
				"Could not remove. The article is still in Favorites.",
			);
		await page.getByRole("button", { name: "Retry" }).click();
		expect(onRetry).toHaveBeenCalledOnce();
	});
});
