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
	/** The figure above the chart, until a point is picked. */
	latest?: { value: number; note: string };
}

const { label, points, granularity, bars = false, latest }: Props = $props();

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

// Half a step each way, cut at the ends so nothing reaches past the chart.
const slice = $derived((index: number) => {
	const half = 50 / Math.max(1, points.length - 1);
	const from = Math.max(0, at(index) - half);
	return { from, width: Math.min(100, at(index) + half) - from };
});

const height = $derived((value: number) => (value / top) * 100);

const line = $derived(
	points
		.map(
			(p, i) =>
				`${(at(i) / 100) * WIDTH},${HEIGHT - (height(p.value) / 100) * HEIGHT}`,
		)
		.join(" "),
);

let picked = $state<string>();
// One tab stop for the whole chart: the arrows move along it.
let stop = $state<string>();
const tabbed = $derived(
	points.find((p) => p.timestamp === stop) ?? points.at(-1),
);

function move(event: KeyboardEvent, index: number) {
	if (event.altKey || event.ctrlKey || event.metaKey) return;
	const to = {
		ArrowLeft: index - 1,
		ArrowRight: index + 1,
		Home: 0,
		End: points.length - 1,
	}[event.key];
	const point = to === undefined ? undefined : points[to];
	if (!point) return;
	event.preventDefault();
	const all = (event.currentTarget as HTMLElement).parentElement;
	all?.querySelectorAll("button")[to as number]?.focus();
	stop = picked = point.timestamp;
}
const chosen = $derived(points.find((p) => p.timestamp === picked));

function pick(timestamp: string | undefined) {
	picked = picked === timestamp ? undefined : timestamp;
}

const reading = $derived(
	chosen
		? {
				value: chosen.value,
				note: `${granularity === "hourly" ? "at" : "on"} ${name(chosen.timestamp)}`,
			}
		: latest,
);

// A labelled bar needs no figure above it; the line is kept so a press moves nothing.
const quiet = $derived(bars && points.length <= NAMED && !chosen);

// Every bar is named; along a line four dates are as many as fit with their years.
const ticks = $derived.by(() => {
	const last = points.length - 1;
	const step =
		bars && points.length <= NAMED ? 1 : Math.max(1, Math.ceil(last / 3));
	return points
		.map((point, i) => ({
			point,
			i,
			left: bars ? ((i + 0.5) / points.length) * 100 : at(i),
		}))
		.filter(({ i }) => i === last || (i % step === 0 && last - i >= step / 2));
});
</script>

{#snippet target(point: Props["points"][number])}
	<button
		type="button"
		aria-label="{name(point.timestamp)}: {formatCount(point.value)}"
		aria-pressed={point.timestamp === picked}
		title="{name(point.timestamp)}: {formatCount(point.value)}"
		class={bars ? "bar" : "hit"}
		style:left={bars ? undefined : `${slice(points.indexOf(point)).from}%`}
		style:width={bars ? undefined : `${slice(points.indexOf(point)).width}%`}
		tabindex={point === tabbed ? 0 : -1}
		onclick={() => {
			stop = point.timestamp;
			pick(point.timestamp);
		}}
		onkeydown={(event) => move(event, points.indexOf(point))}
		onblur={() => {
			if (picked === point.timestamp) picked = undefined;
		}}
	>
		{#if bars}
			{#if points.length <= NAMED}
				<span class="bar__value t-micro">{formatCount(point.value)}</span>
			{/if}
			<span
				class={["bar__fill", point === (chosen ?? points.at(-1)) && "bar__fill--last"]}
				style:height="{(point.value / peak) * 80}%"
			></span>
		{/if}
	</button>
{/snippet}

<div class="chart" data-testid="trend-chart">
	{#if reading}
		<p class={["lead", quiet && "lead--quiet"]}>
			<span class="t-figure">{formatCount(reading.value)}</span>
			<span class="t-meta slate">{reading.note}</span>
		</p>
	{/if}
	{#if bars}
		<div class={["bars", points.length > NAMED && "bars--many"]} role="group" aria-label={spoken}>
			{#each points as point (point.timestamp)}
				{@render target(point)}
			{/each}
		</div>
	{:else}
		<div class="plot" role="group" aria-label={spoken}>
			<span class="scale scale--top t-micro slate">{formatCount(top)}</span>
			<span class="scale scale--zero t-micro slate">0</span>
			<div class="field">
				<svg viewBox="0 0 {WIDTH} {HEIGHT}" preserveAspectRatio="none" aria-hidden="true">
					<line x1="0" x2={WIDTH} y1="0" y2="0" />
					<line x1="0" x2={WIDTH} y1={HEIGHT} y2={HEIGHT} />
					<polyline points={line} />
				</svg>
				<span
					class="end"
					style:left="{at(chosen ? points.indexOf(chosen) : points.length - 1)}%"
					style:bottom="{height((chosen ?? points.at(-1))?.value ?? 0)}%"
				></span>
				{#each points as point (point.timestamp)}
					{@render target(point)}
				{/each}
			</div>
		</div>
	{/if}
	<div class={["axis t-micro slate", !bars && "axis--plot"]} aria-hidden="true">
		<div class="axis__field">
			{#each ticks as { point, left }, i (point.timestamp)}
				<span
					class="tick"
					style:left="{left}%"
					style:translate={!bars && i === 0 ? "0" : !bars && i === ticks.length - 1 ? "-100%" : "-50%"}
				>{short(point.timestamp)}</span>
			{/each}
		</div>
	</div>
	<ul class="sr-only">
		{#each points as point (point.timestamp)}
			<li>{name(point.timestamp)} — {formatCount(point.value)}</li>
		{/each}
	</ul>
</div>

<style>
	.chart {
		margin-top: var(--space-3);
	}
	.lead {
		display: flex;
		flex-wrap: wrap;
		align-items: baseline;
		gap: var(--space-1) var(--space-3);
		margin-top: var(--space-3);
	}
	.lead--quiet {
		visibility: hidden;
	}
	/* No gap between the columns, so that a finger between two bars still lands on one. */
	.bars {
		display: grid;
		grid-auto-flow: column;
		grid-auto-columns: minmax(0, 1fr);
		height: 200px;
		border-bottom: var(--rule-head) solid var(--alt-charcoal);
	}
	.bar {
		display: flex;
		flex-direction: column;
		justify-content: flex-end;
		padding: 0 var(--space-1);
		text-align: center;
		touch-action: manipulation;
	}
	.bars--many .bar {
		padding: 0 1px;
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
		margin-top: var(--space-3);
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
	.hit {
		position: absolute;
		top: 0;
		bottom: 0;
		touch-action: manipulation;
	}
	.axis {
		margin-top: var(--space-2);
	}
	.axis__field {
		position: relative;
		height: 1.35em;
	}
	.axis--plot {
		padding: 0 var(--space-1) 0 calc(var(--space-10) + var(--space-2));
	}
	.tick {
		position: absolute;
		white-space: nowrap;
	}
</style>
