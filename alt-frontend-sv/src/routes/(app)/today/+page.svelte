<script lang="ts">
import { onMount, tick } from "svelte";
import {
	AnnotationStance,
	hideTakeawayFromRevisit,
	listRevisitTakeaways,
	type ReadTodayQueueItem,
	type RevisitTakeawayView,
	resolveTakeawayQuestion,
} from "#lib/connect/reading.js";
import { getReadingTransport } from "#lib/connect/reading-transport.js";
import { createPressHold } from "#lib/lists/press-hold.js";
import { openReaderOverlay } from "#lib/reader/reader-overlay.svelte.js";
import type { ReaderArticleItem } from "#lib/reader/types.js";
import {
	buildArticleAugurHref,
	formatRevisitCount,
	MAX_CURATION_TEXT_LENGTH,
	revisitReasonLabel,
} from "#lib/reading/curation-helpers.js";
import {
	formatTimeLeft,
	sourceLabelOf,
} from "#lib/reading/read-today-format.js";
import { readTodayQueue } from "#lib/reading/read-today-queue.svelte.js";
import { ReadingSurface } from "#lib/reading/reading-events.js";
import TakeawayEntry from "#lib/reading/TakeawayEntry.svelte";
import { sourceTitleOf } from "#lib/reading/themes-format.js";
import { dropDraft, keepDraft } from "#lib/stores/draft.svelte.js";
import { page } from "$app/state";

const presses = createPressHold();

let removeError = $state<string | null>(null);
let queueNotice = $state<string | null>(null);
let liveMessage = $state("");
let revisitItems = $state<RevisitTakeawayView[]>([]);
let revisitTotal = $state(0);
let revisitCapped = $state(false);
let revisitLoadFailed = $state(false);
let revisitError = $state<string | null>(null);
let resolvingId = $state<string | null>(null);
let resolveNote = $state("");

keepDraft(
	() => resolvingId && `resolve:${resolvingId}`,
	() => resolveNote,
	(text) => {
		resolveNote = text;
	},
);
let isResolving = $state(false);
let wasReaderOverlayOpen = false;
let revisitSeq = 0;
let revisitHeadingEl = $state<HTMLElement | null>(null);
let revisitListEl = $state<HTMLElement | null>(null);
let resolveInputEl = $state<HTMLInputElement | null>(null);

const uid = $props.id();
const readHeadingId = `${uid}-read-today`;
const revisitHeadingId = `${uid}-revisit`;

$effect(() => {
	const isOpen = Boolean(page.state.reader);
	if (wasReaderOverlayOpen && !isOpen) {
		loadRevisit();
	}
	wasReaderOverlayOpen = isOpen;
});

$effect(() => {
	const notice = readTodayQueue.pendingNotice;
	if (!notice) return;
	queueNotice = notice;
	liveMessage = notice;
	readTodayQueue.clearPendingNotice();
});

const dateStr = new Date().toLocaleDateString("en-US", {
	weekday: "long",
	year: "numeric",
	month: "long",
	day: "numeric",
});

function loadQueue() {
	removeError = null;
	void readTodayQueue.refresh().catch(() => {
		// Error state is exposed via readTodayQueue.error
	});
}

function loadRevisit() {
	const seq = ++revisitSeq;
	void Promise.resolve(listRevisitTakeaways(getReadingTransport(), new Date()))
		.then((result) => {
			if (seq !== revisitSeq) return;
			revisitItems = result.items;
			revisitTotal = result.totalCount;
			revisitCapped = result.totalCountCapped;
			revisitLoadFailed = false;
		})
		.catch(() => {
			if (seq !== revisitSeq) return;
			revisitLoadFailed = true;
		});
}

onMount(() => {
	loadQueue();
	loadRevisit();
});

function toReaderItem(item: ReadTodayQueueItem): ReaderArticleItem {
	return {
		articleId: item.articleId,
		url: item.url,
		title: item.title,
		author: item.sourceName || null,
	};
}

function handleOpenItem(index: number) {
	if (readTodayQueue.items.length === 0) return;
	openReaderOverlay({
		surface: ReadingSurface.TODAY_QUEUE,
		items: readTodayQueue.items.map(toReaderItem),
		currentIndex: index,
		onArticlesRead: () => {
			void readTodayQueue.refresh().catch(() => {});
		},
	});
}

