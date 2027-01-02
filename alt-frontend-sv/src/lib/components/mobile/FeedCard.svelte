<script lang="ts">
import { sourceHost } from "#lib/feeds/list-labels.js";
import { MARK_AS_READ_FAILED_MESSAGE } from "#lib/feeds/mark-as-read-feedback.js";
import type { RenderFeed } from "#lib/schema/feed.js";
import Button from "#lib/ui/Button.svelte";
import { langOf } from "#lib/ui/format.js";
import Notice from "#lib/ui/Notice.svelte";

interface Props {
	feed: RenderFeed;
	/** Drops the row altogether; `isRead` keeps it and only takes the mark away. */
	isReadStatus?: boolean;
	isRead?: boolean;
	setIsReadStatus: (feedLink: string) => void;
	onSelect?: (feed: RenderFeed) => void;
	/** The last mark did not reach the server. */
	failed?: boolean;
	onRetry?: () => void;
	/** Title and source only, beside a panel that holds the excerpt and the actions. */
	compact?: boolean;
	/** This row is the one the panel shows. */
	current?: boolean;
}

const {
	feed,
	isReadStatus = false,
	isRead = false,
	setIsReadStatus,
	onSelect,
	failed = false,
	onRetry,
	compact = false,
	current = false,
}: Props = $props();

const uid = $props.id();
const from = $derived(
	[sourceHost(feed.link), feed.author].filter(Boolean).join(" · "),
);
</script>

{#if !isReadStatus}
	<article
		class={["entry", isRead && "is-read", compact && "is-compact", current && "is-current"]}
		data-testid="feed-card-container"
		aria-label="Feed: {feed.title}"
	>
		{#if failed}
			<Notice tone="bad">
				{MARK_AS_READ_FAILED_MESSAGE}
				{#snippet action()}<Button variant="quiet" onclick={onRetry}>Retry</Button>{/snippet}
			</Notice>
		{/if}

		<!-- The button's hit area is stretched over the excerpt, which stays out of its name. -->
		<div class="head">
			<button
				type="button"
				class="open"
				aria-label="Open {feed.title}"
				aria-describedby={feed.excerpt && !compact ? uid : undefined}
				aria-current={current ? "true" : undefined}
				onclick={() => onSelect?.(feed)}
			>
				<span class="t-row title" lang={langOf(feed.title)}>{feed.title}</span>
			</button>
			{#if feed.excerpt && !compact}
				<p id={uid} class="excerpt" lang={langOf(feed.excerpt)}>{feed.excerpt}</p>
			{/if}
		</div>

		<div class="foot">
			<span class="t-meta slate from">{from}</span>
			{#if isRead}
				<span class="t-meta slate done">Read</span>
			{:else if !compact}
				<Button
					variant="quiet"
					aria-label="Mark as read: {feed.title}"
					onclick={() => setIsReadStatus(feed.normalizedUrl)}
				>Mark as read</Button>
			{/if}
		</div>
	</article>
{/if}

<style>
	.entry {
		padding: var(--space-4) 0 var(--space-1);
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

	.head:active {
		background: var(--surface-2);
	}

	@media (hover: hover) {
		.head:hover {
			background: var(--surface-2);
		}
	}

	.title,
	.excerpt {
		overflow-wrap: anywhere;
	}

	.title {
		display: block;
	}

	.excerpt {
		display: -webkit-box;
		max-width: var(--measure);
		margin-top: var(--space-1);
		overflow: hidden;
		font-family: var(--font-body);
		font-size: var(--text-ui);
		line-height: 1.6;
		-webkit-box-orient: vertical;
		-webkit-line-clamp: 2;
		line-clamp: 2;
	}

	.is-read .title {
		color: var(--alt-slate);
		font-weight: 500;
	}

	.foot {
		display: flex;
		align-items: center;
		justify-content: space-between;
		gap: var(--space-4);
		min-height: var(--target-min);
	}

	.is-compact {
		padding: var(--space-4);
	}

	.is-compact .foot {
		min-height: 0;
		margin-top: var(--space-1);
	}

	.is-current {
		background: var(--surface-2);
	}

	.from {
		min-width: 0;
		overflow-wrap: anywhere;
	}

	.done {
		flex-shrink: 0;
	}

	.foot :global(.a-btn) {
		flex-shrink: 0;
	}
</style>
