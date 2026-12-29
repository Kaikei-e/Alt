import { describe, expect, it, vi } from "vitest";
import { page } from "vitest/browser";
import { render } from "vitest-browser-svelte";
import FeedFilters from "./FeedFilters.svelte";

describe("FeedFilters", () => {
	it("renders Unread Only checkbox label", async () => {
		await render(FeedFilters, {
			props: { onFilterChange: vi.fn() },
		});

		await expect.element(page.getByText("Unread Only")).toBeInTheDocument();
	});

	it("does not offer an order the server cannot give", async () => {
		await render(FeedFilters, {
			props: { onFilterChange: vi.fn() },
		});

		await expect.element(page.getByText("Unread Only")).toBeInTheDocument();
		expect(page.getByLabelText("Sort feeds").query()).toBeNull();
	});
});
