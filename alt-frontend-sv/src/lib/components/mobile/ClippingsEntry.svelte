<script lang="ts">
import { sourceHost } from "#lib/feeds/list-labels.js";
import type { RenderFeed } from "#lib/schema/feed.js";
import Button from "#lib/ui/Button.svelte";
import { langOf } from "#lib/ui/format.js";
import Notice from "#lib/ui/Notice.svelte";

interface Props {
	feed: RenderFeed;
	onRemove?: (feedUrl: string) => void;
	onSelect?: (feed: RenderFeed) => void;
	/** The last removal did not reach the server. */
	failed?: boolean;
	onRetry?: () => void;
}

const { feed, onRemove, onSelect, failed = false, onRetry }: Props = $props();

const from = $derived(
	[sourceHost(feed.link), feed.author].filter(Boolean).join(" · "),
);
</script>

<article class="entry" aria-label="Favorite: {feed.title}">
	{#if failed}
		<Notice tone="bad">
			Could not confirm the removal. Reload to see if it is still in Favorites.
			{#snippet action()}<Button variant="quiet" onclick={onRetry}>Retry</Button>{/snippet}
		</Notice>
	{/if}

	<!-- The button's hit area is stretched over the source line, so the whole row opens. -->
	<div class="head">
		<button
			type="button"
			class="open"
			aria-label="Open {feed.title}"
			onclick={() => onSelect?.(feed)}
		>
			<span class="t-row title" lang={langOf(feed.title)}>{feed.title}</span>
		</button>
		<div class="foot">
		<span class="t-meta slate from">{from}</span>
		{#if feed.isRead}<span class="t-meta slate">Read</span>{/if}
		{#if onRemove}
			<Button
				variant="quiet"
				aria-label="Remove from Favorites: {feed.title}"
				onclick={() => onRemove(feed.normalizedUrl)}
			>Remove</Button>
		{/if}
		</div>
	</div>
</article>

<style>
	.entry {
		padding-top: var(--space-4);
		border-bottom: var(--rule-row) solid var(--surface-border);
	}

	.entry :global(.a-notice) {
		margin-bottom: var(--space-3);
	}

	.head {
		position: relative;
		color: var(--alt-charcoal);
	}

	.open {
		display: block;
		width: 100%;
		text-align: left;
		touch-action: manipulation;
	}

	.open::after {
		position: absolute;
		inset: 0;
		content: "";
	}

	.head:has(.open:active) {
		background: var(--surface-2);
	}

	@media (hover: hover) {
		.head:has(.open:hover) {
			background: var(--surface-2);
		}
	}

	.title {
		display: block;
		overflow-wrap: anywhere;
	}

	.foot {
		display: flex;
		align-items: center;
		gap: var(--space-4);
		margin-top: var(--space-2);
		padding-bottom: var(--space-3);
	}

	.from {
		flex: 1;
		min-width: 0;
		overflow-wrap: anywhere;
	}

	/* The button keeps its full height to press while taking a line's worth of room. */
	.foot :global(.a-btn) {
		position: relative;
		flex-shrink: 0;
		margin-block: calc(-1 * var(--space-3));
	}
</style>
