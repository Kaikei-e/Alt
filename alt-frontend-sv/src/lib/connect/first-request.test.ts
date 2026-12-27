import { readFileSync } from "node:fs";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { getAllFeedsWithCursorClient } from "#lib/api/client/feeds.js";
import { getReadTodayQueue } from "#lib/connect/reading.js";
import { getReadingTransport } from "#lib/connect/reading-transport.js";
import { getLocalMidnight } from "#lib/reading/read-today-queue.svelte.js";

vi.mock("$app/paths", () => ({ resolve: (path: string) => `/${path}` }));

const appHtml = readFileSync(
	new URL("../../app.html", import.meta.url),
	"utf-8",
);

/** Runs what the browser runs from app.html before any module arrives. */
function openDocument(pathname: string) {
	vi.stubGlobal("location", { pathname });
	const script = /<script nonce="%sveltekit\.nonce%">([\s\S]*?)<\/script>/.exec(
		appHtml,
	)?.[1];
	new Function(script ?? "")();
}

const answer = (body: unknown) =>
	new Response(JSON.stringify(body), {
		headers: { "content-type": "application/json" },
	});

const askQueue = () =>
	getReadTodayQueue(getReadingTransport(), getLocalMidnight());

describe("the first list a screen shows", () => {
	const send = vi.fn<typeof fetch>();
	const opened = performance.now();
	const sinceOpened = vi.spyOn(performance, "now");

	beforeEach(() => {
		sinceOpened.mockReturnValue(2_000);
		send.mockReset();
		send.mockImplementation(async () => answer({ cap: 5, hasMore: true }));
		vi.stubGlobal("fetch", send);
		vi.stubGlobal("window", globalThis);
	});

	afterEach(() => {
		globalThis.firstRequest = undefined;
		vi.unstubAllGlobals();
		sinceOpened.mockReturnValue(opened);
	});

	it("is already on its way when Today asks for it", async () => {
		openDocument("/today");
		expect(send).toHaveBeenCalledOnce();

		expect((await askQueue()).cap).toBe(5);
		expect(send).toHaveBeenCalledOnce();
	});

	it("is already on its way when the Gallery asks for it", async () => {
		openDocument("/feeds/visual-preview");
		expect(send).toHaveBeenCalledOnce();

		expect((await getAllFeedsWithCursorClient()).has_more).toBe(true);
		expect(send).toHaveBeenCalledOnce();
	});

	it("is handed over once, so the next call gets a new answer", async () => {
		openDocument("/today");
		await askQueue();
		await askQueue();
		expect(send).toHaveBeenCalledTimes(2);
	});

	it("is not handed to a call that asks for something else", async () => {
		openDocument("/feeds/visual-preview");
		await getAllFeedsWithCursorClient("next-page");
		expect(send).toHaveBeenCalledTimes(2);
	});

	it("is not handed over long after the page was opened", async () => {
		openDocument("/feeds/visual-preview");
		sinceOpened.mockReturnValue(60_000);
		await getAllFeedsWithCursorClient();
		expect(send).toHaveBeenCalledTimes(2);
	});

	it("fails like the screen's own request, and the retry is a new one", async () => {
		send.mockRejectedValueOnce(new TypeError("offline"));
		openDocument("/today");
		await expect(askQueue()).rejects.toThrow("offline");
		expect((await askQueue()).cap).toBe(5);
	});

	it("is not asked for on other screens", () => {
		openDocument("/feeds");
		expect(send).not.toHaveBeenCalled();
	});
});
