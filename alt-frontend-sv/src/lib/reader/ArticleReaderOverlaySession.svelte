<script lang="ts">
import ChevronLeft from "@lucide/svelte/icons/chevron-left";
import { onDestroy } from "svelte";
import { MediaQuery } from "svelte/reactivity";
import { readTodayQueue } from "#lib/reading/read-today-queue.svelte.js";
import { ReadingSurface } from "#lib/reading/reading-events.js";
import Button from "#lib/ui/Button.svelte";
import { formatMinutes, formatTimeLeft } from "#lib/ui/format.js";
import { articlePrefetcher } from "#lib/utils/articlePrefetcher.js";
import ArticleConnections from "./ArticleConnections.svelte";
import ArticleReaderActions from "./ArticleReaderActions.svelte";
import ArticleReaderBody from "./ArticleReaderBody.svelte";
import { createArticleReader } from "./createArticleReader.svelte.js";
import { requestHeadingFocus } from "./heading-focus.js";
import {
	closeReaderOverlay,
	getReaderOverlaySession,
	navigateReaderOverlay,
	updateReaderOverlayArticleId,
} from "./reader-overlay.svelte.js";
import type { ReaderOverlayRouteState } from "./types.js";

interface Props {
	overlayState: ReaderOverlayRouteState;
}

const { overlayState }: Props = $props();

// The second half of a double press lands on the article the first one opened.
const DOUBLE_PRESS_MS = 500;

const session = $derived(getReaderOverlaySession(overlayState.sessionId));
const items = $derived(session?.items ?? [overlayState.article]);
const hasPrevious = $derived(overlayState.currentIndex > 0);
const hasNext = $derived(
	overlayState.currentIndex >= 0 &&
		overlayState.currentIndex < items.length - 1,
);

let scrollEl = $state<HTMLDivElement | null>(null);
let lastScrollUrl: string | null = null;
const railQuery = new MediaQuery("(min-width: 64rem)", false);
const hasRail = $derived(railQuery.current);

const PLACES: Partial<Record<ReadingSurface, string>> = {
	[ReadingSurface.GALLERY]: "Gallery",
	[ReadingSurface.SWIPE]: "Swipe",
	[ReadingSurface.TODAY_QUEUE]: "Today",
	[ReadingSurface.TODAY_REVISIT]: "Today",
	[ReadingSurface.TAKEAWAY_INDEX]: "Takeaways",
	[ReadingSurface.THEME_PAGE]: "Themes",
};
const place = $derived(PLACES[overlayState.surface]);

const reader = createArticleReader({
	getArticleId: () => overlayState.article.articleId,
	getUrl: () => overlayState.article.url,
	getTitle: () => overlayState.article.title,
	getInitialSummary: () => overlayState.article.initialSummary,
	getSurface: () => overlayState.surface,
	getScrollContainer: () => scrollEl,
	onArticleIdResolved: (articleId, url) => {
		updateReaderOverlayArticleId(articleId, url);
	},
	getOnArticlesRead: () => session?.onArticlesRead,
});

// Reset overlay scroll position when navigating to another article.
$effect(() => {
	const currentUrl = overlayState.article.url;
	if (currentUrl !== lastScrollUrl) {
		lastScrollUrl = currentUrl;
		if (scrollEl) {
			scrollEl.scrollTop = 0;
		}
	}
});

// Lock background page scroll while overlay is open.
$effect(() => {
	const originalOverflow = document.body.style.overflow;
	document.body.style.overflow = "hidden";
	return () => {
		document.body.style.overflow = originalOverflow;
	};
});

// Prefetch the next 2 articles from the surrounding list context.
$effect(() => {
	const currentIndex = overlayState.currentIndex;
	if (currentIndex < 0 || items.length <= 1) return;
	articlePrefetcher.triggerPrefetch(
		items.map((item) => ({ normalizedUrl: item.url })),
		currentIndex,
		2,
	);
});

onDestroy(() => {
	if (overlayState.surface !== ReadingSurface.SWIPE) {
		articlePrefetcher.triggerPrefetch([], -1, 0);
	}
});

function step(to: number) {
	// At either end the button pressed is disabled, so the new title takes the focus.
	if (to === 0 || to === items.length - 1) requestHeadingFocus();
	navigateReaderOverlay(to);
}

function handlePrevious() {
	if (hasPrevious) step(overlayState.currentIndex - 1);
}

function handleNext() {
	if (hasNext) step(overlayState.currentIndex + 1);
}

const nextArticle = $derived.by(() => {
	const item = hasNext ? items[overlayState.currentIndex + 1] : undefined;
	if (!item) return null;
	const queued = readTodayQueue.items.find(
		(q) => q.articleId === item.articleId || q.url === item.url,
	);
	return {
		heading: queued ? "Next in Read today" : "Next article",
		title: item.title ?? item.url,
		meta: [URL.parse(item.url)?.host, formatTimeLeft(queued?.expiresAt)]
			.filter(Boolean)
			.join(" · "),
		onread: () => {
			requestHeadingFocus();
			handleNext();
		},
	};
});

const markAsRead = $derived(
	session?.onMarkAsRead ? () => void handleMarkAsRead() : undefined,
);

