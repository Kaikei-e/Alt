<script lang="ts">
import { getRecapJobs } from "#lib/api/client/dashboard.js";
import {
	stageName,
	stateOf,
} from "#lib/components/recap/job-status/jobView.js";
import type { JobStatus } from "#lib/schema/dashboard.js";
import Button from "#lib/ui/Button.svelte";
import { formatCount, pluralize } from "#lib/ui/format.js";
import Status from "#lib/ui/Status.svelte";
import RecordsPanel from "./RecordsPanel.svelte";
import { CAP, formatAt, RANGE_WORDS, useRecords } from "./records.svelte.js";

interface Props {
	windowSeconds: number;
}

let { windowSeconds }: Props = $props();

const jobs = useRecords(() => getRecapJobs(fetch, windowSeconds, CAP));

const failed = $derived(jobs.rows.filter((j) => j.status === "failed").length);
const summary = $derived(
	jobs.rows.length < CAP
		? `${formatCount(failed)} of ${pluralize(jobs.rows.length, "job")} failed in the last ${RANGE_WORDS[windowSeconds]}.`
		: `${formatCount(failed)} of the newest ${CAP} jobs failed.`,
);
</script>

{#snippet refresh()}
	<Button variant="quiet" busy={jobs.busy} onclick={jobs.retry}>Refresh</Button>
{/snippet}

<RecordsPanel title="Recap Jobs History" what="jobs" {windowSeconds} records={jobs} {summary} action={refresh}>
	<p class="note t-meta slate">Includes morning updates and topic cards jobs.</p>
	<table class="a-table">
		<thead>
			<tr>
				<th scope="col" class="job">Job</th>
				<th scope="col">Kicked at</th>
				<th scope="col">Updated at</th>
			</tr>
		</thead>
		<tbody>
			{#each jobs.rows as job (job.job_id)}
				{@const state = stateOf(job.status as JobStatus)}
				<tr>
					<td>
						<Status tone={state.tone} label={job.status === "morning_completed" ? "Done, morning update" : state.label} />
						<span class="line t-code">{job.job_id}</span>
						{#if job.last_stage}
							<span class="line t-meta slate">Last stage: {stageName(job.last_stage)} <span class="t-code">{job.last_stage}</span></span>
						{:else}
							<span class="line t-meta slate">Last stage: —</span>
						{/if}
					</td>
					<td class="num">{formatAt(job.kicked_at)}</td>
					<td class="num">{formatAt(job.updated_at)}</td>
				</tr>
			{/each}
		</tbody>
	</table>
</RecordsPanel>

<style>
	.line {
		display: block;
		overflow-wrap: anywhere;
	}
	.job {
		width: 56%;
	}
</style>
