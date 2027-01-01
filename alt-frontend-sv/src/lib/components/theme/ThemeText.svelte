<script lang="ts">
import type { ThemeSourceItem } from "#lib/connect/reading.js";
import {
	resolveSourceMarkers,
	sourceTitleOf,
} from "#lib/reading/themes-format.js";
import { CITE_GAP, langOf } from "#lib/ui/format.js";

interface Props {
	/** One sentence of the page, which a model wrote, so it is set in sans. */
	text: string;
	sourceArticleIds: readonly string[];
	sources: readonly ThemeSourceItem[];
	onopen: (sourceIndex: number) => void;
}

const { text, sourceArticleIds, sources, onopen }: Props = $props();

const markers = $derived(resolveSourceMarkers(sourceArticleIds, sources));
// A button may always move to the next line, so the last word is kept together with the numbers.
const end = $derived(text.search(/[!-~]{1,24}$|.{1,2}$/su));
</script>

<p class="t-body" lang={langOf(text)}>{#if markers.length > 0}{text.slice(0, end)}<span class="end" data-testid="theme-marker-row">{text.slice(end)}{#each markers as marker (marker.number)}{CITE_GAP}<button
					type="button"
					class="a-cite"
					aria-label="Open source {marker.number}: {sourceTitleOf(marker.source.title, marker.source.url)}"
					onclick={() => onopen(marker.sourceIndex)}
				>{marker.number}</button>{/each}</span>{:else}{text}{/if}</p>

<style>
	p {
		overflow-wrap: anywhere;
	}

	.end {
		white-space: nowrap;
	}

	/* Tall enough for a finger without opening the lines up; the neighbour limits the width. */
	button.a-cite {
		min-width: calc(var(--space-5) + var(--space-1));
		margin-block: calc(-1 * var(--space-4));
		padding-block: var(--space-4);
		touch-action: manipulation;
	}
</style>
