<script lang="ts">
import type { MetricResult } from "#lib/gen/alt/admin_monitor/v1/admin_monitor_pb.js";
import Status from "#lib/ui/Status.svelte";
import { sanitizeHrefUrl } from "#lib/utils/urlSafety.js";
import SLISparkline from "../SLISparkline.svelte";
import MetricSeriesDigest from "./MetricSeriesDigest.svelte";
import { computeDelta, type SimpleSeries } from "./util";

type Threshold = {
	warn?: (v: number) => boolean;
	value?: number; // optional sparkline reference line
	text?: string;
	/** What to say once the limit is passed. */
	over?: string;
};

let {
	metric,
	label,
	threshold,
	preferLabel = "job",
}: {
	metric: MetricResult | undefined;
	label: string;
	threshold?: Threshold;
	preferLabel?: string;
} = $props();

// All series as framework-agnostic shape for util + digest.
const simpleSeries = $derived(() =>
	(metric?.series ?? []).map<SimpleSeries>((s) => ({
		labels: s.labels ?? {},
		points: s.points.map((p) => ({ time: p.time, value: p.value })),
	})),
);

// Primary (first) series: used for the sparkline and the lead value.
const primary = $derived(() => simpleSeries()[0]);
const primaryPoints = $derived(() =>
	(primary()?.points ?? []).map((p) => p.value),
);
const leadValue = $derived(() => {
	const pts = primary()?.points ?? [];
	return pts[pts.length - 1]?.value ?? null;
});
const delta = $derived(() => {
	const pts = primary()?.points ?? [];
	return pts.length ? computeDelta(pts) : null;
});
const warn = $derived(() => {
	const v = leadValue();
	return v != null && threshold?.warn ? threshold.warn(v) : false;
});

const valueText = $derived(() => formatValue(leadValue(), metric?.unit));
const safeGrafanaUrl = $derived(() => sanitizeHrefUrl(metric?.grafanaUrl));
const deltaText = $derived(() => {
	const d = delta();
	if (!d) return null;
	const direction = d.direction;
	const glyph = direction === "up" ? "▲" : direction === "down" ? "▼" : "·";
	const abs = formatValue(Math.abs(d.absolute), metric?.unit);
	const sign = d.percent === 0 ? "" : d.percent > 0 ? "+" : "−";
	const pct = Number.isFinite(d.percent)
		? `${sign}${Math.abs(d.percent).toFixed(1)}%`
		: "";
	return { glyph, abs, pct, direction };
});

// These values are formatted with their own unit.
const unitWord = $derived(
	["ratio", "bool", "seconds", "bytes"].includes(metric?.unit ?? "")
		? ""
		: (metric?.unit ?? ""),
);

function formatValue(v: number | null, unit: string | undefined): string {
	if (v == null || !Number.isFinite(v)) return "—";
	if (unit === "bytes") return formatBytes(v);
	if (unit === "ratio") return `${(v * 100).toFixed(2)}%`;
	if (unit === "seconds") return `${(v * 1000).toFixed(0)} ms`;
	if (unit === "bool") return v >= 1 ? "up" : "down";
	if (Math.abs(v) >= 1000) return v.toFixed(0);
	if (Math.abs(v) >= 1) return v.toFixed(2);
	return v.toFixed(3);
}

function formatBytes(n: number): string {
	const units = ["B", "KiB", "MiB", "GiB"];
	let v = n;
	let i = 0;
	while (v >= 1024 && i < units.length - 1) {
		v /= 1024;
		i += 1;
	}
	return `${v.toFixed(v >= 100 ? 0 : v >= 10 ? 1 : 2)} ${units[i]}`;
}
</script>

<article
	class="row"
	class:warn={warn()}
	class:degraded={metric?.degraded}
	aria-label="{label} {valueText()}{unitWord ? ` ${unitWord}` : ''}"
