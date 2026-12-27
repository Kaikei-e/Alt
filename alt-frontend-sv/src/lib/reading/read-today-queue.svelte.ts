import {
	type GetReadTodayQueueResult,
	getReadTodayQueue,
	isQueueSuccessOutcome,
	type QueueArticleResult,
	queueArticle,
	type ReadingSurface,
	type ReadTodayQueueItem,
	unqueueArticle,
} from "#lib/connect/reading.js";
import { getReadingTransport } from "#lib/connect/reading-transport.js";
import { normalizeUrl } from "#lib/utils/feed.js";

const DEFAULT_QUEUE_CAP = 7;
// Read-model projections can lag briefly behind writes; overlay recent local
// mutations so a refetch neither drops a newly queued item nor resurrects a
// removed one.
const LOCAL_OVERLAY_TTL_MS = 15_000;
const FORTY_EIGHT_HOURS_MS = 48 * 60 * 60 * 1000;

export interface QueueItemInput {
	articleId: string;
	surface: ReadingSurface;
	title?: string | null;
	url?: string | null;
	sourceName?: string | null;
	imageUrl?: string | null;
	keepalive?: boolean;
}

export interface ReadTodayQueueStoreDeps {
	now?: () => number;
	getQueue?: (readSince: Date) => Promise<GetReadTodayQueueResult>;
	queueItem?: (input: QueueItemInput) => Promise<QueueArticleResult>;
	unqueueItem?: (articleId: string) => Promise<void>;
}

interface OverlayAdd {
	item: ReadTodayQueueItem;
	untilMs: number;
}

interface OverlayRemove {
	untilMs: number;
	queuedUpToMs: number;
}

function queuedAtMs(item: ReadTodayQueueItem): number {
	return item.queuedAt?.getTime() ?? 0;
}

function isRemoved(
	item: ReadTodayQueueItem,
	localRemoves: Map<string, OverlayRemove>,
): boolean {
	const removal = localRemoves.get(item.articleId);
	return removal !== undefined && queuedAtMs(item) <= removal.queuedUpToMs;
}

export function getLocalMidnight(date: Date = new Date()): Date {
	return new Date(
		date.getFullYear(),
		date.getMonth(),
		date.getDate(),
		0,
		0,
		0,
		0,
	);
}

function mergeOverlay(
	serverItems: ReadTodayQueueItem[],
	localAdds: Map<string, OverlayAdd>,
	localRemoves: Map<string, OverlayRemove>,
	nowMs: number,
): ReadTodayQueueItem[] {
	for (const [id, entry] of localAdds) {
		if (entry.untilMs <= nowMs) {
			localAdds.delete(id);
		}
	}
	for (const [id, entry] of localRemoves) {
		if (entry.untilMs <= nowMs) {
			localRemoves.delete(id);
		}
	}

	const result: ReadTodayQueueItem[] = [];
	const seenIds = new Set<string>();

	for (const item of serverItems) {
		if (isRemoved(item, localRemoves)) continue;
		result.push(item);
		seenIds.add(item.articleId);
	}

	for (const [id, entry] of localAdds) {
		if (isRemoved(entry.item, localRemoves) || seenIds.has(id)) continue;
		result.push(entry.item);
		seenIds.add(id);
	}

	return result;
}

