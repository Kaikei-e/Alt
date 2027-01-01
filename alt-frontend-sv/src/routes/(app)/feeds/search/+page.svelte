<script lang="ts">
import { onMount, tick } from "svelte";
import { infiniteScroll } from "#lib/actions/infinite-scroll.js";
import { searchFeedsClient } from "#lib/api/client/feeds.js";
import HitRow from "#lib/components/search/HitRow.svelte";
import LoadFailed from "#lib/lists/LoadFailed.svelte";
import { createLatestRequest } from "#lib/lists/latest-request.js";
import { createLoadMore } from "#lib/lists/load-more.svelte.js";
import { rememberList } from "#lib/lists/remember-list.js";
import { searchFeedItemToReaderItem } from "#lib/reader/mappers.js";
import { openReaderOverlay } from "#lib/reader/reader-overlay.svelte.js";
import { ReadingSurface } from "#lib/reading/instrumentation.js";
import { readTodayQueue } from "#lib/reading/read-today-queue.svelte.js";
import type { SearchFeedItem } from "#lib/schema/search.js";
import BackHeader from "#lib/ui/BackHeader.svelte";
import Button from "#lib/ui/Button.svelte";
import { formatCount, formatDate } from "#lib/ui/format.js";
import StateBlock from "#lib/ui/StateBlock.svelte";
import TextField from "#lib/ui/TextField.svelte";
import { isImeKey } from "#lib/utils/ime.js";
import { transformFeedSearchResult } from "#lib/utils/transformFeedSearchResult.js";
import { goto } from "$app/navigation";
import { page } from "$app/state";

const MAX_RESULTS = 200;
/** As many as Swipe reads before it stops looking. */
const MAX_EMPTY_PAGES = 5;
/** A feed's description can be the whole article; the row shows three lines. */
const SNIPPET_LENGTH = 400;

const initialQuery = page.url.searchParams.get("q")?.trim() ?? "";

let inputValue = $state(initialQuery);
let searched = $state("");
let results = $state<SearchFeedItem[]>([]);
let isLoading = $state(false);
let error = $state<string | null>(null);
let invalid = $state<string | null>(null);
let cursor = $state<number | null>(null);
let hasMore = $state(false);
/** The server ends a search at 200 by sending no cursor, so the end has to be worked out. */
let capped = $state(false);
let emptyPages = $state(0);
let input = $state<HTMLInputElement | HTMLTextAreaElement | null>(null);
let list = $state<HTMLElement | null>(null);

const latest = createLatestRequest();
const more = createLoadMore(latest);

const problemWith = (words: string) => {
	if (!words) return "Please enter a search query";
	if (words.length > 100) return "Search query must be at most 100 characters";
	return null;
};

const keyOf = (item: SearchFeedItem) => item.article_id || item.link;

function withoutRepeats(before: SearchFeedItem[], next: SearchFeedItem[]) {
	const seen = new Set(before.map(keyOf).filter(Boolean));
	const fresh = next.filter((item) => {
		const key = keyOf(item);
		if (!key) return true;
		if (seen.has(key)) return false;
		seen.add(key);
		return true;
	});
	return [...before, ...fresh];
}

async function search(words: string) {
	const isCurrent = latest.next();
	more.reset();
	searched = words;
	results = [];
	error = null;
	cursor = null;
	hasMore = false;
	capped = false;
	emptyPages = 0;
	isLoading = true;
	const answer = await searchFeedsClient(words, undefined, 20);
	if (!isCurrent()) return;
	isLoading = false;
	if (answer.error) {
		error = answer.error;
		return;
	}
	results = withoutRepeats([], transformFeedSearchResult(answer));
	cursor = answer.next_cursor ?? null;
	capped = answer.results.length >= MAX_RESULTS;
	hasMore = cursor !== null && !capped;
}

function submit(event: SubmitEvent) {
	event.preventDefault();
	const words = inputValue.trim();
	invalid = problemWith(words);
	if (invalid) return;
	if (page.url.searchParams.get("q") !== words) {
		void goto(`/feeds/search?q=${encodeURIComponent(words)}`, {
			replace: true,
			reset: false,
		});
	}
	void search(words);
}

// An Enter that ends a Japanese conversion must not send the form.
function keydown(event: KeyboardEvent) {
	if (event.key === "Enter" && isImeKey(event)) event.preventDefault();
}

/** The Retry button is gone once the answer is in, so the box takes the focus. */
async function retry() {
	await search(searched);
	await tick();
	if (document.activeElement === document.body) input?.focus();
}

async function loadMore() {
	if (isLoading || !hasMore) return;
	const pressed = document.activeElement !== document.body;
	const before = results.length;
	await more.run(async (isCurrent) => {
		const answer = await searchFeedsClient(searched, cursor ?? undefined, 20);
		if (answer.error) throw new Error(answer.error);
		if (!isCurrent()) return;
		// A page may hold only repeats, so only the cursor says whether more is left.
		const next = answer.next_cursor ?? null;
		const merged = withoutRepeats(results, transformFeedSearchResult(answer));
		emptyPages = merged.length === results.length ? emptyPages + 1 : 0;
		capped = (cursor ?? 0) + answer.results.length >= MAX_RESULTS;
		hasMore = !capped && next !== null && next > (cursor ?? 0);
		results = merged;
		cursor = next;
	});
	await tick();
	// The last page takes Load more away; the first new row stands where it was.
	if (pressed && document.activeElement === document.body) {
		const rows = list?.querySelectorAll<HTMLElement>(".a-row");
		(rows?.[before] ?? rows?.[rows.length - 1])?.focus();
	}
}

