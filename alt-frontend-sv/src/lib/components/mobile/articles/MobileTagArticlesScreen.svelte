<script lang="ts">
import { ArrowLeft, Loader2, SquareArrowOutUpRight, Tag } from "@lucide/svelte";
import { onMount } from "svelte";
import {
	createClientTransport,
	fetchArticlesByTag,
	type TagTrailArticle,
} from "#lib/connect/index.js";
import LoadFailed from "#lib/lists/LoadFailed.svelte";
import { tagTrailArticleToReaderItem } from "#lib/reader/mappers.js";
import { openReaderOverlay } from "#lib/reader/reader-overlay.svelte.js";
import { ReadingSurface } from "#lib/reading/instrumentation.js";
import { sanitizeHrefUrl } from "#lib/utils/urlSafety.js";
import { browser } from "$app/env";

interface Props {
	tagName: string;
	articles?: TagTrailArticle[];
	isLoading?: boolean;
	error?: string | null;
	hasMore?: boolean;
	isLoadingMore?: boolean;
	moreFailed: boolean;
	onLoadMore?: () => Promise<void> | void;
	/** Asks for the first page again. */
	onRetry: () => void;
}

const {
	tagName,
	articles: externalArticles,
	isLoading: externalIsLoading,
	error: externalError,
	hasMore: externalHasMore,
	isLoadingMore: externalIsLoadingMore,
	moreFailed,
	onLoadMore,
	onRetry,
}: Props = $props();

let internalArticles = $state<TagTrailArticle[]>([]);
let internalIsLoading = $state(true);
let internalError = $state<string | null>(null);
let nextCursor = $state<string | null>(null);
let internalHasMore = $state(false);
let internalIsLoadingMore = $state(false);

const isControlled = $derived(onLoadMore !== undefined);
const articles = $derived(
	isControlled ? (externalArticles ?? []) : internalArticles,
);
const isLoading = $derived(
	isControlled ? (externalIsLoading ?? false) : internalIsLoading,
);
const error = $derived(isControlled ? (externalError ?? null) : internalError);
const hasMore = $derived(
	isControlled ? (externalHasMore ?? false) : internalHasMore,
);
const isLoadingMore = $derived(
	isControlled ? (externalIsLoadingMore ?? false) : internalIsLoadingMore,
);

async function loadArticles(cursor?: string) {
	if (!browser) return;
	try {
		const transport = createClientTransport();
		const result = await fetchArticlesByTag(
			transport,
			tagName,
			undefined,
			cursor ?? undefined,
			20,
		);
		if (cursor) {
			internalArticles = [...internalArticles, ...result.articles];
		} else {
			internalArticles = result.articles;
		}
		nextCursor = result.nextCursor;
		internalHasMore = result.hasMore;
	} catch (e) {
		internalError = e instanceof Error ? e.message : "Failed to load articles";
	}
}

async function loadMore() {
	if (onLoadMore) {
		await onLoadMore();
		return;
	}
	if (!nextCursor || internalIsLoadingMore) return;
	internalIsLoadingMore = true;
	await loadArticles(nextCursor);
	internalIsLoadingMore = false;
}

onMount(async () => {
	if (isControlled) return;
	await loadArticles();
	internalIsLoading = false;
});

function formatDate(dateStr: string): string {
	const date = new Date(dateStr);
	return date.toLocaleDateString(undefined, { month: "short", day: "numeric" });
}

function handleOpenArticle(index: number) {
	openReaderOverlay({
		surface: ReadingSurface.OTHER,
		items: articles.map(tagTrailArticleToReaderItem),
		currentIndex: index,
	});
}
</script>

<div class="flex flex-col h-full" style="background: var(--app-bg);">
	<header class="flex items-center gap-3 px-4 py-3 border-b" style="border-color: var(--surface-border);">
		<a href="/today" class="p-1">
			<ArrowLeft size={20} style="color: var(--text-primary);" />
		</a>
		<div class="flex items-center gap-2">
			<Tag size={16} style="color: var(--alt-primary);" />
			<h1 class="text-base font-semibold" style="color: var(--text-primary);">
				{tagName}
			</h1>
		</div>
	</header>

	<div class="flex-1 overflow-y-auto px-4 py-4">
		{#if isLoading}
			<div class="flex justify-center py-8">
				<Loader2 size={24} class="animate-spin" style="color: var(--alt-primary);" />
			</div>
		{:else if error}
			<LoadFailed message={error} {onRetry} />
		{:else if articles.length === 0}
			<div class="text-center py-8" data-testid="empty-state">
				<p class="text-sm" style="color: var(--text-secondary);">No articles found with this tag.</p>
			</div>
		{:else}
			<div class="flex flex-col gap-3" data-testid="article-list">
				{#each articles as article, i (article.id)}
					<div
						class="p-3 rounded-xl border"
						style="background: var(--surface-bg); border-color: var(--surface-border);"
						data-testid="tag-article-{article.id}"
					>
						<div class="flex items-start gap-2">
							<SquareArrowOutUpRight size={14} class="mt-0.5 flex-shrink-0" style="color: var(--alt-primary);" />
							<div class="flex-1 min-w-0">
								<a
									href={sanitizeHrefUrl(article.link)}
									target="_blank"
									rel="noopener noreferrer"
									class="text-base font-semibold hover:underline leading-snug line-clamp-2"
									style="color: var(--text-primary);"
								>
									{article.title}
								</a>
								<div class="flex items-center justify-between gap-2 mt-1">
									<div class="flex items-center gap-2 min-w-0">
										{#if article.feedTitle}
											<span class="text-xs truncate" style="color: var(--text-secondary);">{article.feedTitle}</span>
											<span style="color: var(--text-secondary);">·</span>
										{/if}
										<span class="text-xs" style="color: var(--text-secondary);">{formatDate(article.publishedAt)}</span>
									</div>
									{#if sanitizeHrefUrl(article.link)}
										<button
											type="button"
											onclick={() => handleOpenArticle(i)}
											class="text-xs font-semibold uppercase tracking-wider px-2.5 py-1 border min-h-[36px] shrink-0"
											style="color: var(--text-primary); border-color: var(--surface-border);"
											aria-label="Show details for {article.title}"
										>
											Details
										</button>
									{/if}
								</div>
							</div>
						</div>
					</div>
				{/each}
			</div>

			{#if moreFailed}
				<LoadFailed onRetry={loadMore} />
			{:else if hasMore}
				<button
					type="button"
					class="w-full py-3 text-sm font-medium rounded-xl mt-4 min-h-[44px] transition-all active:scale-95"
					style="background: var(--muted); color: var(--text-primary);"
					onclick={loadMore}
					disabled={isLoadingMore}
				>
					{#if isLoadingMore}
						Loading...
					{:else}
						Load more
					{/if}
				</button>
			{/if}
		{/if}
	</div>
</div>
