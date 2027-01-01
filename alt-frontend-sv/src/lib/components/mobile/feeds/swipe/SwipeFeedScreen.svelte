<script lang="ts">
import { onMount, tick } from "svelte";
import {
	batchPrefetchImagesClient,
	getFeedContentOnTheFlyClient,
	getFeedsWithCursorClient,
	getReadFeedsWithCursorClient,
	listSubscriptionsClient,
	updateFeedReadStatusClient,
} from "#lib/api/client/index.js";
import type { ConnectFeedSource } from "#lib/connect/feeds.js";
import {
	isQueueSuccessOutcome,
	QueueArticleOutcome,
} from "#lib/connect/reading.js";
import { createPressHold } from "#lib/lists/press-hold.js";
import { renderFeedToReaderItem } from "#lib/reader/mappers.js";
import { openReaderOverlay } from "#lib/reader/reader-overlay.svelte.js";
import { readTodayQueue } from "#lib/reading/read-today-queue.svelte.js";
import { ReadingSurface } from "#lib/reading/reading-events.js";
import type { RenderFeed, SanitizedFeed } from "#lib/schema/feed.js";
import { toRenderFeed } from "#lib/schema/feed.js";
import Button from "#lib/ui/Button.svelte";
import Notice from "#lib/ui/Notice.svelte";
import StateBlock from "#lib/ui/StateBlock.svelte";
import { articlePrefetcher } from "#lib/utils/articlePrefetcher.js";
import { canonicalize } from "#lib/utils/feed.js";
import { browser } from "$app/env";
import DispatchHeader from "./DispatchHeader.svelte";
import {
	createDispatchSession,
	type DismissKind,
} from "./dispatch-session.svelte";
import SwipeFilterSortSheet from "./SwipeFilterSortSheet.svelte";
import SwipeLoadingOverlay from "./SwipeLoadingOverlay.svelte";
import VisualPreviewCard from "./VisualPreviewCard.svelte";

interface Props {
	initialFeeds?: RenderFeed[];
	initialNextCursor?: string | null;
	mode?: "default" | "visual-preview";
}

const {
	initialFeeds = [],
	initialNextCursor,
	mode = "visual-preview",
}: Props = $props();

const isVisualPreview = $derived(mode === "visual-preview");
// ADR-000884: visual-preview was 10; reduced to 4 to stay within the
// backend's 5 rps per-host budget under the per-host serialization gate.
const prefetchAhead = $derived(isVisualPreview ? 4 : 2);

const PAGE_SIZE = 20;
const MAX_EMPTY_FILTERED_PAGES = 5;

// State
// svelte-ignore state_referenced_locally
let feeds = $state<RenderFeed[]>([...(initialFeeds ?? [])]);
// svelte-ignore state_referenced_locally
let cursor = $state<string | null>(initialNextCursor ?? null);
// svelte-ignore state_referenced_locally
let hasMore = $state(initialFeeds.length > 0 ? !!initialNextCursor : true);
let isLoading = $state(false);
let error = $state<string | null>(null);
let readFeeds = $state<Set<string>>(new Set());
let dismissedLinks = new Set<string>();
let failedPassLinks = new Set<string>();
let activeIndex = $state(0);
// svelte-ignore state_referenced_locally
let isInitialLoading = $state((initialFeeds ?? []).length === 0);
let liveRegionMessage = $state("");
let noticeMessage = $state<string | null>(null);
let passButton = $state<HTMLElement | null>(null);
let queueButton = $state<HTMLElement | null>(null);
let inFlightQueueCount = 0;
let isMounted = true;
let loadGeneration = 0;

interface PreparedQueueTarget {
	title: string;
	url: string;
	sourceName?: string;
	imageUrl: string;
	resolvedArticleId: string;
	articleIdPromise: Promise<string> | null;
}

const pendingQueueTargets = new Map<string, PreparedQueueTarget>();
const presses = createPressHold();

// Filter & sort state
let excludedFeedLinkIds = $state<string[]>([]);
let feedSources = $state<ConnectFeedSource[]>([]);
let isFilterSheetOpen = $state(false);

function syncPendingQueueCount(hasPendingQueueSlot: boolean) {
	if (!isMounted) return;
	readTodayQueue.setPendingQueueCount(
		(hasPendingQueueSlot ? 1 : 0) + inFlightQueueCount,
	);
}

