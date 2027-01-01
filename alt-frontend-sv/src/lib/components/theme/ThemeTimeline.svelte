<script lang="ts">
import type {
	ThemeSourceItem,
	ThemeTimelineItem,
} from "#lib/connect/reading.js";
import { formatCalendarDate } from "#lib/reading/themes-format.js";
import { formatDate } from "#lib/ui/format.js";
import Section from "#lib/ui/Section.svelte";
import ThemeText from "./ThemeText.svelte";

interface Props {
	entries: readonly ThemeTimelineItem[];
	sources: readonly ThemeSourceItem[];
	onopen: (sourceIndex: number) => void;
}

const { entries, sources, onopen }: Props = $props();

// A date the server could not read stays blank rather than being guessed at.
const dayOf = (raw: string) =>
	formatCalendarDate(raw) ? formatDate(`${raw.trim()}T00:00:00`) : "";
</script>

<Section title="Timeline" data-testid="theme-section-timeline">
	<ul>
		{#each entries as entry, idx (idx)}
			<li>
				<span class="t-meta slate date">{dayOf(entry.date)}</span>
				<ThemeText
					text={entry.text}
					sourceArticleIds={entry.sourceArticleIds}
					{sources}
					{onopen}
				/>
			</li>
		{/each}
	</ul>
</Section>

<style>
	.date {
		white-space: nowrap;
	}

	/* One column for every date, as wide as the longest. */
	ul {
		display: grid;
		grid-template-columns: minmax(var(--space-16), max-content) minmax(0, 1fr);
		column-gap: var(--space-3);
	}

	li {
		display: grid;
		grid-column: 1 / -1;
		grid-template-columns: subgrid;
		padding: var(--space-3) 0;
		border-bottom: var(--rule-row) solid var(--surface-border);
	}
</style>
