// Deleting a conversation cannot be undone, and a second tap used to land on the row that had just moved up.
import { beforeEach, describe, expect, it, vi } from "vitest";
import { page } from "vitest/browser";
import { render } from "vitest-browser-svelte";
import "../../../layout.css";

vi.mock("$app/navigation", () => ({ goto: vi.fn() }));
vi.mock("$app/state", () => ({ page: { data: {}, state: {} } }));

const { listAugurConversations, deleteAugurConversation } = vi.hoisted(() => ({
	listAugurConversations: vi.fn(),
	deleteAugurConversation: vi.fn(),
}));

vi.mock("#lib/connect/index.js", () => ({
	createClientTransport: vi.fn(() => ({})),
	listAugurConversations,
	deleteAugurConversation,
}));

import Page from "./+page.svelte";

const IDS = ["first", "second", "third"];

function conversation(id: string) {
	return {
		id,
		title: `Conversation ${id}`,
		createdAt: null,
		lastActivityAt: null,
		lastMessagePreview: "",
		messageCount: 2,
	};
}

const deletedIds = () =>
	deleteAugurConversation.mock.calls.map(([, id]) => id as string);

async function settle() {
	await new Promise((resolve) => setTimeout(resolve, 400));
}

describe("Augur history page", () => {
	beforeEach(() => {
		vi.restoreAllMocks();
		listAugurConversations.mockReset().mockResolvedValue({
			conversations: IDS.map(conversation),
			nextPageToken: "",
		});
		deleteAugurConversation.mockReset().mockResolvedValue(undefined);
	});

	const rowDelete = (title: string) =>
		page.getByRole("button", { name: `Delete conversation: ${title}` });
	const confirm = () =>
		page
			.getByRole("group", { name: "Delete this conversation?" })
			.getByRole("button", { name: "Delete conversation" });

	for (const width of [1280, 393]) {
		it(`deletes nothing when the delete button is tapped twice at ${width}px`, async () => {
			await page.viewport(width, 800);
			await render(Page);

			await rowDelete("Conversation first").dblClick();
			await settle();

			expect(deletedIds()).toEqual([]);
		});
	}

	it("deletes only the named conversation when the confirmation is tapped twice", async () => {
		await page.viewport(1280, 800);
		await render(Page);

		await rowDelete("Conversation first").click();
		await expect
			.element(page.getByText("2 messages will be gone"))
			.toBeVisible();
		await confirm().dblClick();
		await settle();

		expect(deletedIds()).toEqual(["first"]);
		expect(page.getByText("Conversation first").elements()).toHaveLength(0);
		await expect.element(rowDelete("Conversation second")).toBeVisible();
	});

	it("moves the focus to the row that takes the deleted one's place", async () => {
		await page.viewport(1280, 800);
		await render(Page);

		await rowDelete("Conversation first").click();
		await confirm().click();

		await expect
			.element(page.getByRole("button", { name: /^Conversation second/ }))
			.toHaveFocus();
	});

	it("keeps the conversation when the confirmation is dismissed, and asks again next time", async () => {
		await page.viewport(1280, 800);
		await render(Page);

		await rowDelete("Conversation first").click();
		const keep = page.getByRole("button", { name: "Keep it" });
		await expect.element(keep).toHaveFocus();
		await keep.click();

		await expect.element(rowDelete("Conversation first")).toHaveFocus();
		expect(deletedIds()).toEqual([]);

		await rowDelete("Conversation first").click();
		await expect.element(confirm()).toBeVisible();
	});

	it("ignores a confirmation that slid under the finger from another row", async () => {
		await page.viewport(1280, 800);
		await render(Page);

		await rowDelete("Conversation first").click();
		// The hold lasts 500ms of real time, which a loaded machine can spend between two clicks.
		vi.spyOn(performance, "now").mockReturnValue(1e6);
		await rowDelete("Conversation second").click();
		await confirm().click();

		expect(deletedIds()).toEqual([]);
	});

	it("brings the row back and says so when deleting fails", async () => {
		deleteAugurConversation.mockRejectedValue(new Error("boom"));
		await page.viewport(1280, 800);
		await render(Page);

		await rowDelete("Conversation first").click();
		await confirm().click();

		await expect
			.element(page.getByRole("alert"))
			.toHaveTextContent(
				"Could not delete this conversation. It is still here.",
			);
		await expect.element(rowDelete("Conversation first")).toBeVisible();
	});

	it("leads back to Ask Augur and counts the conversations once all are listed", async () => {
		await page.viewport(393, 800);
		await render(Page);

		await expect.element(page.getByText("3 conversations")).toBeVisible();
		await expect
			.element(page.getByRole("link", { name: "Ask Augur" }))
			.toHaveAttribute("href", "/augur");
		await expect
			.element(page.getByRole("heading", { level: 1, name: "History" }))
			.toBeVisible();
	});

	it("does not call the history empty before it has been asked for", async () => {
		listAugurConversations.mockReset().mockReturnValue(new Promise(() => {}));
		await render(Page);

		await expect.element(page.getByText("Loading your history…")).toBeVisible();
		expect(page.getByText("No conversations yet").elements()).toHaveLength(0);
	});

	it("says why the list is missing instead of claiming there is none, and can retry", async () => {
		listAugurConversations
			.mockReset()
			.mockRejectedValueOnce(new Error("Service unavailable"))
			.mockResolvedValue({
				conversations: IDS.map(conversation),
				nextPageToken: "",
			});
		await page.viewport(1280, 800);
		await render(Page);

		await expect
			.element(page.getByRole("alert"))
			.toMatchTextContent("Could not load your history.");
		await expect
			.element(page.getByRole("alert"))
			.toMatchTextContent("Service unavailable");
		expect(page.getByText("No conversations yet").elements()).toHaveLength(0);

		await page.getByRole("button", { name: "Retry" }).click();
		await expect.element(page.getByText("Conversation first")).toBeVisible();
		expect(page.getByRole("alert").elements()).toHaveLength(0);
	});

	async function deleteRow(title: string) {
		await rowDelete(title).click();
		await confirm().click();
		await settle();
	}

	const pages = (first: string[], token = "tok-2") =>
		listAugurConversations.mockResolvedValueOnce({
			conversations: first.map(conversation),
			nextPageToken: token,
		});
	const loadMore = () => page.getByRole("button", { name: "Load more" });
	const open = (id: string) =>
		page.getByRole("button", { name: new RegExp(`^Conversation ${id}`) });

	it("does not blame the list for a delete that failed, once another row is asked about", async () => {
		deleteAugurConversation.mockRejectedValue(new Error("boom"));
		await render(Page);

		await deleteRow("Conversation first");
		await rowDelete("Conversation second").click();

		expect(page.getByText(/Could not load/).elements()).toHaveLength(0);
	});

	it("calls the history empty, not unreadable, when the last row goes after a failed delete", async () => {
		listAugurConversations.mockReset();
		pages(["first"], "");
		deleteAugurConversation.mockRejectedValueOnce(new Error("boom"));
		await render(Page);

		await deleteRow("Conversation first");
		await deleteRow("Conversation first");

		await expect.element(page.getByText("No conversations yet.")).toBeVisible();
		expect(page.getByText(/Could not/).elements()).toHaveLength(0);
	});

	it("keeps saying a page failed to load when a delete fails after it", async () => {
		listAugurConversations.mockReset();
		pages(["first", "second"]);
		listAugurConversations.mockRejectedValue(new Error("boom"));
		deleteAugurConversation.mockRejectedValue(new Error("boom"));
		await render(Page);

		await loadMore().click();
		await deleteRow("Conversation first");

		await expect
			.element(page.getByText("Could not load more conversations."))
			.toBeVisible();
		await expect
			.element(page.getByText("Could not delete this conversation."))
			.toBeVisible();
	});

	it("says a page failed to load next to Load more", async () => {
		listAugurConversations.mockReset();
		pages(["first"]);
		listAugurConversations.mockRejectedValue(new Error("boom"));
		await render(Page);

		await loadMore().click();

		const notice = page.getByText("Could not load more conversations.");
		await expect.element(notice).toBeVisible();
		expect(
			open("first").element().compareDocumentPosition(notice.element()) &
				Node.DOCUMENT_POSITION_FOLLOWING,
		).toBeTruthy();
	});

	it("puts the focus on the first added row when the last page takes Load more away", async () => {
		listAugurConversations.mockReset();
		pages(["first"]);
		pages(["second", "third"], "");
		await render(Page);

		await loadMore().click();

		await expect.element(open("second")).toHaveFocus();
	});

	it("does not call the history empty while older pages are still to be read", async () => {
		listAugurConversations.mockReset();
		pages(["first"]);
		listAugurConversations
			.mockRejectedValueOnce(new Error("boom"))
			.mockResolvedValueOnce({
				conversations: [conversation("second")],
				nextPageToken: "",
			});
		await render(Page);

		await deleteRow("Conversation first");
		expect(page.getByText("No conversations yet.").elements()).toHaveLength(0);

		await loadMore().click();
		await expect
			.element(page.getByText("Could not load more conversations."))
			.toBeVisible();
		await loadMore().click();
		await expect.element(open("second")).toBeVisible();
	});

	it("shows a preview without its Markdown marks, and keeps a bare row pressable", async () => {
		listAugurConversations.mockReset().mockResolvedValue({
			conversations: [
				{
					...conversation("first"),
					lastMessagePreview:
						"## Summary\n**Fuel** stops at `one` place [1] [2",
				},
				conversation("second"),
			],
			nextPageToken: "",
		});
		await render(Page);

		await expect
			.element(page.getByText("Summary Fuel stops at one place"))
			.toBeVisible();
		expect(
			open("second").element().getBoundingClientRect().height,
		).toBeGreaterThanOrEqual(44);
	});
});
