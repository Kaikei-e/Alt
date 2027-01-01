<script lang="ts">
import { onDestroy, onMount, tick } from "svelte";
import {
	triggerRecapJob,
	triggerTopicCardsJob,
} from "#lib/api/client/dashboard.js";
import JobHistory from "#lib/components/recap/job-status/JobHistory.svelte";
import JobStages from "#lib/components/recap/job-status/JobStages.svelte";
import {
	activeDone,
	kindOf,
	span,
	stageName,
	startedBy,
} from "#lib/components/recap/job-status/jobView.js";
import { useJobProgress } from "#lib/hooks/useJobProgress.svelte.js";
import type { ActiveJobInfo, TimeWindow } from "#lib/schema/dashboard.js";
import { getLoadingStore } from "#lib/stores/loading.svelte.js";
import { isDesktop } from "#lib/stores/viewport.svelte.js";
import BackHeader from "#lib/ui/BackHeader.svelte";
import Button from "#lib/ui/Button.svelte";
import Figure from "#lib/ui/Figure.svelte";
import { formatTime, pluralize } from "#lib/ui/format.js";
import Notice from "#lib/ui/Notice.svelte";
import ScreenHeader from "#lib/ui/ScreenHeader.svelte";
import Section from "#lib/ui/Section.svelte";
import Segmented from "#lib/ui/Segmented.svelte";
import StateBlock from "#lib/ui/StateBlock.svelte";
import Status from "#lib/ui/Status.svelte";

const loadingStore = getLoadingStore();

const timeWindows: { label: string; value: TimeWindow }[] = [
	{ label: "4 h", value: "4h" },
	{ label: "24 h", value: "24h" },
	{ label: "3 d", value: "3d" },
	{ label: "7 d", value: "7d" },
];

const jobProgress = useJobProgress({
	initialWindow: "24h",
	pollInterval: 5000,
});

let triggering = $state(false);
let triggeringCards = $state(false);
let triggerError = $state<string | null>(null);
let triggerSuccess = $state<string | null>(null);
let justStartedJobId = $state<string | null>(null);

const triggerTimers: ReturnType<typeof setTimeout>[] = [];

function scheduleTriggerTimer(fn: () => void, ms: number) {
	const id = setTimeout(() => {
		const idx = triggerTimers.indexOf(id);
		if (idx >= 0) triggerTimers.splice(idx, 1);
		fn();
	}, ms);
	triggerTimers.push(id);
}

onDestroy(() => {
	for (const id of triggerTimers) clearTimeout(id);
	triggerTimers.length = 0;
});

onMount(async () => {
	loadingStore.startLoading();
	await jobProgress.fetchData();
	loadingStore.stopLoading();
	jobProgress.startPolling();
});

// Polling starts after the first answer, so "not polling" alone is no pause.
let paused = $state(false);
let retrying = $state(false);
let headlineElement = $state<HTMLElement>();

async function retry() {
	retrying = true;
	await jobProgress.refresh();
	retrying = false;
	await tick();
	// The button goes with the failure; leave the focus somewhere.
	if (document.activeElement === document.body) headlineElement?.focus();
}

function togglePolling() {
	paused = jobProgress.isPolling;
	if (jobProgress.isPolling) {
		jobProgress.stopPolling();
	} else {
		jobProgress.startPolling();
	}
}

async function handleTriggerJob() {
	if (triggering || triggeringCards || justStartedJobId || hasRunningJob)
		return;

	triggering = true;
	triggerError = null;
	triggerSuccess = null;

	try {
		const result = await triggerRecapJob(fetch);
		justStartedJobId = result.job_id;
		triggerSuccess = `Job ${result.job_id.slice(0, 8)} started with ${pluralize(result.genres.length, "genre")}`;

		scheduleTriggerTimer(() => {
			void jobProgress
				.refresh()
				.then(() => {
					if (jobProgress.data?.active_job) {
						justStartedJobId = null;
					}
				})
				.catch((err) => {
					console.error("Failed to refresh job progress:", err);
				});
		}, 1000);

		scheduleTriggerTimer(() => {
			justStartedJobId = null;
		}, 10000);

		scheduleTriggerTimer(() => {
			triggerSuccess = null;
		}, 5000);
	} catch (e) {
		console.error("Could not start the job", e);
		triggerError =
			(e as { status?: number }).status === 409
				? "A recap job is already running."
				: "Could not start the job.";
		justStartedJobId = null;
	} finally {
		triggering = false;
	}
}

