<script lang="ts">
import type { MetricResult } from "#lib/gen/alt/admin_monitor/v1/admin_monitor_pb.js";
import Status from "#lib/ui/Status.svelte";
import { formatValue } from "./format";
import MonitorSparkline from "./MonitorSparkline.svelte";
import {
	classify,
	type LatestValueOptions,
	latestValue,
	type Severity,
	seriesPoints,
	type Threshold,
} from "./model";
import { stateOf } from "./words";

let {
	label,
	metric,
	threshold,
	thresholdText,
	emptyText,
	evalOpts,
}: {
	label: string;
	metric: MetricResult | undefined;
	threshold?: Threshold;
	thresholdText?: string;
	emptyText?: string;
	evalOpts?: LatestValueOptions;
} = $props();

const points = $derived(seriesPoints(metric));
const leadValue = $derived(latestValue(metric, undefined, evalOpts));

const resolvedSeverity = $derived.by((): Severity => {
	if (threshold) return classify(leadValue, threshold);
	if (leadValue === null || !Number.isFinite(leadValue)) return "nodata";
	return "ok";
});

const valueText = $derived.by(() => {
	if (leadValue === null || !Number.isFinite(leadValue)) {
		return emptyText ?? "no data";
	}
	return formatValue(leadValue, metric?.unit);
});

const sparkThreshold = $derived(threshold?.warn);
const displayThresholdText = $derived(threshold?.display ?? thresholdText);
const degraded = $derived(metric?.degraded ?? false);
</script>

<article class="card" class:degraded data-state={resolvedSeverity} data-testid="metric-card">
	<p class="t-meta slate">{label}</p>
	<p class="value">
		<span class="num t-figure">{valueText}</span>
		{#if leadValue !== null && metric?.unit && metric.unit !== "bool" && metric.unit !== "ratio" && metric.unit !== "seconds"}
			<span class="t-meta slate">{metric.unit}</span>
		{/if}
	</p>
	<Status {...stateOf(resolvedSeverity)} />
	{#if displayThresholdText}
		<p class="threshold-text t-meta slate">{displayThresholdText}</p>
	{/if}
	<MonitorSparkline {points} {label} unit={metric?.unit} threshold={sparkThreshold} width={220} height={36} />
	{#if degraded}
		<p class="reason t-meta">{metric?.reason || "source degraded"}</p>
	{/if}
</article>

<style>
	.card {
		min-width: 0;
		overflow-wrap: anywhere;
	}
	.card :global(svg.spark-svg) {
		max-width: 100%;
		height: auto;
	}
</style>
