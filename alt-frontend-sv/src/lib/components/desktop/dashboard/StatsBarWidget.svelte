<script lang="ts">
import Button from "#lib/ui/Button.svelte";
import Figure from "#lib/ui/Figure.svelte";
import { formatCount } from "#lib/ui/format.js";
import Section from "#lib/ui/Section.svelte";
import StateBlock from "#lib/ui/StateBlock.svelte";
import Status from "#lib/ui/Status.svelte";

interface Props {
	feedAmount: number;
	totalArticlesAmount: number;
	unsummarizedArticlesAmount: number;
	isConnected: boolean;
	/** Until the first figures arrive a 0 means unknown. */
	hasReceivedStats: boolean;
	retryCount?: number;
	onReconnect?: () => void;
}

const {
	feedAmount,
	totalArticlesAmount,
	unsummarizedArticlesAmount,
	isConnected,
	hasReceivedStats,
	retryCount = 0,
	onReconnect,
}: Props = $props();

// The stream clears its flag on every reconnect but keeps the numbers it had.
let seen = $state(false);
$effect(() => {
	if (hasReceivedStats) seen = true;
});
// The hook says connected before the new connection has delivered anything.
const live = $derived(isConnected && hasReceivedStats);
const hasFigures = $derived(
	hasReceivedStats || seen || totalArticlesAmount > 0 || feedAmount > 0,
);
</script>

<Section title="Alt so far">
	{#snippet action()}
		{#if hasFigures}
			<Status
				tone={live ? "ok" : "warn"}
				label={live ? "Live" : "Offline"}
			/>
		{/if}
	{/snippet}

	{#if hasFigures}
		<div class="figures">
			<Figure label="Articles" value={formatCount(totalArticlesAmount)} />
			<Figure
				label="Summarized"
				value={formatCount(totalArticlesAmount - unsummarizedArticlesAmount)}
			/>
			<Figure label="Feed entries" value={formatCount(feedAmount)} />
		</div>
		{#if !live && retryCount > 0}
			<Button variant="quiet" onclick={onReconnect}>Retry</Button>
		{/if}
	{:else if retryCount > 0}
		<StateBlock state="error" title="Could not load figures." onretry={onReconnect} />
	{:else}
		<StateBlock state="loading" label="Loading figures" />
	{/if}
</Section>

<style>
	.figures {
		display: grid;
		grid-template-columns: repeat(3, minmax(0, 1fr));
		gap: var(--space-4);
		padding-top: var(--space-3);
	}
</style>
