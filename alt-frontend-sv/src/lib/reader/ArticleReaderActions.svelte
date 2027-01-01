<script lang="ts">
import Button from "#lib/ui/Button.svelte";
import { READING_ONLY_SUMMARY_MESSAGE } from "#lib/utils/errorClassification.js";
import type { ArticleReader } from "./createArticleReader.svelte.js";

interface Props {
	reader: ArticleReader;
	/** `extras` is what waits behind More, or sits in the side column when there is one. */
	part?: "row" | "extras";
	hasRail?: boolean;
	onMarkAsRead?: () => void;
	isMarkingAsRead?: boolean;
}

const {
	reader,
	part = "row",
	hasRail = false,
	onMarkAsRead,
	isMarkingAsRead = false,
}: Props = $props();

const uid = $props.id();
const noteId = `${uid}-summarize-unavailable`;
const panelId = `${uid}-more`;

let isOpen = $state(false);
let moreEl = $state<HTMLElement | null>(null);
let wrapperEl = $state<HTMLElement | null>(null);

// A failed body leaves nothing to summarize or translate, and the failure has its own way out.
const hasNoBody = $derived(
	reader.contentPhase === "failed" && !reader.articleContent,
);

$effect(() => {
	void reader.articleUrl;
	isOpen = false;
});

const summarizeState = $derived(reader.summarizer.buttonState);
const summarizeLabel = $derived.by(() => {
	if (summarizeState === "loading") return "Summarizing…";
	if (summarizeState === "error") return "Retry summary";
	if (summarizeState === "success") {
		return reader.isSummaryHidden ? "Show summary" : "Hide summary";
	}
	return "Summarize";
});

const translateState = $derived(reader.translator.buttonState);
const translateLabel = $derived.by(() => {
	if (translateState === "loading") return "Translating…";
	if (translateState === "error") return "Retry translation";
	if (translateState === "success") {
		return reader.translator.showTranslation
			? "Show original"
			: "Show translation";
	}
	return "Translate";
});

const fetchLabel = $derived(
	{
		loading: "Fetching…",
		error: "Retry fetch",
		success: "Fetch again",
		idle: "Fetch article",
	}[reader.fetchButtonState],
);

// Capture phase, so that Escape closes this and not the reader around it.
function handleKeydown(event: KeyboardEvent) {
	if (!isOpen || event.key !== "Escape") return;
	event.preventDefault();
	event.stopPropagation();
	isOpen = false;
	moreEl?.focus();
}

function handleClick(event: MouseEvent) {
	if (isOpen && !event.composedPath().includes(wrapperEl as HTMLElement)) {
		isOpen = false;
	}
}
</script>

<svelte:window onkeydowncapture={handleKeydown} onclickcapture={handleClick} />

{#snippet extras()}
	<Button
		variant="quiet"
		data-testid="read-today-toggle-button"
		onclick={() => void reader.toggleReadToday()}
		disabled={!reader.canToggleQueue}
	>
		{reader.isQueued ? "Remove from Read today" : "Read today"}
	</Button>
	<Button
		variant="quiet"
		data-testid="fetch-button"
		onclick={reader.handleFetch}
		disabled={reader.fetchButtonState === "loading"}
	>
		{fetchLabel}
	</Button>
{/snippet}

{#if part === "extras"}
	<div class="a-acts">{@render extras()}</div>
{:else}
	<div bind:this={wrapperEl}>
		<div class="a-acts reader-actions-cluster" role="group" aria-label="Article actions">
			{#if !hasNoBody}
				<Button
					variant="quiet"
					data-testid="summarize-button"
					aria-describedby={reader.summaryUnavailable ? noteId : undefined}
					onclick={summarizeState === "success"
						? reader.toggleSummary
						: reader.handleSummarize}
					disabled={reader.summaryUnavailable ||
						summarizeState === "loading" ||
						(!reader.articleContent &&
							summarizeState !== "error" &&
							summarizeState !== "success")}
				>
					{summarizeLabel}
				</Button>
				<Button
					variant="quiet"
					data-testid="translate-button"
					aria-pressed={reader.translator.showTranslation}
					onclick={reader.handleTranslate}
					disabled={translateState === "loading" ||
						(!reader.articleContent &&
							translateState !== "error" &&
							translateState !== "success")}
				>
					{translateLabel}
				</Button>
				{#if reader.articleUrl}
					<Button
						variant="quiet"
						href={reader.articleUrl}
						target="_blank"
						rel="noopener noreferrer"
					>
						Open original
					</Button>
				{/if}
			{/if}
			{#if onMarkAsRead}
				<Button
					variant="quiet"
					data-testid="reader-mark-read-button"
					onclick={onMarkAsRead}
					disabled={isMarkingAsRead}
				>
					Mark as read
				</Button>
			{/if}
			{#if !hasRail}
				<Button
					variant="quiet"
					bind:element={moreEl}
					aria-expanded={isOpen}
					aria-controls={isOpen ? panelId : undefined}
					onclick={() => {
						isOpen = !isOpen;
					}}
				>
					More
				</Button>
			{/if}
		</div>

		{#if isOpen && !hasRail}
			<div class="a-acts more" id={panelId} data-testid="reader-more-panel">
				{@render extras()}
			</div>
		{/if}

		{#if reader.summaryUnavailable}
			<p class="t-meta slate" id={noteId} data-testid="summarize-unavailable-note">
				{READING_ONLY_SUMMARY_MESSAGE}
			</p>
		{/if}
	</div>
{/if}

<style>
	.a-acts > :global(.a-btn) {
		min-width: var(--target-min);
		justify-content: center;
	}

	.more {
		border-top: var(--rule-row) solid var(--surface-border);
		border-bottom: var(--rule-row) solid var(--surface-border);
	}
</style>
