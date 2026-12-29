<script lang="ts">
import { onMount, untrack } from "svelte";
import { infiniteScroll } from "#lib/actions/infinite-scroll.js";
import { searchFeedsClient } from "#lib/api/client/feeds.js";
import DesktopFeedCard from "#lib/components/desktop/feeds/DesktopFeedCard.svelte";
import SearchFeedsClient from "#lib/components/mobile/search/SearchFeedsClient.svelte";
import { createMobileSearchSession } from "#lib/components/mobile/search/search-session.js";
import { appendUniqueById } from "#lib/domain/feed/dedupe.js";
import LoadFailed from "#lib/lists/LoadFailed.svelte";
import { createLatestRequest } from "#lib/lists/latest-request.js";
import { createLoadMore } from "#lib/lists/load-more.svelte.js";
import { rememberList } from "#lib/lists/remember-list.js";
import { renderFeedToReaderItem } from "#lib/reader/mappers.js";
import { openReaderOverlay } from "#lib/reader/reader-overlay.svelte.js";
import { ReadingSurface } from "#lib/reading/instrumentation.js";
import {
	type RenderFeed,
	sanitizeFeed,
	stripHtmlToText,
	toRenderFeed,
} from "#lib/schema/feed.js";
import type { FeedSearchResult } from "#lib/schema/search.js";
import { isDesktop } from "#lib/stores/viewport.svelte.js";
import { isImeKey } from "#lib/utils/ime.js";
import { goto } from "$app/navigation";
import { page } from "$app/state";

const initialQuery = page.url.searchParams.get("q")?.trim() ?? "";

let searchQuery = $state(initialQuery);
let lastSearchedQuery = $state("");

let feeds = $state<RenderFeed[]>([]);
let isLoading = $state(false);
let error = $state<Error | null>(null);

let cursor = $state<number | null>(null);
let hasMore = $state(false);
const latest = createLatestRequest();
const more = createLoadMore(latest);

let revealed = $state(false);
let initialLoadDone = $state(false);

/**
 * The phone search's session, held here rather than inside
 * `SearchFeedsClient`.
 *
 * That component sits inside `{#if isDesktop()}`, and the branch is now
 * genuinely reactive: rotating the phone destroys it. When it owned the query,
 * the results and the offset itself, a rotation wiped all three and left the
 * reader staring at an empty search box. The query is shared with the desk's
 * own box for the same reason — one query, two ways of drawing it, so turning
 * the device never loses what you were looking for.
 *
 * The result *lists* are still separate: the desk renders `RenderFeed` cards
 * through the detail modal and the phone renders `SearchFeedItem` results with
 * their own inline summary, and those are two pipelines rather than two
 * layouts. Unifying them is a bigger change than this one and is not what a
 * rotation regression needs.
 */
const mobileSearch = $state(createMobileSearchSession());

const dateStr = $derived(
	new Date().toLocaleDateString("en-US", {
		weekday: "long",
		year: "numeric",
		month: "long",
		day: "numeric",
	}),
);

onMount(() => {
	requestAnimationFrame(() => {
		revealed = true;
	});
});

// The phone runs its own search for ?q=, so the desk waits until it is first shown.
let deskShown = false;
$effect(() => {
	if (deskShown || !isDesktop()) return;
	deskShown = true;
	if (initialQuery) void untrack(handleSearch);
});

const toCards = (answer: FeedSearchResult): RenderFeed[] =>
	answer.results.map((item) =>
		toRenderFeed(sanitizeFeed(item, stripHtmlToText), item.tags),
	);

/** A reload searches for the same words again. */
function putInAddress(words: string) {
	if (page.url.searchParams.get("q") === words) return;
	void goto(`/feeds/search?q=${encodeURIComponent(words)}`, {
		replace: true,
		reset: false,
	});
}

async function handleSearch() {
	const isCurrent = latest.next();
	more.reset();
	feeds = [];
	error = null;
	cursor = null;
	hasMore = false;
	lastSearchedQuery = searchQuery.trim();
	isLoading = lastSearchedQuery !== "";
	if (!isLoading) return;

	putInAddress(lastSearchedQuery);
	initialLoadDone = false;
	try {
		const result = await searchFeedsClient(lastSearchedQuery, undefined, 20);
		if (!isCurrent()) return;
		if (result.error) {
			error = new Error(result.error);
			return;
		}
		// Dedupe the initial page too: Meilisearch hybrid scoring rarely but
		// occasionally returns the same id twice within a single response (the
		// fusion step can collide on adjacent scores). appendUniqueById against
		// an empty list collapses any intra-page duplicates without altering
		// the first-occurrence order.
		feeds = appendUniqueById([], toCards(result));
		cursor = result.next_cursor ?? null;
		hasMore = result.has_more ?? false;
	} finally {
		if (isCurrent()) isLoading = false;
		// Mark initial load done after animation completes so infinite scroll items render instantly
		setTimeout(() => {
			initialLoadDone = true;
		}, 600);
	}
}

const MAX_SEARCH_RESULTS = 200;

