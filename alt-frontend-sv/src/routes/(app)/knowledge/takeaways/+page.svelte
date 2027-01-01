<script lang="ts">
import { onMount, tick } from "svelte";
import {
	AnnotationStance,
	hideTakeawayFromRevisit,
	listRevisitTakeaways,
	listTakeaways,
	resolveTakeawayQuestion,
	type TakeawayView,
} from "#lib/connect/reading.js";
import { getReadingTransport } from "#lib/connect/reading-transport.js";
import { createPressHold } from "#lib/lists/press-hold.js";
import { rememberList } from "#lib/lists/remember-list.js";
import { openReaderOverlay } from "#lib/reader/reader-overlay.svelte.js";
import {
	ANNOTATION_STANCE_OPTIONS,
	buildArticleAugurHref,
	groupTakeawaysByMonth,
	MAX_CURATION_TEXT_LENGTH,
	stanceLabel,
} from "#lib/reading/curation-helpers.js";
import { sourceLabelOf } from "#lib/reading/read-today-format.js";
import { ReadingSurface } from "#lib/reading/reading-events.js";
import TakeawayEntry from "#lib/reading/TakeawayEntry.svelte";
import { sourceTitleOf } from "#lib/reading/themes-format.js";
import { dropDraft, keepDraft } from "#lib/stores/draft.svelte.js";
import BackHeader from "#lib/ui/BackHeader.svelte";
import Button from "#lib/ui/Button.svelte";
import { formatCount, formatDate, pluralize } from "#lib/ui/format.js";
import Notice from "#lib/ui/Notice.svelte";
import ScreenHeader from "#lib/ui/ScreenHeader.svelte";
import Section from "#lib/ui/Section.svelte";
import Segmented from "#lib/ui/Segmented.svelte";
import StateBlock from "#lib/ui/StateBlock.svelte";
import TextField from "#lib/ui/TextField.svelte";

const PAGE_SIZE = 30;
// UNSPECIFIED stands for every kind.
const KINDS = [
	{ value: AnnotationStance.UNSPECIFIED, label: "All" },
	...ANNOTATION_STANCE_OPTIONS.map((o) => ({
		value: o.stance,
		label: o.label,
	})),
];

const presses = createPressHold();

let items = $state<TakeawayView[]>([]);
let nextPageToken = $state("");
let isLoading = $state(true);
let isLoadingMore = $state(false);
let loadError = $state(false);
let moreError = $state(false);
let requestSeq = 0;
let kind = $state(AnnotationStance.UNSPECIFIED);
let total = $state(0);
let totalCapped = $state(false);
let failed = $state<{ id: string; text: string } | null>(null);
let resolvingId = $state<string | null>(null);
let resolveNote = $state("");
let isResolving = $state(false);
let liveMessage = $state("");
let pageEl = $state<HTMLElement | null>(null);
let resolveInputEl = $state<HTMLInputElement | HTMLTextAreaElement | null>(
	null,
);

keepDraft(
	() => resolvingId && `resolve:${resolvingId}`,
	() => resolveNote,
	(text) => {
		resolveNote = text;
	},
);

const groups = $derived(
	groupTakeawaysByMonth(
		kind === AnnotationStance.UNSPECIFIED
			? items
			: items.filter((item) => item.stance === kind),
	),
);

async function loadFirstPage() {
	const seq = ++requestSeq;
	isLoading = true;
	loadError = false;
	try {
		const page = await listTakeaways(getReadingTransport(), {
			pageSize: PAGE_SIZE,
			pageToken: "",
		});
		if (seq !== requestSeq) return;
		items = page.items;
		nextPageToken = page.nextPageToken;
	} catch {
		if (seq !== requestSeq) return;
		loadError = true;
	} finally {
		if (seq === requestSeq) isLoading = false;
	}
}

async function loadMore() {
	if (isLoadingMore || !nextPageToken) return;
	const seq = requestSeq;
	isLoadingMore = true;
	moreError = false;
	try {
		const page = await listTakeaways(getReadingTransport(), {
			pageSize: PAGE_SIZE,
			pageToken: nextPageToken,
		});
		if (seq !== requestSeq) return;
		const seen = new Set(items.map((i) => i.annotationId));
		const added = page.items.filter((i) => !seen.has(i.annotationId));
		items = [...items, ...added];
		nextPageToken = page.nextPageToken;
		// The last page takes the button away, and the focus with it.
		if (!nextPageToken) await keepFocus(rowToFocus(added));
	} catch {
		if (seq === requestSeq) moreError = true;
	} finally {
		isLoadingMore = false;
	}
}

