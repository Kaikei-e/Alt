<script lang="ts">
import { onDestroy } from "svelte";
import { Spring } from "svelte/motion";
import { type SwipeDirection, swipe } from "#lib/actions/swipe.js";
import type { RenderFeed } from "#lib/schema/feed.js";
import { createFling, slidBy } from "#lib/transitions/fling.js";
import { formatDate, langOf } from "#lib/ui/format.js";
import { articlePrefetcher } from "#lib/utils/articlePrefetcher.js";
import {
	type OgImageOutcome,
	ogImageResolver,
} from "#lib/utils/ogImageResolver.js";
import { createProxyImage } from "#lib/utils/proxyImage.svelte.js";

interface Props {
	feed: RenderFeed;
	statusMessage?: string | null;
	/** Answers false when the card has to stay. */
	onDismiss: (direction: number, cardId: string) => boolean;
	onOpenArticle?: () => void;
	thumbnailProxyUrl: string | null;
	isBusy?: boolean;
	isLcp?: boolean;
}

const {
	feed,
	onDismiss,
	onOpenArticle,
	thumbnailProxyUrl,
	isBusy = false,
	isLcp = false,
}: Props = $props();

// svelte-ignore state_referenced_locally (a card that is flying off reads the next card's feed through its props)
const cardId = feed.id;

let thumbnailArea = $state<HTMLElement | null>(null);
let isGone = false;
onDestroy(() => {
	isGone = true;
});

const image = createProxyImage({
	url: () => thumbnailProxyUrl,
	container: () => thumbnailArea,
	resolve: resolveThumbnail,
});

// The text and the image lookup wait for the same publisher slot; the text goes first and may name the image.
async function resolveThumbnail(): Promise<OgImageOutcome> {
	const url = await articlePrefetcher.settledOgImage(feed.normalizedUrl);
	if (url) return { status: "resolved", url };
	// Once this card is gone, `feed` is the feed of the card that replaced it.
	if (isGone) return { status: "unavailable", retryAfterMs: null };
	return ogImageResolver().resolve(feed.feedId ?? "", feed.link);
}

const SWIPE_THRESHOLD = 60;
const HORIZONTAL_DRAG_GUARD_PX = 10;
const DRAG_LABEL_THRESHOLD_PX = 16;
let x = new Spring(0, { stiffness: 0.18, damping: 0.85 });
const fling = createFling();
let isDragging = $state(false);
let dragDeltaX = $state(0);
let movedHorizontally = false;
let swipeElement: HTMLDivElement | null = $state(null);

const dragDirection = $derived.by<"left" | "right" | null>(() => {
	if (!isDragging) return null;
	if (dragDeltaX <= -DRAG_LABEL_THRESHOLD_PX) return "left";
	if (dragDeltaX >= DRAG_LABEL_THRESHOLD_PX) return "right";
	return null;
});

const dragLabel = $derived.by(() => {
	if (dragDirection === "left") return "Pass";
	if (dragDirection === "right") return "Read today";
	return null;
});

const cardStyle = $derived(slidBy(x.current));

const hasDescription = $derived(Boolean(feed.description));
const publishedLabel = $derived(formatDate(feed.created_at || feed.published));

$effect(() => {
	if (!swipeElement) return;

	const swipeHandler = (event: Event) => {
		handleSwipe(event as CustomEvent<{ direction: SwipeDirection }>);
	};

	const swipeMoveHandler = (event: Event) => {
		const moveEvent = event as CustomEvent<{
			deltaX: number;
			deltaY: number;
		}>;
		const { deltaX, deltaY } = moveEvent.detail;

		if (Math.abs(deltaX) > Math.abs(deltaY)) {
			if (Math.abs(deltaX) > HORIZONTAL_DRAG_GUARD_PX) {
				movedHorizontally = true;
			}
			isDragging = true;
			dragDeltaX = deltaX;
			x.set(deltaX, { instant: true });
		}
	};

	const swipeEndHandler = (_event: Event) => {
		isDragging = false;
		dragDeltaX = 0;
		x.target = 0;
		setTimeout(() => {
			movedHorizontally = false;
		}, 0);
	};

	swipeElement.addEventListener("swipe", swipeHandler);
	swipeElement.addEventListener("swipe:move", swipeMoveHandler);
	swipeElement.addEventListener("swipe:end", swipeEndHandler);

	return () => {
		swipeElement?.removeEventListener("swipe", swipeHandler);
		swipeElement?.removeEventListener("swipe:move", swipeMoveHandler);
		swipeElement?.removeEventListener("swipe:end", swipeEndHandler);
	};
});

function handleSwipe(event: CustomEvent<{ direction: SwipeDirection }>) {
	const dir = event.detail.direction;
	if (dir !== "left" && dir !== "right") return;

	// A flick can be over before its first move is reported, and still ends in a click.
	movedHorizontally = true;
	const width = swipeElement?.clientWidth ?? window.innerWidth;
	fling.aim(x.current, dir === "left" ? -width : width);
	if (!onDismiss(dir === "left" ? -1 : 1, cardId)) fling.aim(0, 0);
}

