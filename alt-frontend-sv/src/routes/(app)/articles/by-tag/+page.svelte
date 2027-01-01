<script lang="ts">
import { tick, untrack } from "svelte";
import {
	createClientTransport,
	fetchArticlesByTag,
	type TagTrailArticle,
} from "#lib/connect/index.js";
import LoadFailed from "#lib/lists/LoadFailed.svelte";
import { createLatestRequest } from "#lib/lists/latest-request.js";
import { createLoadMore } from "#lib/lists/load-more.svelte.js";
import { rememberList } from "#lib/lists/remember-list.js";
import { tagTrailArticleToReaderItem } from "#lib/reader/mappers.js";
import { openReaderOverlay } from "#lib/reader/reader-overlay.svelte.js";
import { ReadingSurface } from "#lib/reading/instrumentation.js";
import ArticleRow from "#lib/ui/ArticleRow.svelte";
import BackHeader from "#lib/ui/BackHeader.svelte";
import Button from "#lib/ui/Button.svelte";
import { formatCount, formatDate, langOf } from "#lib/ui/format.js";
import StateBlock from "#lib/ui/StateBlock.svelte";
import { serverMessage } from "#lib/utils/errorClassification.js";
import { sanitizeHrefUrl } from "#lib/utils/urlSafety.js";
import { browser } from "$app/env";
import { page } from "$app/state";

const tagName = $derived(page.url.searchParams.get("tag") ?? "");

const latest = createLatestRequest();
const more = createLoadMore(latest);

let articles = $state<TagTrailArticle[]>([]);
let isLoading = $state(true);
let error = $state<string | null>(null);
let nextCursor = $state<string | null>(null);
let hasMore = $state(false);
let loadedTag = $state<string | null>(null);
let heading = $state<HTMLElement | null>(null);
let list = $state<HTMLElement | null>(null);

function fetchPage(tag: string, cursor?: string) {
	return fetchArticlesByTag(
		createClientTransport(),
		tag,
		undefined,
		cursor,
		20,
	);
}

async function loadFirstPage(tag: string) {
	const isCurrent = latest.next();
	more.reset();
	articles = [];
	isLoading = true;
	error = null;
	nextCursor = null;
	hasMore = false;
	try {
		const result = await fetchPage(tag);
		if (!isCurrent()) return;
		articles = result.articles;
		nextCursor = result.nextCursor;
		hasMore = result.hasMore;
	} catch (e) {
		if (!isCurrent()) return;
		error = serverMessage(e);
	} finally {
		if (isCurrent()) isLoading = false;
	}
}

/** The Retry button is gone once the answer is in, so the tag's name takes the focus. */
async function retry() {
	await loadFirstPage(tagName);
	await tick();
	if (document.activeElement === document.body) heading?.focus();
}

async function loadMore() {
	const cursor = nextCursor;
	if (!cursor) return;
	const before = articles.length;
	await more.run(async (isCurrent) => {
		const result = await fetchPage(tagName, cursor);
		if (!isCurrent()) return;
		articles = [...articles, ...result.articles];
		nextCursor = result.nextCursor;
		hasMore = result.hasMore;
	});
	await tick();
	// The last page takes Load more away; the first new row stands where it was.
	if (document.activeElement === document.body) {
		list?.querySelectorAll<HTMLElement>(".a-row")[before]?.focus();
	}
}

// A link the reader cannot follow is not handed on to be offered as one.
function open(index: number) {
	openReaderOverlay({
		surface: ReadingSurface.OTHER,
		items: articles.map((article) =>
			tagTrailArticleToReaderItem({
				...article,
				link: sanitizeHrefUrl(article.link) ?? "",
			}),
		),
		currentIndex: index,
	});
}

const counted = $derived(
	articles.length === 0
		? ""
		: hasMore
			? `${formatCount(articles.length)} shown`
			: `${formatCount(articles.length)} article${articles.length === 1 ? "" : "s"}`,
);

$effect(() => {
	if (!browser || !tagName || tagName === loadedTag) return;
	loadedTag = tagName;
	void untrack(() => loadFirstPage(tagName));
});

rememberList(
	"tag-articles",
	() =>
		isLoading || articles.length === 0
			? null
			: {
					articles: $state.snapshot(articles),
					nextCursor,
					hasMore,
					tag: loadedTag,
				},
	(saved) => {
		if (saved.tag !== tagName) return;
		latest.next();
		more.reset();
		isLoading = false;
		error = null;
		articles = saved.articles;
		nextCursor = saved.nextCursor;
		hasMore = saved.hasMore;
		loadedTag = saved.tag;
	},
);
</script>

<svelte:head>
	<title>{tagName ? `${tagName} - Articles` : "Tag Articles"} - Alt</title>
</svelte:head>

<div class="a-page">
	<BackHeader label="Tag Trail" href="/feeds/tag-trail">
		{#snippet aside()}
			{#if counted}<span class="t-meta slate">{counted}</span>{/if}
		{/snippet}
	</BackHeader>
	<h1
		bind:this={heading}
		class="t-screen tag-name"
		tabindex="-1"
		lang={langOf(tagName)}
	>
		{tagName || "Tag articles"}
	</h1>

	{#if !tagName}
		<StateBlock
			state="empty"
			title="No tag specified."
			text="Pick a tag in Search to see its articles."
		/>
	{:else if isLoading}
		<StateBlock state="loading" label="Loading articles" />
	{:else if error}
		<StateBlock
			state="error"
			title="Could not load articles."
			text={error}
			onretry={retry}
		/>
	{:else if articles.length === 0}
		<StateBlock
			state="empty"
			title="No articles found with this tag."
			testId="empty-state"
		/>
	{:else}
		<div bind:this={list} class="rows" data-testid="article-list">
			{#each articles as article, i (article.id)}
				<ArticleRow
					title={article.title}
					source={article.feedTitle}
					side={formatDate(article.publishedAt)}
					onclick={() => open(i)}
					data-testid="tag-article-{article.id}"
				/>
			{/each}
		</div>

		{#if more.failed}
			<LoadFailed onRetry={() => void loadMore()} />
		{:else if hasMore}
			<div class="a-btnrow">
				<Button variant="quiet" busy={more.loading} onclick={loadMore}>
					Load more
				</Button>
			</div>
		{/if}
	{/if}
</div>

<style>
	.rows {
		border-top: var(--rule-head) solid var(--alt-charcoal);
	}

	.tag-name {
		margin-block: var(--space-4);
		overflow-wrap: anywhere;
	}
</style>