const position = $derived(
	[
		items.length > 1 && overlayState.currentIndex >= 0
			? `${overlayState.currentIndex + 1} of ${items.length}`
			: "",
		reader.readingTimeMinutes ? formatMinutes(reader.readingTimeMinutes) : "",
	].filter(Boolean),
);

function handleKeydown(event: KeyboardEvent) {
	if (event.defaultPrevented) return;
	const target = event.target as HTMLElement | null;
	if (
		target &&
		(target.tagName === "INPUT" ||
			target.tagName === "TEXTAREA" ||
			target.isContentEditable)
	) {
		return;
	}
	if (event.ctrlKey || event.metaKey || event.altKey || event.shiftKey) return;
	if (event.key === "Escape") {
		event.preventDefault();
		closeReaderOverlay();
	} else if (event.key === "ArrowLeft" && hasPrevious) {
		event.preventDefault();
		handlePrevious();
	} else if (event.key === "ArrowRight" && hasNext) {
		event.preventDefault();
		handleNext();
	}
}

async function handleMarkAsRead() {
	if (!session?.onMarkAsRead) return;
	const sinceAdvance = performance.now() - (session.advancedAt ?? -Infinity);
	if (sinceAdvance < DOUBLE_PRESS_MS) return;
	await session.onMarkAsRead(overlayState.article);
}
</script>

<svelte:window onkeydown={handleKeydown} />

<div
	class="reader-overlay"
	role="dialog"
	aria-modal="true"
	aria-label={reader.mastheadTitle}
	data-testid="reader-overlay"
>
	<header class="a-back overlay-bar">
		<button
			type="button"
			class="a-back__to"
			aria-label={place ? `Back to ${place}` : undefined}
			data-testid="reader-overlay-close"
			onclick={closeReaderOverlay}
		>
			<ChevronLeft size={20} strokeWidth={1.8} aria-hidden="true" />{place ?? "Back"}
		</button>

		<div class="place">
			{#if items.length > 1}
				<Button
					variant="quiet"
					aria-label="Previous article"
					data-testid="reader-prev-button"
					onclick={handlePrevious}
					disabled={!hasPrevious}
				>
					Previous
				</Button>
			{/if}
			{#if position.length > 0}
				<span class="t-meta slate count">
					{position[0]}{#if position[1]}<span class:minutes={items.length > 1}>{` · ${position[1]}`}</span>{/if}
				</span>
			{/if}
			{#if items.length > 1}
				<Button
					variant="quiet"
					aria-label="Next article"
					data-testid="reader-next-button"
					onclick={handleNext}
					disabled={!hasNext}
				>
					Next
				</Button>
			{/if}
			<ArticleReaderActions
				{reader}
				part="bar"
				{hasRail}
				onMarkAsRead={markAsRead}
				isMarkingAsRead={session?.isMarkingAsRead?.() ?? false}
			/>
		</div>
	</header>

	<div
		class="overlay-body"
		bind:this={scrollEl}
		data-testid="reader-overlay-body"
	>
		<ArticleReaderBody
			{reader}
			{hasRail}
			publishedAt={overlayState.article.publishedAt}
			excerpt={overlayState.article.excerpt ??
				overlayState.article.fallbackDescription}
			fallbackDescription={overlayState.article.fallbackDescription}
			next={nextArticle}
			onMarkAsRead={markAsRead}
			isMarkingAsRead={session?.isMarkingAsRead?.() ?? false}
		>
			{#snippet connections({ articleId })}
				<ArticleConnections {articleId} />
			{/snippet}
		</ArticleReaderBody>
	</div>
</div>

<style>
	.reader-overlay {
		position: fixed;
		inset: 0;
		z-index: 50;
		display: flex;
		flex-direction: column;
		background: var(--surface-bg);
		color: var(--alt-charcoal);
		font-family: var(--font-body);
	}

	.overlay-bar {
		container-type: inline-size;
		position: relative;
		z-index: 1;
		flex-wrap: wrap;
		flex-shrink: 0;
		margin: 0 var(--space-5);
		padding-top: env(safe-area-inset-top, 0px);
	}

	.place {
		display: flex;
		align-items: center;
		flex-wrap: wrap;
		gap: 0 var(--space-3);
		min-width: 0;
		white-space: nowrap;
	}

	.place :global(.a-btn) {
		min-width: var(--target-min);
		justify-content: center;
	}

	.overlay-body {
		--rail-max-height: calc(100vh - 6rem);
		flex: 1;
		min-height: 0;
		overflow-y: auto;
		padding: 0 var(--space-5) calc(var(--space-5) + env(safe-area-inset-bottom, 0px));
	}

	@media (width < 48rem) {
		.minutes {
			display: none;
		}

		.place {
			column-gap: var(--space-2);
		}
	}

	/* Below this, a 360px phone, More and the count do not fit on one line. */
	@container (width < 21rem) {
		.place:has(:global(.bar-more)) .count {
			display: none;
		}
	}

	@media (width >= 64rem) {
		.overlay-bar {
			max-width: var(--spread);
			margin: 0 var(--space-10);
		}

		.overlay-body {
			padding: 0 var(--space-10) var(--space-10);
		}
	}
</style>
