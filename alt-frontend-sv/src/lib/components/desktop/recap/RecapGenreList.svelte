<script lang="ts">
import { genreLabel } from "#lib/reading/recap-summary.js";
import type { RecapGenre } from "#lib/schema/recap.js";
import { formatArticles, formatCount } from "#lib/ui/format.js";

interface Props {
	genres: RecapGenre[];
	activeIndex: number;
	onselect: (index: number) => void;
}

const { genres, activeIndex, onselect }: Props = $props();
</script>

<ul aria-label="Topics">
	{#each genres as genre, i (genre.genre)}
		<li>
			<button type="button" aria-current={i === activeIndex || undefined} onclick={() => onselect(i)}>
				<span class="t-ui">{genreLabel(genre.genre)}</span>
				<span class="t-meta slate">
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
	button[aria-current] {
		background: var(--surface-2);
	}
	@media (hover: hover) {
		button:hover {
			background: var(--surface-2);
		}
	}
</style>
