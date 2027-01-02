<script lang="ts">
import { on } from "svelte/events";
import Button from "#lib/ui/Button.svelte";
import { READING_ONLY_SUMMARY_MESSAGE } from "#lib/utils/errorClassification.js";
import type { ArticleReader } from "./createArticleReader.svelte.js";

interface Props {
	reader: ArticleReader;
	/** `extras` sits in the side column; `bar` stands in for the row once it has scrolled away. */
	part?: "row" | "extras" | "bar";
	/** How much of the top of the screen the pinned back row covers. */
	topInset?: number;
	hasRail?: boolean;
	onMarkAsRead?: () => void;
	isMarkingAsRead?: boolean;
}

const {
	reader,
	part = "row",
	topInset = 0,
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
let isRowAway = $state(false);

// A failed body leaves nothing to summarize or translate, and the failure has its own way out.
const hasNoBody = $derived(
	reader.contentPhase === "failed" && !reader.articleContent,
);

$effect(() => {
	void reader.articleUrl;
	void hasRail;
	isOpen = false;
});

$effect(() => {
	const row = reader.actionRowEl;
	if (part !== "bar" || !row) return;
	const observer = new IntersectionObserver(
		(entries) => {
			const isIntersecting = entries.at(-1)?.isIntersecting ?? true;
			// The row is back, so focus leaves the stand-in before it is removed.
			if (isIntersecting && wrapperEl?.contains(document.activeElement)) {
				row
					.querySelector<HTMLElement>("button:not(:disabled), a")
					?.focus({ preventScroll: true });
			}
			isRowAway = !isIntersecting;
			if (isIntersecting) isOpen = false;
		},
		{ rootMargin: `-${topInset}px 0px 0px 0px` },
	);
	observer.observe(row);
	return () => observer.disconnect();
});

function closeAfterChoice(event: MouseEvent) {
	if (!(event.target as HTMLElement).closest("button, a")) return;
	isOpen = false;
	moreEl?.focus({ preventScroll: true });
}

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

{#snippet extras(inBar: boolean)}
	<Button
		variant="quiet"
		data-testid={inBar ? undefined : "read-today-toggle-button"}
		onclick={() => void reader.toggleReadToday()}
		disabled={!reader.canToggleQueue}
	>
		{reader.isQueued ? "Remove from Read today" : "Read today"}
	</Button>
	<Button
		variant="quiet"
		data-testid={inBar ? undefined : "fetch-button"}
		onclick={reader.handleFetch}
		disabled={reader.fetchButtonState === "loading"}
	>
		{fetchLabel}
	</Button>
{/snippet}

{#snippet primary(inBar: boolean)}
	{#if !hasNoBody}
		<Button
			variant="quiet"
			data-testid={inBar ? undefined : "summarize-button"}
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
			data-testid={inBar ? undefined : "translate-button"}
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
			data-testid={inBar ? undefined : "reader-mark-read-button"}
			onclick={onMarkAsRead}
			disabled={isMarkingAsRead}
		>
			Mark as read
		</Button>
	{/if}
{/snippet}

{#if part === "extras"}
	<div class="a-acts">{@render extras(false)}</div>
{:else if part === "bar"}
	{#if isRowAway}
		<div class="bar" bind:this={wrapperEl}>
			<Button
				variant="quiet"
				class="bar-more"
				bind:element={moreEl}
				aria-label="More actions"
				aria-expanded={isOpen}
				aria-controls={isOpen ? panelId : undefined}
				onclick={() => {
					isOpen = !isOpen;
				}}
			>
				More
			</Button>
			{#if isOpen}
				<div
					class="a-acts bar-panel"
					id={panelId}
					role="group"
					aria-label="All article actions"
					{@attach (panel) => on(panel, "click", closeAfterChoice)}
				>
					{@render primary(true)}
					{@render extras(true)}
					{#if reader.summaryUnavailable}
						<p class="t-meta slate" id={noteId}>{READING_ONLY_SUMMARY_MESSAGE}</p>
					{/if}
				</div>
			{/if}
		</div>
	{/if}
{:else}
	<div bind:this={wrapperEl}>
		<div
			class="a-acts reader-actions-cluster"
			role="group"
			aria-label="Article actions"
			bind:this={reader.actionRowEl}
		>
			{@render primary(false)}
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
				{@render extras(false)}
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
		justify-content: flex-start;
	}

	.bar {
		display: contents;
	}

	.bar-panel {
		position: absolute;
		top: 100%;
		right: 0;
		left: 0;
		max-height: 60vh;
		overflow-y: auto;
		background: var(--surface-bg);
		border-bottom: var(--rule-row) solid var(--surface-border);
	}

	.more {
		border-top: var(--rule-row) solid var(--surface-border);
		border-bottom: var(--rule-row) solid var(--surface-border);
	}
</style>