async function loadMore() {
	if (!hasMore) return;
	if (feeds.length >= MAX_SEARCH_RESULTS) {
		hasMore = false;
		return;
	}
	await more.run(async (isCurrent) => {
		const result = await searchFeedsClient(
			lastSearchedQuery,
			cursor ?? undefined,
			20,
		);
		if (result.error) throw new Error(result.error);
		if (!isCurrent()) return;
		// Dedupe by id before concat: Meilisearch hybrid pagination can return
		// the same article on adjacent pages (BM25 + vector score fusion is
		// not stable across offset boundaries), and the keyed each block on
		// (feed.id) crashes on duplicates. If after dedupe the merged list did
		// not grow, the backend is replaying the same page — stop the loop.
		const beforeLen = feeds.length;
		feeds = appendUniqueById(feeds, toCards(result));
		if (feeds.length === beforeLen) {
			hasMore = false;
			return;
		}
		cursor = result.next_cursor ?? null;
		hasMore = result.has_more ?? false;
	});
}

rememberList(
	"feed-search",
	() =>
		feeds.length === 0 && mobileSearch.results.length === 0
			? null
			: $state.snapshot({
					query: searchQuery,
					desk: { searched: lastSearchedQuery, feeds, cursor, hasMore },
					phone: {
						searched: mobileSearch.searched,
						results: mobileSearch.results,
						cursor: mobileSearch.cursor,
						hasMore: mobileSearch.hasMore,
						searchTime: mobileSearch.searchTime,
					},
				}),
	({ query, desk, phone }) => {
		latest.next();
		mobileSearch.latest.next();
		isLoading = false;
		mobileSearch.isLoading = false;
		initialLoadDone = true;
		searchQuery = query;
		lastSearchedQuery = desk.searched;
		feeds = desk.feeds;
		cursor = desk.cursor;
		hasMore = desk.hasMore;
		Object.assign(mobileSearch, phone);
	},
);

function handleKeyDown(event: KeyboardEvent) {
	if (event.key === "Enter" && !isImeKey(event)) {
		event.preventDefault();
		void handleSearch();
	}
}

function handleSelectFeed(_feed: RenderFeed, index: number) {
	openReaderOverlay({
		surface: ReadingSurface.OTHER,
		items: feeds.map(renderFeedToReaderItem),
		currentIndex: index,
	});
}
</script>

<svelte:head>
	<title>Search - Alt</title>
</svelte:head>

