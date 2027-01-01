<script lang="ts">
import { getLogs } from "#lib/api/client/dashboard.js";
import Figure from "#lib/ui/Figure.svelte";
import { formatCount, pluralize } from "#lib/ui/format.js";
import RecordsPanel from "./RecordsPanel.svelte";
import {
	CAP,
	formatAt,
	RANGE_WORDS,
	shownNote,
	useRecords,
} from "./records.svelte.js";

interface Props {
	windowSeconds: number;
}

let { windowSeconds }: Props = $props();

const SOURCE = "Only recap-subworker writes to this error log.";

const logs = useRecords(() => getLogs(windowSeconds, CAP));

let chosen = $state("All");
const types = $derived([...new Set(logs.rows.map((log) => log.error_type))]);
// A new time range may not have the chosen type.
const selected = $derived(types.includes(chosen) ? chosen : "All");
const filtered = $derived(
	selected === "All"
		? logs.rows
		: logs.rows.filter((log) => log.error_type === selected),
);
const capped = $derived(logs.rows.length >= CAP);
const summary = $derived(
	`${capped ? `The newest ${CAP} errors` : pluralize(logs.rows.length, "error")} in the last ${RANGE_WORDS[windowSeconds]}, of ${pluralize(types.length, "type")}, the latest at ${formatAt(logs.rows[0]?.timestamp)}.`,
);
</script>

<RecordsPanel title="Log Analysis" what="log errors" {windowSeconds} records={logs} {summary} source={SOURCE}>
	<p class="note t-meta slate">{SOURCE}</p>
	<div class="a-figs">
		<Figure label="Errors recorded" value={capped ? `${CAP} or more` : formatCount(logs.rows.length)} />
		<Figure label="Unique error types" value={formatCount(types.length)} compare={capped ? `Among the newest ${CAP} errors` : undefined} />
	</div>

	<div class="a-field filter">
		<label for="error-type-select">Filter by error type</label>
		<select id="error-type-select" class="a-input" value={selected} onchange={(event) => { chosen = event.currentTarget.value; }}>
			{#each ["All", ...types] as type (type)}
				<option value={type}>{type}</option>
			{/each}
		</select>
	</div>

	<table class="a-table">
		<thead>
			<tr>
				<th scope="col">Error</th>
				<th scope="col">Timestamp</th>
			</tr>
		</thead>
		<tbody>
			{#each filtered.slice(0, 100) as log}
				<tr>
					<td>
						<span class="t-code">{log.error_type}</span>
						<span class="line">{log.error_message || log.raw_line || "—"}</span>
						<span class="line t-meta slate">{log.service || "Unknown service"}</span>
					</td>
					<td class="num when">{formatAt(log.timestamp)}</td>
				</tr>
			{/each}
		</tbody>
	</table>
	{#if filtered.length > 100}
		<p class="note t-meta slate">{filtered.length < CAP ? shownNote(100, filtered.length) : `Showing 100 of the newest ${CAP} errors.`}</p>
	{/if}
</RecordsPanel>

<style>
	.filter {
		margin-top: var(--space-5);
		max-width: 24rem;
	}
	.line {
		display: block;
		overflow-wrap: anywhere;
	}
	.t-code {
		overflow-wrap: anywhere;
	}
	.when {
		width: 7rem;
	}
</style>
