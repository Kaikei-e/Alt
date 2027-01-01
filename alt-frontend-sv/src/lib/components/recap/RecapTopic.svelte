<script lang="ts">
import { tick } from "svelte";
import { genreLabel } from "#lib/reading/recap-summary.js";
import {
	listRecapSources,
	type RecapTopicGenre,
	readRecapTopic,
	splitCitations,
} from "#lib/reading/recap-topic.js";
import Button from "#lib/ui/Button.svelte";
import Cite from "#lib/ui/Cite.svelte";
import { formatArticles, langOf, pluralize } from "#lib/ui/format.js";
import Section from "#lib/ui/Section.svelte";
import SourceList from "#lib/ui/SourceList.svelte";

interface Props {
	genre: RecapTopicGenre;
	/** On a phone the first three points stand alone until the sources are asked for. */
	collapsible?: boolean;
	/** Where this topic sits among them, as `2 of 8`. */
	position?: string;
	heading?: HTMLElement | null;
}

let {
	genre,
	collapsible = false,
	position,
	heading = $bindable(null),
}: Props = $props();

const id = $props.id();
const topic = $derived(readRecapTopic(genre));
const cited = $derived(listRecapSources(genre));
const label = $derived(genreLabel(genre.genre));
const count = $derived(cited.sources.length);

let expanded = $state(false);
const isOpen = $derived(!collapsible || expanded);
let article: HTMLElement;

// A followed hash would add a history entry, and the list may not be drawn yet.
async function openSource(event: MouseEvent, n: number) {
	event.preventDefault();
	expanded = true;
	await tick();
	const source = article.querySelector(`#${id}-${n}`);
	source?.scrollIntoView({ block: "nearest" });
	source?.querySelector("a")?.focus();
}
</script>

<article bind:this={article} class="topic">
	<p class="t-meta slate">
		{#if topic.headline}<span class="genre-title">{label}</span> ·{/if}
		{formatArticles(genre.articleCount)} · {pluralize(genre.clusterCount, "cluster")}{position ? ` · ${position}` : ""}
	</p>
	<h2
		bind:this={heading}
		class={["t-title", !topic.headline && "genre-title"]}
		lang={langOf(topic.headline)}
		tabindex="-1"
	>{topic.headline ?? label}</h2>

	<Section title="Key points">
		<ul>
			{#each isOpen ? topic.points : topic.points.slice(0, 3) as point, i (i)}
				<li class="t-body" lang={langOf(point)}>
					<p class={{ clamped: !isOpen }}>
						{#each splitCitations(point) as part, j (j)}
							{@const n = typeof part === "number" ? cited.numberOf.get(part) : undefined}
							{#if typeof part === "string"}{part}{:else if n}<Cite
									{n}
									idPrefix={id}
									onclick={(event) => void openSource(event, n)}
								/>{:else}[{part}]{/if}
						{/each}
					</p>
				</li>
			{/each}
		</ul>
		{#if genre.topTerms.length > 0}
			<p class="t-meta slate terms">Keywords: <span lang={langOf(genre.topTerms.join())}>{genre.topTerms.join(", ")}</span></p>
		{/if}
		{#if collapsible}
			<Button variant="quiet" aria-expanded={expanded} onclick={() => (expanded = !expanded)}>
				{#if count === 0}{expanded ? "Collapse" : "Read in full"}
				{:else if expanded}Hide sources
				{:else}{count === 1 ? "See the source" : `See the ${count} sources`}{/if}
			</Button>
		{/if}
	</Section>

	{#if isOpen && count > 0}
		<Section title="Sources">
			<SourceList sources={cited.sources} idPrefix={id} />
		</Section>
	{/if}
</article>

<style>
	.topic {
		max-width: var(--measure);
		padding-top: var(--space-4);
		overflow-wrap: anywhere;
	}
	h2 {
		margin-top: var(--space-2);
	}
	li {
		padding: var(--space-3) 0;
		border-bottom: var(--rule-row) solid var(--surface-border);
	}
	.clamped {
		display: -webkit-box;
		overflow: hidden;
		line-clamp: 3;
		-webkit-line-clamp: 3;
		-webkit-box-orient: vertical;
	}
	.terms {
		margin-top: var(--space-2);
	}
</style>
