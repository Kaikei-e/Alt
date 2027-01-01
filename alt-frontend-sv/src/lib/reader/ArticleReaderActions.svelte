<script lang="ts">
import {
	Bookmark,
	BookmarkCheck,
	Download,
	ExternalLink,
	Languages,
	Loader2,
	RefreshCw,
	Sparkles,
} from "@lucide/svelte";
import { Button } from "#lib/components/ui/button/index.js";
import { READING_ONLY_SUMMARY_MESSAGE } from "#lib/utils/errorClassification.js";
import type { ArticleReader } from "./createArticleReader.svelte.js";

interface Props {
	reader: ArticleReader;
}

const { reader }: Props = $props();
const uid = $props.id();
const summaryUnavailableNoteId = `${uid}-summarize-unavailable`;
</script>

<div class="reader-actions-cluster">
	<Button
		data-testid="read-today-toggle-button"
		aria-label={reader.isQueued ? "In Read today" : "Read today"}
		aria-pressed={reader.isQueued}
		onclick={() => void reader.toggleReadToday()}
		disabled={!reader.canToggleQueue}
		variant={reader.isQueued ? "default" : "outline"}
		size="icon"
		class={reader.isQueued
			? "reader-action-btn reader-action-btn--primary"
			: "reader-action-btn"}
	>
		{#if reader.isQueued}
			<BookmarkCheck class="h-4 w-4" />
			<span class="reader-action-label">In Read today</span>
		{:else}
			<Bookmark class="h-4 w-4" />
			<span class="reader-action-label">Read today</span>
		{/if}
	</Button>

	<Button
		data-testid="fetch-button"
		aria-label={reader.fetchAriaLabel}
		onclick={reader.handleFetch}
		disabled={reader.fetchButtonState === "loading"}
		variant={reader.fetchButtonState === "error" ? "destructive" : "outline"}
		size="icon"
		class={reader.fetchButtonState === "error"
			? "reader-action-btn reader-action-btn--error"
			: "reader-action-btn"}
	>
		{#if reader.fetchButtonState === "loading"}
			<Loader2 class="h-4 w-4 animate-spin" />
			<span class="reader-action-label">Fetching...</span>
		{:else if reader.fetchButtonState === "error"}
			<RefreshCw class="h-4 w-4" />
			<span class="reader-action-label">Try again</span>
		{:else if reader.fetchButtonState === "success"}
			<RefreshCw class="h-4 w-4" />
			<span class="reader-action-label">Re-fetch</span>
		{:else}
			<Download class="h-4 w-4" />
			<span class="reader-action-label">Fetch</span>
		{/if}
	</Button>

	<Button
		data-testid="translate-button"
		aria-label={reader.translateAriaLabel}
		aria-pressed={reader.translator.showTranslation}
		onclick={reader.handleTranslate}
		disabled={reader.translator.buttonState === "loading" ||
			(!reader.articleContent &&
				reader.translator.buttonState !== "error" &&
				reader.translator.buttonState !== "success")}
		variant={reader.translator.buttonState === "error"
			? "destructive"
			: reader.translator.showTranslation
				? "default"
				: "outline"}
		size="icon"
		class={reader.translator.buttonState === "error"
			? "reader-action-btn reader-action-btn--error"
			: reader.translator.showTranslation
				? "reader-action-btn reader-action-btn--primary"
				: "reader-action-btn"}
	>
		{#if reader.translator.buttonState === "loading"}
			<Loader2 class="h-4 w-4 animate-spin" />
			<span class="reader-action-label">Translating...</span>
		{:else if reader.translator.buttonState === "error"}
			<RefreshCw class="h-4 w-4" />
			<span class="reader-action-label">Try again</span>
		{:else if reader.translator.buttonState === "success" && reader.translator.showTranslation}
			<Languages class="h-4 w-4" />
			<span class="reader-action-label">Show original</span>
		{:else if reader.translator.buttonState === "success"}
			<Languages class="h-4 w-4" />
			<span class="reader-action-label">Show translation</span>
		{:else}
			<Languages class="h-4 w-4" />
			<span class="reader-action-label">Translate</span>
		{/if}
	</Button>

	<Button
		data-testid="summarize-button"
		aria-label={reader.summarizeAriaLabel}
		aria-describedby={reader.summaryUnavailable
			? summaryUnavailableNoteId
			: undefined}
		onclick={reader.handleSummarize}
		disabled={reader.summaryUnavailable ||
			reader.summarizer.buttonState === "loading" ||
			(!reader.articleContent &&
				reader.summarizer.buttonState !== "error" &&
				reader.summarizer.buttonState !== "success")}
		variant={reader.summarizer.buttonState === "error" ? "destructive" : "default"}
		size="icon"
		class={reader.summarizer.buttonState === "error"
			? "reader-action-btn reader-action-btn--error"
			: "reader-action-btn reader-action-btn--primary"}
	>
		{#if reader.summarizer.buttonState === "loading"}
			<Loader2 class="h-4 w-4 animate-spin" />
			<span class="reader-action-label">Summarizing...</span>
		{:else if reader.summarizer.buttonState === "error"}
			<RefreshCw class="h-4 w-4" />
			<span class="reader-action-label">Try again</span>
		{:else if reader.summarizer.buttonState === "success"}
			<RefreshCw class="h-4 w-4" />
			<span class="reader-action-label">Re-summarize</span>
		{:else}
			<Sparkles class="h-4 w-4" />
			<span class="reader-action-label">Summarize</span>
		{/if}
	</Button>

	{#if reader.articleUrl}
		<a
			href={reader.articleUrl}
			target="_blank"
			rel="noopener noreferrer"
			aria-label="Open original"
			class="action-link"
		>
			<ExternalLink class="h-4 w-4" />
			<span class="reader-action-label">Open original</span>
		</a>
	{/if}
</div>

{#if reader.summaryUnavailable}
	<p
		class="notice notice--muted"
		id={summaryUnavailableNoteId}
		data-testid="summarize-unavailable-note"
	>
		{READING_ONLY_SUMMARY_MESSAGE}
	</p>
{/if}

{#if reader.queueError}
	<p class="notice notice--error" role="alert" data-testid="reader-queue-error">
		{reader.queueError}
	</p>
{/if}

{#if reader.isSummaryOffScreen && !reader.summaryUnavailable}
	{@const hasFailed = Boolean(reader.summarizer.summaryError)}
	<p
		class="notice"
		class:notice--error={hasFailed}
		role={hasFailed ? undefined : "status"}
		data-testid="reader-summary-notice"
	>
		<span>
			{hasFailed ? "Could not summarize this article." : "Summary added."}
		</span>
		<button type="button" class="notice-action" onclick={reader.showSummary}>
			{hasFailed ? "Show details" : "Show summary"}
		</button>
	</p>
{/if}

<style>
	/* A row of its own under the wrapping action bar. */
	.notice {
		flex-basis: 100%;
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		column-gap: 0.75rem;
		margin: 0;
		padding: 0.25rem 0.75rem;
		font-family: var(--font-body);
		font-size: 0.82rem;
		background: var(--surface-2, #f5f4f1);
		border-left: 3px solid var(--alt-primary, #2f4f4f);
	}

	.notice--muted {
		color: var(--alt-slate, #666666);
		border-left-color: var(--surface-border, #c8c8c8);
	}

	.notice--error {
		color: var(--alt-error, #8c1d1d);
		border-left-color: var(--alt-error, #8c1d1d);
	}

	.notice-action {
		min-height: 44px;
		padding: 0;
		border: none;
		background: transparent;
		font: inherit;
		font-weight: 600;
		color: var(--alt-primary, #2f4f4f);
		text-decoration: underline;
		text-underline-offset: 0.2em;
		cursor: pointer;
	}

	:global(.reader-actions-cluster) {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		gap: 0;
		margin-left: auto;
		min-width: 0;
	}

	:global(.reader-action-label) {
		display: none;
	}

	:global(.reader-action-btn) {
		display: inline-flex;
		align-items: center;
		justify-content: center;
	}

	.action-link {
		display: inline-flex;
		align-items: center;
		justify-content: center;
		width: 2.25rem;
		height: 2.25rem;
		border: 1px solid var(--surface-border, #c8c8c8);
		color: var(--interactive-text, #2f4f4f);
		background: transparent;
		text-decoration: none;
		transition: background 0.15s ease;
	}

	.action-link:hover {
		background: var(--surface-hover, #f3f1ed);
	}

	:global(.reader-action-btn):focus-visible,
	.action-link:focus-visible {
		outline: 2px solid var(--alt-primary, #2f4f4f);
		outline-offset: -2px;
	}

	@media (max-width: 639px) {
		/* Three buttons beside Back before the cluster takes a row of its own. */
		:global(.reader-actions-cluster) {
			flex: 1 1 108px;
			justify-content: flex-end;
		}

		:global(.reader-action-btn),
		.action-link {
			width: 36px;
			height: 44px;
			padding: 0;
			border: none;
			background: transparent;
			box-shadow: none;
			color: var(--alt-charcoal, #1a1a1a);
		}

		:global(.reader-action-btn):hover:not(:disabled),
		.action-link:hover {
			background: transparent;
			color: var(--alt-charcoal, #1a1a1a);
			box-shadow: none;
		}

		:global(.reader-action-btn):active:not(:disabled),
		.action-link:active {
			background: var(--surface-hover, #f3f1ed);
			color: var(--alt-charcoal, #1a1a1a);
		}

		:global(.reader-action-btn[data-testid="read-today-toggle-button"][aria-pressed="true"]),
		:global(.reader-action-btn[data-testid="translate-button"][aria-pressed="true"]) {
			color: var(--alt-primary, #2f4f4f);
			border-bottom: 2px solid var(--alt-primary, #2f4f4f);
		}

		:global(.reader-action-btn[data-testid="read-today-toggle-button"][aria-pressed="true"]):hover:not(:disabled),
		:global(.reader-action-btn[data-testid="read-today-toggle-button"][aria-pressed="true"]):active:not(:disabled),
		:global(.reader-action-btn[data-testid="translate-button"][aria-pressed="true"]):hover:not(:disabled),
		:global(.reader-action-btn[data-testid="translate-button"][aria-pressed="true"]):active:not(:disabled) {
			color: var(--alt-primary, #2f4f4f);
		}

		:global(.reader-action-btn.reader-action-btn--error),
		:global(.reader-action-btn.reader-action-btn--error):hover:not(:disabled),
		:global(.reader-action-btn.reader-action-btn--error):active:not(:disabled) {
			color: var(--alt-error, #8c1d1d);
		}

		:global(.reader-action-btn):disabled {
			color: var(--alt-ash, #999999);
			opacity: 1;
		}
	}

	@media (min-width: 640px) {
		:global(.reader-actions-cluster) {
			gap: 0.25rem;
		}

		:global(.reader-action-label) {
			display: inline;
		}

		:global(.reader-action-btn) {
			width: auto;
			height: auto;
			gap: 0.4rem;
			padding: 0.4rem 0.75rem;
			font-family: var(--font-body);
			font-size: 0.85rem;
		}

		.action-link {
			width: auto;
			height: auto;
			min-height: var(--target);
			gap: 0.4rem;
			padding: 0.4rem 0.75rem;
			font-family: var(--font-body);
			font-size: 0.85rem;
		}
	}
</style>
