<script lang="ts">
import { untrack } from "svelte";
import DesktopTagArticlesScreen from "#lib/components/desktop/articles/DesktopTagArticlesScreen.svelte";
import MobileTagArticlesScreen from "#lib/components/mobile/articles/MobileTagArticlesScreen.svelte";
import {
	createClientTransport,
	fetchArticlesByTag,
	type TagTrailArticle,
} from "#lib/connect/index.js";
import { createLatestRequest } from "#lib/lists/latest-request.js";
import { createLoadMore } from "#lib/lists/load-more.svelte.js";
import { rememberList } from "#lib/lists/remember-list.js";
import { isDesktop } from "#lib/stores/viewport.svelte.js";
import { serverMessage } from "#lib/utils/errorClassification.js";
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

function loadMore() {
	const cursor = nextCursor;
	if (!cursor) return;
	return more.run(async (isCurrent) => {
		const result = await fetchPage(tagName, cursor);
		if (!isCurrent()) return;
		articles = [...articles, ...result.articles];
		nextCursor = result.nextCursor;
		hasMore = result.hasMore;
	});
}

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

{#if !tagName}
	<div class="flex items-center justify-center h-full p-8 text-center">
		<p class="text-[var(--text-secondary)]">No tag specified. Click a tag from Knowledge Home to browse articles.</p>
	</div>
{:else if isDesktop()}
	<DesktopTagArticlesScreen
		{tagName}
		{articles}
		{isLoading}
		{error}
		{hasMore}
		isLoadingMore={more.loading}
		moreFailed={more.failed}
		onLoadMore={loadMore}
		onRetry={() => void loadFirstPage(tagName)}
	/>
{:else}
	<MobileTagArticlesScreen
		{tagName}
		{articles}
		{isLoading}
		{error}
		{hasMore}
		isLoadingMore={more.loading}
		moreFailed={more.failed}
		onLoadMore={loadMore}
		onRetry={() => void loadFirstPage(tagName)}
	/>
{/if}