function handleOpenRevisit(item: RevisitTakeawayView) {
	openReaderOverlay({
		surface: ReadingSurface.TODAY_REVISIT,
		items: [
			{
				articleId: item.articleId,
				url: item.articleUrl,
				title: item.articleTitle,
			},
		],
		currentIndex: 0,
	});
}

async function removeRevisitRow(annotationId: string) {
	// A load that started before this removal must not bring the row back.
	revisitSeq++;
	const index = revisitItems.findIndex((i) => i.annotationId === annotationId);
	revisitItems = revisitItems.filter((i) => i.annotationId !== annotationId);
	presses.start();
	await tick();
	const titles = revisitListEl?.querySelectorAll<HTMLElement>(
		"[data-takeaway-open]",
	);
	const next =
		titles && titles.length > 0
			? titles[Math.min(index, titles.length - 1)]
			: null;
	if (document.activeElement === resolveInputEl) return;
	(next ?? revisitHeadingEl)?.focus();
}

async function handleHide(item: RevisitTakeawayView) {
	revisitError = null;
	try {
		await hideTakeawayFromRevisit(getReadingTransport(), item.annotationId);
		liveMessage = "Hidden from revisit";
		await removeRevisitRow(item.annotationId);
	} catch {
		revisitError = "Could not hide this takeaway.";
	}
}

async function startResolve(item: RevisitTakeawayView) {
	revisitError = null;
	resolvingId = item.annotationId;
	resolveNote = "";
	await tick();
	resolveInputEl?.focus();
}

function cancelResolve(returnFocusTo?: string) {
	dropDraft(`resolve:${resolvingId}`);
	resolvingId = null;
	resolveNote = "";
	if (returnFocusTo) {
		void tick().then(() => {
			revisitListEl
				?.querySelector<HTMLElement>(`[data-resolve-for="${returnFocusTo}"]`)
				?.focus();
		});
	}
}

async function submitResolve(item: RevisitTakeawayView) {
	if (isResolving) return;
	isResolving = true;
	revisitError = null;
	try {
		await resolveTakeawayQuestion(
			getReadingTransport(),
			item.annotationId,
			resolveNote.trim(),
		);
		if (resolvingId === item.annotationId) cancelResolve();
		else dropDraft(`resolve:${item.annotationId}`);
		liveMessage = "Question marked as resolved";
		await removeRevisitRow(item.annotationId);
	} catch {
		revisitError = "Could not resolve this question.";
	} finally {
		isResolving = false;
	}
}

function revisitAugurHref(item: RevisitTakeawayView): string {
	const themeId = item.themeIds[0];
	const base = buildArticleAugurHref({
		question: item.note || item.excerpt,
		articleTitle: item.articleTitle,
		articleId: item.articleId,
	});
	return themeId ? `${base}&themeId=${encodeURIComponent(themeId)}` : base;
}

async function handleRemove(item: ReadTodayQueueItem) {
	removeError = null;
	presses.start();
	try {
		await readTodayQueue.unqueue(item.articleId);
		liveMessage = `Removed ${item.title}`;
	} catch {
		removeError = "Could not remove article. Please try again.";
		liveMessage = removeError;
	}
}
</script>

<svelte:head>
	<title>Today - Alt</title>
</svelte:head>

<div class="sr-only" aria-live="polite" aria-atomic="true">
	{liveMessage}
</div>