// Session bookkeeping: deferred pass/queue flush + one-card undo window
const session = createDispatchSession({
	onPass: (link, opts) => commitPass(link, opts),
	onQueue: (link, opts) => commitQueue(link, opts),
	onPendingChange: (pending) => {
		syncPendingQueueCount(pending?.kind === "queue");
	},
});

// Reactive OGP image update version counter
let ogImageVersion = $state(0);

// Derived
const activeFeed = $derived(feeds[activeIndex]);
const nextFeed = $derived(feeds[activeIndex + 1]);
const canQueue = $derived(readTodayQueue.remainingSlots > 0);

function isFeedQueued(feed: RenderFeed): boolean {
	return (
		readTodayQueue.isQueued(feed.articleId) ||
		readTodayQueue.isQueued(feed.normalizedUrl || feed.link)
	);
}

function fullQueueNotice(cap: number): string {
	return `Read today is full (${cap}). Read or remove one first.`;
}

function passFailureNotice(title?: string | null): string {
	const trimmed = title?.trim();
	return trimmed
		? `Could not mark "${trimmed}" as read.`
		: "Could not mark article as read.";
}

function passSkippedNotice(title?: string | null): string {
	const trimmed = title?.trim();
	return trimmed
		? `Could not mark "${trimmed}" as read again. It stays passed for this session and unread on the server.`
		: "Could not mark article as read again. It stays passed for this session and unread on the server.";
}

function failDeferredPass(link: string, message: string) {
	if (failedPassLinks.has(link)) {
		if (isMounted) {
			readFeeds.delete(link);
			readFeeds = new Set(readFeeds);
			noticeMessage = message;
			liveRegionMessage = message;
		} else {
			readTodayQueue.setPendingNotice(message);
		}
		return;
	}
	failedPassLinks.add(link);
	if (isMounted) {
		readFeeds.delete(link);
		readFeeds = new Set(readFeeds);
		restoreFailedQueueCard(link, message);
	} else {
		readTodayQueue.setPendingNotice(message);
	}
}

async function commitPass(
	link: string,
	commitOptions?: { keepalive?: boolean },
): Promise<void> {
	const feed = feeds.find(
		(f) =>
			canonicalize(f.link) === link || canonicalize(f.normalizedUrl) === link,
	);
	const title = feed?.title;
	try {
		await (commitOptions?.keepalive
			? updateFeedReadStatusClient(link, { keepalive: true })
			: updateFeedReadStatusClient(link));
	} catch {
		const message = failedPassLinks.has(link)
			? passSkippedNotice(title)
			: passFailureNotice(title);
		failDeferredPass(link, message);
	}
}

function queueFailureNotice(title?: string | null): string {
	const trimmed = title?.trim();
	return trimmed
		? `Could not add "${trimmed}" to Read today.`
		: "Could not add to Read today.";
}

function failDeferredQueue(link: string, message: string) {
	if (isMounted) {
		restoreFailedQueueCard(link, message);
	} else {
		readTodayQueue.setPendingNotice(message);
	}
}

function prepareQueueTarget(feed: RenderFeed, link: string): void {
	const targetUrl = feed.normalizedUrl || link;
	const knownId =
		feed.articleId?.trim() ||
		articlePrefetcher.getCachedArticleId(targetUrl)?.trim() ||
		"";
	const entry: PreparedQueueTarget = {
		title: feed.title,
		url: targetUrl,
		sourceName: feed.author,
		imageUrl:
			feed.ogImageProxyUrl ||
			articlePrefetcher.getCachedOgImage(targetUrl) ||
			"",
		resolvedArticleId: knownId,
		articleIdPromise: null,
	};
	if (!knownId) {
		entry.articleIdPromise = getFeedContentOnTheFlyClient(targetUrl)
			.then((res) => {
				const resolved = res.article_id?.trim() || "";
				entry.resolvedArticleId = resolved;
				if (resolved) {
					handleArticleIdResolved(feed.link, resolved);
				}
				return resolved;
			})
			.catch(() => "");
	}
	pendingQueueTargets.set(link, entry);
}

