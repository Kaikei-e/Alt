<script lang="ts">
import { onDestroy, tick, untrack } from "svelte";
import {
	createClientTransport,
	fetchArticlesByTag,
	fetchRandomFeed,
	streamArticleTags,
	type TagTrailArticle,
	type TagTrailTag,
} from "#lib/connect/index.js";
import type { TagTrailHop } from "#lib/schema/tagTrail.js";
import Button from "#lib/ui/Button.svelte";
import { langOf } from "#lib/ui/format.js";
import Notice from "#lib/ui/Notice.svelte";
import ScreenHeader from "#lib/ui/ScreenHeader.svelte";
import StateBlock from "#lib/ui/StateBlock.svelte";
import { sanitizeHrefUrl } from "#lib/utils/urlSafety.js";
import TagArticleList from "./TagArticleList.svelte";
import TagTrailBreadcrumb from "./TagTrailBreadcrumb.svelte";

// Create transport for connect-rpc calls
const transport = createClientTransport();

interface FeedData {
	id: string;
	url: string;
	title?: string;
	description?: string;
	tags?: TagTrailTag[];
	latestArticleId?: string;
}

interface Props {
	initialFeed?: FeedData | null;
	/** Set when the server could not load a first article. */
	initialError?: string;
}

const { initialFeed = null, initialError }: Props = $props();

// One component serves both widths, so the trail survives a rotation.
let currentFeed = $state<FeedData | null>(untrack(() => initialFeed));
let feedTags = $state<TagTrailTag[]>(untrack(() => initialFeed?.tags ?? []));
let isLoadingFeedTags = $state(false);
let isLoadingFeed = $state(false);
let refreshError = $state<string | null>(null);
let feedTagsError = $state<string | null>(null);
let selectedTag = $state<TagTrailTag | null>(null);
let articles = $state<TagTrailArticle[]>([]);
let isLoadingArticles = $state(false);
let hasMoreArticles = $state(false);
let nextCursor = $state<string | undefined>(undefined);
let hops = $state<TagTrailHop[]>([]);
let articleTagsCache = $state<Map<string, TagTrailTag[]>>(new Map());
let loadingArticleTags = $state<Set<string>>(new Set());
let lastProcessedFeedId = $state<string | null>(null);
let articlesHeading = $state<HTMLElement | null>(null);
let originHeading = $state<HTMLElement | null>(null);

const initialFeedValue = $derived(initialFeed);

$effect(() => {
	if (currentFeed === null && initialFeedValue) {
		currentFeed = initialFeedValue;
	}
});

let feedTagsTimeoutId: ReturnType<typeof setTimeout> | null = null;
let articlesError = $state<string | null>(null);
let articlesRequestId = 0;

// Articles whose tags failed to load; kept out of the cache so they can be loaded again
let failedArticleTags = $state<Set<string>>(new Set());

// Track active streaming abort controllers for cleanup
let activeStreamControllers: Map<string, AbortController> = new Map();

// Cleanup on component destroy
onDestroy(() => {
	for (const controller of activeStreamControllers.values()) {
		controller.abort();
	}
	activeStreamControllers = new Map();
	if (feedTagsTimeoutId) {
		clearTimeout(feedTagsTimeoutId);
		feedTagsTimeoutId = null;
	}
});

// Derived state
const sanitizedArticles = $derived(
	articles.map((article) => ({
		...article,
		link: sanitizeHrefUrl(article.link) as string,
	})),
);

// Set tags from currentFeed when it changes (ADR-173: tags come from fetchRandomFeed response)
$effect(() => {
	if (currentFeed) {
		if (currentFeed.id === untrack(() => lastProcessedFeedId)) {
			return;
		}
		lastProcessedFeedId = currentFeed.id;
		if (currentFeed.tags && currentFeed.tags.length > 0) {
			// Tags available from backend (existing article had tags)
			feedTags = currentFeed.tags;
			isLoadingFeedTags = false;
		} else if (currentFeed.latestArticleId) {
			// Tags not included but we have article ID — stream tags directly
			isLoadingFeedTags = true;
			const articleId = currentFeed.latestArticleId;
			untrack(() => streamFeedTags(articleId));
		} else {
			// No tags and no article ID — nothing to load
			feedTags = [];
			isLoadingFeedTags = false;
		}
	}
});

