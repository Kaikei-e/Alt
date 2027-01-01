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
</script>

<nav class="crumbs" data-testid="trail-breadcrumb" aria-label="Trail">
	<ol>
		<li><Button variant="quiet" onclick={() => onHopClick(-1)}>Start</Button></li>
		{#each hops as hop, index (index)}
			<li>
				<ChevronRight size={20} strokeWidth={1.8} aria-hidden="true" />
				{#if index === hops.length - 1}
					<span class="t-ui current" aria-current="page" lang={langOf(hop.name)}>{hop.name}</span>
				{:else}
					<Button variant="quiet" onclick={() => onHopClick(index)}>{hop.name}</Button>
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
		flex-wrap: wrap;
		align-items: center;
		gap: 0 var(--space-2);
	}

	li {
		display: flex;
		align-items: center;
		gap: var(--space-2);
		min-width: 0;
		min-height: var(--target-min);
	}

	.current {
		font-weight: 700;
		overflow-wrap: anywhere;
	}
</style>
