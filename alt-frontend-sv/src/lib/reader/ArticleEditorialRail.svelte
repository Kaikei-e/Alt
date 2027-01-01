<script lang="ts">
import { readTodayQueue } from "#lib/reading/read-today-queue.svelte.js";
import {
	formatDate,
	formatMinutes,
	formatTimeLeft,
	langOf,
} from "#lib/ui/format.js";
import Section from "#lib/ui/Section.svelte";
import ArticleReaderActions from "./ArticleReaderActions.svelte";
import type { ArticleReader } from "./createArticleReader.svelte.js";

interface Props {
	reader: ArticleReader;
	excerpt?: string | null;
	publishedAt?: string | null;
}

const { reader, excerpt = null, publishedAt = null }: Props = $props();

function normalizeComparableText(text: string | null | undefined): string {
	return (text ?? "").trim().replace(/\s+/g, " ");
}

const visibleExcerpt = $derived.by(() => {
	const trimmed = excerpt?.trim() ?? "";
	if (!trimmed) return null;
	const summary = normalizeComparableText(reader.summarizer.summary);
	if (summary && normalizeComparableText(trimmed) === summary) {
		return null;
	}
	return trimmed;
});

const queued = $derived(
	readTodayQueue.items.find(
		(item) => item.articleId === reader.effectiveArticleId,
	),
);

const facts = $derived(
	[
		["Source", reader.sourceHost],
		["Published", formatDate(publishedAt)],
		[
			"Reading time",
			reader.readingTimeMinutes ? formatMinutes(reader.readingTimeMinutes) : "",
		],
		["In Read today", formatTimeLeft(queued?.expiresAt)],
	].filter(([, value]) => value),
);
</script>

<Section title="This article">
	<dl>
		{#each facts as [term, value] (term)}
			<div class="fact">
				<dt class="t-meta slate">{term}</dt>
				<dd class="t-ui">{value}</dd>
			</div>
		{/each}
	</dl>
	<ArticleReaderActions {reader} part="extras" />
</Section>

{#if visibleExcerpt}
	<Section title="Excerpt">
		<p class="t-body excerpt" lang={langOf(visibleExcerpt)}>{visibleExcerpt}</p>
	</Section>
{/if}

<style>
	.fact {
		display: flex;
		align-items: baseline;
		justify-content: space-between;
		gap: var(--space-4);
		padding: var(--space-2) 0;
		border-bottom: var(--rule-row) solid var(--surface-border);
	}

	dd {
		min-width: 0;
		text-align: right;
		overflow-wrap: anywhere;
	}

	.excerpt {
		margin-top: var(--space-2);
		overflow-wrap: anywhere;
	}
</style>
