<script lang="ts">
import type { BackfillJobData } from "#lib/connect/knowledge_home_admin.js";
import type { ActionFailure as Failure } from "#lib/hooks/actionFailure.js";
import Button from "#lib/ui/Button.svelte";
import { formatCount, formatDate, formatTime } from "#lib/ui/format.js";
import Section from "#lib/ui/Section.svelte";
import Status from "#lib/ui/Status.svelte";
import ActionFailure from "./ActionFailure.svelte";

let {
	jobs,
	disableActions = false,
	activeJobId = null,
	failure = null,
	ondismiss,
	onPause,
	onResume,
}: {
	jobs: BackfillJobData[];
	disableActions?: boolean;
	activeJobId?: string | null;
	failure?: Failure | null;
	ondismiss?: () => void;
	onPause?: (job: BackfillJobData) => Promise<void> | void;
	onResume?: (job: BackfillJobData) => Promise<void> | void;
} = $props();

const TONE: Record<string, "ok" | "bad" | "none"> = {
	completed: "ok",
	failed: "bad",
};

const press = $derived((job: BackfillJobData) => {
	if (disableActions || activeJobId === job.jobId) return;
	void (job.status === "running" ? onPause?.(job) : onResume?.(job));
});
</script>

<Section title="Backfills" data-role="backfill-jobs">
	<ActionFailure {failure} {ondismiss} />
	{#if jobs.length === 0}
		<p class="t-body slate">No backfill jobs.</p>
	{:else}
		<ul>
			{#each jobs as job (job.jobId)}
				{@const since = job.startedAt || job.createdAt}
				<li>
					<Status tone={TONE[job.status] ?? "none"} label={job.status.charAt(0).toUpperCase() + job.status.slice(1)} />
					<div class="what">
						<p class="t-ui num">
							{formatCount(job.processedEvents)} of {formatCount(job.totalEvents)} ({job.totalEvents
								? Math.round((job.processedEvents / job.totalEvents) * 100)
								: 0}%)
						</p>
						<p class="t-meta slate num">
							Version {job.projectionVersion} · {job.startedAt ? "Started" : "Created"}
							{since ? `${formatDate(since)}, ${formatTime(since)}` : "—"}
						</p>
						{#if job.errorMessage}<p class="t-meta is-bad">{job.errorMessage}</p>{/if}
					</div>
					{#if job.status === "running" || job.status === "paused"}
						<div class="act">
							<Button
								variant="quiet"
								busy={activeJobId === job.jobId}
								busyLabel={job.status === "running" ? "Pausing…" : "Resuming…"}
								aria-disabled={disableActions || activeJobId === job.jobId || undefined}
								onclick={() => press(job)}
							>
								{job.status === "running" ? "Pause" : "Resume"}
							</Button>
						</div>
					{/if}
				</li>
			{/each}
		</ul>
	{/if}
</Section>

<style>
	li {
		display: grid;
		grid-template-columns: 6rem minmax(0, 1fr);
		align-items: start;
		gap: var(--space-1) var(--space-3);
		padding: var(--space-3) 0;
		border-bottom: var(--rule-row) solid var(--surface-border);
	}
	.what {
		min-width: 0;
		overflow-wrap: anywhere;
	}
	.act {
		grid-column: 2;
	}
	/* The button is as wide as its longer label; the shown one starts with the text. */
	.act :global(.a-btn__labels) {
		justify-items: start;
	}
	@media (width >= 64rem) {
		li {
			grid-template-columns: 6rem minmax(0, 1fr) auto;
		}
		.act {
			grid-column: auto;
		}
	}
</style>
