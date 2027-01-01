<script lang="ts">
import { onDestroy, onMount } from "svelte";
import type { SvelteMap } from "svelte/reactivity";
import { registerFavoriteFeedClient } from "#lib/api/client/articles.js";
import { getArticleTagsClient } from "#lib/api/client/tagTrail.js";
import {
	isQueueSuccessOutcome,
	QueueArticleOutcome,
} from "#lib/connect/reading.js";
import { sourceHost } from "#lib/feeds/list-labels.js";
import { useSummarize } from "#lib/hooks/useSummarize.svelte.js";
import { ReadingSurface } from "#lib/reading/instrumentation.js";
import { readTodayQueue } from "#lib/reading/read-today-queue.svelte.js";
import type { RenderFeed } from "#lib/schema/feed.js";
import type { TagTrailTag } from "#lib/schema/tagTrail.js";
import Button from "#lib/ui/Button.svelte";
import { formatDate, langOf } from "#lib/ui/format.js";
import Notice from "#lib/ui/Notice.svelte";
import { safeArticleHref } from "#lib/utils/safeHref.js";

interface Props {
	feed: RenderFeed;
	/** Kept by the page, so that going back to an article does not offer it again. */
	favorites: SvelteMap<string, "saving" | "saved">;
	/** True just after the panel changed article under the pointer. */
	held: () => boolean;
	onRead: () => void;
	onMarkAsRead: () => void;
	onQueued: (feed: RenderFeed) => void;
}

const { feed, favorites, held, onRead, onMarkAsRead, onQueued }: Props =
	$props();

const summarizer = useSummarize();
const original = $derived(safeArticleHref(feed.link));
const from = $derived(
	[sourceHost(feed.link), formatDate(feed.created_at || feed.published)]
		.filter(Boolean)
		.join(" · "),
);
const articleId = $derived(feed.articleId);
const queued = $derived(readTodayQueue.isQueued(articleId));
const favorite = $derived(favorites.get(feed.normalizedUrl));

let tags = $state<TagTrailTag[]>([]);
let queuing = $state(false);
let queueError = $state<string | null>(null);
let favoriteFailed = $state(false);

$effect(() => {
	if (!articleId) return;
	getArticleTagsClient(articleId)
		.then((found) => {
			tags = found;
		})
		.catch((error) => console.error("Failed to load the tags:", error));
});

onMount(() => {
	if (!readTodayQueue.hasLoaded && !readTodayQueue.isLoading) {
		void readTodayQueue.refresh().catch(() => {});
	}
});
onDestroy(() => summarizer.reset());

async function toggleQueue() {
	if (queuing || held() || !articleId) return;
	// Queuing takes the row off the unread list, and this panel with it.
	const target = feed;
	const report = onQueued;
	const removing = queued;
	queuing = true;
	queueError = null;
	try {
		if (removing) {
			await readTodayQueue.unqueue(articleId);
			return;
		}
		const result =
			readTodayQueue.remainingSlots > 0
				? await readTodayQueue.queue({
						articleId,
						surface: ReadingSurface.OTHER,
						title: target.title,
						url: target.normalizedUrl,
						sourceName: sourceHost(target.link),
					})
				: null;
		if (!result || result.outcome === QueueArticleOutcome.QUEUE_FULL) {
			queueError = `Read today is full (${result?.cap || readTodayQueue.cap}). Read or remove one first.`;
		} else if (isQueueSuccessOutcome(result.outcome)) {
			report(target);
		} else {
			queueError = "Could not add to Read today.";
		}
	} catch (error) {
		console.error("Failed to change Read today:", error);
		queueError = removing
			? "Could not remove from Read today."
			: "Could not add to Read today.";
	} finally {
		queuing = false;
	}
}