function restoreFailedQueueCard(link: string, message: string) {
	dismissedLinks.delete(link);
	const idx = feeds.findIndex((f) => canonicalize(f.link) === link);
	if (idx !== -1) {
		if (idx === activeIndex - 1) {
			activeIndex = Math.max(0, activeIndex - 1);
		} else if (idx < activeIndex - 1) {
			const [card] = feeds.splice(idx, 1);
			if (card) {
				const insertAt = Math.max(0, activeIndex - 1);
				feeds.splice(insertAt, 0, card);
				feeds = [...feeds];
				activeIndex = insertAt;
			}
		}
	}
	session.revertCount();
	noticeMessage = message;
	liveRegionMessage = message;
}

async function commitQueue(
	link: string,
	commitOptions?: { keepalive?: boolean },
): Promise<void> {
	inFlightQueueCount++;
	syncPendingQueueCount(session.pending?.kind === "queue");

	const prepared = pendingQueueTargets.get(link);
	pendingQueueTargets.delete(link);
	const feed = feeds.find(
		(f) =>
			canonicalize(f.link) === link || canonicalize(f.normalizedUrl) === link,
	);
	const title = prepared?.title ?? feed?.title;
	const targetUrl = prepared?.url ?? feed?.normalizedUrl ?? link;

	try {
		let articleId =
			prepared?.resolvedArticleId ||
			feed?.articleId?.trim() ||
			articlePrefetcher.getCachedArticleId(targetUrl)?.trim() ||
			"";

		const articleIdPromise = prepared?.articleIdPromise;
		if (
			!articleId &&
			articleIdPromise !== null &&
			articleIdPromise !== undefined
		) {
			articleId = await articleIdPromise;
		}

		if (!articleId) {
			failDeferredQueue(link, queueFailureNotice(title));
			return;
		}

		// The reader may have added it while the card could still be taken back.
		if (readTodayQueue.isQueued(articleId)) return;

		const result = await readTodayQueue.queue({
			articleId,
			surface: ReadingSurface.SWIPE,
			title,
			url: targetUrl,
			sourceName: prepared?.sourceName ?? feed?.author,
			imageUrl:
				prepared?.imageUrl ??
				feed?.ogImageProxyUrl ??
				articlePrefetcher.getCachedOgImage(targetUrl) ??
				"",
			keepalive: commitOptions?.keepalive,
		});

		if (!isQueueSuccessOutcome(result.outcome)) {
			const cap = result.cap > 0 ? result.cap : readTodayQueue.cap;
			const msg =
				result.outcome === QueueArticleOutcome.QUEUE_FULL
					? fullQueueNotice(cap)
					: queueFailureNotice(title);
			failDeferredQueue(link, msg);
		}
	} catch {
		failDeferredQueue(link, queueFailureNotice(title));
	} finally {
		inFlightQueueCount = Math.max(0, inFlightQueueCount - 1);
		syncPendingQueueCount(session.pending?.kind === "queue");
	}
}

// Initialize read feeds
onMount(() => {
	if (!browser) return;

	const initializeReadFeeds = async () => {
		try {
			const res = await getReadFeedsWithCursorClient(undefined, 32);
			const links = new Set<string>();
			if (res?.data) {
				res.data.forEach((feed: SanitizedFeed) => {
					links.add(canonicalize(feed.link));
				});
			}
			readFeeds = links;
		} catch (err) {
			console.warn("Failed to initialize read feeds:", err);
		}
	};

	if ("requestIdleCallback" in window) {
		window.requestIdleCallback(() => void initializeReadFeeds());
	} else {
		setTimeout(() => void initializeReadFeeds(), 100);
	}
});

// Hydrate Read today queue so remainingSlots and unread filtering are accurate
onMount(() => {
	void readTodayQueue.refresh().catch(() => {
		// Keep default cap when queue refresh fails on mount
	});
});

// Initial load if needed
onMount(() => {
	if (feeds.length === 0 && hasMore) {
		void loadMore();
	} else {
		isInitialLoading = false;
		if (activeFeed) {
			void articlePrefetcher.ensureContent(activeFeed.normalizedUrl);
		}
	}
});

// Load feed sources for filter
onMount(() => {
	void (async () => {
		try {
			feedSources = await listSubscriptionsClient();
		} catch (e) {
			console.warn("Failed to load feed sources:", e);
		}
	})();
});

