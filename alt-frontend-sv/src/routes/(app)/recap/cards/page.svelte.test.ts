import { describe, expect, it, vi } from "vitest";
import { page } from "vitest/browser";
import { render } from "vitest-browser-svelte";
import {
	buildMockDegradedRecapCardsResponse,
	buildMockEmptyRecapCardsResponse,
	buildMockRecapCardsResponse,
} from "../../../../../tests/e2e/fixtures/factories/recapCardsFactory";
import "../../../layout.css";
import TopicCardsPage from "./+page.svelte";

const { mockGetTopicCards } = vi.hoisted(() => ({
	mockGetTopicCards: vi.fn(),
}));

vi.mock("#lib/connect/index.js", async (importOriginal) => {
	const actual = await importOriginal<typeof import("#lib/connect/index.js")>();
	return {
		...actual,
		createClientTransport: vi.fn(() => ({})),
		getTopicCards: mockGetTopicCards,
	};
});

describe("Topic Cards Page (+page.svelte)", () => {
	it("renders loading skeleton initially", async () => {
		mockGetTopicCards.mockImplementation(
			() => new Promise(() => {}), // Never resolves
		);

		await render(TopicCardsPage);

		await expect
			.element(page.getByTestId("recap-cards-skeleton"))
			.toBeInTheDocument();
	});

	it("renders empty state when job is null and no active run", async () => {
		mockGetTopicCards.mockResolvedValueOnce(buildMockEmptyRecapCardsResponse());

		await render(TopicCardsPage);

		await expect
			.element(page.getByTestId("recap-cards-empty"))
			.toBeInTheDocument();
		await expect
			.element(page.getByText("No topic cards yet."))
			.toBeInTheDocument();
		await expect
			.element(
				page.getByText(
					"Topic cards will appear here after the first daily run.",
				),
			)
			.toBeInTheDocument();
	});

	it("renders empty state with 'No topic cards were selected in the latest run.' when job exists but cards array is empty", async () => {
		mockGetTopicCards.mockResolvedValueOnce({
			job: {
				jobId: "job-no-cards",
				kickedAt: "2026-09-22T17:00:00Z",
				from: "2026-09-19T17:00:00Z",
				to: "2026-09-22T17:00:00Z",
				paramsVersion: "cards-v0.2",
				cardsSelected: 0,
				degraded: false,
			},
			cards: [],
		});

		await render(TopicCardsPage);

		await expect
			.element(page.getByTestId("recap-cards-empty"))
			.toBeInTheDocument();
		await expect
			.element(page.getByText("No topic cards yet."))
			.toBeInTheDocument();
		await expect
			.element(
				page.getByText("No topic cards were selected in the latest run."),
			)
			.toBeInTheDocument();
	});

	it("renders running status notice when surfaceStatus.latestRun is running", async () => {
		const mockData = {
			...buildMockRecapCardsResponse(),
			surfaceStatus: {
				generatedAt: "2026-09-22T17:00:00Z",
				windowStart: "2026-09-19T17:00:00Z",
				windowEnd: "2026-09-22T17:00:00Z",
				isStale: false,
				staleAfter: "2026-09-23T23:00:00Z",
				latestRun: {
					jobId: "run-running",
					status: "running",
					kickedAt: "2026-09-22T19:00:00Z",
					updatedAt: "2026-09-22T19:01:00Z",
				},
				degradationReasons: [],
			},
		};
		mockGetTopicCards.mockResolvedValueOnce(mockData);

		await render(TopicCardsPage);

		await expect
			.element(page.getByRole("status"))
			.toHaveTextContent("Update in progress…");
	});

	it("renders failed status notice when surfaceStatus.latestRun is failed", async () => {
		const mockData = {
			...buildMockRecapCardsResponse(),
			surfaceStatus: {
				generatedAt: "2026-09-22T17:00:00Z",
				windowStart: "2026-09-19T17:00:00Z",
				windowEnd: "2026-09-22T17:00:00Z",
				isStale: false,
				staleAfter: "2026-09-23T23:00:00Z",
				latestRun: {
					jobId: "run-failed",
					status: "failed",
					kickedAt: "2026-09-22T19:00:00Z",
					updatedAt: "2026-09-22T19:02:00Z",
				},
				degradationReasons: [],
			},
		};
		mockGetTopicCards.mockResolvedValueOnce(mockData);

		await render(TopicCardsPage);

		await expect
			.element(
				page.getByText(/The latest update failed at .* Showing results from /),
			)
			.toBeInTheDocument();
		await expect
			.element(page.getByRole("alert"))
			.toMatchTextContent("The latest update failed");
	});

	it("renders status banner and does not render empty state when job is null and surfaceStatus.latestRun is pending", async () => {
		mockGetTopicCards.mockResolvedValueOnce({
			job: null,
			cards: [],
			surfaceStatus: {
				generatedAt: "",
				windowStart: "",
				windowEnd: "",
				isStale: false,
				staleAfter: "",
				latestRun: {
					jobId: "run-pending-no-job",
					status: "pending",
					kickedAt: "2026-09-22T19:00:00Z",
					updatedAt: "2026-09-22T19:00:10Z",
				},
				degradationReasons: [],
			},
		});

		await render(TopicCardsPage);

		await expect
			.element(page.getByRole("status"))
			.toHaveTextContent("Update in progress…");
		await expect
			.element(page.getByTestId("recap-cards-empty"))
			.not.toBeInTheDocument();
	});

	it("renders few_cards degradation notice from surfaceStatus.degradationReasons", async () => {
		mockGetTopicCards.mockResolvedValueOnce(
			buildMockDegradedRecapCardsResponse(),
		);

		await render(TopicCardsPage);

		await expect
			.element(page.getByTestId("recap-cards-degraded"))
			.toBeInTheDocument();
		await expect
			.element(
				page.getByText(
					"Fewer topic cards than usual met the quality threshold (1 cards selected).",
				),
			)
			.toBeInTheDocument();
		await expect
			.element(page.getByTestId("recap-topic-card"))
			.toBeInTheDocument();
	});

	it("renders error state when fetch fails", async () => {
		mockGetTopicCards.mockRejectedValueOnce(new Error("BFF Connection Failed"));

		await render(TopicCardsPage);

		await expect
			.element(page.getByTestId("recap-cards-error"))
			.toBeInTheDocument();
		await expect
			.element(page.getByText("Could not load the topic cards."))
			.toBeInTheDocument();
		await expect
			.element(page.getByText("BFF Connection Failed"))
			.not.toBeInTheDocument();
		await expect
			.element(page.getByRole("button", { name: /retry/i }))
			.toBeInTheDocument();
	});

	it("renders populated topic cards in rank order with freshness line", async () => {
		mockGetTopicCards.mockResolvedValueOnce(buildMockRecapCardsResponse());

		await render(TopicCardsPage);

		await expect
			.element(page.getByTestId("recap-cards-window"))
			.toBeInTheDocument();
		await expect
			.element(page.getByTestId("recap-cards-freshness"))
			.toBeInTheDocument();
		await expect.element(page.getByText(/Updated /)).toBeInTheDocument();
		await expect
			.element(page.getByText("大規模推論モデルの国内展開が加速"))
			.toBeInTheDocument();
		await expect
			.element(page.getByText("次世代Webレンダリング標準の策定議論"))
			.toBeInTheDocument();
		await expect
			.element(page.getByText("分散データベースの自動修復機能検証"))
			.toBeInTheDocument();
	});

	it("names the window and leads back to the recap", async () => {
		mockGetTopicCards.mockResolvedValueOnce(buildMockRecapCardsResponse());

		await render(TopicCardsPage);

		await expect
			.element(page.getByTestId("recap-cards-window"))
			.toMatchTextContent(
				/Sep \d+.*, \d\d:\d\d to Sep \d+.*, \d\d:\d\d · 3 topics/,
			);
		await expect
			.element(page.getByRole("link", { name: "3-Day Recap" }))
			.toHaveAttribute("href", "/recap");
		await expect
			.element(page.getByRole("heading", { level: 1 }))
			.toHaveTextContent("Topic Cards");
	});

	it("moves the focus to the first card when a retry brings them back", async () => {
		mockGetTopicCards
			.mockRejectedValueOnce(new Error("BFF Connection Failed"))
			.mockResolvedValueOnce(buildMockRecapCardsResponse());

		await render(TopicCardsPage);
		await page.getByRole("button", { name: "Retry" }).click();

		await expect.poll(() => document.activeElement?.tagName).toBe("H2");
	});

	it("shows the cards when the phone is turned upright while they load", async () => {
		const answer =
			Promise.withResolvers<ReturnType<typeof buildMockRecapCardsResponse>>();
		mockGetTopicCards.mockReturnValueOnce(answer.promise);
		await page.viewport(1180, 820);
		await render(TopicCardsPage);
		await expect.element(page.getByRole("status")).toBeVisible();

		await page.viewport(393, 851);
		answer.resolve(buildMockRecapCardsResponse());

		await expect.element(page.getByTestId("recap-cards-list")).toBeVisible();
		expect(page.getByTestId("recap-cards-skeleton").elements()).toEqual([]);
	});

	it("moves the focus to the screen's name when a retry finds nothing", async () => {
		mockGetTopicCards
			.mockRejectedValueOnce(new Error("BFF Connection Failed"))
			.mockResolvedValueOnce(buildMockEmptyRecapCardsResponse());

		await render(TopicCardsPage);
		await page.getByRole("button", { name: "Retry" }).click();

		await expect
			.element(page.getByTestId("recap-cards-empty"))
			.toBeInTheDocument();
		await expect.poll(() => document.activeElement?.tagName).toBe("H1");
	});
});
