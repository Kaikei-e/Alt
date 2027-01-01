<script lang="ts">
import Section from "#lib/ui/Section.svelte";
import Status from "#lib/ui/Status.svelte";
import MonitorSparkline from "./MonitorSparkline.svelte";
import {
	BURN,
	buildEdgeSignals,
	edgeEmptyText,
	type LatestValueOptions,
	type MetricMap,
	type Severity,
	seriesPoints,
} from "./model";
import { stateOf } from "./words";

let {
	metrics,
	evalOpts,
}: {
	metrics: MetricMap;
	evalOpts?: LatestValueOptions;
} = $props();

const edge = $derived(buildEdgeSignals(metrics, evalOpts));

const pageSeverity = $derived.by((): Severity => {
	if (edge.burn.h1 === null || edge.burn.m5 === null) return "nodata";
	return edge.pageBurn ? "crit" : "ok";
});

const ticketSeverity = $derived.by((): Severity => {
	if (edge.burn.h6 === null || edge.burn.m30 === null) return "nodata";
	return edge.ticketBurn ? "warn" : "ok";
});

const pts1h = $derived(seriesPoints(metrics.get("availability_burn_1h")));
const pts5m = $derived(seriesPoints(metrics.get("edge_burn_5m")));
const pts6h = $derived(seriesPoints(metrics.get("availability_burn_6h")));
const pts30m = $derived(seriesPoints(metrics.get("edge_burn_30m")));

function formatBurn(val: number | null, key: string): string {
	if (val === null || !Number.isFinite(val)) {
		return edgeEmptyText(metrics, key, evalOpts);
	}
	return `${val.toFixed(1)}×`;
}
</script>

<div id="budget" class="slo" role="group" aria-label="SLO burn rate">
<Section title="Error budget">
	<p class="t-meta slate">Burn over paired windows · SLO 99.9% availability at the edge</p>
	{#each [
		{ name: "1 h and 5 min", severity: pageSeverity, rule: `Pages when both are above ${BURN.pageThreshold}×`, limit: BURN.pageThreshold, windows: [
			{ label: "1 h", value: edge.burn.h1, key: "availability_burn_1h", points: pts1h },
			{ label: "5 min", value: edge.burn.m5, key: "edge_burn_5m", points: pts5m },
		] },
		{ name: "6 h and 30 min", severity: ticketSeverity, rule: `Ticket when both are above ${BURN.ticketThreshold}×`, limit: BURN.ticketThreshold, windows: [
			{ label: "6 h", value: edge.burn.h6, key: "availability_burn_6h", points: pts6h },
			{ label: "30 min", value: edge.burn.m30, key: "edge_burn_30m", points: pts30m },
		] },
	] as pair (pair.name)}
		<div class="pair" data-severity={pair.severity}>
			<Status {...stateOf(pair.severity)} />
			<span class="name">
				<span class="t-ui">{pair.name}</span>
				<span class="t-meta slate">{pair.rule}</span>
			</span>
			<span class="windows">
				{#each pair.windows as window (window.key)}
					<span class="window">
						<span class="t-meta slate">{window.label}</span>
						<span class="t-ui num">{formatBurn(window.value, window.key)}</span>
						<MonitorSparkline points={window.points} label="{window.label} burn rate" threshold={pair.limit} width={120} height={28} />
					</span>
				{/each}
			</span>
		</div>
	{/each}
</Section>
</div>

<style>
	.slo {
		min-width: 0;
	}
	.pair {
		display: grid;
		grid-template-columns: 6rem minmax(0, 1fr);
		align-items: center;
		gap: var(--space-2);
		padding: var(--space-3) 0;
		border-bottom: var(--rule-row) solid var(--surface-border);
	}
	.name {
		display: grid;
	}
	.windows {
		grid-column: 2;
		display: grid;
		grid-template-columns: repeat(2, minmax(0, 1fr));
		gap: var(--space-3);
	}
	.window {
		display: grid;
		min-width: 0;
	}
	.window :global(svg.spark-svg) {
		max-width: 100%;
		height: auto;
	}
</style>