// Wire OGP image callback for reactivity
onMount(() => {
	articlePrefetcher.setOnOgImageFetched(() => {
		ogImageVersion++;
	});
	return () => articlePrefetcher.setOnOgImageFetched(null);
});

// Commit the pending action when the surface is left or backgrounded
onMount(() => {
	isMounted = true;
	const flushKeepalive = () => session.flush({ keepalive: true });
	const onVisibilityChange = () => {
		if (document.visibilityState === "hidden") {
			flushKeepalive();
		}
	};
	window.addEventListener("pagehide", flushKeepalive);
	document.addEventListener("visibilitychange", onVisibilityChange);
	return () => {
		isMounted = false;
		window.removeEventListener("pagehide", flushKeepalive);
		document.removeEventListener("visibilitychange", onVisibilityChange);
		session.flush();
		readTodayQueue.setPendingQueueCount(0);
	};
});

$effect(() => {
	const pending = readTodayQueue.pendingNotice;
	if (!pending) return;
	noticeMessage = pending;
	liveRegionMessage = pending;
	readTodayQueue.clearPendingNotice();
});

// Wire articleId callback to trigger batch image prefetch in visual-preview mode
onMount(() => {
	if (!isVisualPreview) return;

	articlePrefetcher.setOnArticleIdCached((feedUrl, articleId) => {
		const index = feeds.findIndex((f) => f.normalizedUrl === feedUrl);
		if (index < activeIndex) return;
		if (index === activeIndex && currentOgImage) return;
		batchPrefetchImagesClient([articleId])
			.then((results) => {
				for (const info of results) {
					if (info.articleId === articleId && info.proxyUrl) {
						articlePrefetcher.seedCache(
							feedUrl,
							articlePrefetcher.getCachedContent(feedUrl) || "",
							articleId,
							info.proxyUrl,
						);
					}
				}
			})
			.catch((err) => {
				console.warn(
					"[SwipeFeedScreen] Batch image prefetch for new articleId failed:",
					err,
				);
			});
	});
	return () => articlePrefetcher.setOnArticleIdCached(null);
});

// Filter remaining (not-yet-swiped) deck items whenever queue membership changes
// without shifting cards before activeIndex.
$effect(() => {
	void readTodayQueue.items;
	if (activeIndex >= feeds.length) return;
	const tail = feeds.slice(activeIndex);
	if (!tail.some((f) => isFeedQueued(f))) return;
	feeds = [
		...feeds.slice(0, activeIndex),
		...tail.filter((f) => !isFeedQueued(f)),
	];
});

// The card's og:image, as a signed proxy path or null.
const currentOgImage = $derived.by(() => {
	void ogImageVersion;
	if (!activeFeed) return null;
	return (
		activeFeed.ogImageProxyUrl ||
		articlePrefetcher.getCachedOgImage(activeFeed.normalizedUrl)
	);
});

// Prefetch next feeds.
$effect(() => {
	if (feeds.length > 0) {
		articlePrefetcher.triggerPrefetch(feeds, activeIndex, prefetchAhead);
	}
});

// Load more when running low
$effect(() => {
	if (!isLoading && !error && hasMore && feeds.length - activeIndex < 5) {
		void loadMore();
	}
});

function filterIncomingFeeds(newFeeds: RenderFeed[]): RenderFeed[] {
	const seenLinks = new Set(feeds.map((f) => canonicalize(f.link)));
	return newFeeds.filter((f) => {
		const link = canonicalize(f.link);
		if (
			seenLinks.has(link) ||
			readFeeds.has(link) ||
			dismissedLinks.has(link) ||
			isFeedQueued(f)
		) {
			return false;
		}
		seenLinks.add(link);
		return true;
	});
}

