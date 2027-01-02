<script lang="ts">
import { Code, ConnectError } from "@connectrpc/connect";
import { onDestroy, tick } from "svelte";
import { SvelteMap, SvelteSet } from "svelte/reactivity";
import { getFavoriteFeedsWithCursorClient } from "#lib/api/client/feeds.js";
import {
	registerFavoriteFeedClient,
	removeFavoriteFeedClient,
} from "#lib/api/client/index.js";
import FeedGrid from "#lib/components/desktop/feeds/FeedGrid.svelte";
import type { FeedGridApi } from "#lib/components/desktop/feeds/feed-grid-types.js";
import ClippingsEntry from "#lib/components/mobile/ClippingsEntry.svelte";
import { renderFeedToReaderItem } from "#lib/reader/mappers.js";
import { openReaderOverlay } from "#lib/reader/reader-overlay.svelte.js";
import { ReadingSurface } from "#lib/reading/instrumentation.js";
import type { RenderFeed } from "#lib/schema/feed.js";
import { useToastStore } from "#lib/stores/toast.svelte.js";
import Button from "#lib/ui/Button.svelte";
import Notice from "#lib/ui/Notice.svelte";
import ScreenHeader from "#lib/ui/ScreenHeader.svelte";
import StateBlock from "#lib/ui/StateBlock.svelte";
import Toast from "#lib/ui/Toast.svelte";

const toast = useToastStore();

let feedGridApi = $state<FeedGridApi | null>(null);
let root = $state<HTMLDivElement>();

const notRemoved = new SvelteSet<string>();
/** Titles by URL of refused Undos; their rows are gone again, so they are said above the list. */
const notRestored = new SvelteMap<string, string>();
const titles = new Map<string, string>();
const offers = new Map<string, string>();
const turns = new Map<string, Promise<unknown>>();
const latest = new Map<string, symbol>();

// One request per article at a time, and only the reader's latest press gets to report back.
function inTurn(feedUrl: string, send: (url: string) => Promise<unknown>) {
	const press = Symbol();
	latest.set(feedUrl, press);
	const sent = (turns.get(feedUrl) ?? Promise.resolve()).then(() =>
		send(feedUrl),
	);
	turns.set(
		feedUrl,
		sent.catch(() => {}),
	);
	return sent.then(
		() => undefined,
		(error) => {
			console.error("Failed to save the favorite:", error);
			return latest.get(feedUrl) === press;
		},
	);
}

function handleSelectFeed(feed: RenderFeed, index: number) {
	const visibleFeeds = feedGridApi?.getVisibleFeeds() ?? [feed];
	const resolvedIndex = visibleFeeds.findIndex(
		(f) => f.normalizedUrl === feed.normalizedUrl,
	);
	openReaderOverlay({
		surface: ReadingSurface.OTHER,
		items: visibleFeeds.map(renderFeedToReaderItem),
		currentIndex: resolvedIndex >= 0 ? resolvedIndex : index,
	});
}

const rows = () => [
	...(root?.querySelectorAll<HTMLElement>(".entry .open") ?? []),
];

async function keepFocus(index: number) {
	await tick();
	if (document.activeElement && document.activeElement !== document.body)
		return;
	const left = rows();
	(left[index] ?? left.at(-1) ?? root)?.focus();
}

function withdraw(feedUrl: string) {
	const id = offers.get(feedUrl);
	if (id) toast.remove(id);
	offers.delete(feedUrl);
}

// The server saying it has no such favorite means the removal is already done.
async function unfavorite(feedUrl: string) {
	try {
		await removeFavoriteFeedClient(feedUrl);
	} catch (error) {
		if (!(error instanceof ConnectError && error.code === Code.NotFound)) {
			throw error;
		}
	}
}

// The row leaves first and comes back where it was if the server refuses, so no scrolled page is lost.
async function remove(feedUrl: string) {
	if (!feedGridApi) return;
	const index = feedGridApi
		.getVisibleFeeds()
		.findIndex((f) => f.normalizedUrl === feedUrl);
	titles.set(feedUrl, feedGridApi.getFeedByUrl(feedUrl)?.title ?? feedUrl);
	notRemoved.delete(feedUrl);
	notRestored.delete(feedUrl);
	feedGridApi.removeFeedByUrl(feedUrl);
	void keepFocus(index);

	offers.set(
		feedUrl,
		toast.push("Removed from Favorites", "success", {
			action: { label: "Undo", run: () => void addBack(feedUrl) },
		}),
	);

	if (!(await inTurn(feedUrl, unfavorite))) return;
	feedGridApi?.restoreFeedByUrl(feedUrl);
	withdraw(feedUrl);
	notRemoved.add(feedUrl);
}

async function addBack(feedUrl: string) {
	offers.delete(feedUrl);
	notRestored.delete(feedUrl);
	feedGridApi?.restoreFeedByUrl(feedUrl);
	if (!(await inTurn(feedUrl, registerFavoriteFeedClient))) return;
	feedGridApi?.removeFeedByUrl(feedUrl);
	notRestored.set(feedUrl, titles.get(feedUrl) ?? feedUrl);
}

onDestroy(() => {
	for (const url of [...offers.keys()]) withdraw(url);
});
</script>

<svelte:head>
	<title>Favorites - Alt</title>
</svelte:head>

<Toast items={toast.items} onDismiss={toast.remove} />

<div class="a-page" data-role="clippings-file-page" bind:this={root} tabindex="-1">
	<ScreenHeader title="Favorites" />

	{#each notRestored as [url, title] (url)}
		<Notice tone="bad" class="lost">
			Could not put “{title}” back. It is no longer in Favorites.
			{#snippet action()}<Button variant="quiet" onclick={() => void addBack(url)}>Retry</Button>{/snippet}
		</Notice>
	{/each}

	<!-- No month headings: the list is ordered by when it was saved, which the response does not carry. -->
	<div data-role="clippings-feed-list">
		<FeedGrid
			onSelectFeed={handleSelectFeed}
			onReady={(api) => (feedGridApi = api)}
			fetchFn={getFavoriteFeedsWithCursorClient}
			gridClass=""
			gridTestId="favorites-list"
			loadingText="Loading favorites"
		>
			{#snippet cardRenderer({ feed, onSelect }: { feed: RenderFeed; index: number; isRead: boolean; onSelect: (feed: RenderFeed) => void })}
				<ClippingsEntry
					{feed}
					{onSelect}
					onRemove={remove}
					failed={notRemoved.has(feed.normalizedUrl)}
					onRetry={() => void remove(feed.normalizedUrl)}
				/>
			{/snippet}

			{#snippet emptyContent()}
				<div role="region" aria-label="Empty favorites state">
					<StateBlock
						state="empty"
						title="No favorites yet."
						text="Articles you add to Favorites show up here."
					/>
				</div>
			{/snippet}
		</FeedGrid>
	</div>
</div>

<style>
	.a-page :global(.lost) {
		overflow-wrap: anywhere;
	}
</style>
