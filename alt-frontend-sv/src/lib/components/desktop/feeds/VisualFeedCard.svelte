<script lang="ts">
import { sourceHost } from "#lib/feeds/list-labels.js";
import type { RenderFeed } from "#lib/schema/feed.js";
import { ogImageOverlay } from "#lib/stores/ogImageOverlay.svelte.js";
import { formatDate, langOf } from "#lib/ui/format.js";
import { ogImageResolver } from "#lib/utils/ogImageResolver.js";
import { createProxyImage } from "#lib/utils/proxyImage.svelte.js";

interface Props {
	feed: RenderFeed;
	onSelect: (feed: RenderFeed) => void;
	isRead?: boolean;
}

let { feed, onSelect, isRead = false }: Props = $props();

// idle/loading -> blank frame; loaded -> <img>; absent -> the title set in the frame.
// A transient rate-limit (429) is retried inside the loader and stays "loading",
// so it never collapses to the fallback the way a sticky onerror used to.
let imageContainer = $state<HTMLElement | null>(null);

// A URL the grid's article-keyed backfill obtains after this card is already
// rendered arrives through the overlay rather than by mutating `feed`, so it
// lands whether the feed object is a state proxy, an SSR plain object, or one a
// `$derived` rebuilt a moment ago. The cell is taken once and held: it outlives
// the card, so a card that scrolls away and back finds the answer waiting.
const overlayCell = $derived(ogImageOverlay.cell(feed.articleId));

const image = createProxyImage({
	url: () => feed.ogImageProxyUrl || overlayCell?.url,
	container: () => imageContainer,
	// Feeds whose RSS carried no image resolve when the reader reaches them,
	// keyed on the feed: most of these have no article row to key on.
	//
	// `feedId`, never `id`. `id` is articles.id or a per-response UUID, and
	// ResolveOgImages matches feeds.id — sending `id` matched nothing and read
	// back as "no feed has an image". Absent on surfaces built without a
	// feeds.id (search results come from Meilisearch hits), and the resolver
	// settles an empty key on `absent` without a request.
	resolve: () => ogImageResolver().resolve(feed.feedId ?? "", feed.link),
});

const uid = $props.id();
const meta = $derived(
	[
		sourceHost(feed.link),
		formatDate(feed.created_at || feed.published),
		isRead ? "Read" : "",
	]
		.filter(Boolean)
		.join(" · "),
);
</script>

<button
	type="button"
	class="a-tile tile"
	data-testid="gallery-tile"
	data-read={isRead}
	aria-label="Open {feed.title}"
	aria-describedby={uid}
	onclick={() => onSelect(feed)}
>
	<!-- The title keeps its room under the frame in every state, so a late "no picture" moves no tile. -->
	<span class="stage">
		<span
			class="a-tile__pic"
			bind:this={imageContainer}
			aria-busy={image.state === "idle" || image.state === "loading"}
		>
			{#if image.state === "loaded" && image.src}
				<img data-testid="tile-image" src={image.src} alt="" decoding="async" />
			{:else if image.state !== "absent"}
				<span class="blank" data-testid="tile-image-loading"></span>
			{/if}
		</span>
		{#if image.state === "absent"}
			<span class="a-tile__type typed" data-testid="tile-image-fallback">
				<span class="set" data-testid="tile-title" lang={langOf(feed.title)}>{feed.title}</span>
			</span>
		{/if}
		<span
			class="t-row under"
			data-testid={image.state === "absent" ? undefined : "tile-title"}
			lang={langOf(feed.title)}
		>{image.state === "absent" ? "" : feed.title}</span>
	</span>
	<span id={uid} class="t-meta slate meta">{meta}</span>
</button>

<style>
	.tile {
		touch-action: manipulation;
		overflow-wrap: anywhere;
	}

	.stage {
		position: relative;
		display: block;
	}

	.typed {
		position: absolute;
		inset: 0;
		background: var(--surface-2);
	}

	.blank {
		display: block;
		height: 100%;
	}

	.set,
	.under {
		display: -webkit-box;
		overflow: hidden;
		-webkit-box-orient: vertical;
	}

	.set {
		-webkit-line-clamp: 5;
		line-clamp: 5;
	}

	.under {
		min-height: 2lh;
		-webkit-line-clamp: 2;
		line-clamp: 2;
	}


	.meta {
		display: block;
		margin-top: var(--space-1);
	}

	.tile[data-read="true"] .under,
	.tile[data-read="true"] .set {
		color: var(--alt-slate);
		font-weight: 500;
	}

	.tile:active .under,
	.tile:active .set {
		text-decoration: underline;
	}

	@media (hover: hover) {
		.tile:hover .under,
		.tile:hover .set {
			text-decoration: underline;
		}
	}
</style>
