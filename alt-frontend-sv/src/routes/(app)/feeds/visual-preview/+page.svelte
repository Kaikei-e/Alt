<script lang="ts">
import { onMount } from "svelte";
import { batchPrefetchImagesClient } from "#lib/api/client/articles.js";
import {
	listSubscriptionsClient,
	updateFeedReadStatusClient,
} from "#lib/api/client/feeds.js";
import FeedGrid from "#lib/components/desktop/feeds/FeedGrid.svelte";
import FeedSourceExcludeFilter from "#lib/components/desktop/feeds/FeedSourceExcludeFilter.svelte";
import type { FeedGridApi } from "#lib/components/desktop/feeds/feed-grid-types.js";
import VisualFeedCard from "#lib/components/desktop/feeds/VisualFeedCard.svelte";
import EmptyFeedState from "#lib/components/mobile/EmptyFeedState.svelte";
import MobileFeedExcludeFilter from "#lib/components/mobile/feeds/MobileFeedExcludeFilter.svelte";
import type { ConnectFeedSource } from "#lib/connect/feeds.js";
import { keepRowInPlace } from "#lib/feeds/keep-row-in-place.js";
import { MARK_AS_READ_FAILED_MESSAGE } from "#lib/feeds/mark-as-read-feedback.js";
import { rememberOnBack } from "#lib/lists/remember-list.js";
import { renderFeedToReaderItem } from "#lib/reader/mappers.js";
import {
	openReaderOverlay,
	replaceReaderOverlayItems,
} from "#lib/reader/reader-overlay.svelte.js";
import type { ReaderArticleItem } from "#lib/reader/types.js";
import {
	ReadingSurface,
	recordSurfaceViewed,
} from "#lib/reading/instrumentation.js";
import type { RenderFeed } from "#lib/schema/feed.js";
import { ogImageOverlay } from "#lib/stores/ogImageOverlay.svelte.js";
import { useToastStore } from "#lib/stores/toast.svelte.js";
import { isDesktop } from "#lib/stores/viewport.svelte.js";
import Button from "#lib/ui/Button.svelte";
import ScreenHeader from "#lib/ui/ScreenHeader.svelte";
import Segmented from "#lib/ui/Segmented.svelte";
import Toast from "#lib/ui/Toast.svelte";
import { getEffectiveDomain } from "#lib/utils/feed-source-filter.js";
import { selectOgImagePrefetchIds } from "#lib/utils/ogImagePrefetch.js";
import { createRequestQueue } from "#lib/utils/requestQueue.js";

const toast = useToastStore();

let filters = $state({
	unreadOnly: false,
	excludedFeedLinkIds: [] as string[],
});
rememberOnBack(
	"feed-filters",
	() => $state.snapshot(filters),
	(saved) => {
		filters = saved;
	},
);
let feedGridApi = $state<FeedGridApi | null>(null);
let feedSources = $state<ConnectFeedSource[]>([]);
let isProcessingMarkAsRead = $state(false);
let isMarkingAsRead = $state(false);
const requestedOgImageArticleIds = new Set<string>();

// A tablet turned and back is on the same tile again.
onMount(() =>
	keepRowInPlace(() =>
		Array.from(
			document.querySelectorAll<HTMLElement>(
				'[data-testid="gallery-grid"] > *',
			),
		),
	),
);

onMount(async () => {
	recordSurfaceViewed(ReadingSurface.GALLERY);
	try {
		feedSources = await listSubscriptionsClient();
	} catch (e) {
		console.error("Failed to load feed sources:", e);
	}
});

const articlePrefetchQueue = createRequestQueue({ concurrency: 4 });

$effect(() => {
	if (!feedGridApi) return;
	const visibleFeeds = feedGridApi.getVisibleFeeds();

	const articleIds = selectOgImagePrefetchIds(
		visibleFeeds,
		requestedOgImageArticleIds,
		ogImageOverlay.has,
	);
	if (articleIds.length === 0) return;

	for (const id of articleIds) requestedOgImageArticleIds.add(id);

	for (const id of articleIds) {
		articlePrefetchQueue
			.add(() => batchPrefetchImagesClient([id]))
			.then((results) => {
				for (const result of results) {
					ogImageOverlay.resolve(result.articleId, result.proxyUrl);
				}
			})
			.catch((err) => {
				console.error(`Failed to prefetch OG image for article ${id}:`, err);
				requestedOgImageArticleIds.delete(id);
			});
	}
});

function handleSelectFeed(feed: RenderFeed, index: number, _total: number) {
	const visibleFeeds = feedGridApi?.getVisibleFeeds() ?? [feed];
	const resolvedIndex = visibleFeeds.findIndex(
		(f) => f.normalizedUrl === feed.normalizedUrl,
	);
	openReaderOverlay({
		surface: ReadingSurface.GALLERY,
		items: visibleFeeds.map(renderFeedToReaderItem),
		currentIndex: resolvedIndex >= 0 ? resolvedIndex : index,
		onMarkAsRead: handleMarkAsReadInOverlay,
		isMarkingAsRead: () => isMarkingAsRead || isProcessingMarkAsRead,
		onArticleIdResolved: (url, articleId) => {
			feedGridApi?.setFeedArticleId(url, articleId);
		},
		onArticlesRead: (articleIds) => {
			feedGridApi?.markFeedReadByArticleIds(articleIds);
		},
	});
}

