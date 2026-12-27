<script lang="ts">
import { Eye } from "@lucide/svelte";
import type { RenderFeed } from "#lib/schema/feed.js";
import { ogImageOverlay } from "#lib/stores/ogImageOverlay.svelte.js";
import { formatPublishedDate } from "#lib/utils/feed.js";
import { ogImageResolver } from "#lib/utils/ogImageResolver.js";
import { createProxyImage } from "#lib/utils/proxyImage.svelte.js";
import { cn } from "#lib/utils.js";

interface Props {
	feed: RenderFeed;
	onSelect: (feed: RenderFeed) => void;
	isRead?: boolean;
}

let { feed, onSelect, isRead = false }: Props = $props();

const arrivedAt = $derived(
	formatPublishedDate(feed.created_at || feed.published),
);

// idle/loading -> shimmer; loaded -> <img>; absent -> fallback gradient.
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

function handleClick() {
	onSelect(feed);
}

const tags = $derived(
	feed.mergedTagsLabel ? feed.mergedTagsLabel.split(" / ").slice(0, 2) : [],
);
</script>

<button
	type="button"
	onclick={handleClick}
	class={cn(
		"w-full text-left border border-[var(--surface-border)] transition-colors duration-200 cursor-pointer group overflow-hidden",
		isRead
			? "bg-[var(--surface-hover)]"
			: "border-l-[3px] border-l-[var(--alt-primary)]",
	)}
	style="background: var(--surface-bg);"
	aria-label="Open {feed.title}"
>
	<!-- Image area -->
	<div
		class="relative aspect-video overflow-hidden bg-[var(--surface-hover)]"
		bind:this={imageContainer}
		aria-busy={image.state === "idle" || image.state === "loading"}
	>
		{#if image.state === "absent"}
			<!-- Fallback gradient: resolution came back empty, the origin refused,
			     or every retry was exhausted. A card with no URL yet is *not*
			     here — it shows the shimmer while it resolves. -->
			<div
				data-testid="image-fallback"
				class="absolute inset-0 fallback-gradient"
			></div>
		{:else if image.state === "loaded" && image.src}
			<img
				data-testid="card-image"
				src={image.src}
				alt=""
				decoding="async"
				class="w-full h-full object-cover reveal"
			/>
		{:else}
			<!-- idle / loading (incl. in-flight retries): image exists, not resolved yet -->
			<div data-testid="image-loading" class="absolute inset-0 shimmer"></div>
		{/if}
	</div>

	<!-- Content area -->
	<div class="p-4 flex flex-col gap-2">
		<!-- Title -->
		<h3
			class={cn(
				"text-sm line-clamp-2 group-hover:text-[var(--accent-primary)] transition-colors",
				isRead
					? "font-normal text-[var(--text-muted)]"
					: "font-semibold text-[var(--text-primary)]",
			)}
		>
			{feed.title}
		</h3>

		<!-- Excerpt -->
		{#if feed.excerpt}
			<p class="text-xs text-[var(--text-secondary)] line-clamp-2">
				{feed.excerpt}
			</p>
		{/if}

		<!-- Footer -->
		<div class="flex items-center justify-between mt-auto pt-2 border-t border-[var(--surface-border)]">
			<div class="flex flex-col gap-0.5">
				{#if feed.author}
					<p class="text-xs text-[var(--text-secondary)] truncate">
						{feed.author}
					</p>
				{/if}
				{#if arrivedAt}
					<p class="text-xs text-[var(--text-muted)]">
						{arrivedAt}
					</p>
				{/if}
			</div>

			{#if isRead}
				<div class="flex items-center gap-1 text-xs text-[var(--text-muted)]">
					<Eye class="h-3 w-3" />
					<span>Read</span>
				</div>
			{/if}
		</div>

		<!-- Tags -->
		{#if tags.length > 0}
			<div data-testid="tags-container" class="flex flex-wrap gap-1">
				{#each tags as tag}
					<span
						class="text-xs px-2 py-0.5 bg-[var(--surface-hover)] text-[var(--text-secondary)] truncate max-w-[120px]"
					>
						{tag}
					</span>
				{/each}
			</div>
		{/if}
	</div>
</button>

<style>
	/* The image is the same size before and after it arrives — the box is an
	   aspect-ratio, and the shimmer sits inside it — so nothing on the card
	   moves when a late resolution lands. Only the fade runs. */
	.reveal {
		animation: reveal 200ms ease-out;
	}

	@keyframes reveal {
		from {
			opacity: 0;
		}
	}

	/* Three passes, not `infinite`. A resolution can now outlive several
	   asks, and an animation that runs for more than five seconds is a WCAG
	   2.2.2 failure with no pause control; motion also stops helping the
	   reader judge progress after about three seconds. The card keeps the
	   flat tint afterwards, which still reads as "not here yet" — and only a
	   settled `absent` ever reaches the fallback. */
	.shimmer {
		background: linear-gradient(
			90deg,
			rgba(0, 0, 0, 0.03) 25%,
			rgba(0, 0, 0, 0.08) 50%,
			rgba(0, 0, 0, 0.03) 75%
		);
		background-size: 200% 100%;
		animation: shimmer 1.5s linear 3 forwards;
	}

	@keyframes shimmer {
		0% {
			background-position: 200% 0;
		}
		100% {
			background-position: -200% 0;
		}
	}

	@media (prefers-reduced-motion: reduce) {
		.shimmer {
			animation: none;
			opacity: 0.7;
		}
		.reveal {
			animation: none;
		}
	}

	.fallback-gradient {
		background: linear-gradient(
			135deg,
			rgba(var(--alt-primary-rgb, 99, 102, 241), 0.15) 0%,
			rgba(var(--alt-secondary-rgb, 168, 85, 247), 0.10) 50%,
			rgba(var(--alt-primary-rgb, 99, 102, 241), 0.05) 100%
		);
	}
</style>
