<script lang="ts">
import { onMount, tick } from "svelte";
import {
	AnnotationStance,
	type ArticleAnnotationItem,
	hideTakeawayFromRevisit,
	listArticleConnections,
	listRevisitTakeaways,
	listThemes,
	type ReadTodayQueueItem,
	RevisitReason,
	type RevisitTakeawayView,
	resolveTakeawayQuestion,
	type ThemeSummaryItem,
} from "#lib/connect/reading.js";
import { getReadingTransport } from "#lib/connect/reading-transport.js";
import { getThreeDayRecap } from "#lib/connect/recap.js";
import { createClientTransport } from "#lib/connect/transport-client.js";
import { createPressHold } from "#lib/lists/press-hold.js";
import { openReaderOverlay } from "#lib/reader/reader-overlay.svelte.js";
import type { ReaderArticleItem } from "#lib/reader/types.js";
import {
	buildArticleAugurHref,
	formatRevisitCount,
	MAX_CURATION_TEXT_LENGTH,
	revisitReasonLabel,
	stanceLabel,
} from "#lib/reading/curation-helpers.js";
import { sourceLabelOf } from "#lib/reading/read-today-format.js";
import { readTodayQueue } from "#lib/reading/read-today-queue.svelte.js";
import { ReadingSurface } from "#lib/reading/reading-events.js";
import { recapHeadline } from "#lib/reading/recap-summary.js";
import TakeawayEntry from "#lib/reading/TakeawayEntry.svelte";
import { sourceTitleOf } from "#lib/reading/themes-format.js";
import { dropDraft, keepDraft } from "#lib/stores/draft.svelte.js";
import { isDesktop } from "#lib/stores/viewport.svelte.js";
import ArticleRow from "#lib/ui/ArticleRow.svelte";
import Button from "#lib/ui/Button.svelte";
import {
	formatArticles,
	formatDate,
	formatScreenDate,
	formatTimeLeft,
	langOf,
} from "#lib/ui/format.js";
import Lead from "#lib/ui/Lead.svelte";
import Notice from "#lib/ui/Notice.svelte";
import ScreenHeader from "#lib/ui/ScreenHeader.svelte";
import Section from "#lib/ui/Section.svelte";
import StateBlock from "#lib/ui/StateBlock.svelte";
import TextField from "#lib/ui/TextField.svelte";
import { page } from "$app/state";

const presses = createPressHold();
// What arrives late moves the rows, so only what cannot be undone is held back.
const reasonArrival = createPressHold();
const recapArrival = createPressHold();
// A form that closes moves the rows below it up, under a second tap.
const formMoved = createPressHold();

let queueNotice = $state<string | null>(null);
let removeFailedId = $state<string | null>(null);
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
let recapLine = $state("");
let themes = $state<ThemeSummaryItem[]>([]);
let leadNote = $state<ArticleAnnotationItem | null>(null);
let revisitListEl = $state<HTMLElement | null>(null);
let resolveInputEl = $state<HTMLInputElement | HTMLTextAreaElement | null>(
	null,
);

const lead = $derived(readTodayQueue.items[0]);
const rest = $derived(readTodayQueue.items.slice(1));

const uid = $props.id();
const readHeadingId = `${uid}-read-today`;

const hasRecap = $derived(!page.data.absentStacks?.includes("recap"));
const isEmptyQueue = $derived(
	readTodayQueue.hasLoaded && !readTodayQueue.error && !lead,
);
const leadId = $derived(lead?.articleId);
const leadNoteText = $derived(
	leadNote?.note.trim() || leadNote?.excerpt.trim(),
);

// The reader's own words about a connected article are the only reason the queue can give.
$effect(() => {
	const id = leadId;
	let stale = false;
	leadNote = null;
	if (!id) return;
	void listArticleConnections(getReadingTransport(), id)
		.then((list) => {
			if (stale) return;
			const note = list
				.flatMap((c) => c.takeaways)
				.find((t) => t.note.trim() || t.excerpt.trim());
			if (!note) return;
			reasonArrival.start();
			leadNote = note;
		})
		.catch(() => {});
	return () => {
		stale = true;
	};
});

