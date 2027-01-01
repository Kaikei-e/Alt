<script lang="ts">
import type { ThemeSourceItem } from "#lib/connect/reading.js";
import {
	resolveSourceMarkers,
	sourceTitleOf,
} from "#lib/reading/themes-format.js";
import { langOf } from "#lib/ui/format.js";

interface Props {
	/** One sentence of the page, which a model wrote, so it is set in sans. */
	text: string;
	sourceArticleIds: readonly string[];
	sources: readonly ThemeSourceItem[];
	onopen: (sourceIndex: number) => void;
}

const { text, sourceArticleIds, sources, onopen }: Props = $props();

const markers = $derived(resolveSourceMarkers(sourceArticleIds, sources));
</script>

<p class="t-body" lang={langOf(text)}>{text}{#if markers.length > 0}<span data-testid="theme-marker-row">{" "}{#each markers as marker (marker.number)}<button
					type="button"
					class="a-cite"
					aria-label="Open source {marker.number}: {sourceTitleOf(marker.source.title, marker.source.url)}"
					onclick={() => onopen(marker.sourceIndex)}
				>{marker.number}</button>{/each}</span>{/if}</p>

<style>
	p {
		overflow-wrap: anywhere;
	}

	/* Tall enough for a finger without opening the lines up; the neighbour limits the width. */
	button.a-cite {
		min-width: calc(var(--space-5) + var(--space-1));
		margin-block: calc(-1 * var(--space-4));
		padding-block: var(--space-4);
		touch-action: manipulation;
	}
</style>
