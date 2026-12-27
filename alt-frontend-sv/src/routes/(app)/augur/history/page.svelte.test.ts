/**
 * Deleting a conversation cannot be undone: the server removes the row. A
 * second tap on the same spot used to land on the row that had just moved up,
 * so tapping "delete" twice removed two conversations.
 */
import { beforeEach, describe, expect, it, vi } from "vitest";
import { page } from "vitest/browser";
import { render } from "vitest-browser-svelte";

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
		listAugurConversations.mockReset().mockResolvedValue({
			conversations: IDS.map(conversation),
			nextPageToken: "",
		});
		deleteAugurConversation.mockReset().mockResolvedValue(undefined);
	});

	for (const width of [1280, 393]) {
		it(`deletes nothing when the delete button is tapped twice at ${width}px`, async () => {
			await page.viewport(width, 800);
			await render(Page);

			const deleteButtons = page.getByRole("button", {
				name: "Delete conversation",
			});
			await expect.element(deleteButtons.first()).toBeVisible();
			await deleteButtons.first().dblClick();
			await settle();

			expect(deletedIds()).toEqual([]);
		});
	}

	it("deletes only the named conversation when the confirmation is tapped twice", async () => {
		await page.viewport(1280, 800);
		await render(Page);

		await page
			.getByRole("button", { name: "Delete conversation" })
			.first()
			.click();
		const dialog = page.getByRole("dialog");
		await expect
			.element(dialog.getByText("Conversation first", { exact: false }))
			.toBeVisible();
		await dialog.getByRole("button", { name: "Delete" }).dblClick();
		await settle();

		expect(deletedIds()).toEqual(["first"]);
		expect(page.getByText("Conversation first").elements()).toHaveLength(0);
		await expect.element(page.getByText("Conversation second")).toBeVisible();
	});

	it("keeps the conversation when the confirmation is dismissed, and asks again next time", async () => {
		await page.viewport(1280, 800);
		await render(Page);

		const deleteButton = page
			.getByRole("button", { name: "Delete conversation" })
			.first();
		const dialog = page.getByRole("dialog");

		await deleteButton.click();
		await dialog.getByRole("button", { name: "Close" }).click();
		await expect.element(dialog).not.toBeInTheDocument();
		expect(deletedIds()).toEqual([]);

		await deleteButton.click();
		await expect.element(dialog).toBeVisible();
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
			.toHaveTextContent("Service unavailable");
		expect(page.getByText("No conversations yet").elements()).toHaveLength(0);

		await page.getByRole("button", { name: "Retry" }).click();
		await expect.element(page.getByText("Conversation first")).toBeVisible();
		expect(page.getByRole("alert").elements()).toHaveLength(0);
	});
});
