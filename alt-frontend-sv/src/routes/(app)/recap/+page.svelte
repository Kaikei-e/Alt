<script lang="ts">
import { Code, ConnectError } from "@connectrpc/connect";
import { tick, untrack } from "svelte";
import RecapGenreList from "#lib/components/desktop/recap/RecapGenreList.svelte";
import SwipeRecapScreen from "#lib/components/mobile/recap/SwipeRecapScreen.svelte";
import {
	fromRecapSearchResult,
	type RecapModalData,
	RecapPreviewModal,
	SurfaceStatusBanner,
} from "#lib/components/recap/index.js";
import RecapTopic from "#lib/components/recap/RecapTopic.svelte";
import {
	createClientTransport,
	getThreeDayRecap,
	type RecapSearchResultItem,
	searchRecaps,
} from "#lib/connect/index.js";
import type { RecapSummaryWithReferences } from "#lib/connect/recap.js";
import { createLatestRequest } from "#lib/lists/latest-request.js";
import { genreLabel } from "#lib/reading/recap-summary.js";
import { readRecapTopic } from "#lib/reading/recap-topic.js";
import { isDesktop } from "#lib/stores/viewport.svelte.js";
import Button from "#lib/ui/Button.svelte";
import {
	formatArticles,
	formatDate,
	formatTime,
	langOf,
	pluralize,
} from "#lib/ui/format.js";
import ScreenHeader from "#lib/ui/ScreenHeader.svelte";
import StateBlock from "#lib/ui/StateBlock.svelte";
import TextField from "#lib/ui/TextField.svelte";
import { goto } from "$app/navigation";
import { page } from "$app/state";

const latest = createLatestRequest();

// One choice for both widths, so that turning the screen keeps it.
let activeIndex = $state(0);
let recapData = $state<RecapSummaryWithReferences | null>(null);
let isLoading = $state(true);
let error = $state<Error | null>(null);
let isRetrying = $state(false);
let root: HTMLElement;
let detail = $state<HTMLElement>();
let box = $state<HTMLInputElement | HTMLTextAreaElement | null>(null);

const genres = $derived(recapData?.genres ?? []);
const activeGenre = $derived(genres[activeIndex]);
const made = $derived(
	recapData
		? `made ${formatDate(recapData.executedAt)}, ${formatTime(recapData.executedAt)}`
		: "",
);
const covered = $derived(
	recapData
		? [
				`${formatDate(recapData.windowStart)} – ${formatDate(recapData.windowEnd)}`,
				formatArticles(recapData.totalArticles),
				isDesktop() && made,
			]
				.filter(Boolean)
				.join(" · ")
		: undefined,
);

// The address says what is searched for. `searchQuery` is what the box holds.
const searchedWords = $derived(page.url.searchParams.get("q")?.trim() ?? "");
const isSearchMode = $derived(searchedWords !== "");
let searchQuery = $state<string>("");
let searchResults = $state<RecapSearchResultItem[]>([]);
let isSearching = $state(false);
let searchError = $state<Error | null>(null);

async function executeSearch(query: string) {
	const isCurrent = latest.next();
	isSearching = true;
	searchError = null;
	searchResults = [];
	try {
		const found = await searchRecaps(createClientTransport(), query, 50);
		if (isCurrent()) searchResults = found;
	} catch (err) {
		if (!isCurrent()) return;
		searchError = err instanceof Error ? err : new Error("Unknown error");
	} finally {
		if (isCurrent()) isSearching = false;
	}
}

function handleSearchSubmit(e: Event) {
	e.preventDefault();
	const trimmed = searchQuery.trim();
	if (!trimmed) return;
	if (trimmed === searchedWords) {
		void executeSearch(trimmed);
		return;
	}
	const url = new URL(page.url.href);
	url.searchParams.set("q", trimmed);
	void goto(url.toString(), { replace: true, reset: false });
}

let selectedSearchRecap = $state<RecapModalData | null>(null);
let recapModalOpen = $state(false);

function openSearchResultModal(item: RecapSearchResultItem) {
	selectedSearchRecap = fromRecapSearchResult(item);
	recapModalOpen = true;
}

function clearSearch() {
	const url = new URL(page.url.href);
	url.searchParams.delete("q");
	void goto(url.toString(), { replace: true });
}

// A retry leaves the failure up, so that its button keeps the focus.
async function fetchRecap() {
	const isCurrent = latest.next();
	if (!isRetrying) {
		isLoading = true;
		error = null;
		recapData = null;
	}
	try {
		const recap = await getThreeDayRecap(createClientTransport());
		if (!isCurrent()) return;
		const wanted = page.url.searchParams.get("genre");
		activeIndex = Math.max(
			0,
			recap.genres.findIndex((g) => g.genre === wanted),
		);
		error = null;
		recapData = recap;
	} catch (err) {
		if (!isCurrent()) return;
		recapData = null;
		// NOT_FOUND means no recap job completed yet
		error =
			err instanceof ConnectError && err.code === Code.NotFound
				? null
				: err instanceof Error
					? err
					: new Error("Unknown error");
	} finally {
		if (isCurrent()) isLoading = false;
	}
}

