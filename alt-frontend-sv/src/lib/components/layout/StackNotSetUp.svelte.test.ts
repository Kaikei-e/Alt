import { beforeEach, describe, expect, it, vi } from "vitest";
import { page } from "vitest/browser";
import { render } from "vitest-browser-svelte";

const { listRevisitTakeaways, queue } = vi.hoisted(() => ({
	listRevisitTakeaways: vi.fn(),
	queue: { items: [] as unknown[], refresh: vi.fn() },
}));

vi.mock("$app/navigation", () => ({ refreshAll: vi.fn() }));
vi.mock("#lib/connect/reading-transport.js", () => ({
	getReadingTransport: () => ({}),
}));
vi.mock("#lib/connect/reading.js", async (importOriginal) => ({
	...(await importOriginal<typeof import("#lib/connect/reading.js")>()),
	listRevisitTakeaways,
}));
vi.mock("#lib/reading/read-today-queue.svelte.js", () => ({
	readTodayQueue: queue,
}));

import StackNotSetUp from "./StackNotSetUp.svelte";

describe("StackNotSetUp", () => {
	beforeEach(() => {
		queue.items = [1, 2, 3, 4, 5];
		queue.refresh.mockReset().mockResolvedValue(undefined);
		listRevisitTakeaways
			.mockReset()
			.mockResolvedValue({ totalCount: 23, totalCountCapped: false });
	});

	it.each([
		["Themes", "Themes are not set up on this server. They run in the recap"],
		["Recap", "Recap is not set up on this server. It runs in the recap"],
		[
			undefined,
			"This feature is not set up on this server. It runs in the recap",
		],
	])("says what is missing: %s", async (name, sentence) => {
		await render(StackNotSetUp, { props: { stack: "recap", name } });
		await expect
			.element(page.getByTestId("stack-not-set-up"))
			.toMatchTextContent(new RegExp(sentence.replaceAll(" ", "\\s+")));
	});

	it("points to screens that open without the stack, and says what waits there", async () => {
		await render(StackNotSetUp, { props: { stack: "recap" } });

		await expect
			.element(page.getByRole("heading", { level: 2, name: "Meanwhile" }))
			.toBeInTheDocument();
		await expect
			.element(
				page.getByRole("link", { name: "Takeaways 23 saved while reading" }),
			)
			.toHaveAttribute("href", "/knowledge/takeaways");
		await expect
			.element(page.getByRole("link", { name: "Today 5 articles to read" }))
			.toHaveAttribute("href", "/today");
		expect(queue.refresh).toHaveBeenCalledOnce();
	});

	it("keeps both ways out when the counts do not come", async () => {
		queue.items = [];
		queue.refresh.mockRejectedValue(new Error("down"));
		listRevisitTakeaways.mockRejectedValue(new Error("down"));
		await render(StackNotSetUp, { props: { stack: "recap" } });

		await expect
			.element(
				page.getByRole("link", { name: "Takeaways Saved while reading" }),
			)
			.toBeInTheDocument();
		await expect
			.element(page.getByRole("link", { name: "Today Articles to read" }))
			.toBeInTheDocument();
	});
});
