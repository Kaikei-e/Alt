<script lang="ts">
import type { TagSectionData } from "#lib/connect/global_search.js";
import ArticleRow from "#lib/ui/ArticleRow.svelte";
import { formatCount } from "#lib/ui/format.js";
import Section from "#lib/ui/Section.svelte";

interface Props {
	section: TagSectionData;
	query: string;
}

const { section }: Props = $props();

const countOf = (n: number) => `${formatCount(n)} article${n === 1 ? "" : "s"}`;
</script>

<Section title="Tags" data-role="reference-tags-section">
	{#if section.hits.length === 0}
		<p class="t-meta slate">No matching tags.</p>
	{:else}
		{#each section.hits as hit (hit.tagName)}
			<ArticleRow
				href={`/articles/by-tag?tag=${encodeURIComponent(hit.tagName)}`}
				title={hit.tagName}
				side={countOf(hit.articleCount)}
				data-role="tag-hit"
			/>
		{/each}
	{/if}
</Section>