/**
 * Stream tags for a feed's latest article using its article ID directly.
 * Avoids the FetchArticleContent roundtrip that returned unnecessary HTML.
 */
function streamFeedTags(articleId: string) {
	feedTagsError = null;

	if (feedTagsTimeoutId) {
		clearTimeout(feedTagsTimeoutId);
		feedTagsTimeoutId = null;
	}

	feedTagsTimeoutId = setTimeout(() => {
		if (isLoadingFeedTags) {
			feedTagsError = "Could not load tags: generation timed out.";
			isLoadingFeedTags = false;
			const ctrl = activeStreamControllers.get(articleId);
			if (ctrl) {
				ctrl.abort();
				activeStreamControllers.delete(articleId);
				activeStreamControllers = new Map(activeStreamControllers);
			}
		}
	}, 45000);

	const controller = streamArticleTags(
		transport,
		articleId,
		(event) => {
			if (event.eventType === "cached" || event.eventType === "completed") {
				feedTags = event.tags;
				isLoadingFeedTags = false;
				feedTagsError = null;
				if (feedTagsTimeoutId) {
					clearTimeout(feedTagsTimeoutId);
					feedTagsTimeoutId = null;
				}
			} else if (event.eventType === "error") {
				console.error("Failed to load feed tags:", event.message);
				feedTagsError = "Could not load tags.";
				isLoadingFeedTags = false;
				if (feedTagsTimeoutId) {
					clearTimeout(feedTagsTimeoutId);
					feedTagsTimeoutId = null;
				}
			}
		},
		(error) => {
			console.error("Failed to stream feed tags:", error);
			feedTagsError = "Could not load tags.";
			isLoadingFeedTags = false;
			if (feedTagsTimeoutId) {
				clearTimeout(feedTagsTimeoutId);
				feedTagsTimeoutId = null;
			}
		},
	);
	activeStreamControllers = new Map([
		...activeStreamControllers,
		[articleId, controller],
	]);
}

// Load tags when articles are loaded
$effect(() => {
	if (articles.length > 0) {
		for (const article of articles) {
			if (
				!untrack(() => articleTagsCache.has(article.id)) &&
				!untrack(() => loadingArticleTags.has(article.id)) &&
				!untrack(() => failedArticleTags.has(article.id))
			) {
				loadArticleTags(article.id);
			}
		}
	}
});

/**
 * Loads article tags using Connect-RPC Server Streaming.
 * This provides real-time feedback for tag generation progress.
 */
function loadArticleTags(articleId: string) {
	if (loadingArticleTags.has(articleId)) return;
	if (articleTagsCache.has(articleId)) return;

	// Mark as loading
	loadingArticleTags = new Set([...loadingArticleTags, articleId]);

	// Start streaming
	const controller = streamArticleTags(
		transport,
		articleId,
		(event) => {
			switch (event.eventType) {
				case "cached":
				case "completed": {
					// Update cache with received tags
					articleTagsCache = new Map([
						...articleTagsCache,
						[articleId, event.tags],
					]);
					// Remove from loading state
					const newLoadingSet = new Set(loadingArticleTags);
					newLoadingSet.delete(articleId);
					loadingArticleTags = newLoadingSet;
					// Remove controller from active list
					activeStreamControllers.delete(articleId);
					break;
				}
				case "generating":
					// Keep loading state - tags are being generated
					break;
				case "error": {
					console.error("Failed to load article tags:", event.message);
					failedArticleTags = new Set([...failedArticleTags, articleId]);
					const newLoadingSetErr = new Set(loadingArticleTags);
					newLoadingSetErr.delete(articleId);
					loadingArticleTags = newLoadingSetErr;
					activeStreamControllers.delete(articleId);
					break;
				}
			}
		},
		(error) => {
			console.error("Tag stream error:", error);
			failedArticleTags = new Set([...failedArticleTags, articleId]);
			const newLoadingSetErr = new Set(loadingArticleTags);
			newLoadingSetErr.delete(articleId);
			loadingArticleTags = newLoadingSetErr;
			activeStreamControllers.delete(articleId);
		},
	);

	// Track controller for cleanup
	activeStreamControllers = new Map([
		...activeStreamControllers,
		[articleId, controller],
	]);
}

