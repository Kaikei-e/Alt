import { describe, expect, it, vi } from "vitest";
import { page } from "vitest/browser";
import { render } from "vitest-browser-svelte";
import { MOCK_RECAP } from "./dashboard-fixtures";
import RecapSummaryWidget from "./RecapSummaryWidget.svelte";
import "../../../../routes/layout.css";

const ready = { recapData: MOCK_RECAP, isLoading: false, error: null };

const point = (n: number) =>
	`Point ${n} ${"says a great deal more. ".repeat(20)}`;

/** What recap-worker sends: a headline, then one long point per line. */
const worker = {
	...MOCK_RECAP,
	genres: ["software_dev", "ai_data"].map((genre) => ({
		...(MOCK_RECAP.genres[0] as (typeof MOCK_RECAP.genres)[number]),
		genre,
		articleCount: 3,
		summary: [`Headline about ${genre}`, point(1), point(2), point(3)].join(
			"\n",
		),
	})),
};

describe("RecapSummaryWidget", () => {
	it("leads with the summary's headline and cuts the first point short", async () => {
		await render(RecapSummaryWidget, {
			props: { ...ready, recapData: worker },
		});

		await expect
			.element(
				page.getByRole("heading", {
					level: 2,
					name: "Headline about software_dev",
				}),
			)
			.toBeInTheDocument();
		await expect
			.element(page.getByText("3-day recap · Software dev · 3 articles"))
			.toBeInTheDocument();
		const body = page.getByText(/^Point 1/).element() as HTMLElement;
		expect(body.textContent).not.toContain("Point 2");
		const lines =
			body.getBoundingClientRect().height /
			Number.parseFloat(getComputedStyle(body).lineHeight);
		expect(lines).toBeLessThanOrEqual(3.05);
		await expect
			.element(page.getByRole("link", { name: /Headline about ai_data/ }))
			.toMatchTextContent(/AI data · 3 articles/);
	});

	it("leads with the first genre and offers one way into the recap", async () => {
		await render(RecapSummaryWidget, { props: ready });

		await expect
			.element(page.getByRole("heading", { level: 2, name: "Technology" }))
			.toBeInTheDocument();
		await expect
			.element(page.getByText(/^3-day recap · Apr 10.* · 45 articles$/))
			.toBeInTheDocument();
		await expect
			.element(page.getByText(/AI infrastructure spending continues/))
			.toBeInTheDocument();
		await expect
			.element(page.getByRole("link", { name: "Open recap" }))
			.toHaveAttribute("href", "/recap");
	});

	it("lists the other genres with their article counts", async () => {
		await render(RecapSummaryWidget, { props: ready });

		await expect
			.element(page.getByRole("heading", { name: "Also in the recap" }))
			.toBeInTheDocument();
		await expect
			.element(page.getByRole("link", { name: /Policy & Regulation/ }))
			.toMatchTextContent(/28 articles/);
		await expect
			.element(page.getByRole("link", { name: /Research/ }))
			.toHaveAttribute("href", "/recap");
	});

	it("says in words that it is loading", async () => {
		await render(RecapSummaryWidget, {
			props: { recapData: null, isLoading: true, error: null },
		});

		await expect
			.element(page.getByRole("status"))
			.toHaveTextContent("Loading the recap…");
	});

	it("says there is no recap yet", async () => {
		await render(RecapSummaryWidget, {
			props: { recapData: null, isLoading: false, error: null },
		});

		await expect.element(page.getByText("No recap yet.")).toBeInTheDocument();
	});

	it("says it could not load the recap, without the server's words, and retries", async () => {
		const onRetry = vi.fn();
		await render(RecapSummaryWidget, {
			props: {
				recapData: null,
				isLoading: false,
				error: new Error("Service unavailable"),
				onRetry,
			},
		});

		await expect
			.element(page.getByRole("alert"))
			.toMatchTextContent(/Could not load the recap\./);
		expect(page.getByText("Service unavailable").elements()).toHaveLength(0);
		await page.getByRole("button", { name: "Retry" }).click();
		expect(onRetry).toHaveBeenCalledOnce();
	});

	it("dates a stale recap, and only a stale one, beside the genre", async () => {
		const surfaceStatus = {
			generatedAt: "",
			windowStart: "",
			windowEnd: "",
			isStale: true,
			staleAfter: "",
			degradationReasons: [],
		};
		await render(RecapSummaryWidget, {
			props: { ...ready, recapData: { ...worker, surfaceStatus } },
		});

		await expect
			.element(
				page.getByText(/^3-day recap · Apr 10.* · Software dev · 3 articles$/),
			)
			.toBeInTheDocument();
	});

	it("cuts a long summary of one line at three lines", async () => {
		const genres = [{ ...worker.genres[0], summary: point(1) }];
		await render(RecapSummaryWidget, {
			props: { ...ready, recapData: { ...MOCK_RECAP, genres } as never },
		});

		const body = page.getByText(/^Point 1/).element();
		const lines =
			body.getBoundingClientRect().height /
			Number.parseFloat(getComputedStyle(body).lineHeight);
		expect(lines).toBeLessThanOrEqual(3.05);
	});
});
