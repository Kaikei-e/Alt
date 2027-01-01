<script lang="ts">
import { formatValue } from "./format";
import MonitorSparkline from "./MonitorSparkline.svelte";
import {
	type MetricMap,
	type ServiceRow,
	seriesPoints,
	THRESHOLDS,
} from "./model";

let {
	row,
	metrics,
}: {
	row: ServiceRow;
	metrics: MetricMap;
} = $props();

function pointsForService(key: string): { t: number; v: number }[] {
	const m = metrics.get(key);
	if (!m) return [];
	for (const job of row.jobs) {
		const pts = seriesPoints(m, { job });
		if (pts.length > 0) return pts;
	}
	return [];
}

const p50Points = $derived(pointsForService("http_latency_p50"));
const p95Points = $derived(pointsForService("http_latency_p95"));
const p99Points = $derived(pointsForService("http_latency_p99"));
const rpsPoints = $derived(pointsForService("http_rps"));
const errPoints = $derived(pointsForService("http_error_ratio"));
</script>

<div class="drill" data-testid="service-drilldown">
	<div class="meta-bar">
		<div class="meta-group">
			<span class="meta-key">Group:</span>
			<span class="meta-val">{row.group}</span>
			<span class="meta-key">Jobs:</span>
			{#each row.jobScrapes as js (js.job)}
				<span class="meta-val">
					{js.job} (age {js.scrapeAgeSeconds !== null ? `${Math.round(js.scrapeAgeSeconds)}s` : "no data"} · scrape {js.scrapeDurationSeconds !== null ? formatValue(js.scrapeDurationSeconds, "seconds") : "no data"})
				</span>
			{/each}
			{#if row.signal}
				<span class="meta-key">Signal:</span>
				<span class="meta-val">{row.signal}</span>
			{/if}
		</div>
		{#if row.reasons.length > 0}
			<ul
				class="reasons"
				data-severity={row.severity}
				data-testid="drilldown-reasons"
			>
				{#each row.reasons as reason (reason)}
					<li>{reason}</li>
				{/each}
			</ul>
		{:else if row.severity === "ok" && row.redMetricsAvailable}
			<span class="meta-ok">All thresholds passing</span>
		{:else if row.severity === "ok"}
			<span class="dim">Targets up · RED unknown</span>
		{:else}
			<span class="dim">No data: target availability unknown</span>
		{/if}
	</div>

	{#if !row.instrumented}
		<p class="dim">
			{row.redMetricsAvailable
				? "This service has no request instrumentation (no request metrics)."
				: "No data: request metrics unavailable."}
		</p>
	{:else}
		<div class="grid">
			<div class="panel">
				<h3 class="t-section">Latency p50 / p95 / p99</h3>
				<div class="spark-list">
					<div class="spark-item">
						<div class="spark-head">
							<span>p50</span>
							<span class:dim={row.p50 === null}>
								{row.p50 !== null ? formatValue(row.p50, "seconds") : "no data"}
							</span>
						</div>
						<MonitorSparkline
							points={p50Points}
							label="{row.service} p50 latency"
							unit="seconds"
							width={240}
							height={30}
							showAxisLabels={true}
						/>
					</div>

					<div class="spark-item">
						<div class="spark-head">
							<span>p95</span>
							<span class:dim={row.p95 === null}>
								{row.p95 !== null ? formatValue(row.p95, "seconds") : "no data"}
							</span>
						</div>
						<MonitorSparkline
							points={p95Points}
							label="{row.service} p95 latency"
							unit="seconds"
							threshold={THRESHOLDS.serviceLatencyP95.warn}
							width={240}
							height={30}
							showAxisLabels={true}
						/>
					</div>

					<div class="spark-item">
						<div class="spark-head">
							<span>p99</span>
							<span class:dim={row.p99 === null}>
								{row.p99 !== null ? formatValue(row.p99, "seconds") : "no data"}
							</span>
						</div>
						<MonitorSparkline
							points={p99Points}
							label="{row.service} p99 latency"
							unit="seconds"
							width={240}
							height={30}
							showAxisLabels={true}
						/>
					</div>
				</div>
			</div>

			<div class="panel">
				<h3 class="t-section">Request rate (req/s)</h3>
				<div class="spark-item">
					<div class="spark-head">
						<span>req/s</span>
						<span class:dim={row.rps === null}>
							{row.rps !== null ? `${formatValue(row.rps, "req/s")} req/s` : "no data"}
						</span>
					</div>
					<MonitorSparkline
						points={rpsPoints}
						label="{row.service} request rate"
						unit="req/s"
						width={240}
						height={36}
						showAxisLabels={true}
					/>
				</div>
			</div>

			<div class="panel">
				<h3 class="t-section">Error ratio (5xx)</h3>
				<div class="spark-item">
					<div class="spark-head">
						<span>5xx ratio</span>
						<span class:dim={row.errorRatio === null}>
							{row.errorRatio !== null
								? formatValue(row.errorRatio, "ratio")
								: "no data"}
						</span>
					</div>
					<MonitorSparkline
						points={errPoints}
						label="{row.service} 5xx ratio"
						unit="ratio"
						threshold={THRESHOLDS.serviceErrorRatio.warn}
						width={240}
						height={36}
						showAxisLabels={true}
					/>
				</div>
			</div>
		</div>
	{/if}
</div>

<style>
	.drill {
		padding: var(--space-3) 0 var(--space-5);
		font-size: var(--text-meta);
		line-height: var(--text-meta--line-height);
		overflow-wrap: anywhere;
	}
	.meta-group {
		display: flex;
		flex-wrap: wrap;
		gap: 0 var(--space-3);
	}
	.meta-key,
	.dim {
		color: var(--alt-slate);
	}
	.reasons {
		margin-top: var(--space-2);
		font-weight: 600;
	}
	.grid {
		display: grid;
		grid-template-columns: repeat(auto-fit, minmax(16rem, 1fr));
		gap: var(--space-5);
		margin-top: var(--space-3);
	}
	.panel {
		min-width: 0;
	}
	.spark-head {
		display: flex;
		justify-content: space-between;
		margin-top: var(--space-2);
		font-variant-numeric: tabular-nums;
	}
	.drill :global(svg.spark-svg) {
		max-width: 100%;
		height: auto;
	}
</style>
