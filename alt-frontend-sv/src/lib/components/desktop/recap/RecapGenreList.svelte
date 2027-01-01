<script lang="ts">
import { genreLabel } from "#lib/reading/recap-summary.js";
import { readRecapTopic } from "#lib/reading/recap-topic.js";
import type { RecapGenre } from "#lib/schema/recap.js";
import { formatArticles, formatCount, langOf } from "#lib/ui/format.js";

interface Props {
	genres: RecapGenre[];
	activeIndex: number;
	onselect: (index: number) => void;
}

const { genres, activeIndex, onselect }: Props = $props();

// The worker splits a large genre into numbered parts, which read alike.
const labels = $derived(genres.map((g) => genreLabel(g.genre)));
const subtitles = $derived(
	genres.map((genre, i) => {
		if (labels.indexOf(labels[i] ?? "") === labels.lastIndexOf(labels[i] ?? ""))
			return "";
		const { headline, points } = readRecapTopic(genre);
		return headline ?? points[0] ?? "";
	}),
);
</script>

<ul aria-label="Topics">
	{#each genres as genre, i (genre.genre)}
		<li>
			<button type="button" aria-current={i === activeIndex || undefined} onclick={() => onselect(i)}>
				<span class="name">
					<span class="t-ui">{labels[i]}</span>
					{#if subtitles[i]}<span class="t-meta slate subtitle" lang={langOf(subtitles[i])}>{subtitles[i]}</span>{/if}
				</span>
				<span class="t-meta slate count">
					{#if i === activeIndex}{formatArticles(genre.articleCount)}{:else}{formatCount(genre.articleCount)}<span class="sr-only">{genre.articleCount === 1 ? " article" : " articles"}</span>{/if}
				</span>
			</button>
		</li>
	{/each}
</ul>

<style>
	button {
		display: flex;
		width: 100%;
		min-height: var(--target);
		align-items: center;
		justify-content: space-between;
		gap: var(--space-3);
		padding: var(--space-2) var(--space-3);
		border-bottom: var(--rule-row) solid var(--surface-border);
		text-align: left;
		overflow-wrap: anywhere;
	}
	.count {
		flex-shrink: 0;
		white-space: nowrap;
	}
	.name {
		display: grid;
		min-width: 0;
	}
	.subtitle {
		overflow: hidden;
		text-overflow: ellipsis;
		white-space: nowrap;
	}
	button[aria-current] {
		background: var(--surface-2);
	}
	@media (hover: hover) {
		button:hover {
			background: var(--surface-2);
		}
	}
</style>