const excludedDomain = $derived.by(() => {
	const [first] = filters.excludedFeedLinkIds;
	const source = feedSources.find((s) => s.id === first);
	return source ? getEffectiveDomain(source.url) : null;
});

function setExcluded(excludedFeedLinkIds: string[]) {
	filters = { ...filters, excludedFeedLinkIds };
}

function setUnreadOnly(unreadOnly: boolean) {
	filters = { ...filters, unreadOnly };
}

async function handleMarkAsReadInOverlay(item: ReaderArticleItem) {
	if (!item.url || isMarkingAsRead) return;

	try {
		isMarkingAsRead = true;
		await updateFeedReadStatusClient(item.url);
		handleMarkAsRead(item.url);
		toast.push("Marked as read", "success");
	} catch (error) {
		console.error("Failed to mark feed as read:", error);
		toast.push(MARK_AS_READ_FAILED_MESSAGE, "error");
	} finally {
		isMarkingAsRead = false;
	}
}

function handleMarkAsRead(feedUrl: string) {
	if (isProcessingMarkAsRead || !feedGridApi) return;

	isProcessingMarkAsRead = true;

	const currentFeeds = feedGridApi.getVisibleFeeds();
	const currentIdx = currentFeeds.findIndex(
		(f: RenderFeed) => f.normalizedUrl === feedUrl,
	);
	const isLastFeed = currentIdx === currentFeeds.length - 1;

	const { nextFeedUrl, totalCount } = feedGridApi.removeFeedByUrl(feedUrl);
	const remainingFeeds = feedGridApi.getVisibleFeeds();

	const isEnd = totalCount === 0 || isLastFeed || nextFeedUrl === null;
	const nextIdx = remainingFeeds.findIndex(
		(f: RenderFeed) => f.normalizedUrl === nextFeedUrl,
	);
	replaceReaderOverlayItems(
		remainingFeeds.map(renderFeedToReaderItem),
		isEnd ? -1 : Math.max(nextIdx, 0),
		feedUrl,
	);

	feedGridApi.fetchReplacementFeed();
	isProcessingMarkAsRead = false;
}

function handleFeedGridReady(api: FeedGridApi) {
	feedGridApi = api;
}
</script>

<svelte:head>
	<title>Gallery - Alt</title>
</svelte:head>

<Toast items={toast.items} onDismiss={toast.remove} />

<div class="a-page">
	<ScreenHeader title="Gallery">
		{#snippet action()}
			{#if isDesktop()}
				<div class="tools">
					<Segmented
						label="Show"
						options={[
							{ value: "unread", label: "Unread" },
							{ value: "all", label: "All" },
						]}
						value={filters.unreadOnly ? "unread" : "all"}
						onchange={(value) => setUnreadOnly(value === "unread")}
					/>
					<FeedSourceExcludeFilter
						sources={feedSources}
						excludedFeedLinkIds={filters.excludedFeedLinkIds}
						onExclude={setExcluded}
						onClearExclusion={() => setExcluded([])}
					/>
				</div>
			{:else}
				<MobileFeedExcludeFilter
					sources={feedSources}
					excludedFeedLinkIds={filters.excludedFeedLinkIds}
					unreadOnly={filters.unreadOnly}
					onUnreadChange={setUnreadOnly}
					onExclude={setExcluded}
					onClearExclusion={() => setExcluded([])}
				/>
			{/if}
		{/snippet}
	</ScreenHeader>

	{#if !isDesktop() && excludedDomain}
		<p class="hiding" data-testid="exclude-chip-active">
			<span class="t-meta slate">Hiding {excludedDomain}</span>
			<Button
				variant="quiet"
				aria-label="Stop hiding {excludedDomain}"
				onclick={() => setExcluded([])}
			>Show</Button>
		</p>
	{/if}

	<FeedGrid
		onSelectFeed={handleSelectFeed}
		unreadOnly={filters.unreadOnly}
		excludedFeedLinkIds={filters.excludedFeedLinkIds}
		excludeQueued={filters.unreadOnly}
		onReady={handleFeedGridReady}
		gridClass="a-tiles"
		gridTestId="gallery-grid"
		loadingText="Loading the gallery"
	>
		{#snippet cardRenderer({ feed, isRead, onSelect }: { feed: RenderFeed; index: number; isRead: boolean; onSelect: (feed: RenderFeed) => void })}
			<VisualFeedCard {feed} {isRead} {onSelect} />
		{/snippet}

		{#snippet emptyContent()}
			<EmptyFeedState />
		{/snippet}
	</FeedGrid>
</div>

<style>
	.tools {
		display: grid;
		grid-template-columns: 11rem 15rem;
		gap: var(--space-3);
	}

	@media (width >= 64rem) {
		.a-page :global(.a-screen) {
			align-items: center;
		}
	}

	.a-page :global(.a-tiles) {
		margin-top: var(--space-5);
	}

	.hiding {
		display: flex;
		align-items: center;
		justify-content: space-between;
		gap: var(--space-4);
		overflow-wrap: anywhere;
	}
</style>
