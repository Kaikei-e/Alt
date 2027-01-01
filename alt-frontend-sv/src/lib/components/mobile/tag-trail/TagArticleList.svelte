<script lang="ts">
import { tagTrailArticleToReaderItem } from "#lib/reader/mappers.js";
import { openReaderOverlay } from "#lib/reader/reader-overlay.svelte.js";
import { ReadingSurface } from "#lib/reading/instrumentation.js";
import type { TagTrailArticle, TagTrailTag } from "#lib/schema/tagTrail.js";
import ArticleRow from "#lib/ui/ArticleRow.svelte";
import Button from "#lib/ui/Button.svelte";
import { formatDate, langOf, pluralize } from "#lib/ui/format.js";
import Notice from "#lib/ui/Notice.svelte";
import StateBlock from "#lib/ui/StateBlock.svelte";
import { sanitizeHrefUrl } from "#lib/utils/urlSafety.js";

interface Props {
	articles: TagTrailArticle[];
	isLoading: boolean;
	hasMore: boolean;
	error?: string | null;
	selectedTagName: string;
	/** Takes the focus when the reader moves along the trail. */
	heading?: HTMLElement | null;
	onTagClick: (tag: TagTrailTag) => void;
	onLoadMore: () => Promise<void> | void;
	onRetry: () => void;
	getArticleTags: (articleId: string) => TagTrailTag[];
	loadingArticleTags: Set<string>;
	failedArticleTags: Set<string>;
	onRetryArticleTags: (articleId: string) => void;
}

let {
	articles,
	isLoading,
	hasMore,
	error = null,
	selectedTagName,
	heading = $bindable(null),
	onTagClick,
	onLoadMore,
	onRetry,
	getArticleTags,
	loadingArticleTags,
	failedArticleTags,
	onRetryArticleTags,
}: Props = $props();

let listEl = $state<HTMLElement | null>(null);

// The server gives no total, so one is claimed only when every page is here.
const title = $derived(
	!hasMore && !isLoading && !error && articles.length > 0
		? `${pluralize(articles.length, "article")} tagged ${selectedTagName}`
		: `Articles tagged ${selectedTagName}`,
);

// A plain click opens the reader; a modified one keeps the link's own way.
function openArticle(event: MouseEvent, index: number) {
	if (event.metaKey || event.ctrlKey || event.shiftKey) return;
	event.preventDefault();
	openReaderOverlay({
		surface: ReadingSurface.OTHER,
		items: articles.map(tagTrailArticleToReaderItem),
		currentIndex: index,
	});
}

// An entry's feed row is the entry itself, so its "source" can be its own title again.
function sourceOf(article: TagTrailArticle, href: string | undefined) {
	const name = article.feedTitle?.trim();
	if (name && name !== article.title.trim()) return name;
	return href ? URL.parse(href)?.host : undefined;
}

function retryTags(event: MouseEvent, articleId: string) {
	// The notice goes as soon as the retry starts, so the focus leaves it first.
	const row = (event.currentTarget as HTMLElement).closest("li");
	(row?.querySelector<HTMLElement>(".a-row") ?? heading)?.focus();
	onRetryArticleTags(articleId);
}

// The last page takes Load more away, and the focus with it.
let pressedFrom = $state<number | null>(null);
$effect(() => {
	if (pressedFrom === null || isLoading) return;
	const from = pressedFrom;
	pressedFrom = null;
	if (hasMore || document.activeElement !== document.body) return;
	const rows = listEl?.querySelectorAll<HTMLElement>(".a-row");
	(rows?.[Math.min(from, rows.length - 1)] ?? heading)?.focus();
});

function retry() {
	heading?.focus();
	onRetry();
}
</script>

<section class="wide" data-testid="tag-article-list" bind:this={listEl}>
	<h2 class="t-section" tabindex="-1" bind:this={heading}>{title}</h2>

	<ul>
		{#each articles as article, i (article.id)}
			{@const href = sanitizeHrefUrl(article.link) || undefined}
			<li data-testid="tag-article-{article.id}">
				{#if href}
					<ArticleRow
						{href}
						target="_blank"
						rel="noopener noreferrer"
						title={article.title}
						source={sourceOf(article, href)}
						side={formatDate(article.publishedAt)}
						onclick={(event) => openArticle(event, i)}
					/>
				{:else}
					<div class="unlinked">
						<p class="t-row" lang={langOf(article.title)}>{article.title}</p>
						<p class="t-meta slate">
							{[sourceOf(article, href), formatDate(article.publishedAt)].filter(Boolean).join(" · ")}
						</p>
					</div>
				{/if}

				{#if loadingArticleTags.has(article.id)}
					<p class="t-meta slate">Loading tags…</p>
				{:else if failedArticleTags.has(article.id)}
					<Notice tone="bad">
						Could not load tags.
						{#snippet action()}
							<Button variant="quiet" onclick={(event) => retryTags(event, article.id)}>Retry</Button>
						{/snippet}
					</Notice>
				{:else if getArticleTags(article.id).length > 0}
					<div class="a-acts" data-testid="tag-chip-list">
						{#each getArticleTags(article.id) as tag (tag.id)}
							<Button variant="quiet" data-testid="tag-chip-{tag.id}" onclick={() => onTagClick(tag)}>
								{tag.name}
							</Button>
						{/each}
					</div>
				{:else}
					<p class="t-meta slate">No tags</p>
				{/if}
			</li>
		{/each}
	</ul>

	{#if isLoading}
		<StateBlock state="loading" label="Loading articles" />
	{:else if error}
		<Notice tone="bad">
			{error}
			{#if articles.length > 0}What is shown is still here.{/if}
			{#snippet action()}
				<Button variant="quiet" onclick={retry}>Retry</Button>
			{/snippet}
		</Notice>
	{:else if articles.length === 0}
		<StateBlock state="empty" title="No articles have this tag." />
	{/if}

	{#if hasMore && !error && articles.length > 0}
		<div class="more">
			<Button
				variant="secondary"
				busy={isLoading}
				busyLabel="Loading…"
				onclick={() => {
					pressedFrom = articles.length;
					void onLoadMore();
				}}
			>
				Load more
			</Button>
		</div>
	{/if}
</section>

<style>
	section {
		padding-top: var(--space-3);
	}

	li {
		padding-bottom: var(--space-2);
		border-bottom: var(--rule-row) solid var(--surface-border);
	}

	li > :global(.a-row) {
		border-bottom: 0;
	}

	.unlinked {
		padding: var(--space-3) 0;
		overflow-wrap: anywhere;
	}

	.more {
		display: flex;
		justify-content: center;
		margin-top: var(--space-5);
	}
</style>
