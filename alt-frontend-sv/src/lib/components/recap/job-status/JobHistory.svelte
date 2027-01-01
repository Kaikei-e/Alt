<script lang="ts">
import * as Sheet from "#lib/components/ui/sheet/index.js";
import type { JobStats, RecentJobSummary } from "#lib/schema/dashboard.js";
import { isDesktop } from "#lib/stores/viewport.svelte.js";
import { formatDate, formatTime } from "#lib/ui/format.js";
import StateBlock from "#lib/ui/StateBlock.svelte";
import Status from "#lib/ui/Status.svelte";
import JobDetail from "./JobDetail.svelte";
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
	jobs: RecentJobSummary[];
	stats: JobStats;
}

const { jobs, stats }: Props = $props();

// Kept as it was opened, so a poll that drops the job leaves what is being read.
let opened = $state<RecentJobSummary>();
const current = $derived(
	jobs.find((j) => j.job_id === opened?.job_id) ?? opened,
);

function toggle(job: RecentJobSummary) {
	opened = opened?.job_id === job.job_id ? undefined : job;
}

function stages(job: RecentJobSummary): string {
	const kind = kindOf(job);
	if (kind === "unknown") {
		return job.status === "failed" ? "no stage finished" : "–";
	}
	if (kind !== "recap") return KINDS[kind];
	if (job.status !== "failed") return `${doneCount(job)} of 8`;
	return job.last_stage
		? `stopped after ${stageName(job.last_stage)}`
		: "stopped";
}
</script>

{#if jobs.length === 0}
	<StateBlock state="empty" title="No jobs in this window." />
{:else}
	<div class="head t-micro slate" aria-hidden="true">
		<span>State</span><span>Started</span><span>Time</span><span>Stages</span><span>Started by</span><span>Job</span>
	</div>
	<ul>
		{#each jobs as job (job.job_id)}
			{@const open = opened?.job_id === job.job_id}
			<li data-role="job-row" data-status={job.status}>
				<button
					type="button"
					class="row t-ui"
					data-testid="job-row-toggle"
					aria-expanded={isDesktop() ? open : undefined}
					onclick={() => toggle(job)}
				>
					<span class="state"><Status {...stateOf(job.status)} /></span>
					<span class="when num">{formatDate(job.kicked_at)}, {formatTime(job.kicked_at)}</span>
					<span class="time num">{span(job.duration_secs)}</span>
					<span class="meta">
						<span class="by">{words(startedBy(job.trigger_source))}</span>
						<span class="stages">{stages(job)}</span>
					</span>
					<span class="id t-code" title={job.job_id}>{job.job_id.slice(0, 12)}</span>
				</button>
				{#if open && isDesktop()}
					<div class="under"><JobDetail job={current ?? job} {stats} /></div>
				{/if}
			</li>
		{/each}
	</ul>
{/if}

<Sheet.Root
	open={!isDesktop() && current !== undefined}
	onOpenChange={(value) => {
		if (!value) opened = undefined;
	}}
>
	<Sheet.Content
		side="bottom"
		class="max-h-[85dvh] gap-0 overflow-y-auto p-5"
		data-testid="mobile-job-detail-sheet"
	>
		<Sheet.Title class="t-section mb-3">Job details</Sheet.Title>
		{#if current}
			<Sheet.Description class="sr-only">{stateOf(current.status).label}</Sheet.Description>
			<Status {...stateOf(current.status)} />
			<JobDetail job={current} {stats} />
		{/if}
	</Sheet.Content>
</Sheet.Root>

<style>
	.head {
		display: none;
	}
	li {
		border-bottom: var(--rule-row) solid var(--surface-border);
	}
	.row {
		display: grid;
		width: 100%;
		grid-template-columns: 6rem minmax(0, 1fr) auto;
		grid-template-areas:
			"state when time"
			"state meta time";
		align-items: center;
		column-gap: var(--space-2);
		padding: var(--space-2) 0;
		min-height: var(--target);
		/* The fixed actions would otherwise cover a row brought into view. */
		scroll-margin-bottom: calc(var(--bottom-nav) + var(--space-16));
		text-align: left;
		touch-action: manipulation;
	}
	.row:active {
		background: var(--surface-2);
	}
	@media (hover: hover) {
		.row:hover {
			background: var(--surface-2);
		}
	}
	.state {
		grid-area: state;
	}
	.when {
		grid-area: when;
	}
	.time {
		grid-area: time;
	}
	.by,
	.stages {
		color: var(--alt-slate);
		font-size: var(--text-meta);
		font-weight: 400;
	}
	/* Wraps on a narrow phone; beside the sidebar its two parts are columns of the row. */
	.meta {
		grid-area: meta;
		display: flex;
		flex-wrap: wrap;
		column-gap: var(--space-2);
	}
	.by {
		grid-area: by;
	}
	.stages {
		grid-area: stages;
	}
	.stages::before {
		content: "· ";
	}
	.id {
		display: none;
	}
	.under {
		padding: var(--space-3) 0 var(--space-5);
	}
	@media (width >= 64rem) {
		.meta {
			display: contents;
		}
		.head,
		.row {
			display: grid;
			grid-template-columns: 5.5rem minmax(0, 11rem) 5rem minmax(8rem, 1fr) 4.5rem 6.5rem;
			grid-template-areas: "state when time stages by id";
			column-gap: var(--space-2);
		}
		.head {
			padding-bottom: var(--space-2);
			border-bottom: var(--rule-head) solid var(--alt-charcoal);
		}
		.row {
			min-height: var(--target-wide);
			font-weight: 400;
			scroll-margin-bottom: var(--space-16);
		}
		.by,
		.stages {
			color: inherit;
			font-size: inherit;
			font-weight: inherit;
		}
		.stages::before {
			content: none;
		}
		.id {
			display: inline;
			grid-area: id;
		}
	}
</style>
