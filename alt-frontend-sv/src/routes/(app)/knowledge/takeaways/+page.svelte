<script lang="ts">
import { onMount } from "svelte";
import { listTakeaways, type TakeawayView } from "#lib/connect/reading.js";
import { getReadingTransport } from "#lib/connect/reading-transport.js";
import { rememberList } from "#lib/lists/remember-list.js";
import { openReaderOverlay } from "#lib/reader/reader-overlay.svelte.js";
import { groupTakeawaysByMonth } from "#lib/reading/curation-helpers.js";
import { sourceLabelOf } from "#lib/reading/read-today-format.js";
import { ReadingSurface } from "#lib/reading/reading-events.js";
import TakeawayEntry from "#lib/reading/TakeawayEntry.svelte";
import { sourceTitleOf } from "#lib/reading/themes-format.js";

const PAGE_SIZE = 30;

let items = $state<TakeawayView[]>([]);
let nextPageToken = $state("");
let isLoading = $state(true);
let isLoadingMore = $state(false);
let loadError = $state(false);
let moreError = $state(false);
let requestSeq = 0;

const groups = $derived(groupTakeawaysByMonth(items));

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
		items = [...items, ...page.items.filter((i) => !seen.has(i.annotationId))];
		nextPageToken = page.nextPageToken;
	} catch {
		if (seq === requestSeq) moreError = true;
	} finally {
		isLoadingMore = false;
	}
}

function statusLabel(item: TakeawayView): string {
	return [item.hiddenAt && "Hidden from revisit", item.resolvedAt && "Resolved"]
		.filter(Boolean)
		.join(" · ");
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
});

rememberList(
	"takeaways",
	() =>
		items.length === 0
			? null
			: { items: $state.snapshot(items), nextPageToken },
	(saved) => {
		requestSeq++;
		isLoading = false;
		loadError = false;
		items = saved.items;
		nextPageToken = saved.nextPageToken;
	},
);
</script>

<svelte:head>
	<title>Takeaways - Alt</title>
</svelte:head>

<div class="takeaways-page">
	<header class="takeaways-header">
		<h1 class="takeaways-title">Takeaways</h1>
		<p class="takeaways-help">Everything you have saved while reading.</p>
		<div class="takeaways-rule" aria-hidden="true"></div>
	</header>

	<div class="takeaways-body">
		{#if isLoading}
			<div class="state-block" data-testid="takeaways-loading">
				<span class="state-text">Loading takeaways...</span>
			</div>
		{:else if loadError}
			<div class="state-block state-error" role="alert" data-testid="takeaways-error">
				<p class="error-text">Could not load takeaways.</p>
				<button type="button" class="text-btn" onclick={() => void loadFirstPage()}>
					Retry
				</button>
			</div>
		{:else if items.length === 0}
			<div class="state-block" data-testid="takeaways-empty">
				<p class="empty-sentence">
					No takeaways yet. Add one at the end of an article.
				</p>
			</div>
		{:else}
			{#each groups as group (group.key)}
				<section class="month-group" aria-labelledby="month-{group.key}">
					<h2 id="month-{group.key}" class="month-heading">{group.label}</h2>
					<ul class="takeaway-list">
						{#each group.items as item (item.annotationId)}
							<li class="takeaway-row" data-testid="takeaway-index-row">
								<TakeawayEntry
									stance={item.stance}
									note={item.note}
									excerpt={item.excerpt}
									title={sourceTitleOf(item.articleTitle, item.articleUrl)}
									sourceLabel={sourceLabelOf("", item.articleUrl)}
									savedAt={item.createdAt}
									reason={statusLabel(item)}
									onOpen={() => openArticle(item)}
								/>
								{#if item.resolvedAt && item.resolutionNote}
									<p class="resolution-note" data-testid="takeaway-resolution">
										{item.resolutionNote}
									</p>
								{/if}
							</li>
						{/each}
					</ul>
				</section>
			{/each}

			{#if moreError}
				<p class="error-text" role="alert">Could not load more takeaways.</p>
			{/if}
			{#if nextPageToken}
				<button
					type="button"
					class="load-more"
					disabled={isLoadingMore}
					onclick={() => void loadMore()}
				>
					Load more
				</button>
			{/if}
		{/if}
	</div>
</div>

<style>
	.takeaways-page {
		max-width: 42rem;
		margin: 0 auto;
		padding: 1rem 1.25rem 2.5rem;
		background: var(--surface-bg);
		color: var(--alt-charcoal);
		font-family: var(--font-body);
		box-sizing: border-box;
	}

	.takeaways-header {
		display: flex;
		flex-direction: column;
		gap: 0.3rem;
	}

	.takeaways-title {
		font-family: var(--font-display);
		font-size: 1.5rem;
		font-weight: 700;
		margin: 0;
		line-height: 1.2;
	}

	.takeaways-help {
		margin: 0;
		font-size: 0.85rem;
		line-height: 1.45;
		color: var(--alt-slate);
	}

	.takeaways-rule {
		height: 1px;
		background: var(--alt-charcoal);
		margin-top: 0.55rem;
	}

	.month-group {
		margin-top: 1.15rem;
	}

	.month-heading {
		margin: 0;
		padding-bottom: 0.4rem;
		border-bottom: 1px solid var(--alt-charcoal);
		font-family: var(--font-body);
		font-size: 0.78rem;
		font-weight: 600;
		letter-spacing: 0.06em;
		text-transform: uppercase;
	}

	.takeaway-list {
		list-style: none;
		margin: 0;
		padding: 0;
	}

	.takeaway-row {
		padding: 0.75rem 0 0;
		border-bottom: 1px solid var(--surface-border);
	}

	.resolution-note {
		margin: 0;
		padding-bottom: 0.75rem;
		font-size: 0.88rem;
		line-height: 1.5;
		color: var(--alt-charcoal);
		overflow-wrap: anywhere;
	}

	.state-block {
		padding: 1.5rem 0;
		border-bottom: 1px solid var(--surface-border);
	}

	.state-error {
		border-left: 3px solid var(--alt-error);
		padding-left: 0.75rem;
	}

	.state-text,
	.empty-sentence {
		margin: 0;
		font-size: 0.9rem;
		color: var(--alt-slate);
	}

	.error-text {
		margin: 0 0 0.5rem;
		font-size: 0.85rem;
		color: var(--alt-error);
	}

	.text-btn,
	.load-more {
		min-height: 44px;
		padding: 0 1.1rem;
		border: 1.5px solid var(--alt-charcoal);
		border-radius: 0;
		background: transparent;
		font-family: var(--font-body);
		font-size: 0.8rem;
		font-weight: 600;
		color: var(--alt-charcoal);
		cursor: pointer;
		touch-action: manipulation;
	}

	.load-more {
		display: block;
		margin: 1.25rem auto 0;
	}

	.load-more:disabled {
		opacity: 0.5;
	}
</style>
