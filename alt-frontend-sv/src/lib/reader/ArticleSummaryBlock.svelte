<script lang="ts">
import Button from "#lib/ui/Button.svelte";
import { langOf } from "#lib/ui/format.js";
import Notice from "#lib/ui/Notice.svelte";
import type { ArticleReader } from "./createArticleReader.svelte.js";

interface Props {
	reader: ArticleReader;
}

const { reader }: Props = $props();

const uid = $props.id();
const headingId = `${uid}-summary`;

const isSpeaking = $derived(
	reader.speech.state === "playing" || reader.speech.state === "loading",
);
const error = $derived(reader.summarizer.summaryError);
</script>

{#if reader.summarizer.summary && !reader.isSummaryHidden}
	<section
		class="summary"
		data-testid="ai-summary"
		aria-labelledby={headingId}
		bind:this={reader.summaryBlockEl}
	>
		<h2 class="t-section" id={headingId}>Summary by Alt</h2>
		<p class="t-body text" lang={langOf(reader.summarizer.summary)}>{reader.summarizer.summary}</p>
		<div class="a-acts">
			{#if reader.canPlaySpeech}
				<Button
					variant="quiet"
					data-testid="summary-speech-button"
					aria-label={isSpeaking ? undefined : "Play summary"}
					disabled={reader.speech.state === "unavailable"}
					onclick={reader.toggleSpeech}
				>
					{isSpeaking ? "Stop" : "Play"}
				</Button>
			{/if}
			{#if !reader.summarizer.isSummarizing && !reader.summaryUnavailable}
				<Button
					variant="quiet"
					onclick={reader.handleSummarize}
					disabled={!reader.articleContent}
				>
					Summarize again
				</Button>
			{/if}
		</div>
		{#if reader.canPlaySpeech}
			<p
				class="t-meta slate"
				data-testid="summary-speech-status"
				role="status"
				aria-live="polite"
			>{reader.speechStatusText}</p>
		{/if}
		{#if error}
			<Notice tone="bad" data-testid="summary-interrupted">
				Could not finish the summary. What is shown is incomplete.
			</Notice>
		{/if}
	</section>
{:else if error && !reader.summarizer.summary}
	{#if reader.summarizer.summaryUnavailable}
		<p
			class="t-meta slate anchor"
			role="status"
			data-testid="summary-reading-only"
			bind:this={reader.summaryBlockEl}
		>
			{error}
		</p>
	{:else}
		<div class="anchor" bind:this={reader.summaryBlockEl}>
			<Notice tone="bad">
				{error.startsWith("Could not") ? error : `Could not summarize this article. ${error}`}
			</Notice>
		</div>
	{/if}
{/if}

<style>
	.summary {
		padding: var(--space-4);
		background: var(--surface-2);
	}

	.summary,
	.anchor {
		/* Clears the standalone page's sticky back row. */
		scroll-margin-top: var(--space-16);
	}

	.text {
		margin-top: var(--space-1);
		white-space: pre-wrap;
		overflow-wrap: anywhere;
	}
</style>
