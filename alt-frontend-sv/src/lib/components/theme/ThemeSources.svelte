<script lang="ts">
import type { ThemeSourceItem } from "#lib/connect/reading.js";
import { sourceHostOf, sourceTitleOf } from "#lib/reading/themes-format.js";
import Button from "#lib/ui/Button.svelte";
import Section from "#lib/ui/Section.svelte";
import SourceList from "#lib/ui/SourceList.svelte";

interface Props {
	sources: readonly ThemeSourceItem[];
	onopen: (sourceIndex: number) => void;
}

const { sources, onopen }: Props = $props();

const SHOWN = 3;
let showAll = $state(false);

// A source with no title is named by its host, which then need not be said twice.
const rows = $derived(
	(showAll ? sources : sources.slice(0, SHOWN)).map((source) => {
		const title = sourceTitleOf(source.title, source.url);
		const host = sourceHostOf(source.url);
		return { title, detail: host === title ? undefined : host };
	}),
);
</script>

<Section title="Sources" data-testid="theme-section-sources">
	{#snippet action()}
		{#if sources.length > SHOWN}
			<Button
				variant="quiet"
				aria-expanded={showAll}
				onclick={() => (showAll = !showAll)}
			>
				{showAll ? "Show fewer" : `All ${sources.length}`}
			</Button>
		{/if}
	{/snippet}
	<SourceList sources={rows} idPrefix="theme-source" {onopen} />
</Section>
