<script lang="ts">
import { Spring } from "svelte/motion";
import { type SwipeDirection, swipe } from "#lib/actions/swipe.js";
import RecapTopic from "#lib/components/recap/RecapTopic.svelte";
import type { RecapTopicGenre } from "#lib/reading/recap-topic.js";
import { createFling, slidBy } from "#lib/transitions/fling.js";

interface Props {
	genre: RecapTopicGenre;
	position?: string;
	onDismiss: (direction: number) => void;
}

const { genre, position, onDismiss }: Props = $props();

// Swipe state with Spring
const SWIPE_THRESHOLD = 60;
let x = new Spring(0, { stiffness: 0.18, damping: 0.85 });
let isDragging = $state(false);
const fling = createFling();
let swipeElement: HTMLDivElement | null = $state(null);

// Derived styles
const cardStyle = $derived(
	`${slidBy(x.current)}; will-change: transform, opacity`,
);

// Set up swipe event listeners reactively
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
			isDragging = true;
			x.set(deltaX, { instant: true });
		}
	};

	const swipeEndHandler = (_event: Event) => {
		x.target = 0;
		isDragging = false;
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

	const width = swipeElement?.clientWidth ?? window.innerWidth;
	fling.aim(x.current, dir === "left" ? -width : width);
	onDismiss(dir === "left" ? -1 : 1);
}
</script>

<div
	bind:this={swipeElement}
	class="recap-card"
	style={cardStyle}
	use:swipe={{ threshold: SWIPE_THRESHOLD, restraint: 120, allowedTime: 500 }}
	out:fling.leave
	data-testid="swipe-recap-card"
>
	<RecapTopic {genre} {position} collapsible />
</div>

<style>
	/* Up and down scrolls the page; sideways is the swipe's. */
	.recap-card {
		background: var(--surface-bg);
		touch-action: pan-y;
		user-select: none;
	}
</style>
