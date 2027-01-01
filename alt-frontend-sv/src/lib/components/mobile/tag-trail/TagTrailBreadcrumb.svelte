<script lang="ts">
import ChevronRight from "@lucide/svelte/icons/chevron-right";
import type { TagTrailHop } from "#lib/schema/tagTrail.js";
import Button from "#lib/ui/Button.svelte";
import { langOf } from "#lib/ui/format.js";

interface Props {
	hops: TagTrailHop[];
	onHopClick: (index: number) => void;
}

const { hops, onHopClick }: Props = $props();

let listEl = $state<HTMLElement | null>(null);

// One line however long the trail gets, scrolled to where the reader is.
$effect(() => {
	if (hops.length && listEl) listEl.scrollLeft = listEl.scrollWidth;
});
</script>

<nav class="crumbs" data-testid="trail-breadcrumb" aria-label="Trail">
	<ol bind:this={listEl}>
		<li><Button variant="quiet" onclick={() => onHopClick(-1)}>Start</Button></li>
		{#each hops as hop, index (index)}
			<li>
				<ChevronRight size={20} strokeWidth={1.8} aria-hidden="true" />
				{#if index === hops.length - 1}
					<span class="t-ui name current" aria-current="page" lang={langOf(hop.name)}>{hop.name}</span>
				{:else}
					<Button variant="quiet" onclick={() => onHopClick(index)}>
						<span class="name" lang={langOf(hop.name)}>{hop.name}</span>
					</Button>
				{/if}
			</li>
		{/each}
	</ol>
</nav>

<style>
	.crumbs {
		border-bottom: var(--rule-control) solid var(--alt-charcoal);
	}

	ol {
		display: flex;
		align-items: center;
		overflow-x: auto;
		/* Room for the focus ring, taken back outside so the names start where the heading does. */
		margin-inline: calc(-1 * var(--space-2));
		padding: var(--space-2);
		scrollbar-width: none;
		gap: 0 var(--space-2);
	}

	li {
		display: flex;
		align-items: center;
		gap: var(--space-2);
		flex: none;
		min-height: var(--target-min);
	}

	.name {
		max-width: calc(var(--space-16) * 2);
		padding-bottom: var(--space-1);
		overflow: hidden;
		white-space: nowrap;
		text-overflow: ellipsis;
	}

	.current {
		font-weight: 700;
	}
</style>
