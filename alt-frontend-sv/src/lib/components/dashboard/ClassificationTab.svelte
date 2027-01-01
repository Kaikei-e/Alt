<script lang="ts">
import { getMetrics } from "#lib/api/client/dashboard.js";
import Figure from "#lib/ui/Figure.svelte";
import RecordsPanel from "./RecordsPanel.svelte";
import { formatAt, metricValue, show, useRecords } from "./records.svelte.js";

interface Props {
	windowSeconds: number;
}

let { windowSeconds }: Props = $props();

const percent = (value: number) => `${(value * 100).toFixed(2)}%`;
const two = (value: number) => value.toFixed(2);
const four = (value: number) => value.toFixed(4);

const metrics = useRecords(() =>
	getMetrics("classification", windowSeconds, 500),
);
const latest = $derived(metrics.rows[0]);
const summary = $derived(
	metricValue(latest, "accuracy") === undefined
		? "The latest run recorded no accuracy."
		: `Latest run: accuracy ${show(latest, "accuracy", percent)}, macro F1 ${show(latest, "macro_f1", two)}.`,
);
</script>

<RecordsPanel title="Classification metrics" what="classification metrics" {windowSeconds} records={metrics} {summary}>
	<div class="a-figs">
		<Figure label="Latest accuracy" value={show(latest, "accuracy", percent)} compare={formatAt(latest?.timestamp)} />
		<Figure label="Latest macro F1" value={show(latest, "macro_f1", two)} compare={formatAt(latest?.timestamp)} />
		<Figure
			label="Hamming loss"
			value={show(latest, "hamming_loss", four)}
			compare={metricValue(latest, "hamming_loss") === undefined ? "Not measured" : formatAt(latest?.timestamp)}
		/>
	</div>

	<table class="a-table">
		<thead>
			<tr>
				<th scope="col">Timestamp</th>
				<th scope="col" class="r">Accuracy</th>
				<th scope="col" class="r">Macro F1</th>
				<th scope="col" class="r">Hamming loss</th>
			</tr>
		</thead>
		<tbody>
			{#each metrics.rows.slice(0, 50) as metric}
				<tr>
					<td class="num">{formatAt(metric.timestamp)}</td>
					<td class="r">{show(metric, "accuracy", percent)}</td>
					<td class="r">{show(metric, "macro_f1", two)}</td>
					<td class="r">{show(metric, "hamming_loss", four)}</td>
				</tr>
			{/each}
		</tbody>
	</table>
	{#if metrics.rows.length > 50}
		<p class="note t-meta slate">Showing the newest 50 of {metrics.rows.length} records.</p>
	{/if}
</RecordsPanel>