function retryArticleTags(articleId: string) {
	const remaining = new Set(failedArticleTags);
	remaining.delete(articleId);
	failedArticleTags = remaining;
	loadArticleTags(articleId);
}

function getArticleTags(articleId: string): TagTrailTag[] {
	return articleTagsCache.get(articleId) ?? [];
}

async function handleRefresh() {
	// A second answer would wipe whatever was picked after the first.
	if (isLoadingFeed) return;
	isLoadingFeed = true;
	try {
		const feed = await fetchRandomFeed(transport);
		refreshError = null;
		// Cleared only now: the previous feed's tags can still fail while this one is fetched
		feedTagsError = null;
		if (feedTagsTimeoutId) {
			clearTimeout(feedTagsTimeoutId);
			feedTagsTimeoutId = null;
		}
		lastProcessedFeedId = null;
		// ADR-173: tags are now included in the fetchRandomFeed response
		currentFeed = feed;
		feedTags = feed.tags ?? [];
		selectedTag = null;
		articles = [];
		hops = [];
		articlesRequestId += 1;
		isLoadingArticles = false;
		articlesError = null;
		// Abort all active tag streams and clear cache
		for (const controller of activeStreamControllers.values()) {
			controller.abort();
		}
		activeStreamControllers = new Map();
		articleTagsCache = new Map();
		loadingArticleTags = new Set();
		failedArticleTags = new Set();
		await tick();
		// The button that asked may be gone with what it stood in.
		if (document.activeElement === document.body) originHeading?.focus();
	} catch (error) {
		console.error("Failed to get random feed:", error);
		refreshError = "Could not load another article.";
	} finally {
		isLoadingFeed = false;
	}
}

async function handleTagClick(tag: TagTrailTag) {
	selectedTag = tag;
	articles = [];
	nextCursor = undefined;
	hasMoreArticles = false;
	articlesError = null;

	// Add to breadcrumb trail
	if (hops.length === 0 && currentFeed) {
		hops = [
			{
				type: "feed",
				id: currentFeed.id,
				name: currentFeed.title || "Article",
			},
			{ type: "tag", id: tag.id, name: tag.name },
		];
	} else {
		hops = [...hops, { type: "tag", id: tag.id, name: tag.name }];
	}

	void focusHeading();
	// Use tag name for cross-feed article discovery
	await loadArticles(tag.name);
}

async function focusHeading() {
	await tick();
	(selectedTag ? articlesHeading : originHeading)?.focus();
}

async function loadArticles(tagName: string) {
	const requestId = ++articlesRequestId;
	articlesError = null;
	isLoadingArticles = true;
	try {
		// Use tag name for cross-feed discovery via connect-rpc
		const response = await fetchArticlesByTag(
			transport,
			tagName,
			undefined,
			nextCursor ?? undefined,
		);
		if (requestId !== articlesRequestId || selectedTag?.name !== tagName) {
			return;
		}
		articles = [...articles, ...response.articles];
		nextCursor = response.nextCursor ?? undefined;
		hasMoreArticles = response.hasMore;
	} catch (error) {
		if (requestId !== articlesRequestId || selectedTag?.name !== tagName) {
			return;
		}
		console.error("Failed to load articles:", error);
		articlesError = "Could not load articles.";
	} finally {
		if (requestId === articlesRequestId) {
			isLoadingArticles = false;
		}
	}
}

