<script lang="ts">
import type { RecapCard } from "#lib/connect/recap.js";
import { ReadingSurface } from "#lib/gen/alt/reading/v1/reading_pb.js";
import { openReaderOverlay } from "#lib/reader/reader-overlay.svelte.js";
import { genreLabel } from "#lib/reading/recap-summary.js";
import { splitCitations } from "#lib/reading/recap-topic.js";
import Cite from "#lib/ui/Cite.svelte";
import { formatDate, langOf } from "#lib/ui/format.js";
import SourceList from "#lib/ui/SourceList.svelte";
import { safeArticleHref } from "#lib/utils/safeHref.js";

interface Props {
	card: RecapCard;
}

const { card }: Props = $props();

const id = $props.id();
const sorted = $derived([...(card.sources ?? [])].sort((a, b) => a.n - b.n));
const addresses = $derived(sorted.map((source) => safeArticleHref(source.url)));
// A list mixes no buttons with links: one unsafe address keeps the others as links.
const opensHere = $derived(addresses.every((url) => url !== null));
const sources = $derived(
	sorted.map((source, i) => ({
		title: source.title,
		detail: [source.host, formatDate(source.pubDate)]
			.filter(Boolean)
			.join(" · "),
		href: opensHere ? undefined : (addresses[i] ?? undefined),
	})),
);
const numberOf = $derived(
	new Map(sorted.map((source, i) => [source.n, i + 1])),
);
let article: HTMLElement;

// A followed hash would add a history entry.
function openSource(event: MouseEvent, n: number) {
	event.preventDefault();
	const source = article.querySelector(`#${id}-${n}`);
	source?.scrollIntoView({ block: "nearest" });
	source?.querySelector<HTMLElement>("a, button")?.focus();
}

function read(currentIndex: number) {
	openReaderOverlay({
		surface: ReadingSurface.OTHER,
		items: sorted.map((source, i) => ({
			url: addresses[i] ?? "",
			title: source.title,
			publishedAt: source.pubDate ?? null,
		})),
		currentIndex,
	});
}
</script>

{#snippet cited(text: string)}
	{#each splitCitations(text) as part, i (i)}
		{@const n = typeof part === "number" ? numberOf.get(part) : undefined}
		{#if typeof part === "string"}{part}{:else if n}<Cite
				{n}
				idPrefix={id}
				onclick={(event) => openSource(event, n)}
			/>{:else}[{part}]{/if}
	{/each}
{/snippet}

<article bind:this={article} class="card" data-testid="recap-topic-card" data-rank={card.rank}>
	<p class="t-meta slate">
		{card.rank}{#if card.genre}{" · "}<span data-testid="card-genre">{genreLabel(card.genre)}</span>{/if}{#if card.continuesCardId}{" · "}<span data-testid="card-continues">Continues an earlier story</span>{/if}
	</p>
	<h2 class="t-title" lang={langOf(card.headlineJa)} tabindex="-1" data-testid="card-headline">
		{card.headlineJa}
	</h2>
	<p class="t-body" lang={langOf(card.whatJa)} data-testid="card-what">
		{@render cited(card.whatJa)}
	</p>
	{#if card.whyJa?.trim()}
		<div data-testid="card-why">
			<h3 class="t-section">Why it matters</h3>
			<p class="t-body" lang={langOf(card.whyJa)}>{@render cited(card.whyJa)}</p>
		</div>
	{/if}
	{#if sources.length > 0}
		<SourceList {sources} idPrefix={id} onopen={opensHere ? read : undefined} />
	{/if}
</article>

<style>
	.card {
		padding: var(--space-5) 0;
		border-top: var(--rule-head) solid var(--alt-charcoal);
		overflow-wrap: anywhere;
	}
	.card:first-child {
		border-top: 0;
	}
	.card > * + * {
		margin-top: var(--space-3);
	}
	h3 + p {
		margin-top: var(--space-1);
	}
</style>