<div class="today-page" onclickcapture={presses.drop}>
	<header class="today-header">
		<span class="today-date">{dateStr}</span>
		<h1 class="today-title">Today</h1>
		<div class="today-rule" aria-hidden="true"></div>
	</header>

	<section class="today-section" aria-labelledby={readHeadingId}>
		<div class="section-head">
			<h2 id={readHeadingId} class="section-heading">Read today</h2>
			<span class="section-count" data-testid="today-queue-count">
				{readTodayQueue.items.length} / {readTodayQueue.cap}
			</span>
		</div>

		{#if queueNotice}
			<p class="inline-notice" role="status" data-testid="today-queue-notice">
				{queueNotice}
			</p>
		{/if}

		{#if removeError}
			<p class="inline-error" role="alert" data-testid="today-remove-error">
				{removeError}
			</p>
		{/if}

		{#if readTodayQueue.isLoading && !readTodayQueue.hasLoaded}
			<div class="state-block state-loading" data-testid="today-loading">
				<span class="loading-dot" aria-hidden="true"></span>
				<span class="state-text">Loading queue...</span>
			</div>
		{:else if readTodayQueue.error && readTodayQueue.items.length === 0}
			<div class="state-block state-error" role="alert" data-testid="today-error">
				<p class="error-text">Could not load Read today.</p>
				<button
					type="button"
					class="action-btn"
					data-testid="today-retry"
					onclick={loadQueue}
				>
					Retry
				</button>
			</div>
		{:else if readTodayQueue.items.length === 0}
			<div class="empty-block" data-testid="today-empty">
				<p class="empty-sentence">Nothing queued.</p>
				<div class="entry-links">
					<a href="/feeds/swipe/visual-preview" class="entry-link">Swipe</a>
					<a href="/feeds/visual-preview" class="entry-link">Gallery</a>
				</div>
			</div>
		{:else}
			<ul class="queue-list" data-testid="today-queue-list">
				{#each readTodayQueue.items as item, index (item.articleId)}
					{@const kicker = sourceLabelOf(item.sourceName, item.url)}
					{@const expiry = formatTimeLeft(item.expiresAt)}
					<li class="queue-row" data-testid="today-queue-row">
						<button
							type="button"
							class="row-open"
							onclick={() => handleOpenItem(index)}
						>
							{#if kicker}
								<span class="row-kicker">{kicker}</span>
							{/if}
							<span class="row-headline">{item.title}</span>
							{#if expiry}
								<span class="row-meta">{expiry}</span>
							{/if}
						</button>
						<button
							type="button"
							class="row-remove"
							aria-label="Remove {item.title}"
							data-testid="today-remove-button"
							onclick={() => void handleRemove(item)}
						>
							Remove
						</button>
					</li>
				{/each}
			</ul>
		{/if}

		{#if readTodayQueue.readCountSince > 0}
			<p class="read-count" data-testid="today-read-count">
				Articles read today: {readTodayQueue.readCountSince}
			</p>
		{/if}
	</section>

	{#if revisitItems.length > 0 || revisitTotal > 0 || revisitLoadFailed}
		<section
			class="today-section"
			aria-labelledby={revisitHeadingId}
			data-testid="today-recall-section"
		>
			<div class="section-head">
				<h2
					id={revisitHeadingId}
					class="section-heading"
					tabindex="-1"
					bind:this={revisitHeadingEl}
				>
					Revisit your takeaways
				</h2>
				{#if revisitTotal > 0}
					<a
						href="/knowledge/takeaways"
						class="section-count section-count-link"
						aria-label="All takeaways, {formatRevisitCount(revisitTotal, revisitCapped)}"
						data-testid="today-recall-count"
					>
						{formatRevisitCount(revisitTotal, revisitCapped)}
					</a>
				{/if}
			</div>
			{#if revisitError}
				<p class="inline-error" role="alert" data-testid="today-recall-error">
					{revisitError}
				</p>
			{/if}
			{#if revisitLoadFailed && revisitItems.length === 0}
				<div class="state-block state-error" role="alert" data-testid="today-recall-load-error">
					<p class="error-text">Could not load takeaways.</p>
					<button type="button" class="action-btn" onclick={loadRevisit}>
						Retry
					</button>
				</div>
			{:else if revisitItems.length === 0}
				<p class="empty-sentence recall-empty" data-testid="today-recall-empty">
					Nothing to revisit today.
				</p>
			{:else}
				<ul class="queue-list" data-testid="today-recall-list" bind:this={revisitListEl}>
					{#each revisitItems as item (item.annotationId)}
						{@const title = sourceTitleOf(item.articleTitle, item.articleUrl)}
						<li class="recall-row" data-testid="today-recall-row">
							<TakeawayEntry
								stance={item.stance}
								note={item.note}
								excerpt={item.excerpt}
								{title}
								sourceLabel={sourceLabelOf("", item.articleUrl)}
								reason={revisitReasonLabel(item)}
								onOpen={() => handleOpenRevisit(item)}
							>
								{#snippet actions()}
									<a
										href={revisitAugurHref(item)}
										aria-label={`Ask Augur about "${title}"`}
									>
										Ask Augur
									</a>
									<button
										type="button"
										aria-label={`Hide "${title}" from revisit`}
										onclick={() => void handleHide(item)}
									>
										Hide
									</button>
									{#if item.stance === AnnotationStance.QUESTION && !item.resolvedAt}
										<button
											type="button"
											data-resolve-for={item.annotationId}
											aria-label={`Resolve "${title}"`}
											aria-expanded={resolvingId === item.annotationId}
											onclick={() => void startResolve(item)}
										>
											Resolve
										</button>
									{/if}
								{/snippet}
							</TakeawayEntry>
							{#if resolvingId === item.annotationId}
								<form
									class="resolve-form"
									onsubmit={(e) => {
										e.preventDefault();
										void submitResolve(item);
									}}
								>
									<input
										type="text"
										class="resolve-input"
										aria-label="Resolution note"
										placeholder="How was it answered?"
										maxlength={MAX_CURATION_TEXT_LENGTH}
										bind:value={resolveNote}
										bind:this={resolveInputEl}
									/>
									<button type="submit" class="resolve-btn" disabled={isResolving}>
										Save
									</button>
									<button
										type="button"
										class="resolve-btn"
										onclick={() => cancelResolve(item.annotationId)}
									>
										Cancel
									</button>
								</form>
							{/if}
						</li>
					{/each}
				</ul>
			{/if}
		</section>
	{/if}
</div>

<style>
	.sr-only {
		position: absolute;
		left: -10000px;
		width: 1px;
		height: 1px;
		overflow: hidden;
	}

	.today-page {
		max-width: 42rem;
		margin: 0 auto;
		padding: 1rem 1.25rem 2rem;
		background: var(--surface-bg);
		color: var(--alt-charcoal);
		font-family: var(--font-body);
	}

	.today-header {
		display: flex;
		flex-direction: column;
		gap: 0.15rem;
	}

	.today-date {
		font-family: var(--font-mono);
		font-size: 0.7rem;
		color: var(--alt-ash);
		letter-spacing: 0.06em;
	}

	.today-title {
		font-family: var(--font-display);
		font-size: 1.5rem;
		font-weight: 700;
		color: var(--alt-charcoal);
		margin: 0;
		line-height: 1.2;
	}

	.today-rule {
		height: 1px;
		background: var(--surface-border);
		margin-top: 0.65rem;
	}

	.today-section {
		margin-top: 1.15rem;
	}

	.section-head {
		display: flex;
		align-items: baseline;
		justify-content: space-between;
		padding-bottom: 0.5rem;
		border-bottom: 1px solid var(--alt-charcoal);
	}

	.section-heading {
		font-family: var(--font-body);
		font-size: 0.78rem;
		font-weight: 600;
		letter-spacing: 0.06em;
		text-transform: uppercase;
		color: var(--alt-charcoal);
		margin: 0;
	}

	.section-count {
		font-family: var(--font-mono);
		font-size: 0.75rem;
		color: var(--alt-slate);
	}

	.inline-notice {
		margin: 0.75rem 0 0;
		padding: 0.5rem 0.75rem;
		font-size: 0.85rem;
		color: var(--alt-charcoal);
		border-left: 3px solid var(--alt-charcoal);
		background: var(--surface-2);
	}

	.inline-error {
		margin: 0.75rem 0 0;
		padding: 0.5rem 0.75rem;
		font-size: 0.85rem;
		color: var(--alt-error);
		border-left: 3px solid var(--alt-error);
		background: var(--surface-2);
	}

	.queue-list {
		list-style: none;
		margin: 0;
		padding: 0;
	}

	.queue-row {
		display: flex;
		align-items: flex-start;
		justify-content: space-between;
		gap: 0.75rem;
		padding: 0.75rem 0;
		border-bottom: 1px solid var(--surface-border);
	}

	.row-open {
		flex: 1;
		min-width: 0;
		min-height: 44px;
		padding: 0;
		border: none;
		background: transparent;
		text-align: left;
		display: flex;
		flex-direction: column;
		gap: 0.2rem;
		cursor: pointer;
		touch-action: manipulation;
	}

	.row-open:active .row-headline {
		text-decoration: underline;
	}

	.row-kicker {
		font-family: var(--font-mono);
		font-size: 0.68rem;
		letter-spacing: 0.04em;
		color: var(--alt-slate);
	}

	.row-headline {
		font-family: var(--font-display);
		font-size: 1rem;
		font-weight: 600;
		line-height: 1.3;
		color: var(--alt-primary);
		word-break: break-word;
	}

	.row-meta {
		font-family: var(--font-mono);
		font-size: 0.68rem;
		color: var(--alt-ash);
	}

	.row-remove {
		flex-shrink: 0;
		display: inline-flex;
		align-items: flex-start;
		justify-content: flex-end;
		min-height: 44px;
		min-width: 44px;
		padding: 0;
		border: none;
		background: transparent;
		font-family: var(--font-mono);
		font-size: 0.72rem;
		line-height: 1.3;
		color: var(--alt-slate);
		text-decoration: underline;
		text-underline-offset: 0.2em;
		cursor: pointer;
		touch-action: manipulation;
	}

	.row-remove:active {
		color: var(--alt-charcoal);
	}

	.empty-block {
		padding: 1.75rem 0;
		border-bottom: 1px solid var(--surface-border);
		display: flex;
		flex-direction: column;
		gap: 1rem;
	}

	.empty-sentence {
		margin: 0;
		font-size: 0.95rem;
		color: var(--alt-slate);
	}

	.entry-links {
		display: flex;
		gap: 0.75rem;
		flex-wrap: wrap;
	}

	.entry-link {
		display: inline-flex;
		align-items: center;
		justify-content: center;
		min-height: 44px;
		padding: 0.5rem 1.25rem;
		border: 1.5px solid var(--alt-charcoal);
		font-family: var(--font-body);
		font-size: 0.85rem;
		font-weight: 600;
		color: var(--alt-charcoal);
		text-decoration: none;
		touch-action: manipulation;
	}

	.entry-link:active {
		background: var(--alt-charcoal);
		color: var(--surface-bg);
	}

	.state-block {
		padding: 1.5rem 0;
		border-bottom: 1px solid var(--surface-border);
	}

	.state-loading {
		display: flex;
		align-items: center;
		gap: 0.5rem;
	}

	.loading-dot {
		width: 8px;
		height: 8px;
		border-radius: 50%;
		background: var(--alt-ash);
		animation: pulse 1.2s ease-in-out infinite;
	}

	.state-text {
		font-size: 0.85rem;
		color: var(--alt-slate);
	}

	.state-error {
		border-left: 3px solid var(--alt-error);
		padding-left: 0.75rem;
	}

	.error-text {
		margin: 0 0 0.75rem;
		font-size: 0.85rem;
		color: var(--alt-error);
	}

	.action-btn {
		min-height: 44px;
		padding: 0.45rem 1.1rem;
		border: 1.5px solid var(--alt-charcoal);
		background: transparent;
		font-family: var(--font-body);
		font-size: 0.8rem;
		font-weight: 600;
		color: var(--alt-charcoal);
		cursor: pointer;
	}

	.action-btn:active {
		background: var(--alt-charcoal);
		color: var(--surface-bg);
	}

	.read-count {
		margin: 1rem 0 0;
		font-family: var(--font-mono);
		font-size: 0.75rem;
		color: var(--alt-slate);
	}

	.recall-row {
		padding: 0.75rem 0 0;
		border-bottom: 1px solid var(--surface-border);
	}

	.recall-empty {
		padding: 1rem 0;
		border-bottom: 1px solid var(--surface-border);
	}

	.section-heading:focus-visible {
		outline: 2px solid var(--alt-primary);
		outline-offset: 2px;
	}

	.section-count-link {
		display: inline-flex;
		align-items: center;
		min-height: 44px;
		margin: -0.6rem 0 -0.5rem;
		padding: 0 0.2rem;
		text-decoration: underline;
		text-underline-offset: 0.2em;
	}

	.resolve-form {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		gap: 0.5rem;
		padding-bottom: 0.75rem;
	}

	.resolve-input {
		flex: 1 1 14rem;
		min-height: 44px;
		padding: 0 0.6rem;
		border: 1px solid var(--surface-border);
		border-radius: 0;
		background: transparent;
		font-family: var(--font-body);
		font-size: 0.9rem;
		color: var(--alt-charcoal);
	}

	.resolve-btn {
		min-height: 44px;
		padding: 0 0.9rem;
		border: 1px solid var(--alt-charcoal);
		border-radius: 0;
		background: transparent;
		font-family: var(--font-mono);
		font-size: 0.72rem;
		color: var(--alt-charcoal);
		cursor: pointer;
		touch-action: manipulation;
	}

	.resolve-btn:disabled {
		opacity: 0.5;
	}

	@keyframes pulse {
		0%,
		100% {
			opacity: 0.3;
		}
		50% {
			opacity: 1;
		}
	}

	@media (prefers-reduced-motion: reduce) {
		.loading-dot {
			animation: none;
			opacity: 0.6;
		}
	}
</style>
