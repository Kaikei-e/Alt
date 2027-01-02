<script lang="ts">
import { onMount, tick } from "svelte";
import { MediaQuery } from "svelte/reactivity";
import ArticleConnections from "#lib/reader/ArticleConnections.svelte";
import ArticleReaderActions from "#lib/reader/ArticleReaderActions.svelte";
import ArticleReaderBody from "#lib/reader/ArticleReaderBody.svelte";
import { createArticleReader } from "#lib/reader/createArticleReader.svelte.js";
import {
	ReadingSurface,
	recordSurfaceViewed,
} from "#lib/reading/instrumentation.js";
import { readTodayQueue } from "#lib/reading/read-today-queue.svelte.js";
import BackHeader from "#lib/ui/BackHeader.svelte";
import Button from "#lib/ui/Button.svelte";
import { formatMinutes, formatTimeLeft } from "#lib/ui/format.js";
import { beforeNavigate, goto } from "$app/navigation";
import { page } from "$app/state";
import ArticleVisit from "./ArticleVisit.svelte";

const articleId = $derived(page.params.id);
const paramUrl = $derived(page.url.searchParams.get("url"));
const paramTitle = $derived(page.url.searchParams.get("title"));

const reader = createArticleReader({
	getArticleId: () => articleId,
	getUrl: () => paramUrl,
	getTitle: () => paramTitle,
	getSurface: () => ReadingSurface.ARTICLE_PAGE,
	getAutoSummarize: () => page.url.searchParams.get("summarize") === "true",
	getUsePrefetchCache: () => false,
});

const railQuery = new MediaQuery("(min-width: 64rem)", false);
const hasRail = $derived(railQuery.current);

const queueIndex = $derived(
	readTodayQueue.items.findIndex(
		(item) => item.articleId === reader.effectiveArticleId,
	),
);

// The queue's order while this article was in it; reading it takes it out.
let seen = $state.raw<{ articleId: string; ids: string[] } | null>(null);
$effect(() => {
	const articleId = reader.effectiveArticleId;
	if (!articleId || queueIndex < 0) return;
	seen = { articleId, ids: readTodayQueue.items.map((item) => item.articleId) };
});
const order = $derived(
	seen?.articleId === reader.effectiveArticleId
		? seen.ids
		: readTodayQueue.items.map((item) => item.articleId),
);
const place = $derived(order.indexOf(reader.effectiveArticleId ?? ""));

const position = $derived(
	[
		reader.isFinished
			? "Finished"
			: place >= 0
				? `${place + 1} of ${order.length}`
				: "",
		reader.readingTimeMinutes ? formatMinutes(reader.readingTimeMinutes) : "",
	]
		.filter(Boolean)
		.join(" · "),
);

const nextArticle = $derived.by(() => {
	// Forward through the queue; an article that was never in it leads to the first.
	const item = order
		.slice(place + 1)
		.map((id) => readTodayQueue.items.find((queued) => queued.articleId === id))
		.find(Boolean);
	if (!item) return null;
	const query = new URLSearchParams({ url: item.url, title: item.title });
	return {
		heading: "Next in Read today",
		title: item.title,
		meta: [item.sourceName, formatTimeLeft(item.expiresAt)]
			.filter(Boolean)
			.join(" · "),
		onread: () =>
			void readNext(`/articles/${encodeURIComponent(item.articleId)}?${query}`),
	};
});

let pageEl = $state<HTMLDivElement | null>(null);

// After the navigation, which would otherwise leave the focus on the body.
async function readNext(href: string) {
	await goto(href);
	await tick();
	pageEl?.querySelector("h1")?.focus({ preventScroll: true });
}

// Matches --notice-top below.
const BACK_ROW_HEIGHT = 53;

onMount(() => {
	recordSurfaceViewed(ReadingSurface.ARTICLE_PAGE);
});

beforeNavigate(({ shallow }) => {
	if (!shallow) {
		reader.endActiveSession();
	}
});
</script>

<svelte:head>
	<title>Article - Alt</title>
</svelte:head>

<div class="a-page" bind:this={pageEl}>
	<div class="back">
		<BackHeader label="Today" href="/today">
			{#snippet aside()}
				<div class="back-aside">
					{#if position}<span class="t-meta slate">{position}</span>{/if}
					<ArticleReaderActions {reader} part="bar" {hasRail} topInset={BACK_ROW_HEIGHT} />
				</div>
			{/snippet}
		</BackHeader>
	</div>

	{#key articleId}
		{#if articleId}
			<ArticleVisit {articleId} />
		{/if}
		<article>
			<ArticleReaderBody {reader} {hasRail} next={nextArticle}>
				{#snippet emptyAction()}
					<Button variant="secondary" onclick={() => goto("/today")}>
						Return to Today
					</Button>
				{/snippet}
				{#snippet connections({ articleId })}
					<ArticleConnections {articleId} />
				{/snippet}
			</ArticleReaderBody>
		</article>
	{/key}
</div>

<style>
	/* The sticky back row's height, which pinned things stop under. */
	.a-page {
		--notice-top: 53px;
		--rail-top: 64px;
		--rail-max-height: calc(100vh - 80px);
	}

	.back {
		position: sticky;
		top: 0;
		z-index: 20;
		background: var(--surface-bg);
	}

	.back-aside {
		display: flex;
		align-items: center;
		gap: var(--space-3);
	}

	@media (width < 64rem) {
		.back {
			padding-top: env(safe-area-inset-top, 0px);
		}
	}

	@media (width >= 64rem) {
		.back {
			max-width: var(--spread);
		}
	}
</style>