// The total is only a caption, so the list does not wait for it or fail with it.
function loadTotal() {
	void listRevisitTakeaways(getReadingTransport(), new Date())
		.then((result) => {
			total = result.totalCount;
			totalCapped = result.totalCountCapped;
		})
		.catch(() => {});
}

// The first added row on screen, or else the last one there, so a filter does not send you to the top.
function rowToFocus(added: TakeawayView[]): string | undefined {
	const shown = groups.flatMap((group) => group.items);
	const ids = new Set(added.map((item) => item.annotationId));
	const first = shown.find((item) => ids.has(item.annotationId));
	return (first ?? shown.at(-1))?.annotationId;
}

async function keepFocus(annotationId: string | undefined) {
	await tick();
	if (document.activeElement !== document.body) return;
	const row = pageEl?.querySelector<HTMLElement>(
		`[data-annotation="${annotationId}"] [data-takeaway-open]`,
	);
	(row ?? pageEl?.querySelector<HTMLElement>('[aria-pressed="true"]'))?.focus();
}

function change(annotationId: string, patch: Partial<TakeawayView>) {
	items = items.map((item) =>
		item.annotationId === annotationId ? { ...item, ...patch } : item,
	);
}

async function hide(item: TakeawayView) {
	// Resolving or closing a form moves rows, and hiding cannot be undone.
	if (presses.held()) return;
	failed = null;
	try {
		await hideTakeawayFromRevisit(getReadingTransport(), item.annotationId);
		change(item.annotationId, { hiddenAt: new Date() });
		liveMessage = "Hidden from revisit";
		await keepFocus(item.annotationId);
	} catch {
		failed = { id: item.annotationId, text: "Could not hide this takeaway." };
	}
}

async function startResolve(item: TakeawayView) {
	if (resolvingId !== item.annotationId) {
		// The other form closes, and a second tap would land on this one's Save.
		if (resolvingId) presses.start();
		failed = null;
		resolvingId = item.annotationId;
		resolveNote = "";
	}
	await tick();
	resolveInputEl?.focus();
}

async function cancelResolve(returnFocusTo: string) {
	presses.start();
	dropDraft(`resolve:${resolvingId}`);
	resolvingId = null;
	resolveNote = "";
	await tick();
	pageEl
		?.querySelector<HTMLElement>(`[data-resolve-for="${returnFocusTo}"]`)
		?.focus();
}

async function submitResolve(item: TakeawayView) {
	if (isResolving || presses.held()) return;
	isResolving = true;
	failed = null;
	const note = resolveNote.trim();
	try {
		await resolveTakeawayQuestion(
			getReadingTransport(),
			item.annotationId,
			note,
		);
		dropDraft(`resolve:${item.annotationId}`);
		if (resolvingId === item.annotationId) resolvingId = null;
		presses.start();
		change(item.annotationId, {
			resolvedAt: new Date(),
			resolutionNote: note,
		});
		liveMessage = "Question marked as resolved";
		await keepFocus(item.annotationId);
	} catch {
		failed = {
			id: item.annotationId,
			text: "Could not resolve this question. Your note is still here.",
		};
	} finally {
		isResolving = false;
	}
}

function statusLabel(item: TakeawayView): string {
	return [
		item.hiddenAt && "Hidden from revisit",
		item.resolvedAt && `resolved ${formatDate(item.resolvedAt)}`,
	]
		.filter(Boolean)
		.join(" · ");
}

function augurHref(item: TakeawayView): string {
	const base = buildArticleAugurHref({
		question: item.note || item.excerpt,
		articleTitle: item.articleTitle,
		articleId: item.articleId,
	});
	const themeId = item.themeIds[0];
	return themeId ? `${base}&themeId=${encodeURIComponent(themeId)}` : base;
}

