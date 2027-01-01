<script lang="ts">
import { getReadFeedsWithCursorClient } from "#lib/api/client/feeds.js";
import FeedGrid from "#lib/components/desktop/feeds/FeedGrid.svelte";
import type { FeedGridApi } from "#lib/components/desktop/feeds/feed-grid-types.js";
import EmptyViewedFeedsState from "#lib/components/mobile/EmptyViewedFeedsState.svelte";
import { sourceHost } from "#lib/feeds/list-labels.js";
import { renderFeedToReaderItem } from "#lib/reader/mappers.js";
import { openReaderOverlay } from "#lib/reader/reader-overlay.svelte.js";
import { ReadingSurface } from "#lib/reading/instrumentation.js";
import type { RenderFeed } from "#lib/schema/feed.js";
import ArticleRow from "#lib/ui/ArticleRow.svelte";
import { formatDate } from "#lib/ui/format.js";
import ScreenHeader from "#lib/ui/ScreenHeader.svelte";

let feedGridApi = $state<FeedGridApi | null>(null);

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
</script>

<svelte:head>
	<title>Viewed - Alt</title>
</svelte:head>

<div class="a-page" data-role="morgue-desk-page">
	<ScreenHeader title="Viewed" />

	<!-- No day headings: the list is ordered by when it was read, which the response does not carry. -->
	<div data-role="morgue-feed-list">
		<FeedGrid
			onSelectFeed={handleSelectFeed}
			onReady={(api) => (feedGridApi = api)}
			fetchFn={getReadFeedsWithCursorClient}
			gridClass=""
			gridTestId="viewed-list"
			loadingText="Loading viewed articles"
		>
			{#snippet cardRenderer({ feed, onSelect }: { feed: RenderFeed; index: number; isRead: boolean; onSelect: (feed: RenderFeed) => void })}
				<ArticleRow
					title={feed.title}
					source={[sourceHost(feed.link), feed.author].filter(Boolean).join(" · ")}
					side={formatDate(feed.created_at || feed.published)}
					aria-label="Open {feed.title}"
					onclick={() => onSelect(feed)}
				/>
			{/snippet}

			{#snippet emptyContent()}
				<EmptyViewedFeedsState />
			{/snippet}
		</FeedGrid>
	</div>
</div>
