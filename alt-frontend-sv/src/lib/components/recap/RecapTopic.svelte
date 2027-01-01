<script lang="ts">
import { ReadingSurface } from "#lib/gen/alt/reading/v1/reading_pb.js";
import { openReaderOverlay } from "#lib/reader/reader-overlay.svelte.js";
import type { ReaderArticleItem } from "#lib/reader/types.js";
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
}

let { genre, collapsible = false, position }: Props = $props();

const id = $props.id();
const topic = $derived(readRecapTopic(genre));
const cited = $derived(listRecapSources(genre));
const label = $derived(genreLabel(genre.genre));
const count = $derived(cited.sources.length);
// A list mixes no buttons with links: one source the reader cannot take keeps every address.
const articles = $derived(
	cited.articles.every((a): a is ReaderArticleItem => a !== null)
		? cited.articles
		: null,
);

let expanded = $state(false);
const isOpen = $derived(!collapsible || expanded);
let article: HTMLElement;

// A followed hash would add a history entry.
function showSource(event: MouseEvent, n: number) {
	event.preventDefault();
	const source = article.querySelector(`#${id}-${n}`);
	source?.scrollIntoView({ block: "nearest" });
	source?.querySelector<HTMLElement>("a, button")?.focus();
}

function read(currentIndex: number) {
	if (!articles) return;
	openReaderOverlay({
		surface: ReadingSurface.OTHER,
		items: articles,
		currentIndex,
	});
}
</script>

<article bind:this={article} class="topic">
	<p class="t-meta slate">
		{#if topic.headline}<span class="genre-title">{label}</span> ·{/if}
		{formatArticles(genre.articleCount)} · {pluralize(genre.clusterCount, "cluster")}{position ? ` · ${position}` : ""}
	</p>
	<h2
		class={["t-title", !topic.headline && "genre-title"]}
		lang={langOf(topic.headline)}
		tabindex="-1"
	>{topic.headline ?? label}</h2>
	{#if !collapsible && articles?.length}
		<Button variant="quiet" onclick={() => read(0)}>Read this article</Button>
	{/if}

	<Section title="Key points">
		<ul>
			{#each isOpen ? topic.points : topic.points.slice(0, 3) as point, i (i)}
				<li class="t-body" lang={langOf(point)}>
					<p class={{ clamped: !isOpen }}>
						{#each splitCitations(point) as part, j (j)}
							{@const n = typeof part === "number" ? cited.numberOf.get(part) : undefined}
							{#if typeof part === "string"}{part}{:else if n && isOpen}<Cite
									{n}
									idPrefix={id}
									onclick={(event) => showSource(event, n)}
								/>{:else}[{n ?? part}]{/if}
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
				{:else if expanded}Show less
				{:else}Show all points and {count === 1 ? "the source" : `${count} sources`}{/if}
			</Button>
		{/if}
	</Section>

	{#if isOpen && count > 0}
		<Section title="Sources">
			<SourceList
				sources={articles ? cited.sources.map((s) => ({ ...s, href: undefined })) : cited.sources}
				idPrefix={id}
				onopen={articles ? read : undefined}
			/>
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