{#if isDesktop()}
	<div class="archive-page" class:revealed data-role="archive-desk-page">
		<header class="archive-header">
			<span class="archive-date">{dateStr}</span>
			<h1 class="archive-title">Archive Desk</h1>
			<div class="archive-rule" aria-hidden="true"></div>
		</header>

		<form onsubmit={(e) => { e.preventDefault(); handleSearch(); }} class="archive-search-form">
			<input
				type="search"
				class="archive-input"
				data-role="archive-search-input"
				bind:value={searchQuery}
				onkeydown={handleKeyDown}
				placeholder="Search by title, content, or author..."
				disabled={isLoading}
			/>
			<button
				type="submit"
				class="archive-btn"
				data-role="archive-search-btn"
				disabled={isLoading || !searchQuery.trim()}
			>
				{#if isLoading}
					<span class="loading-pulse"></span>
					<span class="archive-btn-text">Searching...</span>
				{:else}
					SEARCH
				{/if}
			</button>
		</form>

		<div class="w-full">
			{#if !lastSearchedQuery && !isLoading}
				<div class="archive-empty">
					<p class="archive-empty-text">Enter a query to search the archive.</p>
				</div>
			{:else if isLoading}
				<div class="archive-loading">
					<span class="loading-pulse"></span>
					<span class="archive-loading-text">Searching...</span>
				</div>
			{:else if error}
				<div class="error-stripe" role="alert">
					Error searching: {error.message}
				</div>
			{:else if feeds.length === 0}
				<div class="archive-empty">
					<p class="archive-empty-text">
						No results found for "{lastSearchedQuery}"
					</p>
				</div>
			{:else}
				<p class="archive-result-count">
					{feeds.length} result{feeds.length === 1 ? "" : "s"} for "{lastSearchedQuery}"
					{#if hasMore}<span class="archive-result-more">(scroll for more)</span>{/if}
				</p>
				<div class="grid grid-cols-2 md:grid-cols-3 lg:grid-cols-3 gap-4">
					{#each feeds as feed, index (feed.id)}
						<div class={initialLoadDone ? "" : "stagger-entry"} style={initialLoadDone ? "" : `--stagger: ${index}`}>
							<DesktopFeedCard {feed} onSelect={(f: RenderFeed) => handleSelectFeed(f, index)} />
						</div>
					{/each}
				</div>

				{#if more.loading}
					<div class="archive-loading" style="padding: 1.5rem 0;">
						<span class="loading-pulse"></span>
						<span class="archive-loading-text">Loading more...</span>
					</div>
				{/if}

				{#if !hasMore && feeds.length > 0}
					<p class="archive-end">No more results</p>
				{/if}

				{#if more.failed}
					<LoadFailed onRetry={() => void loadMore()} />
				{:else if hasMore}
					<div
						use:infiniteScroll={{ callback: loadMore, disabled: more.loading }}
						aria-hidden="true"
						style="height: 50px; min-height: 50px; width: 100%;"
					></div>
				{/if}
			{/if}
		</div>
	</div>
{:else}
	<SearchFeedsClient
		{initialQuery}
		query={searchQuery}
		setQuery={(q: string) => (searchQuery = q)}
		onSearch={putInAddress}
		session={mobileSearch}
	/>
{/if}

<style>
	.archive-page {
		opacity: 0;
		transform: translateY(6px);
		transition: opacity 0.4s ease, transform 0.4s ease;
	}

	.archive-page.revealed {
		opacity: 1;
		transform: translateY(0);
	}

	.archive-header {
		padding: 1.5rem 0 0;
	}

	.archive-date {
		font-family: var(--font-mono);
		font-size: 0.7rem;
		color: var(--alt-ash);
		letter-spacing: 0.06em;
	}

	.archive-title {
		font-family: var(--font-display);
		font-size: 1.6rem;
		font-weight: 800;
		color: var(--alt-charcoal);
		letter-spacing: -0.01em;
		margin: 0.15rem 0 0;
		line-height: 1.2;
	}

	.archive-rule {
		height: 1px;
		background: var(--surface-border);
		margin-top: 0.75rem;
	}

	.archive-search-form {
		display: flex;
		gap: 0.5rem;
		max-width: 640px;
		margin-top: 1.25rem;
		margin-bottom: 1.5rem;
	}

	.archive-input {
		flex: 1;
		padding: 0.625rem 0.75rem;
		font-family: var(--font-body);
		font-size: 1rem;
		color: var(--alt-charcoal);
		background: var(--surface-bg);
		border: 1px solid var(--surface-border);
		border-radius: 0;
		outline: none;
		transition: border-color 0.15s;
	}

	.archive-input:focus {
		border-color: var(--alt-charcoal);
	}

	.archive-input::placeholder {
		color: var(--alt-ash);
	}

	.archive-btn {
		display: inline-flex;
		align-items: center;
		justify-content: center;
		gap: 0.4rem;
		padding: 0 1.5rem;
		min-height: 44px;
		font-family: var(--font-body);
		font-size: 0.75rem;
		font-weight: 600;
		letter-spacing: 0.04em;
		text-transform: uppercase;
		color: var(--alt-charcoal);
		background: transparent;
		border: 1.5px solid var(--alt-charcoal);
		cursor: pointer;
		transition: background 0.15s, color 0.15s;
	}

	.archive-btn:hover:not(:disabled) {
		background: var(--alt-charcoal);
		color: var(--surface-bg);
	}

	.archive-btn:disabled {
		opacity: 0.4;
		cursor: not-allowed;
	}

	.archive-btn-text {
		font-style: italic;
	}

	.archive-result-count {
		font-family: var(--font-mono);
		font-size: 0.7rem;
		color: var(--alt-ash);
		letter-spacing: 0.04em;
		margin: 0 0 0.75rem;
	}

	.archive-result-more {
		color: var(--alt-ash);
	}

	.archive-empty {
		padding: 3rem 0;
		text-align: center;
	}

	.archive-empty-text {
		font-family: var(--font-body);
		font-size: 0.9rem;
		color: var(--alt-ash);
		font-style: italic;
		margin: 0;
	}

	.archive-loading {
		display: flex;
		align-items: center;
		justify-content: center;
		gap: 0.5rem;
		padding: 3rem 0;
	}

	.archive-loading-text {
		font-family: var(--font-body);
		font-size: 0.85rem;
		color: var(--alt-ash);
		font-style: italic;
	}

	.archive-end {
		font-family: var(--font-mono);
		font-size: 0.65rem;
		color: var(--alt-ash);
		text-align: center;
		padding: 1rem 0;
		margin: 0;
	}

	.error-stripe {
		padding: 0.75rem 1rem;
		border-left: 3px solid var(--alt-terracotta);
		font-family: var(--font-body);
		font-size: 0.85rem;
		color: var(--alt-terracotta);
	}

	.stagger-entry {
		opacity: 0;
		animation: reveal 0.3s ease forwards;
		animation-delay: calc(var(--stagger) * 60ms);
	}

	@keyframes reveal {
		to {
			opacity: 1;
		}
	}

	.loading-pulse {
		width: 8px;
		height: 8px;
		border-radius: 50%;
		background: currentColor;
		animation: pulse 1.2s ease-in-out infinite;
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

	@media (prefers-reduced-motion: reduce) {
		.archive-page {
			opacity: 1;
			transform: none;
			transition: none;
		}

		.stagger-entry {
			animation: none;
			opacity: 1;
		}

		.loading-pulse {
			animation: none;
			opacity: 1;
		}
	}
</style>