function mapCardsTriggerError(e: unknown): string {
	if (e && typeof e === "object" && "status" in e) {
		if (e.status === 409) return "A topic cards job is already running.";
		if (e.status === 503)
			return "Topic cards are not configured on the server.";
	}
	return "Could not start the topic cards job.";
}

async function handleTriggerCardsJob() {
	if (triggering || triggeringCards || justStartedJobId || hasRunningJob)
		return;

	triggeringCards = true;
	triggerError = null;
	triggerSuccess = null;

	try {
		const result = await triggerTopicCardsJob(fetch);
		justStartedJobId = result.job_id;
		triggerSuccess = "Topic cards job started";

		scheduleTriggerTimer(() => {
			void jobProgress
				.refresh()
				.then(() => {
					if (jobProgress.data?.active_job) {
						justStartedJobId = null;
					}
				})
				.catch((err) => {
					console.error("Failed to refresh job progress:", err);
				});
		}, 1000);

		scheduleTriggerTimer(() => {
			justStartedJobId = null;
		}, 10000);

		scheduleTriggerTimer(() => {
			triggerSuccess = null;
		}, 5000);
	} catch (e) {
		triggerError = mapCardsTriggerError(e);
		justStartedJobId = null;
	} finally {
		triggeringCards = false;
	}
}

const data = $derived(jobProgress.data);
const active = $derived(data?.active_job);
const hasRunningJob = $derived(active != null);
const blocked = $derived(
	triggering || triggeringCards || hasRunningJob || justStartedJobId !== null,
);

const reason = $derived.by(() => {
	if (justStartedJobId) return "Job is starting…";
	if (!active) return undefined;
	const source = active.trigger_source === "user" ? "user" : "system";
	return `A ${source} job is already running`;
});

const newestFirst = $derived(
	[...(data?.recent_jobs ?? [])].sort(
		(a, b) => Date.parse(b.kicked_at) - Date.parse(a.kicked_at),
	),
);

// A morning update that starts during a recap becomes the "active" job, so the list is asked too.
const shown = $derived.by(() => {
	if (!active) return undefined;
	const history =
		newestFirst.find((j) => j.job_id === active.job_id)?.status_history ?? [];
	const own = kindOf({ ...active, status_history: history });
	const recap =
		own === "recap"
			? undefined
			: newestFirst.find(
					(j) => j.status === "running" && kindOf(j) === "recap",
				);
	if (!recap) return { job: active, history, kind: own };
	const job: ActiveJobInfo = {
		...recap,
		current_stage: recap.last_stage,
		stage_index: 0,
		stages_completed: [],
		genre_progress: {},
		total_articles: null,
		user_article_count: null,
		sub_stage_progress: null,
	};
	return { job, history: recap.status_history, kind: "recap" as const };
});

const live = $derived(!jobProgress.stale && !paused);

const RUNNING = {
	recap: "A recap",
	morning: "A morning update",
	cards: "A topic cards job",
	unknown: "A job",
};

const headline = $derived.by(() => {
	if (!data) return "";
	const at = live ? "" : ` at ${formatTime(new Date(received))}`;
	const was = (verb: string) => (live ? `is ${verb}` : `was ${verb}${at}`);
	if (shown) {
		const what = RUNNING[shown.kind];
		if (shown.kind === "unknown") return `${what} ${was("starting")}.`;
		return shown.kind === "recap"
			? `${what} ${was("running")}, ${activeDone(shown.job)} of 8 stages done`
			: `${what} ${was("running")}.`;
	}
	const ours = newestFirst.filter((j) =>
		["recap", "unknown"].includes(kindOf(j)),
	);
	const ended = ours.find(
		(j) =>
			kindOf(j) === "recap" &&
			(j.status === "completed" || j.status === "failed"),
	);
	const outcome = (subject: string) => {
		if (!ended) return "";
		if (ended.status === "completed") return ` ${subject} finished.`;
		const after = ended.last_stage
			? ` after ${stageName(ended.last_stage)}`
			: "";
		return ` ${subject} failed${after}.`;
	};
	const newest = ours[0];
	if (newest && kindOf(newest) === "unknown") {
		const first =
			newest.status === "failed"
				? "A job failed before its first stage."
				: `A job ${was("starting")}.`;
		return `${first}${outcome("The last recap")}`;
	}
	if (newest?.status === "pending") return `A recap ${was("starting")}.`;
	return `No recap ${was("running")}.${outcome("The last one")}`;
});

