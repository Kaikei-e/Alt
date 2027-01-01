<script lang="ts">
import { getJobs } from "#lib/api/client/dashboard.js";
import { span, words } from "#lib/components/recap/job-status/jobView.js";
import type { AdminJob } from "#lib/schema/dashboard.js";
import Figure from "#lib/ui/Figure.svelte";
import { formatCount } from "#lib/ui/format.js";
import type { Tone } from "#lib/ui/Mark.svelte";
import Status from "#lib/ui/Status.svelte";
import RecordsPanel from "./RecordsPanel.svelte";
import { CAP, formatAt, RANGE_WORDS, useRecords } from "./records.svelte.js";

interface Props {
	windowSeconds: number;
}

let { windowSeconds }: Props = $props();

const TONES: Record<string, Tone> = {
	succeeded: "ok",
	partial: "warn",
	failed: "bad",
};
const jobs = useRecords(() => getJobs(windowSeconds, CAP));

const running = $derived(
	jobs.rows.filter((j) => j.status === "running").length,
);
const failed = $derived(jobs.rows.filter((j) => j.status === "failed").length);
const succeeded = $derived(
	jobs.rows.filter((j) => j.status === "succeeded" || j.status === "partial")
		.length,
);
const summary = $derived(
	`${formatCount(failed)} failed, ${formatCount(running)} running, ${formatCount(succeeded)} succeeded or partial ${jobs.rows.length < CAP ? `in the last ${RANGE_WORDS[windowSeconds]}` : `among the newest ${CAP}`}.`,
);

function duration(job: AdminJob): string {
	if (!job.finished_at) return "—";
	const ms = Date.parse(job.finished_at) - Date.parse(job.started_at);
	return span(Math.round(ms / 1000));
}
</script>

<RecordsPanel title="Admin Jobs (Graph / Learning)" what="admin jobs" {windowSeconds} records={jobs} {summary}>
	<div class="a-figs">
		<Figure label="Failed" value={formatCount(failed)} />
		<Figure label="Running" value={formatCount(running)} />
		<Figure label="Succeeded or partial" value={formatCount(succeeded)} />
	</div>

	<table class="a-table">
		<thead>
			<tr>
				<th scope="col" class="job">Job</th>
				<th scope="col">Status</th>
				<th scope="col">Started at</th>
				<th scope="col" class="r">Duration</th>
			</tr>
		</thead>
		<tbody>
			{#each jobs.rows as job (job.job_id)}
				<tr class={{ "has-error": job.error }}>
					<td>
						<span>{words(job.kind)}</span>
						<span class="line t-code">{job.job_id}</span>
					</td>
					<td><Status tone={TONES[job.status] ?? "none"} label={words(job.status)} /></td>
					<td class="num">{formatAt(job.started_at)}</td>
					<td class="r">{duration(job)}</td>
				</tr>
				{#if job.error}
					<tr>
						<td class="error" colspan="4">Error: {job.error}</td>
					</tr>
				{/if}
			{/each}
		</tbody>
	</table>
</RecordsPanel>

<style>
	.line {
		display: block;
		overflow-wrap: anywhere;
	}
	.a-table tr.has-error td {
		border-bottom: 0;
	}
	.a-table td.error {
		height: auto;
		color: var(--alt-error);
		overflow-wrap: anywhere;
	}
	.job {
		width: 48%;
	}
</style>
