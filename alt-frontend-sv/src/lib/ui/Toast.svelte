<script lang="ts">
import { tick } from "svelte";
import { createPressHold } from "#lib/lists/press-hold.js";
import type { ToastItem } from "#lib/stores/toast.svelte.js";

interface Props {
	items: readonly ToastItem[];
	onDismiss: (id: string) => void;
}

const { items, onDismiss }: Props = $props();

const SHOWN_MS = 6000;

const latest = $derived(items.at(-1));
let heldId = $state<string>();
let place = $state<HTMLElement>();
let cameFrom: EventTarget | null = null;
const closing = createPressHold();
let lastPlace: DOMRect | undefined;

$effect(() => {
	if (!latest || latest.kind === "error" || latest.id === heldId) return;
	const { id } = latest;
	const timer = setTimeout(() => onDismiss(id), SHOWN_MS);
	return () => clearTimeout(timer);
});

// A button that leaves takes the focus with it, so it goes back to where the reader was.
$effect.pre(() => {
	void latest?.id;
	if (!place?.contains(document.activeElement)) return;
	void tick().then(() => {
		if (document.activeElement !== document.body) return;
		const back =
			cameFrom instanceof HTMLElement && cameFrom.isConnected
				? cameFrom
				: document.getElementById("main");
		back?.focus({ preventScroll: true });
	});
});

function remember(event: FocusEvent) {
	if (!place?.contains(event.relatedTarget as Node | null))
		cameFrom = event.relatedTarget;
}

function close(item: ToastItem) {
	lastPlace = place?.getBoundingClientRect();
	closing.start();
	onDismiss(item.id);
}

function act(item: ToastItem) {
	item.action?.run();
	close(item);
}

// The second tap of a button that has just gone is not meant for what was under it.
function catchSecondTap(event: MouseEvent) {
	if (!lastPlace || place?.contains(event.target as Node)) return;
	const { left, right, top, bottom } = lastPlace;
	const { clientX: x, clientY: y } = event;
	if (x < left || x > right || y < top || y > bottom) return;
	closing.drop(event);
}
</script>

<svelte:window onclickcapture={catchSecondTap} />

{#snippet message(item: ToastItem)}
	{#key item.id}
		<div class="a-toast">
			<span>{item.message}</span>
			{#if item.action}
				<button
					type="button"
					onclick={() => act(item)}
					onfocus={() => { heldId = item.id; }}
					onblur={() => { heldId = undefined; }}
				>{item.action.label}</button>
			{/if}
			{#if item.kind === "error"}
				<button type="button" onclick={() => close(item)}>Close</button>
			{/if}
		</div>
	{/key}
{/snippet}

<div class="place" bind:this={place} onfocusin={remember}>
	<!-- It has to be there before the words are, or a screen reader may not say them. -->
	<div role="status">{#if latest && latest.kind !== "error"}{@render message(latest)}{/if}</div>
	{#if latest?.kind === "error"}<div role="alert">{@render message(latest)}</div>{/if}
</div>

<style>
	.place {
		position: fixed;
		right: var(--space-5);
		bottom: calc(var(--bottom-nav) + var(--space-3));
		left: var(--space-5);
		/* Above the article overlay, which is 50. */
		z-index: 60;
		max-width: var(--measure);
		margin-inline: auto;
	}

	@media (width >= 64rem) {
		.place {
			bottom: var(--space-5);
			left: calc(240px + var(--space-5));
		}
	}
</style>
