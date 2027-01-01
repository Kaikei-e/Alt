<script lang="ts">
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

const origin = $derived(
	[
		"3-day recap",
		formatDate(recapData?.executedAt),
		first && formatArticles(first.articleCount),
	]
		.filter(Boolean)
		.join(" · "),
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
		<Lead title={first.genre} source={origin}>
			<p class="t-body" lang={langOf(first.summary)}>{first.summary}</p>
			{#snippet actions()}
				<Button href="/recap">Open recap</Button>
			{/snippet}
		</Lead>
	</div>

	{#if others.length > 0}
		<Section title="Also in the recap">
			{#each others as genre (genre.genre)}
				<ArticleRow
					href="/recap"
					title={genre.genre}
					source={formatArticles(genre.articleCount)}
				/>
			{/each}
		</Section>
	{/if}
{/if}

<style>
	.lead {
		padding-top: var(--space-4);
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