function handleCardClick(event: MouseEvent) {
	if (movedHorizontally) return;
	const target = event.target as HTMLElement | null;
	if (target?.closest("a, button")) return;
	onOpenArticle?.();
}
</script>

<!-- svelte-ignore a11y_click_events_have_key_events, a11y_no_static_element_interactions -->
<div
  bind:this={swipeElement}
  class="swipe-card"
  use:swipe={{ threshold: SWIPE_THRESHOLD, restraint: 120, allowedTime: 500 }}
  out:fling.leave
  aria-busy={isBusy}
  data-testid="visual-preview-card"
  onclick={handleCardClick}
  style="{cardStyle}; touch-action: none;"
>
  <div class="card-inner">
    {#if dragLabel}
      <div
        class="drag-label t-micro"
        class:drag-label--pass={dragDirection === "left"}
        class:drag-label--queue={dragDirection === "right"}
        data-testid="swipe-direction-label"
      >
        {dragLabel}
      </div>
    {/if}

    <div class="thumbnail-area" bind:this={thumbnailArea}>
      {#if image.state === "absent"}
        <div class="thumbnail-fallback" data-testid="thumbnail-fallback">
          <span class="t-micro slate">No preview</span>
        </div>
      {:else if image.state === "loaded" && image.src}
        <img
          src={image.src}
          alt=""
          loading={isLcp ? "eager" : "lazy"}
          fetchpriority={isLcp ? "high" : undefined}
          decoding="async"
          data-testid="thumbnail-image"
          class="thumbnail-img"
        />
      {:else}
        <div class="thumbnail-pending" data-testid="thumbnail-pending"></div>
      {/if}
    </div>

    <div
      style="touch-action: pan-y; overflow-x: hidden;"
      class="scroll-area"
      data-testid="unified-scroll-area"
    >
      {#if publishedLabel}
        <p class="t-meta slate card-dateline">{publishedLabel}</p>
      {/if}
      <h2 class="t-title card-title" lang={langOf(feed.title)}>{feed.title}</h2>
      {#if hasDescription}
        <div class="t-body summary-prose" lang={langOf(feed.description)}>
          {feed.description}
        </div>
      {/if}
      <a
        class="a-btn a-btn--quiet"
        href={feed.link}
        target="_blank"
        rel="noopener noreferrer"
      >Open original</a>
    </div>
  </div>
</div>

<style>
  .swipe-card {
    position: absolute;
    width: 100%;
    height: 100%;
    max-width: calc(100% - 2 * var(--space-5));
    background: var(--surface-bg);
    border: var(--rule-row) solid var(--alt-charcoal);
    user-select: none;
    overflow: hidden;
    cursor: pointer;
  }

  .card-inner {
    position: relative;
    display: flex;
    flex-direction: column;
    height: 100%;
  }

  .drag-label {
    position: absolute;
    top: var(--space-3);
    z-index: 4;
    padding: var(--space-1) var(--space-3);
    background: var(--surface-bg);
    border: var(--rule-control) solid var(--alt-charcoal);
    pointer-events: none;
  }

  .drag-label--pass {
    right: var(--space-3);
    color: var(--alt-charcoal);
  }

  .drag-label--queue {
    left: var(--space-3);
    color: var(--alt-primary);
    border-color: var(--alt-primary);
  }

  .thumbnail-area {
    position: relative;
    flex: 0 1 272px;
    max-height: 45%;
    overflow: hidden;
    background: var(--surface-2);
  }

  .thumbnail-img {
    position: absolute;
    inset: 0;
    width: 100%;
    height: 100%;
    object-fit: cover;
    animation: thumbnail-reveal 200ms ease-out;
  }

  @keyframes thumbnail-reveal {
    from {
      opacity: 0;
    }
  }

  .thumbnail-fallback {
    position: absolute;
    inset: 0;
    display: flex;
    align-items: center;
    justify-content: center;
  }

  .scroll-area {
    flex: 1 1 0;
    min-height: 40%;
    padding: var(--space-4) var(--space-4) var(--space-5);
    overflow-y: auto;
    overscroll-behavior: contain;
  }

  .scroll-area > * + * {
    margin-top: var(--space-2);
  }

  .scroll-area,
  .scroll-area :global(*) {
    -webkit-user-select: none;
    user-select: none;
  }

  .card-title,
  .summary-prose {
    display: -webkit-box;
    -webkit-box-orient: vertical;
    overflow: hidden;
    overflow-wrap: anywhere;
  }

  .card-title {
    -webkit-line-clamp: 3;
    line-clamp: 3;
  }

  .summary-prose {
    -webkit-line-clamp: 4;
    line-clamp: 4;
  }

  /* A phone on its side: the words need the height more than the picture does. */
  @media (height < 500px) {
    .thumbnail-area {
      max-height: 30%;
    }
  }

  @media (prefers-reduced-motion: reduce) {
    .thumbnail-img {
      animation: none;
    }
  }
</style>
