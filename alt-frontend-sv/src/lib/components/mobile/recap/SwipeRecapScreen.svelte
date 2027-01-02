<script lang="ts">
import { tick } from "svelte";
import { genreLabel } from "#lib/reading/recap-summary.js";
import {
	type RecapTopicGenre,
	readRecapTopic,
} from "#lib/reading/recap-topic.js";
import ArticleRow from "#lib/ui/ArticleRow.svelte";
import { formatArticles } from "#lib/ui/format.js";
import Section from "#lib/ui/Section.svelte";
import SwipeRecapCard from "./SwipeRecapCard.svelte";

interface Props {
	genres: RecapTopicGenre[];
	activeIndex?: number;
}

let { genres, activeIndex = $bindable(0) }: Props = $props();

const activeGenre = $derived(genres[activeIndex]);
let pile = $state<HTMLElement>();

// The card that left may still be flying out, and it is inert until it is gone.
async function show(index: number, takeFocus = false) {
	activeIndex = index;
	await tick();
	if (!pile) return;
	if (pile.getBoundingClientRect().top < 0) pile.scrollIntoView();
	if (takeFocus)
		pile
			.querySelector<HTMLElement>(":scope > :not([inert]) h2")
			?.focus({ preventScroll: true });
}

function handleSwipe(direction: number) {
	const step = direction > 0 ? genres.length - 1 : 1;
	void show((activeIndex + step) % genres.length);
}
</script>

{#if activeGenre}
	<div bind:this={pile} class="card-container">
		{#key activeGenre.genre}
			<SwipeRecapCard
				genre={activeGenre}
				position={genres.length > 1 ? `${activeIndex + 1} of ${genres.length}` : undefined}
				onDismiss={handleSwipe}
			/>
		{/key}
	</div>

	{#if genres.length > 1}
		<Section title="Also in these 3 days">
			{#each genres as genre, i (genre.genre)}
				{#if i !== activeIndex}
					{@const headline = readRecapTopic(genre).headline}
					<ArticleRow
						title={headline ?? genreLabel(genre.genre)}
						source={headline
							? `${genreLabel(genre.genre)} · ${formatArticles(genre.articleCount)}`
							: formatArticles(genre.articleCount)}
						onclick={() => void show(i, true)}
					/>
				{/if}
			{/each}
		</Section>
	{/if}
{/if}

<style>
	/* Both cards take one cell, so the next one is in place while the last flies off. */
	.card-container {
		display: grid;
		overflow-x: clip;
	}
	.card-container > :global(*) {
		grid-area: 1 / 1;
		min-width: 0;
	}
</style>
