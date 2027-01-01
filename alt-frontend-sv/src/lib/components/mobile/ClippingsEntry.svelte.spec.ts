import { describe, expect, it, vi } from "vitest";
import { page } from "vitest/browser";
import { render } from "vitest-browser-svelte";

import { renderFeedFixture } from "../../../../tests/fixtures/feeds";
import "../../../routes/layout.css";
import ClippingsEntry from "./ClippingsEntry.svelte";

const readFeed = { ...renderFeedFixture, isRead: true };
const unreadFeed = { ...renderFeedFixture, isRead: false };

describe("ClippingsEntry", () => {
	it("shows the title, source and author, and no date", async () => {
		await render(ClippingsEntry, { props: { feed: unreadFeed } });

		await expect
			.element(page.getByText(renderFeedFixture.title))
			.toBeInTheDocument();
		const host = new URL(renderFeedFixture.link).hostname.replace(/^www\./, "");
		await expect
			.element(page.getByText(`${host} · ${renderFeedFixture.author}`))
			.toBeInTheDocument();
		// The lists run in saved and read order, which the article's date would seem to break.
		expect(page.getByText(/2025/).query()).toBeNull();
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
				"Could not confirm the removal. Reload to see if it is still in Favorites.",
			);
		await page.getByRole("button", { name: "Retry" }).click();
		expect(onRetry).toHaveBeenCalledOnce();
	});

	it("tints the row for the article, not for Remove", async () => {
		await render(ClippingsEntry, {
			props: { feed: unreadFeed, onRemove: vi.fn() },
		});
		const head = document.querySelector(".head");
		if (!head) throw new Error("no row");
		const tint = () => getComputedStyle(head).backgroundColor;
		const resting = tint();

		await page.getByRole("button", { name: /^Remove from Favorites/ }).hover();
		expect(tint()).toBe(resting);

		await page.getByRole("button", { name: /^Open / }).hover();
		await expect.poll(tint).not.toBe(resting);
	});
});
