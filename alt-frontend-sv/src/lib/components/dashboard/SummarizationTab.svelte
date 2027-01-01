<script lang="ts">
import { getMetrics } from "#lib/api/client/dashboard.js";
import Figure from "#lib/ui/Figure.svelte";
import { formatCount } from "#lib/ui/format.js";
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

const two = (value: number) => value.toFixed(2);
const whole = (value: number) => formatCount(Math.round(value));

const FIGURES = [
	{
		key: "faithfulness",
		label: "Alignment (faithfulness)",
		word: "faithfulness",
		unit: "",
		form: two,
		missing: "Not recorded",
	},
	{
		key: "coverage_score",
		label: "Coverage score",
		word: undefined,
		unit: "",
		form: two,
		missing: "Not measured",
	},
	{
		key: "json_validation_errors",
		label: "JSON errors",
		word: undefined,
		unit: "",
		form: whole,
		missing: "Not recorded",
	},
	{
		key: "mmr_diversity",
		label: "MMR diversity",
		word: undefined,
		unit: "",
		form: two,
		missing: "Not measured",
	},
	{
		key: "processing_time_ms",
		label: "Processing time (ms)",
		word: "processing time",
		unit: " ms",
		form: whole,
		missing: "Not recorded",
	},
];

const metrics = useRecords(() =>
	getMetrics("summarization", windowSeconds, CAP),
);
const figures = $derived(
	FIGURES.map((figure) => {
		const record = newestWith(metrics.rows, figure.key);
		return {
			...figure,
			value: show(record, figure.key, figure.form),
			at: record ? formatAt(record.timestamp) : figure.missing,
		};
	}),
);
const summary = $derived.by(() => {
	const known = figures
		.filter((figure) => figure.word && figure.value !== "—")
		.map((figure) => `${figure.word} ${figure.value}${figure.unit}`);
	return known.length
		? `Latest ${known.join(", ")}.`
		: "No summarization score was recorded.";
});
</script>

<RecordsPanel title="Summarization metrics" what="summarization metrics" {windowSeconds} records={metrics} {summary}>
	<div class="a-figs">
		{#each figures as figure (figure.key)}
			<Figure label={figure.label} value={figure.value} compare={figure.at} />
		{/each}
	</div>

	<table class="a-table">
		<thead>
			<tr>
				<th scope="col">Timestamp</th>
				<th scope="col" class="r">Faithfulness</th>
				<th scope="col" class="r">Coverage</th>
				<th scope="col" class="r">Processing time (ms)</th>
			</tr>
		</thead>
		<tbody>
			{#each metrics.rows.slice(0, 50) as metric}
				<tr>
					<td class="num">{formatAt(metric.timestamp)}</td>
					<td class="r">{show(metric, "faithfulness", two)}</td>
					<td class="r">{show(metric, "coverage_score", two)}</td>
					<td class="r">{show(metric, "processing_time_ms", whole)}</td>
				</tr>
			{/each}
		</tbody>
	</table>
	{#if metrics.rows.length > 50}
		<p class="note t-meta slate">{shownNote(50, metrics.rows.length)}</p>
	{/if}
</RecordsPanel>
