<script lang="ts" module>
export type { FeedGridApi, RemoveFeedResult } from "./feed-grid-types";
</script>

<script lang="ts">
	import type { Snippet } from "svelte";
	import { getFeedsWithCursorClient, getAllFeedsWithCursorClient } from "#lib/api/client/feeds.js";
	import { appendUniqueFeeds } from "#lib/domain/feed/dedupe.js";
	import LoadFailed from "#lib/lists/LoadFailed.svelte";
	import { createLatestRequest } from "#lib/lists/latest-request.js";
	import { createLoadMore } from "#lib/lists/load-more.svelte.js";
	import { createPressHold } from "#lib/lists/press-hold.js";
	import { rememberList } from "#lib/lists/remember-list.js";
	import { readTodayQueue } from "#lib/reading/read-today-queue.svelte.js";
	import type { RenderFeed } from "#lib/schema/feed.js";
	import { serverMessage } from "#lib/utils/errorClassification.js";
	import type { FeedGridApi, RemoveFeedResult } from "./feed-grid-types";
	import DesktopFeedCard from "./DesktopFeedCard.svelte";
	import { onDestroy, onMount, untrack } from "svelte";
	import { infiniteScroll } from "#lib/actions/infinite-scroll.js";

	interface Props {
		onSelectFeed: (feed: RenderFeed, index: number, totalCount: number) => void;
		unreadOnly?: boolean;
		excludedFeedLinkIds?: string[];
		onReady?: (api: FeedGridApi) => void;
		fetchFn?: (cursor?: string, limit?: number) => Promise<import("#lib/api.js").CursorResponse<RenderFeed>>;
		cardRenderer?: Snippet<[{ feed: RenderFeed; index: number; isRead: boolean; onSelect: (feed: RenderFeed) => void }]>;
		gridClass?: string;
		/** data-testid for the grid element itself, so a caller can assert its layout. */
		gridTestId?: string;
		emptyText?: string;
		loadingText?: string;
		/**
		 * Rows the page already has — server-rendered on the first paint of
		 * `/feeds`. They are shown immediately and the first cursor page is
		 * merged in behind them, deduped by id.
		 */
		initialFeeds?: RenderFeed[];
		/**
		 * Richer stand-ins for `emptyText` / `loadingText`. The phone layouts each
		 * brought their own — a labelled empty region with an ornament and a way
		 * out, and a shimmer skeleton — and those are the ones worth keeping, so
		 * they are passed in rather than lost when their bespoke list was deleted.
		 */
		emptyContent?: Snippet;
		loadingContent?: Snippet;
		excludeQueued?: boolean;
	}

	let { onSelectFeed, unreadOnly = false, excludedFeedLinkIds = [], onReady, fetchFn, cardRenderer, gridClass = "grid grid-cols-2 md:grid-cols-3 lg:grid-cols-3 gap-4", gridTestId, emptyText = "No dispatches on the wire", loadingText = "Retrieving dispatches", initialFeeds = [], emptyContent, loadingContent, excludeQueued = false }: Props = $props();

	// Track initial load completion to only animate first batch
	let initialLoadDone = $state(false);

	// Simple state for infinite scroll.
	//
	// Seeded from `initialFeeds` so a server-rendered first screen is on the
	// page before any request goes out; `loadFeeds` merges the first cursor page
	// into it rather than replacing it.
	// svelte-ignore state_referenced_locally
	let feeds = $state<RenderFeed[]>([...initialFeeds]);

	/**
	 * The server-rendered rows, held separately so a *fresh* load can put them
	 * back under the first cursor page instead of blinking them away.
	 *
	 * Dropped the moment the list stops being about the same query — a filter
	 * change or an explicit refresh — because the seed was rendered for the
	 * unfiltered wire and would otherwise reappear under a filter that excludes
	 * it. Plain `let`, not `$state`: nothing reads it outside a load.
	 *
	 * A one-time capture on purpose — the seed is what the server rendered for
	 * this arrival, and a later value would be a different page's first screen.
	 */
	// svelte-ignore state_referenced_locally
	let seedFeeds: RenderFeed[] = [...initialFeeds];

	// Track removed feed URLs for optimistic updates
	let removedUrls = $state<Set<string>>(new Set());

	const latest = createLatestRequest();
	const more = createLoadMore(latest);
	const presses = createPressHold();

	// The server's order is the list's order: newest first on the wire, last read
	// first on the morgue desk, last clipped first in the clippings file.
	const visibleFeeds = $derived(
		feeds.filter((feed) => {
			if (removedUrls.has(feed.normalizedUrl)) return false;
			if (unreadOnly && feed.isRead) return false;
			if (
				excludeQueued &&
				(readTodayQueue.isQueued(feed.articleId) ||
					readTodayQueue.isQueued(feed.normalizedUrl || feed.link))
			) {
				return false;
			}
			return true;
		}),
	);

	/**
	 * Connect-RPC serialises an absent cursor as the empty string — proto3 has no
	 * nullable `string` — so a terminal page arrives as `{ next_cursor: "",
	 * has_more: false }`. Reading `next_cursor` for truthiness rather than for
	 * `!== null` is what stops the infinite-scroll sentinel re-requesting page
	 * one forever (the `each_key_duplicate` crash on /feeds).
	 */
	function nextCursorOf(result: { next_cursor?: string | null }): string | undefined {
		return result.next_cursor ? result.next_cursor : undefined;
	}

	function hasMorePages(result: { next_cursor?: string | null; has_more?: boolean }): boolean {
		return result.has_more ?? Boolean(result.next_cursor);
	}

	/**
	 * A backend with nothing filed answers 404. That is an empty shelf, not a
	 * failure, and rendering it as an error stripe told readers something had
	 * broken when the honest answer was "nothing here yet".
	 */
	function isNotFound(err: unknown): boolean {
		return err instanceof Error && err.message.includes("404");
	}

	const PAGE_SIZE = 20;

	/** Fetch feeds using the correct API based on unreadOnly or custom fetchFn */
	function fetchFeedsApi(cursor?: string, limit: number = PAGE_SIZE) {
		if (fetchFn) return fetchFn(cursor, limit);
		if (unreadOnly) {
			return getFeedsWithCursorClient(cursor, limit, excludedFeedLinkIds.length > 0 ? excludedFeedLinkIds : undefined);
		}
		return getAllFeedsWithCursorClient(cursor, limit, excludedFeedLinkIds.length > 0 ? excludedFeedLinkIds : undefined);
	}

	type FeedPage = Awaited<ReturnType<typeof fetchFeedsApi>>;

	async function fetchPage(cursor?: string, limit?: number): Promise<FeedPage> {
		try {
			return await fetchFeedsApi(cursor, limit);
		} catch (err) {
			if (isNotFound(err)) return { data: [], next_cursor: null, has_more: false };
			throw err;
		}
	}

	function followCursor(result: FeedPage): void {
		nextCursor = nextCursorOf(result);
		hasNextPage = hasMorePages(result);
		if ((result.data ?? []).length === 0) autoRefillStopped = true;
	}

	/**
	 * Synchronously removes a feed by URL and returns navigation info.
	 * This is the key fix for the race condition - no async operations here.
	 *
	 * Navigation behavior:
	 * - If there's a next feed, return its URL (navigate forward)
	 * - If no next feed (was viewing last item), return null (close modal)
	 */
	function removeFeedByUrl(url: string): RemoveFeedResult {
		// Find the index of the feed being removed BEFORE mutation
		const currentIndex = visibleFeeds.findIndex((f) => f.normalizedUrl === url);

		// If URL not found, return null to close modal (defensive)
		if (currentIndex === -1) {
			return { nextFeedUrl: null, totalCount: visibleFeeds.length };
		}

		const wasLastItem = currentIndex === visibleFeeds.length - 1;

		// Calculate the remaining visible feeds in the order on screen
		// before mutating removedUrls so nextFeedUrl matches what the reader sees.
		const newVisibleFeeds = visibleFeeds.filter((f) => f.normalizedUrl !== url);

		// Synchronously update removed URLs
		removedUrls = new Set(removedUrls).add(url);
		presses.start();

		const totalCount = newVisibleFeeds.length;

		if (totalCount === 0) {
			return { nextFeedUrl: null, totalCount: 0 };
		}

		// If the removed item was the last one, return null to signal "close modal"
		// (Don't navigate to previous - this matches expected UX)
		if (wasLastItem) {
			return { nextFeedUrl: null, totalCount };
		}

		// Return the item at the same index (which is now the "next" item)
		// Safety check: ensure index is within bounds
		if (currentIndex >= newVisibleFeeds.length) {
			return { nextFeedUrl: null, totalCount };
		}

		return {
			nextFeedUrl: newVisibleFeeds[currentIndex]!.normalizedUrl,
			totalCount,
		};
	}

	/**
	 * Puts a removed feed back. The feed object itself was never dropped from
	 * `feeds` — only masked by `removedUrls` — so this is the exact inverse of
	 * `removeFeedByUrl`, order included.
	 */
	function restoreFeedByUrl(url: string): void {
		if (!removedUrls.has(url)) return;
		const next = new Set(removedUrls);
		next.delete(url);
		removedUrls = next;
	}

	/**
	 * Get a feed by its URL.
	 */
	function getFeedByUrl(url: string): RenderFeed | null {
		return visibleFeeds.find((f) => f.normalizedUrl === url) ?? null;
	}

	/**
	 * Fetch a replacement feed in the background (fire-and-forget).
	 * Separated from removeFeedByUrl to avoid race conditions.
	 */
	function fetchReplacementFeed(): void {
		if (!hasNextPage || !nextCursor) return;

		void more.run(async (isCurrent) => {
			try {
				const result = await fetchPage(nextCursor, 1);
				if (!isCurrent()) return;
				feeds = appendUniqueFeeds(feeds, result.data ?? []);
				followCursor(result);
			} catch (err) {
				// The reader asked for a card to go, not for this one to come.
				console.error("Failed to fetch replacement feed:", err);
			}
		});
	}

	function markFeedReadByArticleIds(articleIds: string[]): void {
		if (articleIds.length === 0) return;
		const idSet = new Set(articleIds);
		if (unreadOnly) {
			const nextRemoved = new Set(removedUrls);
			let changed = false;
			for (const feed of feeds) {
				if (feed.articleId && idSet.has(feed.articleId)) {
					nextRemoved.add(feed.normalizedUrl);
					changed = true;
				}
			}
			if (changed) {
				removedUrls = nextRemoved;
			}
		} else {
			let changed = false;
			const updated = feeds.map((feed) => {
				if (feed.articleId && idSet.has(feed.articleId) && !feed.isRead) {
					changed = true;
					return { ...feed, isRead: true };
				}
				return feed;
			});
			if (changed) {
				feeds = updated;
			}
		}
	}

	function setFeedArticleId(url: string, articleId: string): void {
		if (!articleId) return;
		const index = feeds.findIndex(
			(f) => f.normalizedUrl === url || f.link === url,
		);
		if (index === -1 || feeds[index]?.articleId === articleId) return;
		feeds = feeds.map((f, i) => (i === index ? { ...f, articleId } : f));
	}

	/**
	 * Refresh the feed list from scratch.
	 * Used for Safari connection recovery after prolonged background, and
	 * whenever the filters ask a different question.
	 */
	function refresh(): void {
		seedFeeds = [];
		feeds = [];
		nextCursor = undefined;
		hasNextPage = true;
		autoRefillStopped = false;
		removedUrls = new Set();
		void loadFirstPage();
	}

	// Track if onReady has been called
	let onReadyCalled = false;

	// Expose API to parent - only on initial mount
	$effect(() => {
		if (onReadyCalled || isLoading) return;

		onReadyCalled = true;
		onReady?.({
			removeFeedByUrl,
			restoreFeedByUrl,
			getVisibleFeeds: () => visibleFeeds,
			getFeedByUrl,
			fetchReplacementFeed,
			markFeedReadByArticleIds,
			setFeedArticleId,
			refresh,
		});
	});
	let isLoading = $state(true);
	/** Page one did not arrive. A later page that did not is `more.failed`. */
	let error = $state<Error | null>(null);
	let nextCursor = $state<string | undefined>(undefined);
	let hasNextPage = $state(true);
	let autoRefillStopped = $state(false);

	async function loadFirstPage() {
		const isCurrent = latest.next();
		more.reset();
		isLoading = true;
		error = null;
		try {
			const result = await fetchPage();
			if (!isCurrent()) return;
			// Always merged rather than concatenated, on the first page as well as
			// on later ones. The keyed `{#each}` below cannot hold two siblings
			// under the same key — a duplicate is a hard runtime error, not a
			// warning (https://svelte.dev/e/each_key_duplicate) — and duplicates
			// arrive from two directions: the server-rendered `initialFeeds` the
			// first cursor page overlaps with, and cursor pages that overlap each
			// other when the wire gained a row between requests. `appendUniqueFeeds`
			// also matches on `normalizedUrl`, because the SSR read and the client
			// read are two separate queries and the same article can come back
			// under two different row ids. Page one leads, so a row that arrived
			// between the two reads is on top.
			feeds = appendUniqueFeeds(
				appendUniqueFeeds([], result.data ?? []),
				seedFeeds,
			);
			followCursor(result);
		} catch (err) {
			if (isCurrent()) error = err as Error;
		} finally {
			if (isCurrent()) isLoading = false;
		}
	}

	async function loadMore() {
		if (!hasNextPage) return;
		await more.run(async (isCurrent) => {
			const result = await fetchPage(nextCursor);
			if (!isCurrent()) return;
			feeds = appendUniqueFeeds(feeds, result.data ?? []);
			followCursor(result);
		});
	}

	/**
	 * Announced to screen readers when a retry lands. A retry replaces the error
	 * stripe with a grid of cards, which is a big visual change and a silent one:
	 * focus stays on a Retry button that is no longer there. The phone lists this
	 * grid replaces each carried a live region for exactly this, so it moves here
	 * rather than being lost with them.
	 */
	let statusMessage = $state("");
	let statusTimer: ReturnType<typeof setTimeout> | null = null;

	function announce(message: string) {
		if (statusTimer) clearTimeout(statusTimer);
		statusMessage = message;
		statusTimer = setTimeout(() => {
			statusMessage = "";
			statusTimer = null;
		}, 2000);
	}

	onDestroy(() => {
		if (statusTimer) clearTimeout(statusTimer);
	});

	async function retry() {
		await loadFirstPage();
		if (!error) announce("The list was reloaded.");
	}

	const filterKey = $derived(`${unreadOnly}:${excludedFeedLinkIds.join(",")}`);
	// svelte-ignore state_referenced_locally
	let loadedFilterKey = filterKey;

	$effect(() => {
		if (filterKey === loadedFilterKey) return;
		loadedFilterKey = filterKey;
		untrack(refresh);
	});

	rememberList(
		"feed-grid",
		() =>
			isLoading || feeds.length === 0
				? null
				: {
						feeds: $state.snapshot(feeds),
						removed: [...removedUrls],
						nextCursor,
						hasNextPage,
						filterKey: loadedFilterKey,
					},
		(saved) => {
			// Page one is on its way by now, and would replace what is put back.
			latest.next();
			more.reset();
			isLoading = false;
			error = null;
			feeds = saved.feeds;
			removedUrls = new Set(saved.removed);
			nextCursor = saved.nextCursor;
			hasNextPage = saved.hasNextPage;
			loadedFilterKey = saved.filterKey;
			initialLoadDone = true;
		},
	);

	$effect(() => {
		if (excludeQueued && !readTodayQueue.hasLoaded && !readTodayQueue.isLoading) {
			void readTodayQueue.refresh().catch(() => {});
		}
	});

	// When hidden rows (queued or marked read) drop visible count below a page,
	// pull the next page automatically so pagination does not stall.
	$effect(() => {
		if (
			isLoading ||
			more.loading ||
			more.failed ||
			error ||
			!hasNextPage ||
			autoRefillStopped
		) {
			return;
		}
		if (visibleFeeds.length < feeds.length && visibleFeeds.length < PAGE_SIZE) {
			void loadMore();
		}
	});

	onMount(async () => {
		await loadFirstPage();
		// Mark initial load done so subsequent infinite scroll items appear instantly
		setTimeout(() => { initialLoadDone = true; }, 600);
	});