// The figure beside it counts one day, so an older stage would not belong to it.
const stoppedAfter = $derived(
	newestFirst.find(
		(j) =>
			j.status === "failed" &&
			kindOf(j) === "recap" &&
			now - Date.parse(j.kicked_at) < 86_400_000,
	)?.last_stage,
);

// The rate is also 0 on a day without jobs, so the job count decides.
const successRate = $derived.by(() => {
	const stats = data?.stats;
	if (!stats?.total_jobs_24h) return "—";
	return `${Math.round(stats.success_rate_24h * 1000) / 10}%`;
});

let now = $state(Date.now());
let received = $state(0);
$effect(() => {
	if (jobProgress.data) received = Date.now();
});
onMount(() => {
	const tick = setInterval(() => {
		now = Date.now();
	}, 1000);
	return () => clearInterval(tick);
});
const age = $derived(Math.max(0, Math.round((now - received) / 1000)));

const elapsed = $derived(
	shown
		? Math.max(
				0,
				Math.floor(
					((live ? now : received) - Date.parse(shown.job.kicked_at)) / 1000,
				),
			)
		: 0,
);

const connection = $derived.by(() => {
	if (jobProgress.stale || (!data && jobProgress.error)) {
		return { tone: "warn" as const, label: "Offline" };
	}
	if (!data) return { tone: "none" as const, label: "Connecting" };
	return paused
		? { tone: "none" as const, label: "Paused" }
		: { tone: "ok" as const, label: "Live" };
});
</script>

<svelte:head>
	<title>Job Status - Alt</title>
</svelte:head>