export function createReadTodayQueueStore(deps: ReadTodayQueueStoreDeps = {}) {
	const now = deps.now ?? (() => Date.now());
	const fetchQueue =
		deps.getQueue ??
		((readSince: Date) =>
			getReadTodayQueue(getReadingTransport(false), readSince));
	const sendQueue =
		deps.queueItem ??
		((input: QueueItemInput) =>
			queueArticle(getReadingTransport(input.keepalive), {
				articleId: input.articleId,
				surface: input.surface,
			}));
	const sendUnqueue =
		deps.unqueueItem ??
		((articleId: string) =>
			unqueueArticle(getReadingTransport(false), { articleId }));

	let serverItems = $state<ReadTodayQueueItem[]>([]);
	let items = $state<ReadTodayQueueItem[]>([]);
	let cap = $state(DEFAULT_QUEUE_CAP);
	let readCountSince = $state(0);
	let pendingQueueCount = $state(0);
	let isLoading = $state(false);
	let hasLoaded = $state(false);
	let error = $state<string | null>(null);
	let pendingNotice = $state<string | null>(null);

	const localAdds = new Map<string, OverlayAdd>();
	const localRemoves = new Map<string, OverlayRemove>();
	let refreshToken = 0;

	function recompute() {
		items = mergeOverlay(serverItems, localAdds, localRemoves, now());
	}

	const remainingSlots = $derived(
		Math.max(0, cap - items.length - pendingQueueCount),
	);

	function isQueued(urlOrArticleId: string | null | undefined): boolean {
		const target = urlOrArticleId?.trim();
		if (!target) return false;
		const normalizedTarget = normalizeUrl(target);
		for (const item of items) {
			if (item.articleId === target) return true;
			if (!item.url) continue;
			if (item.url === target || normalizeUrl(item.url) === normalizedTarget) {
				return true;
			}
		}
		return false;
	}

	function setPendingQueueCount(count: number): void {
		pendingQueueCount = Math.max(0, Math.trunc(count));
	}

	async function refresh(): Promise<void> {
		const token = ++refreshToken;
		isLoading = true;
		error = null;
		try {
			const result = await fetchQueue(getLocalMidnight(new Date(now())));
			if (token !== refreshToken) return;
			serverItems = result.items;
			if (result.cap > 0) {
				cap = result.cap;
			}
			readCountSince = result.readCountSince;
			hasLoaded = true;
			recompute();
		} catch (err) {
			if (token !== refreshToken) return;
			error =
				err instanceof Error ? err.message : "Failed to load Read today queue";
			throw err;
		} finally {
			if (token === refreshToken) {
				isLoading = false;
			}
		}
	}

	async function queue(input: QueueItemInput): Promise<QueueArticleResult> {
		const articleId = input.articleId.trim();
		if (!articleId) {
			throw new Error("articleId is required to queue an article");
		}
		const sentAt = new Date(now());
		const listAtSend = refreshToken;
		const result = await sendQueue({ ...input, articleId });
		if (result.cap > 0) {
			cap = result.cap;
		}
		if (listAtSend === refreshToken) {
			serverItems = result.items;
		}

		if (isQueueSuccessOutcome(result.outcome)) {
			const nowMs = now();
			localRemoves.delete(articleId);
			const fromServer = result.items.find((i) => i.articleId === articleId);
			const fallbackItem: ReadTodayQueueItem = {
				articleId,
				title: input.title?.trim() || "Untitled",
				url: input.url?.trim() || "",
				sourceName: input.sourceName?.trim() || "",
				imageUrl: input.imageUrl?.trim() || "",
				queuedAt: sentAt,
				expiresAt: new Date(nowMs + FORTY_EIGHT_HOURS_MS),
			};
			localAdds.set(articleId, {
				item: { ...(fromServer ?? fallbackItem), queuedAt: sentAt },
				untilMs: nowMs + LOCAL_OVERLAY_TTL_MS,
			});
			hasLoaded = true;
		}

		recompute();
		return result;
	}

	async function unqueue(articleId: string): Promise<void> {
		const targetId = articleId.trim();
		if (!targetId) return;

		const nowMs = now();
		const previousAdd = localAdds.get(targetId);
		const previousRemove = localRemoves.get(targetId);

		localAdds.delete(targetId);
		localRemoves.set(targetId, {
			untilMs: nowMs + LOCAL_OVERLAY_TTL_MS,
			queuedUpToMs: Number.POSITIVE_INFINITY,
		});
		recompute();

		try {
			await sendUnqueue(targetId);
			serverItems = serverItems.filter((item) => item.articleId !== targetId);
		} catch (err) {
			localRemoves.delete(targetId);
			if (previousRemove !== undefined && previousRemove.untilMs > now()) {
				localRemoves.set(targetId, previousRemove);
			}
			if (previousAdd !== undefined) {
				localAdds.set(targetId, previousAdd);
			}
			recompute();
			throw err;
		}
	}

	// Same rule as the server: only a reading that began after the article was queued takes it off.
	function applyReadArticleIds(
		articleIds: readonly string[],
		readingStartedAtMs: ReadonlyMap<string, number>,
	): void {
		const untilMs = now() + LOCAL_OVERLAY_TTL_MS;
		for (const id of articleIds) {
			const startedAtMs = readingStartedAtMs.get(id);
			if (startedAtMs === undefined) continue;
			const added = localAdds.get(id);
			if (added && queuedAtMs(added.item) > startedAtMs) continue;
			localAdds.delete(id);
			localRemoves.set(id, {
				untilMs,
				queuedUpToMs: Math.max(
					localRemoves.get(id)?.queuedUpToMs ?? startedAtMs,
					startedAtMs,
				),
			});
		}
		serverItems = serverItems.filter((item) => !isRemoved(item, localRemoves));
		recompute();
	}

	function setPendingNotice(message: string | null): void {
		pendingNotice = message?.trim() || null;
	}

	function clearPendingNotice(): void {
		pendingNotice = null;
	}

	function reset(): void {
		refreshToken++;
		serverItems = [];
		items = [];
		cap = DEFAULT_QUEUE_CAP;
		readCountSince = 0;
		pendingQueueCount = 0;
		isLoading = false;
		hasLoaded = false;
		error = null;
		pendingNotice = null;
		localAdds.clear();
		localRemoves.clear();
	}

	return {
		get items() {
			return items;
		},
		get cap() {
			return cap;
		},
		get readCountSince() {
			return readCountSince;
		},
		get remainingSlots() {
			return remainingSlots;
		},
		get isLoading() {
			return isLoading;
		},
		get hasLoaded() {
			return hasLoaded;
		},
		get error() {
			return error;
		},
		get pendingNotice() {
			return pendingNotice;
		},
		isQueued,
		setPendingQueueCount,
		setPendingNotice,
		clearPendingNotice,
		refresh,
		queue,
		unqueue,
		applyReadArticleIds,
		reset,
	};
}

export const readTodayQueue = createReadTodayQueueStore();
