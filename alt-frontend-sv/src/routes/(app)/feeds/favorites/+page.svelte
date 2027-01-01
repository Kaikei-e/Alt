<script lang="ts">
import { onDestroy, tick } from "svelte";
import { SvelteSet } from "svelte/reactivity";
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
/** The article whose Undo the server refused; its row is gone again, so it is said above the list. */
let notRestored = $state<string | null>(null);
const offers = new Map<string, string>();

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

// The row leaves first and comes back where it was if the server refuses, so no scrolled page is lost.
async function remove(feedUrl: string) {
	if (!feedGridApi) return;
	const index = feedGridApi
		.getVisibleFeeds()
		.findIndex((f) => f.normalizedUrl === feedUrl);
	notRemoved.delete(feedUrl);
	feedGridApi.removeFeedByUrl(feedUrl);
	void keepFocus(index);

	const sent = removeFavoriteFeedClient(feedUrl).then(
		() => true,
		(error) => {
			console.error("Failed to remove favorite:", error);
			feedGridApi?.restoreFeedByUrl(feedUrl);
			withdraw(feedUrl);
			notRemoved.add(feedUrl);
			return false;
		},
	);
	offers.set(
		feedUrl,
		toast.push("Removed from Favorites", "success", {
			action: { label: "Undo", run: () => void undo(feedUrl, sent) },
		}),
	);
}

async function undo(feedUrl: string, sent: Promise<boolean>) {
	offers.delete(feedUrl);
	feedGridApi?.restoreFeedByUrl(feedUrl);
	// Adding back before the removal lands would leave the article removed.
	if (await sent) await addBack(feedUrl);
}

async function addBack(feedUrl: string) {
	notRestored = null;
	feedGridApi?.restoreFeedByUrl(feedUrl);
	try {
		await registerFavoriteFeedClient(feedUrl);
	} catch (error) {
		console.error("Failed to add the favorite back:", error);
		feedGridApi?.removeFeedByUrl(feedUrl);
		notRestored = feedUrl;
	}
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

	{#if notRestored}
		{@const url = notRestored}
		<Notice tone="bad">
			Could not put the article back. It is no longer in Favorites.
			{#snippet action()}<Button variant="quiet" onclick={() => void addBack(url)}>Retry</Button>{/snippet}
		</Notice>
	{/if}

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
