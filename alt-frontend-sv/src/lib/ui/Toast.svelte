<script lang="ts">
import type { ToastItem } from "#lib/stores/toast.svelte.js";

interface Props {
	items: readonly ToastItem[];
	onDismiss: (id: string) => void;
}

const { items, onDismiss }: Props = $props();

const latest = $derived(items.at(-1));

function act(item: ToastItem) {
	item.action?.run();
	onDismiss(item.id);
}
</script>

{#if latest}
	{#key latest.id}
		<div class="place">
			<div class="a-toast" role={latest.kind === "error" ? "alert" : "status"}>
				<span>{latest.message}</span>
				{#if latest.action}
					<button type="button" onclick={() => act(latest)}>{latest.action.label}</button>
				{/if}
			</div>
		</div>
	{/key}
{/if}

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