</script>

{#snippet restOfList()}
	{#if error}
		<LoadFailed message={serverMessage(error)} onRetry={() => void retry()} />
	{:else if more.failed}
		<LoadFailed onRetry={() => void loadMore()} />
	{:else}
		<div
			use:infiniteScroll={{
				callback: loadMore,
				// `isLoading` is in the guard because a server-rendered first
				// screen is on the page *before* the first request answers, and on
				// a phone that screen is short enough that the sentinel is already
				// in view. Without it the sentinel fired straight away and page one
				// was requested twice.
				disabled: isLoading || more.loading || !hasNextPage || autoRefillStopped,
				threshold: 0.1,
				rootMargin: "0px 0px 200px 0px",
			}}
			class="load-more"
			role="status"
			aria-live="polite"
		>
			{#if more.loading}
				<div class="loading-state">
					<span class="loading-pulse"></span>
					<span class="loading-text">Loading more&hellip;</span>
				</div>
			{:else if hasNextPage}
				<p class="scroll-hint">Scroll for more</p>
			{:else}
				<p class="scroll-hint">End of wire</p>
			{/if}
		</div>
	{/if}
{/snippet}

<div class="wire-container" onclickcapture={presses.drop}>
	<div class="sr-only" role="status" aria-live="polite" aria-atomic="true">{statusMessage}</div>

	<!--
		`isLoading` alone would hide a server-rendered first screen behind a
		spinner until the first client request answered — which is the whole
		point of having sent it. Show what is already here; the fetch merges
		into it.
	-->
	{#if isLoading && visibleFeeds.length === 0}
		{#if loadingContent}
			{@render loadingContent()}
		{:else}
			<div class="loading-state">
				<span class="loading-pulse"></span>
				<span class="loading-text">{loadingText}&hellip;</span>
			</div>
		{/if}
	{:else if visibleFeeds.length === 0}
		{#if error || more.failed}
			{@render restOfList()}
		{:else}
			{#if emptyContent}
				{@render emptyContent()}
			{:else}
				<p class="empty-state">{emptyText}</p>
			{/if}
			{#if hasNextPage}
				{@render restOfList()}
			{/if}
		{/if}
	{:else}
		<div class={gridClass} data-testid={gridTestId}>
			{#each visibleFeeds as feed, index (feed.id)}
				<div class={initialLoadDone ? "" : "dispatch-item"} style={initialLoadDone ? "" : `--stagger: ${index};`}>
					{#if cardRenderer}
						{@render cardRenderer({ feed, index, isRead: feed.isRead ?? false, onSelect: (f) => onSelectFeed(f, index, visibleFeeds.length) })}
					{:else}
						<DesktopFeedCard {feed} isRead={feed.isRead ?? false} onSelect={(f) => onSelectFeed(f, index, visibleFeeds.length)} />
					{/if}
				</div>
			{/each}
		</div>

		{@render restOfList()}
	{/if}
</div>

<style>
	.wire-container {
		width: 100%;
	}

	.sr-only {
		position: absolute;
		left: -10000px;
		width: 1px;
		height: 1px;
		overflow: hidden;
	}

	.dispatch-item {
		opacity: 0;
		animation: entry-in 0.3s ease forwards;
		animation-delay: calc(var(--stagger) * 40ms);
	}

	.load-more {
		padding: 1.5rem 0;
	}

	.loading-state {
		display: flex;
		align-items: center;
		gap: 0.5rem;
		padding: 2rem 0;
		justify-content: center;
	}

	.loading-pulse {
		width: 8px;
		height: 8px;
		border-radius: 50%;
		background: var(--alt-ash);
		animation: pulse 1.2s ease-in-out infinite;
	}

	.loading-text {
		font-family: var(--font-body);
		font-size: 0.85rem;
		font-style: italic;
		color: var(--alt-ash);
	}

	.empty-state {
		font-family: var(--font-body);
		font-size: 0.85rem;
		color: var(--alt-ash);
		padding: 2rem 0;
		margin: 0;
		text-align: center;
	}

	.scroll-hint {
		font-family: var(--font-mono);
		font-size: 0.65rem;
		color: var(--alt-ash);
		text-align: center;
		margin: 0;
	}

	@keyframes pulse {
		0%,
		100% {
			opacity: 0.3;
		}
		50% {
			opacity: 1;
		}
	}

	@keyframes entry-in {
		to {
			opacity: 1;
		}
	}

	@media (prefers-reduced-motion: reduce) {
		.dispatch-item {
			animation: none;
			opacity: 1;
		}
		.loading-pulse {
			animation: none;
			opacity: 1;
		}
	}
</style>
