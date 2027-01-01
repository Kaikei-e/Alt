<script lang="ts">
import type { RenderFeed } from "#lib/schema/feed.js";
import { formatDate, langOf } from "#lib/ui/format.js";

interface Props {
	feed: RenderFeed;
	onSelect: (feed: RenderFeed) => void;
	isRead?: boolean;
}

let { feed, onSelect, isRead = false }: Props = $props();

const byline = $derived(
	[feed.author, ...(feed.mergedTagsLabel?.split(" / ").slice(0, 3) ?? [])]
		.filter(Boolean)
		.join(" · "),
);
const date = $derived(formatDate(feed.created_at || feed.published));
</script>

<button
	type="button"
	class={["a-row", isRead && "is-read"]}
	aria-label="Open {feed.title}"
	onclick={() => onSelect(feed)}
>
	<span class="a-row__main">
		<span class="t-row dispatch-title" lang={langOf(feed.title)}>{feed.title}</span>
		{#if feed.excerpt}
			<span class="excerpt" lang={langOf(feed.excerpt)}>{feed.excerpt}</span>
		{/if}
		{#if byline}<span class="t-meta slate a-row__why">{byline}</span>{/if}
	</span>
	<span class="a-row__side">
		{#if date}<span class="t-meta slate">{date}</span>{/if}
		{#if isRead}<span class="sr-only">Read</span>{/if}
	</span>
</button>

<style>
	.dispatch-title {
		overflow-wrap: anywhere;
	}

	.a-row__main > .excerpt {
		display: -webkit-box;
		margin-top: var(--space-1);
		overflow: hidden;
		font-family: var(--font-body);
		font-size: var(--text-ui);
		line-height: 1.6;
		overflow-wrap: anywhere;
		-webkit-box-orient: vertical;
		-webkit-line-clamp: 2;
		line-clamp: 2;
	}
</style>
