import { beforeEach, describe, expect, it, vi } from "vitest";

vi.mock("#lib/connect/index.js", () => ({
	createClientTransport: vi.fn(() => ({ transport: true })),
	listAugurConversations: vi.fn(),
	deleteAugurConversation: vi.fn(),
}));

import {
	type AugurConversationSummary,
	deleteAugurConversation,
	listAugurConversations,
} from "#lib/connect/index.js";
import { useAugurHistory } from "./useAugurHistory.svelte";

function makeSummary(
	id: string,
	title = `Conversation ${id}`,
	messageCount = 2,
): AugurConversationSummary {
	return {
		id,
		title,
		createdAt: new Date("2026-03-20T09:00:00Z"),
		lastActivityAt: new Date("2026-03-20T09:05:00Z"),
		lastMessagePreview: `Preview for ${id}`,
		messageCount,
	};
}

describe("useAugurHistory", () => {
	beforeEach(() => {
		vi.clearAllMocks();
	});

	it("replaces conversations and updates hasMore on refresh()", async () => {
		const conv1 = makeSummary("c-1");
		const conv2 = makeSummary("c-2");
		vi.mocked(listAugurConversations).mockResolvedValueOnce({
			conversations: [conv1, conv2],
			nextPageToken: "token-page-2",
		});

		const history = useAugurHistory({ pageSize: 10 });
		expect(history.conversations).toEqual([]);
		expect(history.hasMore).toBe(false);

		await history.refresh();

		expect(listAugurConversations).toHaveBeenCalledWith(expect.anything(), {
			pageSize: 10,
		});
		expect(history.conversations).toEqual([conv1, conv2]);
		expect(history.hasMore).toBe(true);
		expect(history.isLoading).toBe(false);
		expect(history.errorMessage).toBe("");
	});

	it("appends next page on loadMore() when nextPageToken is present", async () => {
		const conv1 = makeSummary("c-1");
		const conv2 = makeSummary("c-2");

		vi.mocked(listAugurConversations).mockResolvedValueOnce({
			conversations: [conv2],
			nextPageToken: "",
		});

		const history = useAugurHistory({
			pageSize: 15,
			initialConversations: [conv1],
			initialNextPageToken: "next-token-1",
		});

		expect(history.hasMore).toBe(true);
		await history.loadMore();

		expect(listAugurConversations).toHaveBeenCalledWith(expect.anything(), {
			pageSize: 15,
			pageToken: "next-token-1",
		});
		expect(history.conversations.map((c) => c.id)).toEqual(["c-1", "c-2"]);
		expect(history.hasMore).toBe(false);

		// Calling loadMore() again when nextPageToken is empty is a no-op
		await history.loadMore();
		expect(listAugurConversations).toHaveBeenCalledTimes(1);
	});

	it("optimistically removes a conversation on remove(id) and rolls back if deleteAugurConversation throws", async () => {
		const conv1 = makeSummary("c-1");
		const conv2 = makeSummary("c-2");

		let rejectDelete!: (err: Error) => void;
		vi.mocked(deleteAugurConversation).mockImplementationOnce(
			() =>
				new Promise<void>((_resolve, reject) => {
					rejectDelete = reject;
				}),
		);

		const history = useAugurHistory({
			initialConversations: [conv1, conv2],
		});

		const removePromise = history.remove("c-1");
		// Optimistically removed before the RPC settles
		expect(history.conversations.map((c) => c.id)).toEqual(["c-2"]);

		rejectDelete(new Error("Delete RPC failed"));
		await expect(removePromise).rejects.toThrow("Delete RPC failed");

		// Rolled back to original snapshot and errorMessage set
		expect(history.conversations.map((c) => c.id)).toEqual(["c-1", "c-2"]);
		// The list itself was read fine, so a failed delete is not its error.
		expect(history.errorMessage).toBe("");
	});

	it("lists a conversation once when a new one pushed it onto the next page", async () => {
		vi.mocked(listAugurConversations).mockResolvedValueOnce({
			conversations: [makeSummary("c-2"), makeSummary("c-3")],
			nextPageToken: "",
		});

		const history = useAugurHistory({
			initialConversations: [makeSummary("c-1"), makeSummary("c-2")],
			initialNextPageToken: "page-2",
		});
		await history.loadMore();

		expect(history.conversations.map((c) => c.id)).toEqual([
			"c-1",
			"c-2",
			"c-3",
		]);
	});

	it("does not bring back a conversation deleted while a page was loading", async () => {
		let resolvePage!: (page: {
			conversations: AugurConversationSummary[];
			nextPageToken: string;
		}) => void;
		vi.mocked(listAugurConversations).mockImplementationOnce(
			() =>
				new Promise((resolve) => {
					resolvePage = resolve;
				}),
		);
		vi.mocked(deleteAugurConversation).mockResolvedValueOnce(undefined);

		const history = useAugurHistory({
			initialConversations: [makeSummary("c-1"), makeSummary("c-2")],
		});
		const refreshed = history.refresh();
		await history.remove("c-1");
		resolvePage({
			conversations: [makeSummary("c-1"), makeSummary("c-2")],
			nextPageToken: "",
		});
		await refreshed;

		expect(history.conversations.map((c) => c.id)).toEqual(["c-2"]);
	});

	it("restores only the conversation whose deletion failed", async () => {
		let rejectFirst!: (err: Error) => void;
		vi.mocked(deleteAugurConversation)
			.mockImplementationOnce(
				() =>
					new Promise<void>((_resolve, reject) => {
						rejectFirst = reject;
					}),
			)
			.mockResolvedValueOnce(undefined);

		const history = useAugurHistory({
			initialConversations: [
				makeSummary("c-1"),
				makeSummary("c-2"),
				makeSummary("c-3"),
			],
		});
		const first = history.remove("c-1");
		await history.remove("c-2");
		rejectFirst(new Error("Delete c-1 failed"));
		await expect(first).rejects.toThrow("Delete c-1 failed");

		expect(history.conversations.map((c) => c.id)).toEqual(["c-1", "c-3"]);
	});

	it("drops an older response that arrives after a newer refresh", async () => {
		let resolveOlder!: (page: {
			conversations: AugurConversationSummary[];
			nextPageToken: string;
		}) => void;
		vi.mocked(listAugurConversations)
			.mockImplementationOnce(
				() =>
					new Promise((resolve) => {
						resolveOlder = resolve;
					}),
			)
			.mockResolvedValueOnce({
				conversations: [makeSummary("fresh-1")],
				nextPageToken: "",
			});

		const history = useAugurHistory({
			initialConversations: [makeSummary("old-1")],
			initialNextPageToken: "page-2",
		});
		const older = history.loadMore();
		await history.refresh();
		resolveOlder({
			conversations: [makeSummary("old-2")],
			nextPageToken: "page-3",
		});
		await older;

		expect(history.conversations.map((c) => c.id)).toEqual(["fresh-1"]);
		expect(history.hasMore).toBe(false);
	});
});
