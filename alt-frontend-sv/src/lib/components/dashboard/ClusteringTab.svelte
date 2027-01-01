<script lang="ts">
import { getMetrics } from "#lib/api/client/dashboard.js";
import Figure from "#lib/ui/Figure.svelte";
import RecordsPanel from "./RecordsPanel.svelte";
import {
	CAP,
	formatAt,
	newestWith,
	show,
	shownNote,
	useRecords,
} from "./records.svelte.js";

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

const metrics = useRecords(() => getMetrics("clustering", windowSeconds, CAP));
const latest = $derived(metrics.rows[0]);
// The scores are the latest run's; only the cluster count, absent there, may be older.
const figures = $derived(
	FIGURES.map((figure) => {
		const record = figure.short ? latest : newestWith(metrics.rows, figure.key);
		const value = show(record, figure.key, figure.form);
		return {
			...figure,
			value,
			at: value === "—" ? "Not measured" : formatAt(record?.timestamp),
		};
	}),
);
const summary = $derived.by(() => {
	const scores = figures.filter((figure) => figure.short);
	if (scores.every((figure) => figure.value === "—")) {
		return "The latest run measured no clustering score.";
	}
	const words = scores.map(
		(figure) =>
			`${figure.short} ${figure.value === "—" ? "not measured" : figure.value}`,
	);
	return `Latest run: ${words.join(", ")}.`;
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
		<p class="note t-meta slate">{shownNote(50, metrics.rows.length)}</p>
	{/if}
</RecordsPanel>
