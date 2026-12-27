import { describe, expect, it, vi } from "vitest";
import { page } from "vitest/browser";
import { render } from "vitest-browser-svelte";
import { searchFeedsClient } from "#lib/api/client/index.js";
import SearchFeedsClient from "./SearchFeedsClient.svelte";
import { createMobileSearchSession } from "./search-session";

vi.mock("#lib/api/client/index.js", () => ({
	searchFeedsClient: vi.fn(() =>
		Promise.resolve({
			results: [],
			error: null,
			next_cursor: null,
			has_more: false,
		}),
	),
}));

vi.mock("#lib/reader/reader-overlay.svelte.js", () => ({
	openReaderOverlay: vi.fn(),
	replaceReaderOverlayItems: vi.fn(),
	closeReaderOverlay: vi.fn(),
	updateReaderOverlayArticleId: vi.fn(),
	navigateReaderOverlay: vi.fn(),
	getReaderOverlaySession: vi.fn(),
	resetReaderOverlaySessions: vi.fn(),
}));

vi.mock("#lib/utils/transformFeedSearchResult.js", () => ({
	transformFeedSearchResult: vi.fn(() => []),
}));

vi.mock("$app/env", () => ({
	browser: true,
}));

const NOTHING = {
	results: [],
	error: null,
	next_cursor: null,
	has_more: false,
};

/**
 * The query and the rest of the session now belong to the route — they used to
 * be this component's own `$state`, which a rotation destroyed along with the
 * component. Each render here supplies its own so the cases stay independent.
 */
const props = () => ({
	query: "",
	setQuery: () => {},
	onSearch: () => {},
	session: createMobileSearchSession(),
});

describe("SearchFeedsClient Alt-Paper compliance", () => {
	it("renders archive desk title", async () => {
		await render(SearchFeedsClient, { props: props() });

		await expect.element(page.getByText("Search Feeds")).toBeInTheDocument();
	});

	it("renders subtitle", async () => {
		await render(SearchFeedsClient, { props: props() });

		await expect
			.element(page.getByText(/Search across your RSS feeds/))
			.toBeInTheDocument();
	});

	it("renders search input area", async () => {
		await render(SearchFeedsClient, { props: props() });

		const input = page.getByRole("textbox", { name: /search query/i });
		await expect.element(input).toBeInTheDocument();
	});

	it("renders tip text without emoji", async () => {
		await render(SearchFeedsClient, { props: props() });

		await expect
			.element(page.getByText(/Try searching for topics/))
			.toBeInTheDocument();
	});
});

describe("SearchFeedsClient when a search fails", () => {
	const noResults = page.getByText("No results found");
	const failure = page.getByText("Please try again.");

	async function searchFor(answer: ReturnType<typeof searchFeedsClient>) {
		vi.mocked(searchFeedsClient).mockReturnValueOnce(answer);
		const session = $state(createMobileSearchSession());
		const { rerender } = await render(SearchFeedsClient, {
			props: { ...props(), query: "kernel", session },
		});
		await page.getByRole("button", { name: "SEARCH" }).click();
		return { rerender, session };
	}

	it("says so and does not say that nothing was found", async () => {
		await searchFor(
			Promise.resolve({ ...NOTHING, error: "Please try again." }),
		);

		await expect.element(failure).toBeInTheDocument();
		await expect.element(noResults).not.toBeInTheDocument();
		await expect
			.element(page.getByRole("alert"))
			.toMatchTextContent("Please try again.");
	});

	it("still does not say it once other words are typed", async () => {
		const { rerender, session } = await searchFor(
			Promise.resolve({ ...NOTHING, error: "Please try again." }),
		);
		await expect.element(failure).toBeInTheDocument();

		await page.getByRole("textbox", { name: /search query/i }).fill("kernels");
		await rerender({ ...props(), query: "kernels", session });
		await expect.element(noResults).not.toBeInTheDocument();
	});

	it("says that nothing was found when the next search finds nothing", async () => {
		await searchFor(
			Promise.resolve({ ...NOTHING, error: "Please try again." }),
		);
		await expect.element(failure).toBeInTheDocument();

		await page.getByRole("button", { name: "SEARCH" }).click();
		await expect.element(noResults).toBeInTheDocument();
		await expect.element(failure).not.toBeInTheDocument();
	});
});
