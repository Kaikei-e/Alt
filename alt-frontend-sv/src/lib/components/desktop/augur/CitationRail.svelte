<script lang="ts">
import { langOf } from "#lib/ui/format.js";
import SourceList from "#lib/ui/SourceList.svelte";
import { type Citation, groupSources } from "./sources";

type Props = {
	citations: Citation[];
	relatedCitations?: Citation[];
	/** True once there is an answer to speak of. */
	answered?: boolean;
};

let { citations, relatedCitations = [], answered = false }: Props = $props();

const sources = $derived(groupSources(citations).sources);
const related = $derived(groupSources(relatedCitations).sources);
</script>

<aside class="citation-rail" aria-label="Augur citations">
	{#if sources.length > 0}
		<section aria-labelledby="rail-citations-heading">
			<h2 id="rail-citations-heading" class="t-section">Sources</h2>
			<SourceList {sources} idPrefix="rail" />
		</section>
	{:else if answered}
		<p class="t-meta slate">This answer cites no sources.</p>
	{/if}

	{#if related.length > 0}
		<section class="also" aria-labelledby="rail-related-heading">
			<h2 id="rail-related-heading" class="t-section">Also read on this</h2>
			<ul class="rail-list-related">
				{#each related as item}
					<li>
						{#if item.href}
							<a
								class="t-row"
								lang={langOf(item.title)}
								href={item.href}
								target={item.href.startsWith("http") ? "_blank" : undefined}
								rel={item.href.startsWith("http") ? "noopener noreferrer" : undefined}
							>{item.title}</a>
						{:else}
							<p class="t-row" lang={langOf(item.title)}>{item.title}</p>
						{/if}
						{#if item.detail}<p class="t-meta slate">{item.detail}</p>{/if}
					</li>
				{/each}
			</ul>
		</section>
	{/if}
</aside>

<style>
	.citation-rail {
		display: grid;
		align-content: start;
		gap: var(--space-5);
		padding-top: var(--space-5);
	}

	.also {
		border-top: var(--rule-head) solid var(--alt-charcoal);
		padding-top: var(--space-3);
	}

	li {
		padding: var(--space-3) 0;
		border-bottom: var(--rule-row) solid var(--surface-border);
	}

	li:last-child {
		border-bottom: 0;
	}

	li > a {
		text-underline-offset: 4px;
	}

	li > a:active {
		text-decoration: underline;
	}

	@media (hover: hover) {
		li > a:hover {
			text-decoration: underline;
		}
	}
</style>
