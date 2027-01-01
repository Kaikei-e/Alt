<script lang="ts">
import type { JobStats, RecentJobSummary } from "#lib/schema/dashboard.js";
import { formatDate, formatTime } from "#lib/ui/format.js";
import Status from "#lib/ui/Status.svelte";
import {
	calculateJobMetrics,
	getPerformanceLabel,
} from "#lib/utils/stageMetrics.js";
import {
	doneCount,
	KINDS,
	kindOf,
	span,
	stageName,
	startedBy,
	stateOf,
	words,
} from "./jobView";

interface Props {
	job: RecentJobSummary;
	stats: JobStats;
}

const { job, stats }: Props = $props();

const metrics = $derived(
	calculateJobMetrics(
		job.status_history,
		job.kicked_at,
		job.status,
		job.duration_secs,
		stats.avg_duration_secs,
	),
);
const kind = $derived(kindOf(job));
const performance = $derived(
	getPerformanceLabel(metrics.performanceRatio).label,
);
const delta = $derived(
	stats.avg_duration_secs && metrics.totalDurationSecs
		? metrics.totalDurationSecs - stats.avg_duration_secs
		: null,
);
const against = $derived.by(() => {
	if (delta === null) return "–";
	if (delta === 0) return "the same";
	return `${span(Math.abs(delta))} ${delta > 0 ? "slower" : "faster"}`;
});
const longest = $derived(
	Math.max(1, ...metrics.stageDurations.map((s) => s.durationSecs)),
);
const total = $derived(
	metrics.stageDurations.reduce((sum, s) => sum + s.durationSecs, 0),
);

// Seconds matter when a transition is matched against a log line.
function clock(iso: string): string {
	return `${formatTime(iso)}:${String(new Date(iso).getSeconds()).padStart(2, "0")}`;
}
</script>

<div class="detail">
	<p class="t-code">{job.job_id}</p>
	<dl class="facts">
		<div><dt>Started</dt><dd>{formatDate(job.kicked_at)}, {formatTime(job.kicked_at)}</dd></div>
		<div><dt>Duration</dt><dd>{span(job.duration_secs)}</dd></div>
		<div><dt>Started by</dt><dd>{words(startedBy(job.trigger_source))}</dd></div>
		<div><dt>Last stage</dt><dd>{job.last_stage ? stageName(job.last_stage) : "–"}</dd></div>
		<div><dt>Performance</dt><dd>{performance === "-" ? "–" : performance}</dd></div>
		<div>
			<dt>Against average</dt>
			<dd>{against}</dd>
		</div>
		{#if kind === "recap"}
			<div><dt>Stages</dt><dd>{doneCount(job)} of {metrics.stageDurations.length}</dd></div>
		{:else}
			<div><dt>Kind</dt><dd>{KINDS[kind]}</dd></div>
		{/if}
	</dl>

	{#if kind === "recap"}
	<h3 class="t-section">Stage duration</h3>
	<ul>
		{#each metrics.stageDurations as stage (stage.stage)}
			<li class="took">
				<span>{stageName(stage.stage)}</span>
				<span class="bar" aria-hidden="true"><span style:width="{(stage.durationSecs / longest) * 100}%"></span></span>
				<span class="num">{stage.durationSecs > 0 ? span(stage.durationSecs) : "–"}</span>
			</li>
		{/each}
		<li class="took"><b>Total</b><span></span><b class="num">{span(total)}</b></li>
	</ul>
	{/if}

	<h3 class="t-section">Status history</h3>
	{#if job.status_history.length === 0}
		<p class="t-meta slate">No status history.</p>
	{:else}
		<ol>
			{#each job.status_history as step (step.id)}
				<li class="step">
					<span class="num slate">{clock(step.transitioned_at)}</span>
					<Status {...stateOf(step.status)} />
					<span>{step.stage ? stageName(step.stage) : ""}</span>
					{#if step.reason}<span class="reason slate">{step.reason}</span>{/if}
				</li>
			{/each}
		</ol>
	{/if}
</div>

<style>
	.detail {
		font-size: var(--text-meta);
		line-height: var(--text-meta--line-height);
		overflow-wrap: anywhere;
	}
	.facts {
		display: grid;
		grid-template-columns: repeat(auto-fill, minmax(8rem, 1fr));
		gap: var(--space-3);
		margin-top: var(--space-3);
	}
	dt {
		color: var(--alt-slate);
	}
	h3 {
		margin-top: var(--space-5);
	}
	.took,
	.step {
		display: grid;
		align-items: center;
		gap: var(--space-2);
		padding: var(--space-1) 0;
		border-bottom: var(--rule-row) solid var(--surface-border);
	}
	.took {
		grid-template-columns: 6rem minmax(0, 1fr) 5rem;
	}
	.took > :last-child {
		text-align: right;
	}
	.bar > span {
		display: block;
		height: var(--space-1);
		background: var(--alt-slate);
	}
	.step {
		grid-template-columns: 4.5rem 7rem minmax(0, 1fr);
	}
	.reason {
		grid-column: 2 / -1;
	}
</style>