// Themes are listed beside the others on a desktop screen only.
let themesAsked = false;
$effect(() => {
	if (themesAsked || !hasRecap || !isDesktop()) return;
	themesAsked = true;
	void listThemes(getReadingTransport())
		.then((list) => {
			themes = list.slice(0, 3);
		})
		.catch(() => {});
});

function loadRecapLine() {
	if (!hasRecap) return;
	void getThreeDayRecap(createClientTransport())
		.then((recap) => {
			if (recap.surfaceStatus?.isStale) return;
			const line = recapHeadline(recap.genres[0]?.summary ?? "");
			if (!line) return;
			recapArrival.start();
			recapLine = line;
		})
		.catch(() => {});
}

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

const dateStr = formatScreenDate();

function loadQueue() {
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
	loadRecapLine();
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
	if ([reasonArrival, recapArrival, formMoved].some((it) => it.held())) return;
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
	if (resolvingId !== item.annotationId) {
		// The form above closes, and a second tap would land on this one's Save.
		if (resolvingId) formMoved.start();
		revisitError = null;
		resolvingId = item.annotationId;
		resolveNote = "";
	}
	await tick();
	resolveInputEl?.focus();
}

function cancelResolve(returnFocusTo?: string) {
	formMoved.start();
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
	if (isResolving || formMoved.held()) return;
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

/** The line above the lead: where it comes from and how long it stays. */
function originOf(item: ReadTodayQueueItem): string {
	return [
		sourceLabelOf(item.sourceName, item.url),
		formatTimeLeft(item.expiresAt),
	]
		.filter(Boolean)
		.join(" · ");
}

/** An open question says so by its stance already. */
function reasonFor(item: RevisitTakeawayView): string {
	return item.stance === AnnotationStance.QUESTION &&
		item.reason === RevisitReason.OPEN_QUESTION
		? ""
		: revisitReasonLabel(item);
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
	if (reasonArrival.held()) return;
	presses.start();
	removeFailedId = null;
	try {
		await readTodayQueue.unqueue(item.articleId);
		liveMessage = `Removed ${item.title}`;
	} catch {
		removeFailedId = item.articleId;
	}
}
</script>

<svelte:head>
	<title>Today - Alt</title>
</svelte:head>

<div class="sr-only" aria-live="polite" aria-atomic="true">
	{liveMessage}
</div>

{#snippet removeError(articleId: string)}
	{#if removeFailedId === articleId}
		<Notice tone="bad">Could not remove the article. It is still queued.</Notice>
	{/if}
{/snippet}

{#snippet lastDays()}
	{#if hasRecap && recapLine}
		<Section title="From the last 3 days">
			{#snippet action()}
				<Button variant="quiet" href="/recap">Recap</Button>
			{/snippet}
			<p class="t-body recap-line" lang={langOf(recapLine)}>{recapLine}</p>
		</Section>
	{/if}
{/snippet}

<div class="a-page" onclickcapture={presses.drop}>
	<ScreenHeader title="Today">
		{#snippet action()}
			<p class="t-meta slate">
				{dateStr}
				{#if readTodayQueue.items.length > 0}
					·
					<span data-testid="today-queue-count">
						{readTodayQueue.items.length} of {formatArticles(readTodayQueue.cap)}
					</span>
				{/if}
			</p>
		{/snippet}
	</ScreenHeader>

	<section aria-labelledby={readHeadingId}>
		<h2 id={readHeadingId} class="sr-only">Read today</h2>

		{#if queueNotice}
			<Notice tone="warn" data-testid="today-queue-notice">{queueNotice}</Notice>
		{/if}

		{#if !readTodayQueue.hasLoaded && !readTodayQueue.error}
			<StateBlock state="loading" label="Loading your queue" testId="today-loading" />
		{:else if readTodayQueue.error && readTodayQueue.items.length === 0}
			<StateBlock
				state="error"
				title="Could not load Read today."
				onretry={loadQueue}
				testId="today-error"
			/>
		{:else if !lead}
			<StateBlock
				state="empty"
				title="Nothing queued."
				text="Articles you pick in Swipe or Gallery stay here for 48 hours."
				testId="today-empty"
			>
				{#snippet actions()}
					<div class={["a-btnrow", isDesktop() && "a-btnrow--wide"]}>
						<Button href="/feeds/swipe/visual-preview">Open Swipe</Button>
						<Button variant="secondary" href="/feeds/visual-preview">Gallery</Button>
					</div>
				{/snippet}
			</StateBlock>
		{:else}
			<div
				class={["queue", rest.length > 0 && "is-split"]}
				data-testid="today-queue-list"
			>
				<!-- Keyed so that a second press on Remove cannot land on the article that moves up. -->
				{#key lead.articleId}
					<div class="lead" data-testid="today-queue-row">
						<Lead title={lead.title} source={originOf(lead)} wide>
							{#if leadNote && leadNoteText}
								<div>
									<p class="t-meta yours">
										{[`Your ${stanceLabel(leadNote.stance).toLowerCase()}`, formatDate(leadNote.createdAt)]
											.filter(Boolean)
											.join(", ")}
									</p>
									<p class="t-note reason" lang={langOf(leadNoteText)}>{leadNoteText}</p>
								</div>
							{/if}
							{#snippet actions()}
								<div class="a-btnrow lead-actions">
									<Button
										aria-label="Read {lead.title}"
										onclick={() => handleOpenItem(0)}
									>
										Read
									</Button>
									<Button
										variant="secondary"
										aria-label="Remove {lead.title}"
										data-testid="today-remove-button"
										onclick={() => void handleRemove(lead)}
									>
										Remove
									</Button>
								</div>
							{/snippet}
						</Lead>
						{@render removeError(lead.articleId)}
					</div>
				{/key}
				{#if rest.length > 0}
					<ul class="rest wide">
						{#each rest as item, index (item.articleId)}
							<li class="queued" data-testid="today-queue-row">
								<ArticleRow
									title={item.title}
									source={sourceLabelOf(item.sourceName, item.url)}
									onclick={() => handleOpenItem(index + 1)}
								/>
								<div class="queued__side">
									<span class="t-meta slate">{formatTimeLeft(item.expiresAt)}</span>
									<Button
										variant="quiet"
										aria-label="Remove {item.title}"
										data-testid="today-remove-button"
										onclick={() => void handleRemove(item)}
									>
										Remove
									</Button>
								</div>
								{@render removeError(item.articleId)}
							</li>
						{/each}
					</ul>
				{/if}
			</div>
		{/if}

		{#if readTodayQueue.readCountSince > 0}
			<p class="t-meta slate read-count" data-testid="today-read-count">
				Articles read today: {readTodayQueue.readCountSince}
			</p>
		{/if}
	</section>

	<div class={["below", hasRecap && "is-split"]}>
	{#if !isEmptyQueue}
		{@render lastDays()}
	{/if}

	{#if revisitItems.length > 0 || revisitTotal > 0 || revisitLoadFailed}
		<Section
			title="Revisit your takeaways"
			bind:heading={revisitHeadingEl}
			data-testid="today-recall-section"
		>
			{#snippet action()}
				{#if revisitTotal > 0}
					{@const all = formatRevisitCount(revisitTotal, revisitCapped)}
					<Button
						variant="quiet"
						href="/knowledge/takeaways"
						aria-label="All {all} takeaways"
						data-testid="today-recall-count"
					>
						All {all}
					</Button>
				{/if}
			{/snippet}
			{#if revisitError}
				<Notice tone="bad" data-testid="today-recall-error">{revisitError}</Notice>
			{/if}
			{#if revisitLoadFailed && revisitItems.length === 0}
				<StateBlock
					state="error"
					title="Could not load takeaways."
					onretry={loadRevisit}
					testId="today-recall-load-error"
				/>
			{:else if revisitItems.length === 0}
				<p class="t-body slate recall-empty" data-testid="today-recall-empty">
					Nothing to revisit today.
				</p>
			{:else}
				<ul class="recall" data-testid="today-recall-list" bind:this={revisitListEl}>
					{#each revisitItems as item (item.annotationId)}
						{@const title = sourceTitleOf(item.articleTitle, item.articleUrl)}
						<li data-testid="today-recall-row">
							<TakeawayEntry
								stance={item.stance}
								note={item.note}
								excerpt={item.excerpt}
								{title}
								sourceLabel={sourceLabelOf("", item.articleUrl)}
								reason={reasonFor(item)}
								savedAt={reasonFor(item) ? null : item.createdAt}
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
									<TextField
										label="Resolution note"
										placeholder="How was it answered?"
										maxlength={MAX_CURATION_TEXT_LENGTH}
										bind:value={resolveNote}
										bind:element={resolveInputEl}
									/>
									<div class="a-acts resolve-acts">
										<Button variant="secondary" type="submit" disabled={isResolving}>
											Save
										</Button>
										<Button
											variant="quiet"
											onclick={() => cancelResolve(item.annotationId)}
										>
											Cancel
										</Button>
									</div>
								</form>
							{/if}
						</li>
					{/each}
				</ul>
			{/if}
		</Section>
	{/if}

	{#if isEmptyQueue}
		{@render lastDays()}
	{/if}

	{#if hasRecap && isDesktop() && themes.length > 0}
		<Section title="Updated themes">
			{#each themes as theme (theme.themeId)}
				<ArticleRow
					href="/knowledge/themes/{encodeURIComponent(theme.themeId)}"
					title={theme.title}
					source={[
						`Version ${theme.latestVersion}`,
						formatArticles(theme.articleCount),
						formatDate(theme.updatedAt),
					]
						.filter(Boolean)
						.join(" · ")}
				/>
			{/each}
		</Section>
	{/if}
	</div>
</div>

<style>
	.queue > .lead {
		padding: var(--space-4) 0 var(--space-5);
	}

	.queue.is-split > .lead {
		border-bottom: var(--rule-row) solid var(--surface-border);
	}

	.queued {
		display: flex;
		flex-wrap: wrap;
		align-items: flex-start;
		column-gap: var(--space-4);
		border-bottom: var(--rule-row) solid var(--surface-border);
	}

	.queued:last-child {
		border-bottom: 0;
	}

	.queued > :global(.a-row) {
		flex: 1;
		min-width: 0;
		border-bottom: 0;
	}

	.queued > :global(.a-notice) {
		flex-basis: 100%;
	}

	.queued__side {
		display: flex;
		flex-direction: column;
		align-items: flex-end;
		padding-top: var(--space-4);
		white-space: nowrap;
	}

	.read-count {
		margin-top: var(--space-4);
	}

	.recall-empty {
		padding: var(--space-4) 0;
	}

	.reason {
		display: -webkit-box;
		overflow: hidden;
		line-clamp: 3;
		-webkit-line-clamp: 3;
		-webkit-box-orient: vertical;
	}

	.recap-line {
		padding: var(--space-3) 0;
	}

	.resolve-form {
		display: grid;
		gap: var(--space-2);
		padding: var(--space-3) 0;
	}

	.resolve-acts {
		align-items: center;
	}

	@media (width >= 64rem) {
		.below.is-split {
			display: grid;
			grid-template-columns: repeat(3, minmax(0, 1fr));
			column-gap: var(--space-7);
			align-items: start;
		}

		.queue.is-split {
			display: grid;
			grid-template-columns: minmax(0, 1.55fr) minmax(0, 1fr);
			column-gap: var(--space-10);
			align-items: start;
		}

		.queue.is-split > .lead {
			border-bottom: 0;
		}

		.lead {
			padding-top: var(--space-5);
		}

		.lead-actions {
			grid-template-columns: repeat(2, 180px);
		}

		.rest {
			padding-left: var(--space-7);
			border-left: var(--rule-row) solid var(--surface-border);
		}
	}
</style>