const metaOf = (item: SearchFeedItem) =>
	[
		item.author?.name || item.authors?.[0]?.name,
		formatDate(item.created_at || item.published),
		(item.tags ?? []).slice(0, 3).join(", "),
		readTodayQueue.isQueued(item.article_id || item.link)
			? "in Read today"
			: "",
	]
		.filter(Boolean)
		.join(" · ");

function open(item: SearchFeedItem) {
	const readable = results.filter((result) => Boolean(result.link));
	openReaderOverlay({
		surface: ReadingSurface.OTHER,
		items: readable.map(searchFeedItemToReaderItem),
		currentIndex: Math.max(readable.indexOf(item), 0),
	});
}

const counted = $derived(
	results.length === 0
		? ""
		: hasMore || capped
			? `${formatCount(results.length)} shown`
			: `${formatCount(results.length)} article${results.length === 1 ? "" : "s"}`,
);

rememberList(
	"feed-search-list",
	() =>
		results.length === 0
			? null
			: $state.snapshot({
					inputValue,
					searched,
					results,
					cursor,
					hasMore,
					capped,
				}),
	(saved) => {
		latest.next();
		isLoading = false;
		error = null;
		inputValue = saved.inputValue;
		searched = saved.searched;
		results = saved.results;
		cursor = saved.cursor;
		hasMore = saved.hasMore;
		capped = saved.capped;
	},
);

onMount(() => {
	if (!readTodayQueue.hasLoaded) void readTodayQueue.refresh().catch(() => {});
	if (!initialQuery) return;
	invalid = problemWith(initialQuery);
	if (!invalid) void search(initialQuery);
});
</script>

<svelte:head>
	<title>Search - Alt</title>
</svelte:head>

<div class="a-page" data-role="archive-desk-page">
	<BackHeader
		label="Search"
		href={searched ? `/search?q=${encodeURIComponent(searched)}` : "/search"}
	>
		{#snippet aside()}
			{#if counted}<span class="t-meta slate">{counted}</span>{/if}
		{/snippet}
	</BackHeader>
	<h1 class="sr-only">All matching articles</h1>

	<form class="search-form" onsubmit={submit}>
		<TextField
			class="search-form__field"
			label="Words to search for"
			hideLabel
			type="search"
			placeholder="Search articles"
			autocomplete="off"
			bind:value={inputValue}
			bind:element={input}
			error={invalid ?? undefined}
			oninput={() => {
				if (inputValue.trim().length <= 100) invalid = null;
			}}
			onkeydown={keydown}
			data-testid="search-input"
		/>
		<Button type="submit" disabled={!inputValue.trim()}>Search</Button>
	</form>

	{#if isLoading}
		<StateBlock state="loading" label="Searching" />
	{:else if error}
		<StateBlock
			state="error"
			title="Could not search."
			text={`${error} Your words are kept.`}
			onretry={retry}
		/>
	{:else if !searched}
		<StateBlock
			state="empty"
			title="Search your articles by title, content or author."
		/>
	{:else if results.length === 0}
		<StateBlock state="empty" title={`Nothing matches “${searched}”.`}>
			{#snippet actions()}
				<Button variant="quiet" href={`/augur?q=${encodeURIComponent(searched)}`}>
					Ask Augur instead
				</Button>
			{/snippet}
		</StateBlock>
	{:else}
		<ul bind:this={list} aria-label="Search results">
			{#each results as result, i (result.article_id || `${result.link}-${i}`)}
				<li>
					<HitRow
						title={result.title}
						snippet={result.description?.slice(0, SNIPPET_LENGTH)}
						query={searched}
						meta={metaOf(result)}
						onclick={result.link ? () => open(result) : undefined}
						data-testid="search-result-item"
					/>
				</li>
			{/each}
		</ul>

		{#if more.loading}
			<StateBlock state="loading" label="Loading more" />
		{/if}

		{#if capped}
			<p class="t-meta slate end">Showing the first {formatCount(results.length)} results.</p>
		{:else if more.failed}
			<LoadFailed onRetry={() => void loadMore()} />
		{:else if hasMore}
			{#if emptyPages < MAX_EMPTY_PAGES}
				<div
					class="sentinel"
					use:infiniteScroll={{
						callback: loadMore,
						disabled: more.loading,
						rootMargin: "0px 0px 200px 0px",
					}}
					aria-hidden="true"
					data-testid="infinite-scroll-sentinel"
				></div>
			{/if}
			<div class="a-btnrow">
				<Button variant="quiet" busy={more.loading} onclick={loadMore}>
					Load more
				</Button>
			</div>
		{:else}
			<p class="t-meta slate end">No more results to load</p>
		{/if}
	{/if}
</div>

<style>
	.search-form {
		display: flex;
		align-items: flex-start;
		gap: var(--space-3);
		margin-block: var(--space-4);
	}

	.search-form :global(.search-form__field) {
		flex: 1;
		min-width: 0;
	}

	.sentinel {
		height: var(--target-min);
	}

	.end {
		padding-block: var(--space-4);
	}
</style>