async function loadMore() {
	if (isLoading || !hasMore) return;
	const generation = ++loadGeneration;
	isLoading = true;
	error = null;

	const isFirstLoad = feeds.length === 0;
	const requestExcludedIds =
		excludedFeedLinkIds.length > 0 ? [...excludedFeedLinkIds] : undefined;
	let emptyPages = 0;

	try {
		while (hasMore) {
			const requestCursor = cursor ?? undefined;
			const res = await getFeedsWithCursorClient(
				requestCursor,
				PAGE_SIZE,
				requestExcludedIds,
			);
			if (generation !== loadGeneration) return;
			const newFeeds = res.data.map((f: SanitizedFeed) => toRenderFeed(f));
			const filtered = filterIncomingFeeds(newFeeds);

			cursor = res.next_cursor || null;
			hasMore = Boolean(res.next_cursor);

			if (filtered.length > 0) {
				feeds = [...feeds, ...filtered];
				isInitialLoading = false;

				if (isFirstLoad) {
					const firstFeed = filtered[0];
					if (firstFeed) {
						const cacheKey = firstFeed.normalizedUrl;

						if (!articlePrefetcher.getCachedContent(cacheKey)) {
							getFeedContentOnTheFlyClient(cacheKey)
								.then((articleRes) => {
									if (articleRes.content) {
										articlePrefetcher.seedCache(
											cacheKey,
											articleRes.content,
											articleRes.article_id || "",
											articleRes.og_image_proxy_url || null,
										);
									}
								})
								.catch((err) => {
									console.warn(
										`[SwipeFeedScreen] Failed to fetch article content for first feed: ${cacheKey}`,
										err,
									);
								});
						}
					}
				} else if (isVisualPreview) {
					triggerBatchImagePrefetch(filtered);
				}
				break;
			}

			emptyPages++;
			if (!hasMore) {
				break;
			}
			if (emptyPages >= MAX_EMPTY_FILTERED_PAGES) {
				error = "Could not find new articles in several pages.";
				break;
			}
		}
	} catch (err) {
		if (generation !== loadGeneration) return;
		console.warn("Failed to load feeds:", err);
		error = "Could not load feeds.";
	} finally {
		if (generation === loadGeneration) {
			isLoading = false;
			isInitialLoading = false;
		}
	}
}

function triggerBatchImagePrefetch(newFeeds: RenderFeed[]) {
	const articleIds: string[] = [];
	for (const feed of newFeeds.slice(0, 10)) {
		if (feed.articleId) {
			articleIds.push(feed.articleId);
		}
	}
	if (articleIds.length === 0) return;

	batchPrefetchImagesClient(articleIds)
		.then((results) => {
			for (const info of results) {
				for (const feed of newFeeds) {
					if (feed.articleId === info.articleId && info.proxyUrl) {
						articlePrefetcher.seedCache(
							feed.normalizedUrl,
							articlePrefetcher.getCachedContent(feed.normalizedUrl) || "",
							info.articleId,
							info.proxyUrl,
						);
						break;
					}
				}
			}
		})
		.catch((err) => {
			console.warn("[SwipeFeedScreen] Batch image prefetch failed:", err);
		});
}

function handleExclude(ids: string[]) {
	excludedFeedLinkIds = ids;
	resetAndReload();
}

function handleClearExclusion() {
	excludedFeedLinkIds = [];
	resetAndReload();
}

function resetAndReload() {
	loadGeneration++;
	isLoading = false;
	error = null;
	feeds = [];
	activeIndex = 0;
	cursor = null;
	hasMore = true;
	isInitialLoading = true;
	void loadMore();
}

function handleDismiss(direction: number, cardId?: string): boolean {
	if (!activeFeed) return false;
	if (cardId !== undefined && cardId !== activeFeed.id) return false;

	noticeMessage = null;
	const kind: DismissKind = direction > 0 ? "queue" : "pass";

	if (kind === "queue" && readTodayQueue.remainingSlots <= 0) {
		const msg = fullQueueNotice(readTodayQueue.cap);
		noticeMessage = msg;
		liveRegionMessage = msg;
		return false;
	}

	presses.start();
	const currentLink = canonicalize(activeFeed.link);
	dismissedLinks.add(currentLink);

	if (kind === "pass") {
		readFeeds.add(currentLink);
		readFeeds = new Set(readFeeds);
		articlePrefetcher.markAsDismissed(currentLink);
		liveRegionMessage = "Passed";
	} else {
		prepareQueueTarget(activeFeed, currentLink);
		liveRegionMessage = "Added to Read today";
	}

	setTimeout(() => {
		liveRegionMessage = "";
	}, 1000);

	activeIndex++;
	session.dismiss(currentLink, kind);

	// With no next card on screen there may be no next dismissal — commit
	// now rather than gambling on the pagehide flush surviving unload.
	if (!feeds[activeIndex]) {
		session.flush();
	}

	return true;
}

