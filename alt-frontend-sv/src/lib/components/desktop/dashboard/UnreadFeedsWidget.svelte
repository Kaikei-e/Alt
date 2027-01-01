<script lang="ts">
import type { RenderFeed } from "#lib/schema/feed.js";
import ArticleRow from "#lib/ui/ArticleRow.svelte";
import Button from "#lib/ui/Button.svelte";
import { formatDate } from "#lib/ui/format.js";
import Section from "#lib/ui/Section.svelte";
import StateBlock from "#lib/ui/StateBlock.svelte";

interface Props {
	feeds: RenderFeed[];
	isLoading: boolean;
	error: Error | null;
	onRetry?: () => void;
}

const { feeds, isLoading, error, onRetry }: Props = $props();
</script>

<Section title="New and unread">
	{#snippet action()}
		<Button variant="quiet" href="/feeds">See all</Button>
	{/snippet}

	{#if isLoading}
		<StateBlock state="loading" label="Loading new articles" />
	{:else if error}
		<StateBlock state="error" title="Could not load new articles." onretry={onRetry} />
	{:else if feeds.length === 0}
		<StateBlock state="empty" title="No unread articles." />
	{:else}
		{#each feeds as feed (feed.id)}
			<ArticleRow
				href={feed.link}
				target="_blank"
				rel="noopener noreferrer"
				title={feed.title}
				source={feed.author}
				side={formatDate(feed.created_at || feed.published)}
			/>
		{/each}
	{/if}
</Section>
