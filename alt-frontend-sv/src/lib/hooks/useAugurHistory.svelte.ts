/**
 * State hook for the Ask Augur history index.
 *
 * Wraps listAugurConversations/deleteAugurConversation with Svelte 5 Runes
 * so the /augur/history route can stay declarative.
 */

import {
	type AugurConversationSummary,
	createClientTransport,
	deleteAugurConversation,
	listAugurConversations,
} from "#lib/connect/index.js";

export interface UseAugurHistoryOptions {
	/** Page size for listConversations (default 20). */
	pageSize?: number;
	/** Pre-seed the list when SSR already fetched it. */
	initialConversations?: AugurConversationSummary[];
	/** Pre-seed the continuation token from SSR. */
	initialNextPageToken?: string;
}

export function useAugurHistory(options: UseAugurHistoryOptions = {}) {
	let loaded = $state<AugurConversationSummary[]>(
		options.initialConversations ?? [],
	);
	// Kept after the server confirms: a page requested earlier can still carry the row.
	let removedIds = $state<string[]>([]);
	const conversations = $derived(
		loaded.filter((c) => !removedIds.includes(c.id)),
	);
	let nextPageToken = $state<string>(options.initialNextPageToken ?? "");
	let isLoading = $state(false);
	let errorMessage = $state<string>("");
	let requestSeq = 0;

	async function refresh() {
		const seq = ++requestSeq;
		isLoading = true;
		errorMessage = "";
		try {
			const result = await listAugurConversations(createClientTransport(), {
				pageSize: options.pageSize ?? 20,
			});
			if (seq !== requestSeq) return;
			loaded = result.conversations;
			nextPageToken = result.nextPageToken;
		} catch (err) {
			if (seq !== requestSeq) return;
			errorMessage = err instanceof Error ? err.message : "Failed to load";
		} finally {
			if (seq === requestSeq) isLoading = false;
		}
	}

	async function loadMore() {
		if (!nextPageToken || isLoading) return;
		const seq = ++requestSeq;
		isLoading = true;
		errorMessage = "";
		try {
			const result = await listAugurConversations(createClientTransport(), {
				pageSize: options.pageSize ?? 20,
				pageToken: nextPageToken,
			});
			if (seq !== requestSeq) return;
			const known = new Set(loaded.map((c) => c.id));
			loaded = [
				...loaded,
				...result.conversations.filter((c) => !known.has(c.id)),
			];
			nextPageToken = result.nextPageToken;
		} catch (err) {
			if (seq !== requestSeq) return;
			errorMessage = err instanceof Error ? err.message : "Failed to load";
		} finally {
			if (seq === requestSeq) isLoading = false;
		}
	}

	async function remove(id: string) {
		removedIds = [...removedIds, id];
		try {
			await deleteAugurConversation(createClientTransport(), id);
		} catch (err) {
			removedIds = removedIds.filter((removed) => removed !== id);
			errorMessage = err instanceof Error ? err.message : "Failed to delete";
			throw err;
		}
	}

	return {
		get conversations() {
			return conversations;
		},
		get isLoading() {
			return isLoading;
		},
		get errorMessage() {
			return errorMessage;
		},
		get hasMore() {
			return nextPageToken !== "";
		},
		refresh,
		loadMore,
		remove,
	};
}
