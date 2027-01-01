<script lang="ts">
import { tick } from "svelte";
import {
	createClientTransport,
	fetchArticlesByTag,
	type TagTrailArticle,
} from "#lib/connect/index.js";
import Button from "#lib/ui/Button.svelte";
import { formatCount, formatDate, langOf } from "#lib/ui/format.js";
import Notice from "#lib/ui/Notice.svelte";
import StateBlock from "#lib/ui/StateBlock.svelte";
import { sanitizeHrefUrl } from "#lib/utils/urlSafety.js";

interface Props {
	tagName: string;
	/** How many the tag has, for the way to all of them. */
	total?: number;
}

let { tagName, total = 0 }: Props = $props();

let articles = $state<TagTrailArticle[]>([]);
let isLoading = $state(true);
let nextCursor = $state<string | null>(null);
let hasMore = $state(false);
let error = $state<string | null>(null);
let listEl = $state<HTMLElement | null>(null);

let lastTag: string | null = null;
let requestSeq = 0;

async function loadMoreArticles() {
	if (!nextCursor || isLoading) return;
	const cursor = nextCursor;
	const currentTag = tagName;
	const seq = ++requestSeq;
	isLoading = true;
	error = null;
	try {
		const transport = createClientTransport();
		const result = await fetchArticlesByTag(
			transport,
			currentTag,
			undefined,
			cursor,
			20,
		);
		if (seq !== requestSeq) return;
		articles = [...articles, ...result.articles];
		nextCursor = result.nextCursor;
		hasMore = result.hasMore;
	} catch (e) {
		if (seq !== requestSeq) return;
		error = "Could not load articles.";
	} finally {
		if (seq === requestSeq) {
			isLoading = false;
		}
	}
}

$effect(() => {
	if (tagName === lastTag) return;
	lastTag = tagName;
	articles = [];
	nextCursor = null;
	hasMore = false;
	void loadFirstPage();
});

async function loadFirstPage() {
	const seq = ++requestSeq;
	isLoading = true;
	error = null;
	try {
		const result = await fetchArticlesByTag(
			createClientTransport(),
			tagName,
			undefined,
			undefined,
			20,
		);
		if (seq !== requestSeq) return;
		articles = result.articles;
		nextCursor = result.nextCursor;
		hasMore = result.hasMore;
	} catch {
		if (seq === requestSeq) error = "Could not load articles.";
	} finally {
		if (seq === requestSeq) isLoading = false;
	}
}

// The button that asked goes with the last page, so the focus moves to what it brought.
async function askAgain(ask: () => Promise<void>) {
	const before = articles.length;
	await ask();
	await tick();
	if (document.activeElement !== document.body) return;
	const links = listEl?.querySelectorAll<HTMLElement>("a");
	links?.[Math.min(before, links.length - 1)]?.focus();
}

// An entry's feed row is the entry itself, so its "source" can be its own title again.
function sourceOf(article: TagTrailArticle): string | undefined {
	const name = article.feedTitle?.trim();
	if (name && name !== article.title.trim()) return name;
	return URL.parse(article.link)?.host;
}
</script>

<ul bind:this={listEl}>
	{#each articles as article (article.id)}
		<li>
			<a href={sanitizeHrefUrl(article.link) ?? "#"} target="_blank" rel="noopener noreferrer">
				<span class="t-row" lang={langOf(article.title)}>{article.title}</span>
				<span class="t-meta slate">
					{[sourceOf(article), formatDate(article.publishedAt)].filter(Boolean).join(" · ")}
				</span>
			</a>
		</li>
	{/each}
</ul>

{#if isLoading && articles.length === 0}
	<StateBlock state="loading" label="Loading articles" />
{:else if error}
	<Notice tone="bad">
		{error}
		{#snippet action()}
			<Button variant="quiet" onclick={() => void askAgain(nextCursor ? loadMoreArticles : loadFirstPage)}>
				Retry
			</Button>
		{/snippet}
	</Notice>
{:else if articles.length === 0}
	<StateBlock state="empty" title="No articles have this tag." />
{/if}

<div class="a-acts">
	{#if hasMore && !error && nextCursor}
		<Button
			variant="quiet"
			busy={isLoading}
			busyLabel="Loading…"
			onclick={() => void askAgain(loadMoreArticles)}
		>
			Load more
		</Button>
	{/if}
	{#if total > articles.length && articles.length > 0}
		<Button variant="quiet" href="/articles/by-tag?tag={encodeURIComponent(tagName)}">
			All {formatCount(total)}
		</Button>
	{/if}
</div>

<style>
	li {
		border-bottom: var(--rule-row) solid var(--surface-border);
	}

	a {
		display: grid;
		gap: var(--space-1);
		min-height: var(--target-min);
		padding: var(--space-3) 0;
		overflow-wrap: anywhere;
	}

	a:active {
		background: var(--surface-2);
	}

	@media (hover: hover) {
		a:hover {
			background: var(--surface-2);
		}
	}
</style>
