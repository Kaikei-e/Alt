<script lang="ts">
import { tick } from "svelte";
import type { ReprojectRunData } from "#lib/connect/knowledge_home_admin.js";
import type { ActionFailure as Failure } from "#lib/hooks/actionFailure.js";
import Button from "#lib/ui/Button.svelte";
import { formatDate, formatTime } from "#lib/ui/format.js";
import Section from "#lib/ui/Section.svelte";
import Status from "#lib/ui/Status.svelte";
import ActionFailure from "./ActionFailure.svelte";
import ArmedConfirm from "./ArmedConfirm.svelte";

let {
	runs,
	liveVersion,
	disableActions = false,
	running = null,
	runningId = null,
	failure = null,
	ondismiss,
	onCompare,
	onSwap,
	onRollback,
}: {
	runs: ReprojectRunData[] | null;
	/** The version readers see now. */
	liveVersion?: number;
	disableActions?: boolean;
	/** The action under way, and the run it works on. */
	running?: string | null;
	runningId?: string | null;
	failure?: Failure | null;
	ondismiss?: () => void;
	onCompare?: (run: ReprojectRunData) => Promise<void> | void;
	onSwap?: (run: ReprojectRunData) => Promise<void> | void;
	onRollback?: (run: ReprojectRunData) => Promise<void> | void;
} = $props();

const TONE: Record<string, "ok" | "bad" | "none"> = {
	swappable: "ok",
	swapped: "ok",
	failed: "bad",
};
const MODE: Record<string, string> = {
	dry_run: "Dry run",
	user_subset: "User subset",
	time_range: "Time range",
	full: "Full",
};

let asked = $state<{ id: string; action: "swap" | "rollback" }>();
let heading = $state<HTMLElement | null>(null);
let root = $state<HTMLElement>();

// A question about a run that has moved on is withdrawn with it.
const open = $derived(
	runs?.find(
		(run) =>
			run.reprojectRunId === asked?.id &&
			run.status === (asked.action === "swap" ? "swappable" : "swapped"),
	),
);

const stamp = $derived((iso: string) =>
	iso ? `${formatDate(iso)}, ${formatTime(iso)}` : "—",
);

const busy = $derived(
	(run: ReprojectRunData, action: string) =>
		running === action && runningId === run.reprojectRunId,
);

const range = $derived((run: ReprojectRunData) =>
	run.rangeStart && run.rangeEnd
		? `Events ${stamp(run.rangeStart)} to ${stamp(run.rangeEnd)}`
		: "",
);

async function answer(run: ReprojectRunData) {
	const action = asked?.action;
	asked = undefined;
	await tick();
	heading?.focus();
	await (action === "swap" ? onSwap?.(run) : onRollback?.(run));
}
</script>

<Section title="Reprojection runs" bind:heading data-role="reproject-runs">
	<ActionFailure {failure} {ondismiss} />
	{#if runs === null}
		<p class="t-body slate">Could not read the reprojection runs.</p>
	{:else if runs.length === 0}
		<p class="t-body slate">No reprojection runs.</p>
	{:else}
		<ul bind:this={root}>
			{#each runs as run (run.reprojectRunId)}
				<li>
					<Status tone={TONE[run.status] ?? "none"} label={run.status.charAt(0).toUpperCase() + run.status.slice(1)} />
					<div class="what">
						<p class="t-ui">{run.fromVersion} to {run.toVersion} · {MODE[run.mode] ?? run.mode}</p>
						<p class="t-meta slate num">Created {stamp(run.createdAt)} · Finished {stamp(run.finishedAt)}</p>
						{#if range(run)}
							<p class="t-meta slate num">{range(run)}</p>
						{/if}
						{#if run.mode === "dry_run" && run.status === "swappable"}
							<p class="t-meta slate">Preview only; it cannot be swapped.</p>
						{/if}
					</div>
					<div class="acts">
						{#if open === run && asked}
							<ArmedConfirm
								title={asked.action === "swap"
									? `Swap the live version to ${run.toVersion}?`
									: `Roll back to ${run.fromVersion}?`}
								text={[
									liveVersion ? `Version ${liveVersion} is live now.` : "",
									`Readers see ${asked.action === "swap" ? run.toVersion : run.fromVersion} as soon as it is done.`,
									asked.action === "rollback" ? "A rolled back run cannot be swapped again." : "",
									range(run) ? `${range(run)}.` : "",
									`Run created ${stamp(run.createdAt)}.`,
								]
									.filter(Boolean)
									.join(" ")}
								disabled={disableActions}
								confirmLabel={asked.action === "swap" ? `Swap to ${run.toVersion}` : `Roll back to ${run.fromVersion}`}
								returnTo={() => root?.querySelector<HTMLElement>(`[data-ask="${run.reprojectRunId}"]`)}
								onconfirm={() => void answer(run)}
								oncancel={() => (asked = undefined)}
							/>
						{:else if run.status === "swappable"}
							<Button variant="quiet" busy={busy(run, "compare")} busyLabel="Comparing…" aria-disabled={disableActions || undefined} onclick={() => { if (!disableActions) void onCompare?.(run); }}>
								Compare
							</Button>
							{#if run.mode !== "dry_run"}
								<Button variant="quiet" data-ask={run.reprojectRunId} busy={busy(run, "swap")} busyLabel="Swapping…" aria-disabled={disableActions || undefined} onclick={() => { if (!disableActions) asked = { id: run.reprojectRunId, action: "swap" }; }}>
									Swap
								</Button>
							{/if}
						{:else if run.status === "swapped"}
							<Button variant="quiet" data-ask={run.reprojectRunId} busy={busy(run, "rollback")} busyLabel="Rolling back…" aria-disabled={disableActions || undefined} onclick={() => { if (!disableActions) asked = { id: run.reprojectRunId, action: "rollback" }; }}>
								Roll back
							</Button>
						{/if}
					</div>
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
	.acts {
		grid-column: 2;
		display: flex;
		flex-wrap: wrap;
		gap: 0 var(--space-5);
	}
</style>