>
	<header class="row-head">
		<span class="label">{label}</span>
		{#if warn()}
			<Status tone="warn" label={threshold?.over ?? "Over its limit"} />
		{:else if threshold?.text}
			<span class="limit">{threshold.text}</span>
		{/if}
		{#if deltaText()}
			<span class="delta" data-direction={deltaText()!.direction}>
				<span class="glyph" aria-hidden="true">{deltaText()!.glyph}</span>
				<span class="delta-abs">{deltaText()!.abs}{unitWord ? ` ${unitWord}` : ''}</span>
				{#if deltaText()!.pct}
					<span class="delta-pct">{deltaText()!.pct}</span>
				{/if}
				<span class="delta-window">5m</span>
			</span>
		{/if}
	</header>

	<div class="row-body">
		<span class="value">
			<span class="value-num">{valueText()}</span>
			{#if unitWord}
				<span class="value-unit">{unitWord}</span>
			{/if}
		</span>
		<span class="spark" aria-hidden="true">
			{#if primaryPoints().length >= 2}
				<SLISparkline
					values={primaryPoints()}
					threshold={threshold?.value}
					width={140}
					height={28}
				/>
			{:else}
				<span class="dim">—</span>
			{/if}
		</span>
		<span class="digest">
			<MetricSeriesDigest
				series={simpleSeries()}
				preferLabel={preferLabel}
				unit={metric?.unit ?? ""}
				limit={3}
			/>
		</span>
	</div>

	{#if safeGrafanaUrl()}
		<a
			class="grafana"
			href={safeGrafanaUrl()}
			target="_blank"
			rel="noreferrer noopener"
			aria-label="Open {label} in Grafana"
		>
			Open in Grafana
		</a>
	{/if}

	{#if metric?.degraded}
		<div class="reason">{metric.reason || "degraded"}</div>
	{/if}
</article>

<style>
	.row {
		display: grid;
		grid-template-columns: minmax(0, 1fr);
		gap: var(--space-1);
		min-width: 0;
		padding: var(--space-3) 0;
		border-bottom: var(--rule-row) solid var(--surface-border);
	}
	.row.degraded,
	.row.degraded .value {
		color: var(--alt-slate);
	}
	.row.warn .value-num {
		color: var(--alt-warning);
	}
	.row-head {
		display: flex;
		flex-wrap: wrap;
		align-items: baseline;
		gap: var(--space-1) var(--space-3);
		min-width: 0;
	}
	.label {
		margin-right: auto;
		font-size: var(--text-ui);
		font-weight: 600;
	}
	.limit,
	.delta,
	.reason,
	.value-unit,
	.dim {
		font-size: var(--text-meta);
		color: var(--alt-slate);
	}
	.delta {
		display: inline-flex;
		align-items: baseline;
		gap: var(--space-1);
		font-variant-numeric: tabular-nums;
	}
	.delta[data-direction="up"] .glyph,
	.delta[data-direction="up"] .delta-pct {
		color: var(--alt-warning);
	}
	.delta[data-direction="down"] .glyph,
	.delta[data-direction="down"] .delta-pct {
		color: var(--alt-success);
	}
	.row-body {
		display: grid;
		grid-template-columns: minmax(0, auto) minmax(0, 1fr);
		align-items: center;
		gap: var(--space-2) var(--space-3);
	}
	.value {
		font-variant-numeric: tabular-nums;
	}
	.value-num {
		font-size: var(--text-row);
		font-weight: 600;
	}
	.value-unit {
		margin-left: var(--space-1);
	}
	.spark {
		display: inline-flex;
		align-items: center;
		justify-self: end;
	}
	.digest {
		grid-column: 1 / -1;
		min-width: 0;
		overflow: hidden;
	}
	.grafana {
		justify-self: start;
		display: inline-flex;
		align-items: center;
		min-height: var(--target-min);
		font-size: var(--text-meta);
		color: var(--alt-primary);
		text-decoration: underline;
		text-underline-offset: 4px;
	}
	.reason {
		overflow-wrap: anywhere;
	}
	@media (width >= 64rem) {
		.row-body {
			grid-template-columns: minmax(7rem, auto) 10rem minmax(0, 1fr);
		}
		.spark {
			justify-self: start;
		}
		.digest {
			grid-column: auto;
		}
		.grafana {
			min-height: var(--target-wide);
		}
	}
</style>
