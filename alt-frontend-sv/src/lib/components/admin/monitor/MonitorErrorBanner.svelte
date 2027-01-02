<script lang="ts">
import type { MetricResult } from "#lib/gen/alt/admin_monitor/v1/admin_monitor_pb.js";
import type { StreamState } from "#lib/hooks/useConnectAdminMetrics.svelte.js";
import Notice from "#lib/ui/Notice.svelte";

let {
	metrics,
	streamState,
	lastError = null,
}: {
	metrics: MetricResult[];
	streamState: StreamState;
	lastError?: string | null;
} = $props();

const anyDegraded = $derived(metrics.some((m) => m.degraded));

const reasons = $derived.by(() => {
	const items = new Set<string>();
	if (lastError) items.add(lastError);
	for (const m of metrics) {
		if (m.degraded && m.reason) {
			items.add(m.reason);
		}
	}
	return [...items];
});

const visible = $derived(
	anyDegraded ||
		Boolean(lastError) ||
		streamState === "degraded" ||
		streamState === "connecting",
);

const headline = $derived.by(() => {
	if (streamState === "connecting") return "Connecting to observability stream";
	if (streamState === "degraded" || lastError)
		return "Stream degraded, reconnecting";
	if (anyDegraded) return "One or more metric sources are degraded";
	return "";
});
</script>

{#if visible}
	<Notice tone="warn" data-testid="monitor-error-banner">
		{headline}
		{#each reasons as r (r)}
			<span class="reason t-meta">{r}</span>
		{/each}
	</Notice>
{/if}

<style>
	.reason {
		display: block;
		overflow-wrap: anywhere;
	}
</style>