function handleRetryArticles() {
	if (selectedTag) {
		void loadArticles(selectedTag.name);
	}
}

function handleLoadMore() {
	if (selectedTag && nextCursor) {
		void loadArticles(selectedTag.name);
	}
}

function handleHopClick(index: number) {
	if (index === -1) {
		// Go back to start
		selectedTag = null;
		articles = [];
		hops = [];
		articlesRequestId += 1;
		isLoadingArticles = false;
		articlesError = null;
		// Abort all active tag streams and clear cache
		for (const controller of activeStreamControllers.values()) {
			controller.abort();
		}
		activeStreamControllers = new Map();
		articleTagsCache = new Map();
		loadingArticleTags = new Set();
		failedArticleTags = new Set();
	} else if (index < hops.length - 1) {
		// Go back to a previous hop
		const targetHop = hops[index];
		if (!targetHop) return;
		hops = hops.slice(0, index + 1);

		if (targetHop.type === "feed") {
			selectedTag = null;
			articles = [];
			articlesRequestId += 1;
			isLoadingArticles = false;
			articlesError = null;
		} else {
			selectedTag = { id: targetHop.id, name: targetHop.name };
			articles = [];
			nextCursor = undefined;
			hasMoreArticles = false;
			articlesError = null;
			// Use tag name for cross-feed article discovery
			void loadArticles(targetHop.name);
		}
	}
}

function handleCrumb(index: number) {
	handleHopClick(index);
	void focusHeading();
}
</script>

