<script lang="ts">
import {
	fromGlobalRecapHit,
	type RecapModalData,
	RecapPreviewModal,
} from "#lib/components/recap/index.js";
import type {
	GlobalRecapHitData,
	RecapSectionData,
} from "#lib/connect/global_search.js";
import Button from "#lib/ui/Button.svelte";
import { formatCount, formatDate } from "#lib/ui/format.js";
import Section from "#lib/ui/Section.svelte";
import HitRow from "./HitRow.svelte";

interface Props {
	section: RecapSectionData;
	query: string;
}

const { section, query }: Props = $props();

let selectedRecap = $state<RecapModalData | null>(null);
let modalOpen = $state(false);

function openRecapModal(hit: GlobalRecapHitData) {
	selectedRecap = fromGlobalRecapHit(hit);
	modalOpen = true;
}

/** A genre arrives as a key such as `software_dev`. */
const nameOf = (genre: string) =>
	/^[a-z0-9]+(_[a-z0-9]+)*$/.test(genre)
		? genre.charAt(0).toUpperCase() + genre.slice(1).replaceAll("_", " ")
		: genre;

const metaOf = (hit: GlobalRecapHitData) =>
	[
		`${hit.windowDays}-Day Recap`,
		formatDate(hit.executedAt),
		hit.topTerms.slice(0, 5).join(", "),
	]
		.filter(Boolean)
		.join(" · ");

const total = $derived(formatCount(section.estimatedTotal));
</script>

<Section title="Recaps" data-role="reference-recaps-section">
	{#snippet action()}
		{#if section.hasMore}
			<Button
				variant="quiet"
				href={`/recap?q=${encodeURIComponent(query)}`}
				aria-label={`All ${total} recaps`}
				data-role="see-all-recaps">All {total}</Button
			>
		{/if}
	{/snippet}
	{#if section.hits.length === 0}
		<p class="t-meta slate">No matching recaps.</p>
	{:else}
		{#each section.hits as hit (hit.id)}
			<HitRow
				title={nameOf(hit.genre)}
				snippet={hit.summary}
				{query}
				meta={metaOf(hit)}
				onclick={() => openRecapModal(hit)}
				data-role="recap-hit"
			/>
		{/each}
	{/if}
</Section>

<RecapPreviewModal
	data={selectedRecap}
	open={modalOpen}
	onOpenChange={(value) => (modalOpen = value)}
/>
