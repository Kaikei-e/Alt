<script lang="ts">
import Mark, { type Tone } from "./Mark.svelte";

interface Props {
	label: string;
	/** With separators, and the unit right behind it. */
	value: string;
	/** Against the day before, or against the limit. A number alone says nothing. */
	compare?: string;
	tone?: Tone;
	points?: readonly number[];
	limit?: number;
}

const { label, value, compare, tone, points, limit }: Props = $props();

const WIDTH = 240;
const HEIGHT = 48;

const range = $derived.by(() => {
	const all = [...(points ?? []), ...(limit === undefined ? [] : [limit])];
	const low = Math.min(...all);
	return { low, span: Math.max(...all) - low || 1 };
});

function y(value: number): number {
	return HEIGHT - 1 - ((value - range.low) / range.span) * (HEIGHT - 2);
}

const line = $derived(
	points && points.length > 1
		? points
				.map(
					(p, i) => `${(i / (points.length - 1)) * WIDTH},${y(p).toFixed(1)}`,
				)
				.join(" ")
		: undefined,
);
</script>

<dl class="a-fig">
	<dt class="t-meta slate">{label}</dt>
	<dd class="t-figure">{value}</dd>
	{#if compare}
		<dd class={["t-meta", tone ? `is-${tone}` : "slate"]}>
			{#if tone}<Mark {tone} />{/if}
			{compare}
		</dd>
	{/if}
	{#if line}
		<svg viewBox="0 0 {WIDTH} {HEIGHT}" preserveAspectRatio="none" aria-hidden="true">
			{#if limit !== undefined}<line x1="0" x2={WIDTH} y1={y(limit)} y2={y(limit)} />{/if}
			<polyline points={line} />
		</svg>
	{/if}
</dl>