const retry = async () => {
	isRetrying = true;
	await fetchRecap();
	isRetrying = false;
	await tick();
	if (error) return;
	// An empty answer has no topic to land on, only the screen's name.
	const target =
		root.querySelector<HTMLElement>("article h2") ??
		root.querySelector<HTMLElement>("h1");
	if (target) target.tabIndex = -1;
	target?.focus();
};

function selectTopic(index: number) {
	activeIndex = index;
	if (detail && detail.getBoundingClientRect().top < 0) detail.scrollIntoView();
}

$effect(() => {
	const words = searchedWords;
	untrack(() => {
		searchQuery = words;
		void (words ? executeSearch(words) : fetchRecap());
	});
});
</script>

<svelte:head>
	<title>{isSearchMode ? `Search: ${searchedWords}` : "3-Day Recap"} - Alt</title>
</svelte:head>

{#snippet onward()}
	<div class="a-acts">
		<!-- Besides the sidebar, this is the only way to the topic cards. -->
		<Button variant="quiet" href="/recap/cards">Topic Cards</Button>
		<Button variant="quiet" href="/search">Search recaps</Button>
		{#if !isDesktop()}
			<Button variant="quiet" href="/recap/job-status">Job status</Button>
		{/if}
	</div>
{/snippet}

<div bind:this={root} class="a-page">
	{#if isSearchMode}
		<ScreenHeader title="Recap search">
			{#snippet action()}
				<Button variant="quiet" onclick={clearSearch}>Back to latest</Button>
			{/snippet}
		</ScreenHeader>

		<form onsubmit={handleSearchSubmit}>
			<TextField label="Search recaps" bind:value={searchQuery} bind:element={box} />
		</form>

		{#if isSearching}
			<StateBlock state="loading" label="Searching recaps" />
		{:else if searchError}
			<StateBlock
				state="error"
				title="Could not search recaps."
				text="Your words are still here."
				onretry={() => {
					box?.focus();
					void executeSearch(searchedWords);
				}}
			/>
		{:else if searchResults.length === 0}
			<StateBlock state="empty" title="No matching recaps." text="Try other words." />
		{:else}
			<p class="t-meta slate count">{pluralize(searchResults.length, "result")}</p>
			{#each searchResults as item (item.jobId + item.genre)}
				{@const found = readRecapTopic(item)}
				<button type="button" class="a-row" onclick={() => openSearchResultModal(item)}>
					<span class="a-row__main">
						<span class="t-row" lang={langOf(found.headline)}>{found.headline ?? genreLabel(item.genre)}</span>
						<span class="t-meta slate">
							{genreLabel(item.genre)} · {item.windowDays}-day{item.topTerms.length ? ` · ${item.topTerms.slice(0, 5).join(", ")}` : ""}
						</span>
						{#if found.points[0]}
							<span class="t-body point" lang={langOf(found.points[0])}>{found.points[0]}</span>
						{/if}
					</span>
					<span class="a-row__side"><span class="t-meta slate">{formatDate(item.executedAt)}</span></span>
				</button>
			{/each}
		{/if}

		<RecapPreviewModal data={selectedSearchRecap} open={recapModalOpen} onOpenChange={(v) => { recapModalOpen = v; }} />
	{:else}
		<ScreenHeader title="3-Day Recap" summary={covered} />
		{#if recapData}
			<SurfaceStatusBanner surfaceStatus={recapData.surfaceStatus} />
		{/if}

		{#if isLoading}
			<StateBlock state="loading" label="Loading the recap" testId="recap-skeleton-container" />
		{:else if error}
			<StateBlock state="error" title="Could not load the recap.">
				{#snippet actions()}
					<Button variant="secondary" busy={isRetrying} busyLabel="Retrying" onclick={() => void retry()}>Retry</Button>
				{/snippet}
			</StateBlock>
		{:else if !activeGenre}
			<StateBlock state="empty" title="No recap yet." text="The 3-day recap appears here once it has run." />
		{/if}

		{#if !isLoading && !error && activeGenre}
			{#if isDesktop()}
				<div class="desk">
					<div class="index">
						<RecapGenreList {genres} {activeIndex} onselect={selectTopic} />
						{@render onward()}
					</div>
					<div bind:this={detail}>
						{#key activeGenre.genre}
							<RecapTopic genre={activeGenre} />
						{/key}
					</div>
				</div>
			{:else}
				<SwipeRecapScreen {genres} bind:activeIndex />
				{@render onward()}
				<p class="t-meta slate">Recap {made}</p>
			{/if}
		{:else}
			{@render onward()}
		{/if}
	{/if}
</div>

<style>
	.count {
		margin-top: var(--space-5);
	}
	form {
		margin-top: var(--space-4);
		max-width: var(--measure);
	}
	.a-row__main > .point {
		display: -webkit-box;
		overflow: hidden;
		line-clamp: 3;
		-webkit-line-clamp: 3;
		-webkit-box-orient: vertical;
	}
	.a-acts {
		margin-top: var(--space-3);
	}
	/* The list stays in reach while a long topic scrolls. */
	.desk {
		display: grid;
		grid-template-columns: 260px minmax(0, 1fr);
		align-items: start;
		gap: var(--space-10);
	}
	.index {
		position: sticky;
		top: 0;
		max-height: 100dvh;
		overflow-y: auto;
		margin: 0 calc(-1 * var(--space-1));
		padding: var(--space-1);
	}
</style>