async function addFavorite() {
	const url = feed.normalizedUrl;
	if (favorites.has(url)) return;
	favoriteFailed = false;
	favorites.set(url, "saving");
	try {
		await registerFavoriteFeedClient(url);
		favorites.set(url, "saved");
	} catch (error) {
		console.error("Failed to add to Favorites:", error);
		favorites.delete(url);
		favoriteFailed = true;
	}
}

function summarize() {
	summarizer.summarize(feed.normalizedUrl, articleId, feed.title);
}
</script>

<section class="detail" aria-label="Selected article">
	<p class="t-meta slate">{from}</p>
	<h2 class="t-title title" tabindex="-1" lang={langOf(feed.title)}>{feed.title}</h2>
	{#if feed.excerpt}
		<p class="excerpt" lang={langOf(feed.excerpt)}>{feed.excerpt}</p>
	{/if}

	<div class="acts">
		<Button onclick={onRead}>Read</Button>
		{#if articleId}
			<Button variant="secondary" busy={queuing} onclick={toggleQueue}>
				{queued ? "Remove from Read today" : "Read today"}
			</Button>
		{/if}
		{#if !feed.isRead}
			<Button
				variant="quiet"
				aria-label="Mark as read: {feed.title}"
				onclick={() => {
					if (!held()) onMarkAsRead();
				}}
			>Mark as read</Button>
		{/if}
	</div>
	<div class="a-acts">
		{#if !summarizer.summary && !summarizer.summaryUnavailable}
			<Button variant="quiet" busy={summarizer.isSummarizing} busyLabel="Summarizing…" onclick={summarize}>
				Summarize
			</Button>
		{/if}
		{#if favorite === "saved"}
			<span class="t-ui slate done" role="status">Added to Favorites</span>
		{:else}
			<Button variant="quiet" busy={favorite === "saving"} onclick={addFavorite}>Add to Favorites</Button>
		{/if}
		{#if original}
			<Button variant="quiet" href={original} target="_blank" rel="noopener noreferrer">Open original</Button>
		{/if}
	</div>

	{#if queueError}
		<Notice tone="bad">{queueError}</Notice>
	{/if}
	{#if favoriteFailed}
		<Notice tone="bad">
			Could not add to Favorites. The article is still here.
			{#snippet action()}<Button variant="quiet" onclick={addFavorite}>Retry</Button>{/snippet}
		</Notice>
	{/if}
	{#if summarizer.summaryError}
		<Notice tone="bad">
			{summarizer.summaryError}
			{#snippet action()}
				{#if !summarizer.summaryUnavailable}
					<Button variant="quiet" onclick={summarize}>Retry</Button>
				{/if}
			{/snippet}
		</Notice>
	{/if}

	{#if summarizer.summary}
		<div class="a-section">
			<h3 class="t-section">Summary by Alt</h3>
			<p class="t-body summary" lang={langOf(summarizer.summary)}>{summarizer.summary}</p>
		</div>
	{/if}
	{#if tags.length > 0}
		<div class="a-section">
			<h3 class="t-section">Tags</h3>
			<div class="a-acts">
				{#each tags as tag (tag.id)}
					<Button variant="quiet" href="/articles/by-tag?tag={encodeURIComponent(tag.name)}">{tag.name}</Button>
				{/each}
			</div>
		</div>
	{/if}
</section>

<style>
	.detail {
		padding: var(--space-4) 0;
		overflow-wrap: anywhere;
	}

	.title {
		margin-top: var(--space-1);
	}

	.excerpt {
		max-width: var(--measure);
		margin-top: var(--space-3);
		font-family: var(--font-display);
		font-size: var(--text-body);
		line-height: 1.8;
	}

	.acts {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		gap: var(--space-3);
		margin-top: var(--space-5);
		margin-bottom: var(--space-1);
	}

	.done {
		display: inline-flex;
		align-items: center;
		min-height: var(--target-min);
	}

	.summary {
		margin-top: var(--space-3);
		white-space: pre-wrap;
	}
</style>
