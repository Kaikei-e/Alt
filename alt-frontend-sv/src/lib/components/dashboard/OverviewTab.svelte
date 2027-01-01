<script lang="ts">
import { getOverview } from "#lib/api/client/dashboard.js";
import { pluralize } from "#lib/ui/format.js";
import RecordsPanel from "./RecordsPanel.svelte";
import { formatAt, RANGE_WORDS, useRecords } from "./records.svelte.js";

interface Props {
	windowSeconds: number;
}

let { windowSeconds }: Props = $props();

// The server answers with 200 records at most.
const LIMIT = 200;

const activities = useRecords(() => getOverview(windowSeconds, LIMIT));

const summary = $derived(
	`${
		activities.rows.length < LIMIT
			? `${pluralize(activities.rows.length, "metric record")} in the last ${RANGE_WORDS[windowSeconds]}`
			: `The newest ${LIMIT} metric records of the last ${RANGE_WORDS[windowSeconds]}`
	}, the latest at ${formatAt(activities.rows[0]?.timestamp)}.`,
);
</script>

<RecordsPanel title="Recent activity" what="recent activity" {windowSeconds} records={activities} {summary}>
	<table class="a-table">
		<thead>
			<tr>
				<th scope="col">Job ID</th>
				<th scope="col">Metric type</th>
				<th scope="col">Timestamp</th>
			</tr>
		</thead>
		<tbody>
			{#each activities.rows as activity}
				<tr>
					<td class="t-code">{activity.job_id || "—"}</td>
					<td class="word">{activity.metric_type.charAt(0).toUpperCase() + activity.metric_type.slice(1)}</td>
					<td class="num">{formatAt(activity.timestamp)}</td>
				</tr>
			{/each}
		</tbody>
	</table>
</RecordsPanel>
