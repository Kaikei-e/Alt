import { beforeEach, describe, expect, it, vi } from "vitest";
import { page } from "vitest/browser";
import { render } from "vitest-browser-svelte";

const { exportOPMLClient, importOPMLClient } = vi.hoisted(() => ({
	exportOPMLClient: vi.fn(),
	importOPMLClient: vi.fn(),
}));

vi.mock("#lib/api/client/index.js", () => ({
	exportOPMLClient,
	importOPMLClient,
	opmlFileName: () => "feeds.opml",
}));

// The result dialog closes on Back, which needs a router this test has none of.
vi.mock("$app/navigation", () => ({ goto: vi.fn() }));

import OpmlSection from "./OpmlSection.svelte";

const file = () => new File(["<opml/>"], "feeds.opml", { type: "text/x-opml" });
const choose = (chosen: File) =>
	page.getByLabelText("Select OPML file").upload(chosen);

describe("OpmlSection", () => {
	beforeEach(() => {
		vi.clearAllMocks();
		importOPMLClient.mockResolvedValue({
			total: 1200,
			imported: 1198,
			skipped: 1,
			failed: 1,
			failed_urls: ["https://example.com/broken.xml"],
		});
	});

	it("offers both ways as plain actions, and no export of nothing", async () => {
		await render(OpmlSection, {
			props: { feedCount: 0, onImportComplete: vi.fn() },
		});

		await expect
			.element(page.getByRole("button", { name: "Import OPML" }))
			.toBeEnabled();
		await expect
			.element(page.getByRole("button", { name: "Export OPML" }))
			.toBeDisabled();
	});

	it("says what an import did, with counts written as counts", async () => {
		const onImportComplete = vi.fn();
		await render(OpmlSection, { props: { feedCount: 3, onImportComplete } });

		await choose(file());

		const dialog = page.getByRole("dialog", { name: "OPML import results" });
		await expect.element(dialog).toMatchTextContent("1,198");
		await expect
			.element(dialog)
			.toMatchTextContent("https://example.com/broken.xml");
		expect(onImportComplete).toHaveBeenCalledTimes(1);
	});

	it("takes a file dropped on it", async () => {
		await render(OpmlSection, {
			props: { feedCount: 3, onImportComplete: vi.fn() },
		});
		const transfer = new DataTransfer();
		transfer.items.add(file());

		page
			.getByRole("region", { name: "All feeds as one file" })
			.element()
			.dispatchEvent(
				new DragEvent("drop", { dataTransfer: transfer, bubbles: true }),
			);

		await expect.poll(() => importOPMLClient.mock.calls.length).toBe(1);
	});

	it("claims nothing about a failed import, and loads the list again", async () => {
		importOPMLClient.mockRejectedValue(new Error("upstream"));
		const onImportComplete = vi.fn();
		await render(OpmlSection, { props: { feedCount: 3, onImportComplete } });

		await choose(file());

		await expect
			.element(page.getByRole("alert"))
			.toMatchTextContent(
				"Could not confirm the import. Your feed list shows what was added.",
			);
		expect(onImportComplete).toHaveBeenCalledTimes(1);
	});
});