<div class="a-page" data-role="tag-trail-screen">
	<ScreenHeader title="Tag Trail">
		{#snippet action()}
			<Button variant="quiet" busy={isLoadingFeed} busyLabel="Finding…" onclick={handleRefresh}>
				Another article
			</Button>
		{/snippet}
	</ScreenHeader>

	{#if refreshError && currentFeed}
		<Notice tone="bad">
			{refreshError} What is shown is still here.
			{#snippet action()}
				<Button variant="quiet" busy={isLoadingFeed} onclick={handleRefresh}>Retry</Button>
			{/snippet}
		</Notice>
	{/if}

	{#if !currentFeed}
		{#if initialError || refreshError}
			<StateBlock
				state="error"
				title="Could not load an article to start from."
				text="Your subscriptions are unchanged."
				busy={isLoadingFeed}
				onretry={handleRefresh}
			>
				{#snippet actions()}
					<Button variant="quiet" href="/settings/feeds">Manage feeds</Button>
				{/snippet}
			</StateBlock>
		{:else}
			<StateBlock
				state="empty"
				title="No subscriptions yet."
				text="Add a feed and the trail starts from it."
			>
				{#snippet actions()}
					<Button href="/settings/feeds">Manage feeds</Button>
				{/snippet}
			</StateBlock>
		{/if}
	{:else}
		{@const feedTitle = currentFeed.title || currentFeed.url}
		{@const feedHref = sanitizeHrefUrl(currentFeed.url)}
		<div class="layout" class:is-following={selectedTag !== null}>
			<div class="trail">
				{#if hops.length > 0}
					<TagTrailBreadcrumb {hops} onHopClick={handleCrumb} />
				{/if}
				{#if selectedTag}
					<TagArticleList
						bind:heading={articlesHeading}
						articles={sanitizedArticles}
						isLoading={isLoadingArticles}
						hasMore={hasMoreArticles}
						error={articlesError}
						selectedTagName={selectedTag.name}
						onTagClick={handleTagClick}
						onLoadMore={handleLoadMore}
						onRetry={handleRetryArticles}
						{getArticleTags}
						{loadingArticleTags}
						{failedArticleTags}
						onRetryArticleTags={retryArticleTags}
					/>
				{:else}
					<p class="t-body slate hint">Pick a tag to see its articles from all your feeds.</p>
				{/if}
			</div>

			<aside class="origin" data-testid="random-feed-card">
				<h2 class="t-section" tabindex="-1" bind:this={originHeading}>You started from</h2>
				<p class="t-row feed-title" lang={langOf(feedTitle)}>{feedTitle}</p>
				{#if currentFeed.description}
					<p class="t-body feed-desc" lang={langOf(currentFeed.description)}>
						{currentFeed.description}
					</p>
				{/if}
				<div class="a-acts">
					{#if feedHref}
						<Button variant="quiet" href={feedHref} target="_blank" rel="noopener noreferrer">
							Open original
						</Button>
					{/if}
					{#if selectedTag}
						<span class="all">
							<Button variant="quiet" onclick={() => handleCrumb(-1)}>All its tags</Button>
						</span>
					{/if}
				</div>

				<div class="tags">
					<h3 class="t-section">Its tags</h3>
					{#if feedTagsError}
						<Notice tone="bad">
							{feedTagsError}
							{#snippet action()}
								<Button variant="quiet" busy={isLoadingFeed} onclick={handleRefresh}>Try another</Button>
							{/snippet}
						</Notice>
					{:else if isLoadingFeedTags}
						<StateBlock state="loading" label="Generating tags" />
					{:else if feedTags.length === 0}
						<p class="t-body slate">No tags available</p>
					{:else}
						<ul>
							{#each feedTags as tag (tag.id)}
								<li>
									<button
										type="button"
										class="t-ui tag"
										aria-current={selectedTag?.id === tag.id || undefined}
										onclick={() => handleTagClick(tag)}
									>
										{tag.name}
									</button>
								</li>
							{/each}
						</ul>
					{/if}
				</div>
			</aside>
		</div>
	{/if}
</div>

<style>
	.layout {
		display: grid;
		gap: var(--space-5);
		margin-top: var(--space-3);
	}

	.trail,
	.origin {
		min-width: 0;
	}

	.hint {
		display: none;
	}

	/* A phone reads the trail first and keeps where it began underneath. */
	.origin {
		order: -1;
	}

	.is-following .origin {
		order: 1;
		padding-top: var(--space-4);
		border-top: var(--rule-control) solid var(--alt-charcoal);
	}

	.is-following .tags {
		display: none;
	}

	.origin > * + * {
		margin-top: var(--space-2);
	}

	.feed-title,
	.feed-desc {
		overflow-wrap: anywhere;
	}

	/* The whole article body arrives here, and the tags have to stay in reach. */
	.feed-desc {
		display: -webkit-box;
		overflow: hidden;
		line-clamp: 2;
		-webkit-line-clamp: 2;
		-webkit-box-orient: vertical;
	}

	.tags {
		padding-top: var(--space-3);
	}

	li {
		border-bottom: var(--rule-row) solid var(--surface-border);
	}

	.tag {
		width: 100%;
		min-height: var(--target-min);
		text-align: left;
		font-weight: 700;
		overflow-wrap: anywhere;
		cursor: pointer;
	}

	.tag:active,
	.tag[aria-current] {
		background: var(--surface-2);
	}

	@media (hover: hover) {
		.tag:hover {
			background: var(--surface-2);
		}
	}

	@media (width >= 64rem) {
		.layout {
			grid-template-columns: minmax(0, 1fr) minmax(0, 2fr);
			gap: var(--space-7);
		}

		.origin,
		.is-following .origin {
			order: -1;
			padding-top: 0;
			border-top: 0;
		}

		.tags {
			margin-top: var(--space-5);
			border-top: var(--rule-control) solid var(--alt-charcoal);
		}

		.is-following .tags {
			display: block;
		}

		.hint {
			display: block;
		}

		.all {
			display: none;
		}
	}
</style>
