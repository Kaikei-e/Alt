import { describe, expect, it, vi } from "vitest";
import { page } from "vitest/browser";
import { render } from "vitest-browser-svelte";

import { formatPublishedDate } from "#lib/utils/feed.js";
import { renderFeedFixture } from "../../../../tests/fixtures/feeds";
import MorgueClipping from "./MorgueClipping.svelte";

const feed = { ...renderFeedFixture, isRead: true };

describe("MorgueClipping", () => {
	it("renders feed title, excerpt, and author", async () => {
		await render(MorgueClipping, { props: { feed } });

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

	it("has data-role morgue-clipping attribute", async () => {
		await render(MorgueClipping, { props: { feed } });

		await expect
			.element(page.getByRole("article"))
			.toHaveAttribute("data-role", "morgue-clipping");
	});

	it("has a Details button and calls onSelect when clicked", async () => {
		const onSelect = vi.fn();
		await render(MorgueClipping, { props: { feed, onSelect } });

		const detailsBtn = page.getByRole("button", { name: /details/i });
		await expect.element(detailsBtn).toBeInTheDocument();
		await detailsBtn.click();

		expect(onSelect).toHaveBeenCalledWith(feed);
	});

	it("has an Open link pointing to normalizedUrl with target _blank", async () => {
		await render(MorgueClipping, { props: { feed } });

		const openLink = page.getByRole("link", { name: /open/i });
		await expect.element(openLink).toBeInTheDocument();
		await expect
			.element(openLink)
			.toHaveAttribute("href", renderFeedFixture.normalizedUrl);
		await expect.element(openLink).toHaveAttribute("target", "_blank");
	});

	it("does not use glassmorphism styling", async () => {
		await render(MorgueClipping, { props: { feed } });

		const article = page.getByRole("article");
		await expect.element(article).toBeInTheDocument();
		// No rounded corners or backdrop-filter in Alt-Paper
		const el = article.element() as HTMLElement;
		const style = window.getComputedStyle(el);
		expect(style.borderRadius).toBe("0px");
	});
});
