<script lang="ts">
import { tick } from "svelte";
import type { MorningLetterBulletEnrichment } from "#lib/gen/alt/morning_letter/v2/morning_letter_pb.js";
import Button from "#lib/ui/Button.svelte";
import Section from "#lib/ui/Section.svelte";
import StateBlock from "#lib/ui/StateBlock.svelte";
import ArticleDeckCard from "./ArticleDeckCard.svelte";

type Props = {
	enrichments: MorningLetterBulletEnrichment[];
	loading?: boolean;
	error?: boolean;
	onretry?: () => void;
};

let { enrichments, loading = false, error = false, onretry }: Props = $props();

let heading = $state<HTMLElement | null>(null);
// Once asked for again the section stays, or the focus in it would be lost.
let retried = $state(false);
let showsAll = $state(false);
let list = $state<HTMLElement>();

// The same articles are already under Sources, so a few are enough to start with.
const shown = $derived(showsAll ? enrichments : enrichments.slice(0, 3));

async function showAll() {
	showsAll = true;
	await tick();
	list?.querySelectorAll<HTMLElement>("article .t-row")[3]?.focus();
}
</script>

{#if enrichments.length > 0 || loading || error || retried}
	<Section title="Related stories" data-role="article-deck" bind:heading>
		{#if error}
			<StateBlock
				state="error"
				title="Could not load related stories."
				onretry={() => {
					retried = true;
					heading?.focus();
					onretry?.();
				}}
			/>
		{:else if loading && enrichments.length === 0}
			<StateBlock state="loading" label="Loading related stories" />
		{:else if enrichments.length === 0}
			<p class="t-meta slate">No related stories for this letter.</p>
		{:else}
			<div bind:this={list}>
				{#each shown as e (`${e.sectionKey}:${e.articleId}`)}
					<ArticleDeckCard enrichment={e} />
				{/each}
			</div>
			{#if shown.length < enrichments.length}
				<Button variant="quiet" onclick={() => void showAll()}>Show all {enrichments.length} stories</Button>
			{/if}
		{/if}
	</Section>
{/if}
