<script lang="ts">
import type { MetricResult } from "#lib/gen/alt/admin_monitor/v1/admin_monitor_pb.js";
import Status from "#lib/ui/Status.svelte";
import { type SimpleSeries, serviceHealthRows } from "./util";

// notInstrumented is still a list because it is the one thing the series
// cannot tell us: these services have no scrape job at all, so they never
// produce an `up` sample and must be labelled as uninstrumented rather than
// left off the table where they would read as "nothing to worry about".
let {
	availability,
	notInstrumented = ["pre-processor", "auth-hub", "rask-log-aggregator"],
}: {
	availability: MetricResult | undefined;
	notInstrumented?: string[];
} = $props();

// Rows come from the series, not from a job list kept here: a hardcoded list
// drops any job it has not been taught about, so a fully-down service renders
// as no row at all instead of a red one. See serviceHealthRows in ./util.
const rows = $derived(() =>
	serviceHealthRows(
		(availability?.series ?? []).map<SimpleSeries>((s) => ({
			labels: s.labels ?? {},
			points: s.points.map((p) => ({ time: p.time, value: p.value })),
		})),
	).sort((a, b) => Number(a.up >= 1) - Number(b.up >= 1)),
);
</script>

<table class="a-table" aria-label="Service availability">
	<thead>
		<tr>
			<th scope="col">Service</th>
			<th scope="col">Status</th>
		</tr>
	</thead>
	<tbody>
		{#if rows().length === 0}
			<tr>
				<td>Awaiting a snapshot from Prometheus</td>
				<td><Status tone="none" label="No data" /></td>
			</tr>
		{/if}
		{#each rows() as row (row.job)}
			<tr>
				<td class="t-code">{row.job}</td>
				<td>
					<Status tone={row.up >= 1 ? "ok" : "bad"} label={row.up >= 1 ? "Up" : "Down"} />
				</td>
			</tr>
		{/each}
		{#each notInstrumented as job (job)}
			<tr>
				<td class="t-code slate">{job}</td>
				<td><Status tone="none" label="Not instrumented" /></td>
			</tr>
		{/each}
	</tbody>
</table>

<style>
	table {
		margin-top: var(--space-3);
	}
	td:first-child {
		overflow-wrap: anywhere;
	}
</style>