/** Retry goes away while it loads, so the filter takes the focus. */
async function retryLoad() {
	const loading = loadMore();
	await tick();
	if (document.activeElement === document.body) {
		document
			.querySelector<HTMLElement>('[data-testid="swipe-filter-trigger"]')
			?.focus();
	}
	await loading;
}

async function handleUndo() {
	noticeMessage = null;
	const restored = session.undo();
	if (!restored) return;

	if (restored.kind === "queue") {
		pendingQueueTargets.delete(restored.link);
	}

	dismissedLinks.delete(restored.link);
	if (restored.kind === "pass") {
		readFeeds.delete(restored.link);
		readFeeds = new Set(readFeeds);
	}
	// A changed filter reloads the pile, and then there is no card to bring back.
	const behind = feeds[activeIndex - 1];
	const inPile =
		behind !== undefined && canonicalize(behind.link) === restored.link;
	// The reader may have added it meanwhile, and the pile leaves those out.
	const stays = inPile && restored.kind === "queue" && isFeedQueued(behind);
	const returns = inPile && !stays;
	if (returns) activeIndex--;

	liveRegionMessage = returns
		? "Returned card to the pile"
		: stays
			? "It is already in Read today."
			: restored.kind === "queue"
				? "Adding it to Read today was cancelled."
				: "Marking it as read was cancelled.";
	setTimeout(() => {
		liveRegionMessage = "";
	}, 1000);

	// Undo leaves the page with the pending action; focus goes back to the button it undid.
	await tick();
	const pressed = restored.kind === "queue" ? queueButton : passButton;
	const filter = '[data-testid="swipe-filter-trigger"]';
	(pressed?.isConnected
		? pressed
		: document.querySelector<HTMLElement>(filter)
	)?.focus();
}

function handleArticleIdResolved(feedLink: string, articleId: string) {
	// Only reassign when something actually changed: `feeds` drives the prefetch
	// $effect, and every card called this on mount, so an unconditional rebuild
	// re-ran the effect (and rescheduled the prefetch ladder) for nothing.
	const index = feeds.findIndex((f) => f.link === feedLink);
	if (index === -1 || feeds[index]?.articleId === articleId) return;
	feeds = feeds.map((f, i) => (i === index ? { ...f, articleId } : f));
}

function removeArticlesByIdsFromDeck(articleIds: string[]) {
	if (articleIds.length === 0) return;
	const idSet = new Set(articleIds);
	for (const f of feeds) {
		if (f.articleId && idSet.has(f.articleId)) {
			readFeeds.add(canonicalize(f.link));
		}
	}
	readFeeds = new Set(readFeeds);
	if (activeIndex >= feeds.length) return;
	const tail = feeds.slice(activeIndex);
	if (!tail.some((f) => f.articleId && idSet.has(f.articleId))) return;
	feeds = [
		...feeds.slice(0, activeIndex),
		...tail.filter((f) => !f.articleId || !idSet.has(f.articleId)),
	];
}

function handleOpenArticle() {
	if (!activeFeed) return;
	noticeMessage = null;
	openReaderOverlay({
		surface: ReadingSurface.SWIPE,
		items: feeds.map(renderFeedToReaderItem),
		currentIndex: activeIndex,
		onArticleIdResolved: (url, articleId) => {
			const match = feeds.find(
				(f) => f.normalizedUrl === url || f.link === url,
			);
			if (match) {
				handleArticleIdResolved(match.link, articleId);
			}
		},
		onArticlesRead: removeArticlesByIdsFromDeck,
	});
}
</script>

