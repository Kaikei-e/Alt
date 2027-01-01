<script lang="ts">
import { getMetrics } from "#lib/api/client/dashboard.js";
import Figure from "#lib/ui/Figure.svelte";
import RecordsPanel from "./RecordsPanel.svelte";
import { formatAt, newestWith, show, useRecords } from "./records.svelte.js";

interface Props {
	windowSeconds: number;
}

let { windowSeconds }: Props = $props();

const three = (value: number) => value.toFixed(3);
const whole = (value: number) => String(Math.round(value));
const percent = (value: number) => `${(value * 100).toFixed(2)}%`;

const FIGURES = [
	{ key: "dbcv_score", label: "DBCV score", short: "DBCV", form: three },
	{
		key: "silhouette_score",
		label: "Silhouette score",
		short: "silhouette",
		form: three,
	},
	{ key: "num_clusters", label: "Clusters", short: undefined, form: whole },
	{ key: "noise_ratio", label: "Noise ratio", short: "noise", form: percent },
];

const metrics = useRecords(() => getMetrics("clustering", windowSeconds, 500));
const figures = $derived(
	FIGURES.map((figure) => {
		const record = newestWith(metrics.rows, figure.key);
		return {
			...figure,
			value: show(record, figure.key, figure.form),
			at: record ? formatAt(record.timestamp) : "Not recorded",
		};
	}),
);
const summary = $derived.by(() => {
	const known = figures
		.filter((figure) => figure.short && figure.value !== "—")
		.map((figure) => `${figure.short} ${figure.value}`);
	return known.length
		? `Latest ${known.join(", ")}.`
		: "No clustering score was recorded.";
});
</script>

<RecordsPanel title="Clustering metrics" what="clustering metrics" {windowSeconds} records={metrics} {summary}>
	<div class="a-figs">
		{#each figures as figure (figure.key)}
			<Figure label={figure.label} value={figure.value} compare={figure.at} />
		{/each}
	</div>

	<table class="a-table">
		<thead>
			<tr>
				<th scope="col">Timestamp</th>
				<th scope="col" class="r">DBCV</th>
				<th scope="col" class="r">Silhouette</th>
				<th scope="col" class="r">Clusters</th>
				<th scope="col" class="r">Noise</th>
			</tr>
		</thead>
		<tbody>
			{#each metrics.rows.slice(0, 50) as metric}
				<tr>
					<td class="num">{formatAt(metric.timestamp)}</td>
					<td class="r">{show(metric, "dbcv_score", three)}</td>
					<td class="r">{show(metric, "silhouette_score", three)}</td>
					<td class="r">{show(metric, "num_clusters", whole)}</td>
					<td class="r">{show(metric, "noise_ratio", percent)}</td>
				</tr>
			{/each}
		</tbody>
	</table>
	{#if metrics.rows.length > 50}
		<p class="note t-meta slate">Showing the newest 50 of {metrics.rows.length} records.</p>
	{/if}
</RecordsPanel>
