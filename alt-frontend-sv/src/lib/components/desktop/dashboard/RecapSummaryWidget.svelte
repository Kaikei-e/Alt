<script lang="ts">
import { genreLabel, readRecapSummary } from "#lib/reading/recap-summary.js";
import type { RecapSummary } from "#lib/schema/recap.js";
import ArticleRow from "#lib/ui/ArticleRow.svelte";
import Button from "#lib/ui/Button.svelte";
import { formatArticles, formatDate, langOf } from "#lib/ui/format.js";
import Lead from "#lib/ui/Lead.svelte";
import Section from "#lib/ui/Section.svelte";
import StateBlock from "#lib/ui/StateBlock.svelte";

interface Props {
	recapData: RecapSummary | null;
	isLoading: boolean;
	error: Error | null;
	onRetry?: () => void;
}

const { recapData, isLoading, error, onRetry }: Props = $props();

const first = $derived(recapData?.genres[0]);
const others = $derived(recapData?.genres.slice(1, 4) ?? []);

const text = $derived(first && readRecapSummary(first.summary));

const isStale = $derived(recapData?.surfaceStatus?.isStale);

const origin = $derived(
	[
		"3-day recap",
		// A headline leaves the genre unnamed, and needs a date only once it is old.
		(!text || isStale) && formatDate(recapData?.executedAt),
		text && first && genreLabel(first.genre),
		first && formatArticles(first.articleCount),
	]
		.filter(Boolean)
		.join(" · "),
);

const rows = $derived(
	others.map((genre) => {
		const headline = readRecapSummary(genre.summary)?.headline;
		const size = formatArticles(genre.articleCount);
		return {
			key: genre.genre,
			title: headline ?? genreLabel(genre.genre),
			source: headline ? `${genreLabel(genre.genre)} · ${size}` : size,
		};
	}),
);
</script>

{#if isLoading}
	<StateBlock state="loading" label="Loading the recap" />
{:else if error}
	<StateBlock state="error" title="Could not load the recap." onretry={onRetry} />
{:else if !first}
	<StateBlock
		state="empty"
		title="No recap yet."
		text="The 3-day recap appears here once it has run."
	/>
{:else}
	<div class="lead">
		<Lead title={text?.headline ?? genreLabel(first.genre)} source={origin}>
			{#if text}
				<p class="t-body point" lang={langOf(text.point)}>{text.point}</p>
			{:else}
				<p class="t-body point" lang={langOf(first.summary)}>{first.summary}</p>
			{/if}
			{#snippet actions()}
				<Button href="/recap">Open recap</Button>
			{/snippet}
		</Lead>
	</div>

	{#if others.length > 0}
		<Section title="Also in the recap">
			{#each rows as row (row.key)}
				<ArticleRow href="/recap" title={row.title} source={row.source} />
			{/each}
		</Section>
	{/if}
{/if}

<style>
	.lead {
		padding-top: var(--space-4);
	}

	.point {
		display: -webkit-box;
		overflow: hidden;
		line-clamp: 3;
		-webkit-line-clamp: 3;
		-webkit-box-orient: vertical;
	}

	.lead :global(.a-btn) {
		width: 100%;
	}

	@media (width >= 64rem) {
		.lead {
			padding-top: var(--space-5);
		}

		.lead :global(.a-btn) {
			width: 180px;
		}
	}
</style>