function openArticle(item: TakeawayView) {
	openReaderOverlay({
		surface: ReadingSurface.TAKEAWAY_INDEX,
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

onMount(() => {
	void loadFirstPage();
	loadTotal();
});

rememberList(
	"takeaways",
	() =>
		items.length === 0
			? null
			: { items: $state.snapshot(items), nextPageToken, kind },
	(saved) => {
		requestSeq++;
		isLoading = false;
		loadError = false;
		items = saved.items;
		nextPageToken = saved.nextPageToken;
		kind = saved.kind;
	},
);
</script>

<svelte:head>
	<title>Takeaways - Alt</title>
</svelte:head>

<div class="sr-only" aria-live="polite" aria-atomic="true">{liveMessage}</div>

<div class="a-page" bind:this={pageEl}>
	<BackHeader label="Themes" href="/knowledge">
		{#snippet aside()}
			{#if total > 0}
				<span class="t-meta slate">
					{totalCapped ? `${formatCount(total)}+ takeaways` : pluralize(total, "takeaway")}
				</span>
			{/if}
		{/snippet}
	</BackHeader>
	<ScreenHeader title="Takeaways" />

	{#if isLoading}
		<StateBlock state="loading" label="Loading takeaways" testId="takeaways-loading" />
	{:else if loadError}
		<StateBlock
			state="error"
			title="Could not load takeaways."
			onretry={() => void loadFirstPage()}
			testId="takeaways-error"
		/>
	{:else if items.length === 0}
		<StateBlock
			state="empty"
			title="No takeaways yet."
			text="Add one at the end of an article."
			testId="takeaways-empty"
		/>
	{:else}
		<div class="kinds">
			<Segmented label="Kind" options={KINDS} value={kind} onchange={(value) => (kind = value)} />
		</div>

		{#each groups as group (group.key)}
			<Section title={group.label}>
				<ul>
					{#each group.items as item (item.annotationId)}
						{@const title = sourceTitleOf(item.articleTitle, item.articleUrl)}
						<li data-testid="takeaway-index-row" data-annotation={item.annotationId}>
							<TakeawayEntry
								stance={item.stance}
								note={item.note}
								excerpt={item.excerpt}
								{title}
								sourceLabel={sourceLabelOf("", item.articleUrl)}
								savedAt={item.createdAt}
								reason={statusLabel(item)}
								resolution={item.resolvedAt ? item.resolutionNote : ""}
								onOpen={() => openArticle(item)}
							>
								{#snippet actions()}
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
									<a href={augurHref(item)} aria-label={`Ask Augur about "${title}"`}>
										Ask Augur
									</a>
									{#if !item.hiddenAt}
										<button
											type="button"
											aria-label={`Hide "${title}" from revisit`}
											onclick={() => void hide(item)}
										>
											Hide
										</button>
									{/if}
								{/snippet}
							</TakeawayEntry>
							{#if failed?.id === item.annotationId}
								<Notice tone="bad">{failed.text}</Notice>
							{/if}
							{#if resolvingId === item.annotationId}
								<form
									class="resolve-form"
									onsubmit={(event) => {
										event.preventDefault();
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
									<div class="a-acts">
										<Button variant="secondary" type="submit" busy={isResolving}>Save</Button>
										<Button variant="quiet" onclick={() => void cancelResolve(item.annotationId)}>
											Cancel
										</Button>
									</div>
								</form>
							{/if}
						</li>
					{/each}
				</ul>
			</Section>
		{:else}
			<p class="t-body slate none">
				No {stanceLabel(kind)} takeaways{nextPageToken ? " loaded so far" : ""}.
			</p>
		{/each}

		{#if moreError}
			<Notice tone="bad">Could not load more takeaways. What is shown is still here.</Notice>
		{/if}
		{#if nextPageToken}
			<div class="more">
				<Button variant="secondary" busy={isLoadingMore} busyLabel="Loading…" onclick={() => void loadMore()}>
					Load more
				</Button>
			</div>
		{/if}
	{/if}
</div>

<style>
	.kinds {
		margin-top: var(--space-4);
		max-width: var(--measure);
	}

	/* Five kinds share a narrow screen, where "All" would fall under a finger's width. */
	.kinds > :global(.a-seg > *) {
		min-width: var(--target-min);
		padding: 0 var(--space-1);
	}

	/* The rule goes under a row's notice and form, not between them and the entry. */
	li:not(:last-child) {
		border-bottom: var(--rule-row) solid var(--surface-border);
	}

	li > :global(.a-take) {
		border-bottom: 0;
	}

	.resolve-form {
		display: grid;
		gap: var(--space-2);
		padding: var(--space-3) 0;
		max-width: var(--measure);
	}

	.none {
		padding: var(--space-5) 0;
	}

	.more {
		display: flex;
		justify-content: center;
		margin-top: var(--space-5);
	}
</style>
