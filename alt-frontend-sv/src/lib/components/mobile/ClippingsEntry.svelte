<script lang="ts">
import { sourceHost } from "#lib/feeds/list-labels.js";
import type { RenderFeed } from "#lib/schema/feed.js";
import Button from "#lib/ui/Button.svelte";
import { formatDate, langOf } from "#lib/ui/format.js";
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
const date = $derived(formatDate(feed.created_at || feed.published));
</script>

<article class="entry" aria-label="Favorite: {feed.title}">
	{#if failed}
		<Notice tone="bad">
			Could not remove. The article is still in Favorites.
			{#snippet action()}<Button variant="quiet" onclick={onRetry}>Retry</Button>{/snippet}
		</Notice>
	{/if}

	<button
		type="button"
		class="open"
		aria-label="Open {feed.title}"
		onclick={() => onSelect?.(feed)}
	>
		<span class="t-row title" lang={langOf(feed.title)}>{feed.title}</span>
		{#if date}<span class="t-meta slate date">{date}</span>{/if}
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
</article>

<style>
	.entry {
		padding: var(--space-4) 0 var(--space-1);
		border-bottom: var(--rule-row) solid var(--surface-border);
	}

	.entry :global(.a-notice) {
		margin-bottom: var(--space-3);
	}

	.open {
		display: flex;
		align-items: flex-start;
		justify-content: space-between;
		gap: var(--space-4);
		width: 100%;
		min-height: var(--target-min);
		color: var(--alt-charcoal);
		text-align: left;
		touch-action: manipulation;
	}

	.open:active {
		background: var(--surface-2);
	}

	@media (hover: hover) {
		.open:hover {
			background: var(--surface-2);
		}
	}

	.title {
		min-width: 0;
		overflow-wrap: anywhere;
	}

	.date {
		flex-shrink: 0;
	}

	.foot {
		display: flex;
		align-items: center;
		gap: var(--space-4);
		min-height: var(--target-min);
	}

	.from {
		flex: 1;
		min-width: 0;
		overflow-wrap: anywhere;
	}

	.foot :global(.a-btn) {
		flex-shrink: 0;
	}
</style>
