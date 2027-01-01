<script lang="ts">
import Button from "#lib/ui/Button.svelte";
import { formatCount } from "#lib/ui/format.js";
import ScreenHeader from "#lib/ui/ScreenHeader.svelte";

interface Props {
	/** Articles that counted as read since midnight, as the server says. */
	readToday: number;
	swiped: number;
	onOpenFilter: () => void;
	filterActive?: boolean;
}

const {
	readToday,
	swiped,
	onOpenFilter,
	filterActive = false,
}: Props = $props();
</script>

<div class="dispatch-header" data-testid="dispatch-header">
	<ScreenHeader title="Swipe">
		{#snippet action()}
			<div class="a-acts">
				<!-- The screen has no bottom tabs, so this is the way out. -->
				<Button variant="quiet" href="/today" aria-label="Back to Today" data-testid="dispatch-back">Today</Button>
				<Button
					variant="quiet"
					onclick={onOpenFilter}
					aria-label={filterActive ? "Filter, on" : "Filter"}
					data-testid="swipe-filter-trigger"
				>
					Filter{#if filterActive}<span data-testid="filter-active-badge">(on)</span>{/if}
				</Button>
			</div>
		{/snippet}
	</ScreenHeader>
	<p class="counts t-meta slate">
		{#if readToday > 0}<span data-testid="swipe-read-today">{formatCount(readToday)} read today</span>{/if}
		{#if swiped > 0}<span data-testid="dispatch-counter">{formatCount(swiped)} swiped</span>{/if}
	</p>
</div>

<style>
	.dispatch-header {
		width: 100%;
		padding-top: env(safe-area-inset-top, 0px);
		flex-shrink: 0;
	}

	/* The line is kept while empty, so a count arriving moves nothing. */
	.counts {
		display: flex;
		flex-wrap: wrap;
		gap: 0 var(--space-4);
		min-height: 1lh;
		margin: var(--space-2) 0;
	}
</style>
