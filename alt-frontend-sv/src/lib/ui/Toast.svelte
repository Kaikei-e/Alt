<script lang="ts">
import type { ToastItem } from "#lib/stores/toast.svelte.js";

interface Props {
	items: readonly ToastItem[];
	onDismiss: (id: string) => void;
}

const { items, onDismiss }: Props = $props();

const SHOWN_MS = 6000;

const latest = $derived(items.at(-1));
let heldId = $state<string>();

$effect(() => {
	if (!latest || latest.kind === "error" || latest.id === heldId) return;
	const { id } = latest;
	const timer = setTimeout(() => onDismiss(id), SHOWN_MS);
	return () => clearTimeout(timer);
});

function act(item: ToastItem) {
	item.action?.run();
	onDismiss(item.id);
}
</script>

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
			{:else if item.kind === "error"}
				<button type="button" onclick={() => onDismiss(item.id)}>Close</button>
			{/if}
		</div>
	{/key}
{/snippet}

<div class="place">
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
