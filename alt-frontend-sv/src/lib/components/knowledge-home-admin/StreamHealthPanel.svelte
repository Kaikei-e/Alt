<script lang="ts">
import type { StreamMetricsData } from "#lib/connect/knowledge_home_admin.js";
import Figure from "#lib/ui/Figure.svelte";
import { formatCount } from "#lib/ui/format.js";
import Section from "#lib/ui/Section.svelte";

let { stream }: { stream: StreamMetricsData | null } = $props();

const rate = $derived(
	Math.max(0, Math.min(100, stream?.disconnectRatePct ?? 0)),
);
</script>

<Section title="Stream" data-role="stream-health">
	{#if stream}
		<div class="a-figs figs">
			<Figure label="Connections" value={formatCount(stream.connectionsTotal)} />
			<Figure label="Disconnects" value={formatCount(stream.disconnectsTotal)} />
			<Figure
				label="Reconnects"
				value={stream.reconnectsTotal ? formatCount(stream.reconnectsTotal) : "—"}
				compare={stream.reconnectsTotal ? undefined : "Not reported"}
			/>
			<Figure label="Deliveries" value={formatCount(stream.deliveriesTotal)} />
			<Figure
				label="Disconnect rate"
				value="{rate.toFixed(1)}%"
				compare="Warns at 5%, fails at 20%"
				tone={rate >= 20 ? "bad" : rate >= 5 ? "warn" : undefined}
			/>
		</div>
	{:else}
		<p class="t-body slate">Could not read the stream metrics.</p>
	{/if}
</Section>

<style>
	.figs {
		padding-top: var(--space-3);
	}
	.figs :global(.a-mark) {
		display: inline-block;
		margin-right: var(--space-1);
	}
</style>