{#snippet updates()}
	<span class="updates">
		<Status {...connection} />
		{#if !isDesktop() && data}
			<span class="t-meta slate num">{age} s ago</span>
		{/if}
		{#if isDesktop() || paused}
			<Button variant="quiet" onclick={togglePolling} data-role="auto-refresh">
				{paused ? "Start live updates" : "Stop live updates"}
			</Button>
		{/if}
	</span>
{/snippet}

{#snippet windows()}
	<div class="windows">
		<Segmented
			label="Time window"
			options={timeWindows}
			value={jobProgress.currentWindow}
			onchange={(window) => jobProgress.setWindow(window)}
		/>
	</div>
{/snippet}

<div class="a-page" data-role="job-status-page">
	{#if isDesktop()}
		<ScreenHeader plain title="Job Status" action={updates} />
	{:else}
		<BackHeader label="Menu" href="/menu" aside={updates} />
	{/if}

	{#if headline || !isDesktop()}
		<svelte:element
			this={isDesktop() ? "h2" : "h1"}
			bind:this={headlineElement}
			class="headline t-title"
			tabindex="-1"
		>
			{headline || "Job Status"}
		</svelte:element>
	{/if}

	{#if data}
		{#if jobProgress.stale}
			<Notice tone="warn" data-role="load-error">
				Could not refresh the job status. These are the last figures received.
			</Notice>
		{/if}

		{#if shown}
			<div data-role="active-job" data-status={shown.job.status}>
				<p class="t-meta slate num meta">
					<span>Started {formatTime(shown.job.kicked_at)}</span>
					<span>by {startedBy(shown.job.trigger_source)}</span>
					{#if shown.job.total_articles}
						<span>{pluralize(shown.job.total_articles, "article")}</span>
					{/if}
					{#if shown.job.user_article_count !== null}
						<span>{shown.job.user_article_count} yours</span>
					{/if}
					<span>{span(elapsed)} {live ? "so far" : "by then"}</span>
					<span class="t-code" data-role="active-job-id">{shown.job.job_id}</span>
				</p>
				{#if shown.kind === "recap"}
					<JobStages job={shown.job} history={shown.history} />
				{/if}
			</div>
		{/if}

		<Section title="Last 24 hours">
			<div class="figures" data-role="ledger">
				<Figure
					label="Success rate"
					value={successRate}
					compare={data.stats.failed_jobs_24h
						? `${data.stats.failed_jobs_24h} of ${data.stats.total_jobs_24h} failed`
						: undefined}
					tone={data.stats.failed_jobs_24h ? "warn" : undefined}
				/>
				<Figure label="Average time" value={span(data.stats.avg_duration_secs)} />
				<Figure
					label="Jobs today"
					value={String(data.stats.total_jobs_24h)}
					compare={`${data.stats.running_jobs} running`}
				/>
				<Figure
					label="Failed"
					value={String(data.stats.failed_jobs_24h)}
					compare={data.stats.failed_jobs_24h && stoppedAfter
						? `Stopped after ${stageName(stoppedAfter)}`
						: undefined}
				/>
			</div>
		</Section>

		<Section
			title="Recent jobs"
			action={isDesktop() ? windows : undefined}
			data-role="recent-jobs"
		>
			{#if !isDesktop()}{@render windows()}{/if}
			<JobHistory jobs={data.recent_jobs} stats={data.stats} />
		</Section>
	{:else if jobProgress.error || retrying}
		<StateBlock
			state="error"
			title="Could not load the job status."
			busy={retrying}
			onretry={retry}
		/>
	{:else}
		<StateBlock state="loading" label="Loading job status" />
	{/if}

	<div class="actions" data-testid="job-actions">
		{#if triggerSuccess}
			<Notice tone="ok" data-role="trigger-success">{triggerSuccess}</Notice>
		{/if}
		{#if triggerError}
			<Notice tone="bad" data-role="trigger-error">{triggerError}</Notice>
		{/if}
		<div class="buttons">
			<Button
				variant="secondary"
				busy={jobProgress.loading}
				onclick={() => jobProgress.refresh()}
				data-role="refresh"
			>
				Refresh
			</Button>
			<Button
				variant="secondary"
				busy={triggering}
				busyLabel="Starting…"
				aria-disabled={blocked || undefined}
				title={reason ?? "Start a new recap job"}
				onclick={handleTriggerJob}
				data-role="start-job"
			>
				Start job
			</Button>
			<Button
				variant="secondary"
				busy={triggeringCards}
				busyLabel="Starting…"
				aria-disabled={blocked || undefined}
				title={reason ?? "Make topic cards"}
				onclick={handleTriggerCardsJob}
				data-role="generate-topic-cards"
			>
				Make topic cards
			</Button>
		</div>
	</div>
</div>

<style>
	.updates {
		display: flex;
		align-items: center;
		gap: var(--space-3);
	}
	.a-page :global(.a-notice) {
		margin: var(--space-3) 0;
	}
	.headline {
		margin-top: var(--space-5);
		font-family: var(--font-body);
	}
	.meta {
		display: flex;
		flex-wrap: wrap;
		column-gap: var(--space-3);
		margin-top: var(--space-1);
		overflow-wrap: anywhere;
	}
	.figures {
		display: grid;
		grid-template-columns: repeat(2, minmax(0, 1fr));
		gap: var(--space-5);
		padding-top: var(--space-3);
	}
	.figures :global(.a-mark) {
		display: inline-block;
		margin-right: var(--space-1);
	}
	.windows {
		margin: var(--space-2) 0;
	}
	.actions {
		position: sticky;
		bottom: var(--bottom-nav);
		margin-top: var(--space-5);
		padding: var(--space-3) 0;
		border-top: var(--rule-row) solid var(--surface-border);
		background: var(--surface-bg);
	}
	.buttons {
		display: flex;
		flex-wrap: wrap;
		gap: var(--space-2);
	}
	.buttons > :global(*) {
		flex: 1 1 auto;
		white-space: nowrap;
		padding-inline: var(--space-2);
		font-size: var(--text-ui);
	}
	@media (width >= 64rem) {
		.figures {
			grid-template-columns: repeat(4, minmax(0, 1fr));
		}
		.windows {
			width: 280px;
		}
		.actions {
			bottom: 0;
		}
		.buttons {
			gap: var(--space-3);
		}
		.buttons > :global(*) {
			flex: 0 0 auto;
			padding-inline: var(--space-5);
		}
	}
</style>
