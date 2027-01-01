<script lang="ts">
import type { TrendDataResponse } from "#lib/schema/stats.js";
import {
	formatCount,
	formatDate,
	formatScreenDate,
	formatTime,
} from "#lib/ui/format.js";

interface Props {
	label: string;
	points: readonly { timestamp: string; value: number }[];
	granularity: TrendDataResponse["granularity"];
	/** Columns with their figures, for a narrow screen; otherwise one line. */
	bars?: boolean;
}

const { label, points, granularity, bars = false }: Props = $props();

const WIDTH = 1000;
const HEIGHT = 120;
const NAMED = 8;

// A daily bucket is a UTC calendar day, whatever zone the reader is in.
function day(timestamp: string): Date {
	const date = new Date(timestamp);
	return new Date(date.getUTCFullYear(), date.getUTCMonth(), date.getUTCDate());
}

function name(timestamp: string): string {
	return granularity === "hourly"
		? formatTime(timestamp)
		: formatDate(day(timestamp));
}

function short(timestamp: string): string {
	return bars && granularity === "daily" && points.length <= NAMED
		? formatScreenDate(day(timestamp)).slice(0, 3)
		: name(timestamp);
}

const spoken = $derived(
	`${label}, ${name(points.at(0)?.timestamp ?? "")} to ${name(points.at(-1)?.timestamp ?? "")}`,
);

const peak = $derived(Math.max(1, ...points.map((p) => p.value)));

// The next 1 to 5 above the peak, so the upper rule has a round number.
const top = $derived.by(() => {
	const unit = 10 ** Math.floor(Math.log10(peak));
	return unit * ([1, 2, 3, 4, 5, 10].find((n) => n * unit >= peak) ?? 10);
});

const at = $derived((index: number) =>
	points.length > 1 ? (index / (points.length - 1)) * 100 : 50,
);

const height = $derived((value: number) => (value / top) * 100);

const line = $derived(
	points
		.map(
			(p, i) =>
				`${(at(i) / 100) * WIDTH},${HEIGHT - (height(p.value) / 100) * HEIGHT}`,
		)
		.join(" "),
);

const ticks = $derived(
	points.length > NAMED
		? points.filter(
				(_, i) =>
					i === points.length - 1 ||
					(i % Math.floor(points.length / 3) === 0 && i < points.length - 2),
			)
		: points,
);
</script>

<div class="chart" data-testid="trend-chart">
	{#if bars}
		<div class="bars" role="img" aria-label={spoken}>
			{#each points as point, i (point.timestamp)}
				<div class="bar" title="{name(point.timestamp)}: {formatCount(point.value)}">
					{#if points.length <= NAMED}
						<span class="bar__value t-micro">{formatCount(point.value)}</span>
					{/if}
					<span
						class={["bar__fill", i === points.length - 1 && "bar__fill--last"]}
						style:height="{(point.value / peak) * 80}%"
					></span>
				</div>
			{/each}
		</div>
	{:else}
		<div class="plot" role="img" aria-label={spoken}>
			<span class="scale scale--top t-micro slate">{formatCount(top)}</span>
			<span class="scale scale--zero t-micro slate">0</span>
			<div class="field">
				<svg viewBox="0 0 {WIDTH} {HEIGHT}" preserveAspectRatio="none">
					<line x1="0" x2={WIDTH} y1="0" y2="0" />
					<line x1="0" x2={WIDTH} y1={HEIGHT} y2={HEIGHT} />
					<polyline points={line} />
				</svg>
				<span
					class="end"
					style:left="{at(points.length - 1)}%"
					style:bottom="{height(points.at(-1)?.value ?? 0)}%"
				></span>
				<div class="hits">
					{#each points as point (point.timestamp)}
						<span title="{name(point.timestamp)}: {formatCount(point.value)}"></span>
					{/each}
				</div>
			</div>
		</div>
	{/if}
	<div
		class={["axis t-micro slate", bars && points.length <= NAMED && "axis--cells"]}
		aria-hidden="true"
	>
		{#each ticks as point (point.timestamp)}
			<span>{short(point.timestamp)}</span>
		{/each}
	</div>
	<ul class="sr-only">
		{#each points as point (point.timestamp)}
			<li>{name(point.timestamp)} — {formatCount(point.value)}</li>
		{/each}
	</ul>
</div>

<style>
	.chart {
		margin-top: var(--space-5);
	}
	.bars {
		display: grid;
		grid-auto-flow: column;
		grid-auto-columns: minmax(0, 1fr);
		gap: var(--space-2);
		height: 200px;
		border-bottom: var(--rule-head) solid var(--alt-charcoal);
	}
	.bars:has(.bar:nth-child(9)) {
		gap: var(--space-1);
	}
	.bar {
		display: flex;
		flex-direction: column;
		justify-content: flex-end;
		text-align: center;
	}
	.bar__value {
		margin-bottom: var(--space-1);
	}
	.bar__fill {
		display: block;
		background: var(--alt-slate);
	}
	.bar__fill--last {
		background: var(--alt-charcoal);
	}
	.plot {
		position: relative;
		height: 120px;
		padding: 0 var(--space-1) 0 calc(var(--space-10) + var(--space-2));
	}
	.scale {
		position: absolute;
		left: 0;
		width: var(--space-10);
		text-align: right;
		transform: translateY(-50%);
	}
	.scale--top {
		top: 0;
	}
	.scale--zero {
		top: 100%;
	}
	.field {
		position: relative;
		height: 100%;
	}
	svg {
		display: block;
		width: 100%;
		height: 100%;
		overflow: visible;
	}
	line,
	polyline {
		fill: none;
		stroke: var(--surface-border);
		stroke-width: 1;
		vector-effect: non-scaling-stroke;
	}
	polyline {
		stroke: var(--alt-charcoal);
		stroke-width: 2;
	}
	.end {
		position: absolute;
		width: var(--space-2);
		height: var(--space-2);
		border-radius: var(--radius-dot);
		background: var(--alt-charcoal);
		transform: translate(-50%, 50%);
	}
	.hits {
		position: absolute;
		inset: 0;
		display: flex;
	}
	.hits span {
		flex: 1;
	}
	.axis {
		display: flex;
		justify-content: space-between;
		gap: var(--space-2);
		margin-top: var(--space-2);
	}
	.axis--cells {
		display: grid;
		grid-auto-flow: column;
		grid-auto-columns: minmax(0, 1fr);
		text-align: center;
	}
	.plot + .axis {
		padding-left: calc(var(--space-10) + var(--space-2));
	}
</style>
