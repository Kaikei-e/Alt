<script lang="ts">
import type {
	ArticleSectionData,
	GlobalArticleHitData,
} from "#lib/connect/global_search.js";
import { readTodayQueue } from "#lib/reading/read-today-queue.svelte.js";
import Button from "#lib/ui/Button.svelte";
import { formatCount, formatDate } from "#lib/ui/format.js";
import Section from "#lib/ui/Section.svelte";
import HitRow from "./HitRow.svelte";

interface Props {
	section: ArticleSectionData;
	query: string;
}

const { section, query }: Props = $props();

function addressOf(hit: GlobalArticleHitData): string {
	const params = new URLSearchParams();
	if (hit.link) params.set("url", hit.link);
	if (hit.title) params.set("title", hit.title);
	return `/articles/${hit.id}?${params.toString()}`;
}

const metaOf = (hit: GlobalArticleHitData) =>
	[
		formatDate(hit.publishedAt),
		hit.tags.slice(0, 3).join(", "),
		hit.matchedFields.length
			? `matched in ${hit.matchedFields.join(", ")}`
			: "",
		readTodayQueue.isQueued(hit.id) ? "in Read today" : "",
	]
		.filter(Boolean)
		.join(" · ");

const total = $derived(formatCount(section.estimatedTotal));
</script>

<Section title="Articles" data-role="reference-articles-section">
	{#snippet action()}
		{#if section.hasMore}
			<Button
				variant="quiet"
				href={`/feeds/search?q=${encodeURIComponent(query)}`}
				aria-label={`All ${total} articles`}
				data-role="see-all-articles">All {total}</Button
			>
		{/if}
	{/snippet}
	{#if section.hits.length === 0}
		<p class="t-meta slate">No matching articles.</p>
	{:else}
		{#each section.hits as hit (hit.id)}
			<HitRow
				href={addressOf(hit)}
				title={hit.title}
				snippet={hit.snippet}
				{query}
				meta={metaOf(hit)}
				data-role="article-hit"
			/>
		{/each}
	{/if}
</Section>