<div class="a-page swipe-screen">
	<!-- Live Region -->
	<div
		aria-live="polite"
		aria-atomic="true"
		class="sr-only"
	>
		{liveRegionMessage}
	</div>

	<DispatchHeader
		readToday={readTodayQueue.readCountSince}
		swiped={session.readCount}
		onOpenFilter={() => {
			isFilterSheetOpen = true;
		}}
		filterActive={excludedFeedLinkIds.length > 0}
	/>

	{#if noticeMessage}
		<Notice
			tone={noticeMessage.startsWith("Could not") ? "bad" : "warn"}
			data-testid="swipe-notice"
		>{noticeMessage}</Notice>
	{/if}

	{#if isInitialLoading}
		<div class="deck-state"><StateBlock state="loading" label="Loading feeds" /></div>
	{:else if error && !activeFeed}
		<div class="deck-state">
			<StateBlock
				state="error"
				title={error}
				text="What you sorted is kept."
				onretry={() => void retryLoad()}
			/>
		</div>
	{:else if activeFeed}
		<div class="card-container">
			<!-- Next card (background) -->
			{#if nextFeed}
				<div class="background-card" aria-hidden="true"></div>
			{/if}

			<!-- Active card -->
			{#key activeFeed.id}
				<VisualPreviewCard
					feed={activeFeed}
					statusMessage={liveRegionMessage}
					onDismiss={handleDismiss}
					onOpenArticle={handleOpenArticle}
					thumbnailProxyUrl={currentOgImage}
					isBusy={isLoading}
					isLcp={activeIndex === 0}
				/>
			{/key}

			<SwipeLoadingOverlay isVisible={isLoading} />
		</div>
	{:else if isLoading}
		<div class="deck-state"><StateBlock state="loading" label="Loading feeds" /></div>
	{:else}
		<div class="deck-state">
			<StateBlock state="empty" title="No more feeds." text="New articles appear here after your feeds are fetched.">
				{#snippet actions()}
					<Button variant="secondary" onclick={() => resetAndReload()}>Refresh</Button>
				{/snippet}
			</StateBlock>
		</div>
	{/if}

	<div class="swipe-foot">
		<!-- The row is kept while empty, so the buttons never move under a finger. -->
		<div class="a-btnrow undo-row">
			{#if session.pending}
				<Button
					variant="quiet"
					class={["undo", session.pending.kind === "queue" && "undo--queue"]}
					onclick={() => void handleUndo()}
					data-testid="dispatch-undo"
				>Undo</Button>
			{/if}
		</div>

		{#if !isInitialLoading && activeFeed}
			<div
				class="a-btnrow"
				data-testid="swipe-actions"
				onclickcapture={presses.drop}
			>
				<Button
					variant="secondary"
					bind:element={passButton}
					data-testid="swipe-pass-button"
					onclick={() => handleDismiss(-1)}
				>Pass</Button>
				<Button
					bind:element={queueButton}
					aria-disabled={!canQueue ? "true" : undefined}
					data-testid="swipe-queue-button"
					onclick={() => handleDismiss(1)}
				>Read today</Button>
			</div>
		{/if}
	</div>

	<SwipeFilterSortSheet
		bind:open={isFilterSheetOpen}
		sources={feedSources}
		excludedFeedLinkIds={excludedFeedLinkIds}
		onExclude={handleExclude}
		onClearExclusion={handleClearExclusion}
	/>
</div>

<style>
	.swipe-screen {
		height: 100dvh;
		width: 100%;
		max-width: 34rem;
		margin-inline: auto;
		display: flex;
		flex-direction: column;
		overflow: hidden;
		background: var(--surface-bg);
		padding-bottom: 0;
	}

	@media (width >= 64rem) {
		.swipe-screen {
			padding-inline: var(--space-10);
		}
	}

	.deck-state {
		flex: 1;
		min-height: 0;
		overflow-y: auto;
	}

	/* Reaches past the page's margins, so a flicked card is cut at the edge of the screen. */
	.card-container {
		position: relative;
		flex: 1;
		min-height: 0;
		margin-inline: calc(-1 * var(--space-5));
		padding-inline: var(--space-5);
		overflow: hidden;
	}

	.background-card {
		position: absolute;
		width: calc(100% - 2 * var(--space-5));
		height: 100%;
		background: var(--surface-bg);
		border: var(--rule-row) solid var(--surface-border);
		opacity: 0.35;
		pointer-events: none;
	}

	.swipe-foot {
		flex-shrink: 0;
		margin-top: auto;
		padding-bottom: calc(var(--space-3) + env(safe-area-inset-bottom, 0px));
	}

	.undo-row {
		min-height: var(--target-min);
		margin-block: var(--space-1);
	}

	@media (height < 500px) {
		.undo-row {
			margin-block: 0;
		}

		.swipe-foot {
			padding-bottom: calc(var(--space-1) + env(safe-area-inset-bottom, 0px));
		}
	}

	.undo-row :global(.undo) {
		grid-column: 1;
		justify-content: center;
		text-align: center;
	}

	.undo-row :global(.undo--queue) {
		grid-column: 2;
	}
</style>
