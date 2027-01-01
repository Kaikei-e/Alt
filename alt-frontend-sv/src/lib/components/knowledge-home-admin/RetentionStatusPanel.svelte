<script lang="ts">
import type { ActionFailure as Failure } from "#lib/hooks/actionFailure.js";
import type {
	EligiblePartitionsResult,
	RetentionLogEntry,
} from "#lib/types/sovereign-admin.js";
import Button from "#lib/ui/Button.svelte";
import { formatCount, formatDate, formatTime } from "#lib/ui/format.js";
import Section from "#lib/ui/Section.svelte";
import Status from "#lib/ui/Status.svelte";
import ActionFailure from "./ActionFailure.svelte";
import ArmedConfirm from "./ArmedConfirm.svelte";
import { formatBytes, runStatus } from "./storage.js";
import "./rows.css";

interface Props {
	retentionLogs: RetentionLogEntry[];
	eligiblePartitions: EligiblePartitionsResult[];
	disabled?: boolean;
	running?: string | null;
	failure?: Failure | null;
	ondismiss?: () => void;
	onRunRetention?: (dryRun: boolean) => Promise<void> | void;
}

let {
	retentionLogs,
	eligiblePartitions,
	disabled = false,
	running = null,
	failure = null,
	ondismiss,
	onRunRetention,
}: Props = $props();

let asking = $state(false);
let heading = $state<HTMLElement | null>(null);
let liveButton = $state<HTMLElement | null>(null);

const eligible = $derived(
	eligiblePartitions.flatMap((ep) =>
		ep.eligible.map((part) => ({ ...part, table: ep.table })),
	),
);
</script>

<Section title="Retention and archival" bind:heading data-role="retention-status" data-testid="retention-status-panel">
	<ActionFailure {failure} {ondismiss} />
	<div class="act">
		{#if asking}
			<ArmedConfirm
				title="Run live retention?"
				text="It exports eligible partitions to JSONL.gz archives. Make sure a valid snapshot exists first. This cannot be undone."
				confirmLabel="Run live retention"
				returnTo={() => liveButton}
				{disabled}
				onconfirm={() => {
					asking = false;
					heading?.focus();
					void onRunRetention?.(false);
				}}
				oncancel={() => (asking = false)}
			/>
		{:else}
			<Button variant="secondary" busy={running === "retention-dry"} busyLabel="Running…" aria-disabled={disabled || undefined} onclick={() => { if (!disabled) void onRunRetention?.(true); }}>
				Run retention (dry run)
			</Button>
			<Button variant="secondary" bind:element={liveButton} busy={running === "retention-live"} busyLabel="Running…" aria-disabled={disabled || undefined} onclick={() => { if (!disabled) asking = true; }}>
				Run retention
			</Button>
		{/if}
	</div>

	<h3 class="t-ui">Partitions ready to archive ({formatCount(eligible.length)})</h3>
	{#if eligible.length === 0}
		<p class="t-body slate">No partitions are ready to archive.</p>
	{:else}
		<ul class="ops-rows">
			{#each eligible as part (part.name)}
				<li>
					<span class="t-meta slate num">{formatBytes(part.sizeBytes)}</span>
					<div>
						<p class="t-code">{part.name}</p>
						<p class="t-meta slate num">
							{part.table} · {formatDate(part.rangeStart) || "?"} to {formatDate(part.rangeEnd) || "?"} ·
							{formatCount(part.rowCount)} rows
						</p>
					</div>
				</li>
			{/each}
		</ul>
	{/if}

	<h3 class="t-ui">Recent retention operations</h3>
	{#if retentionLogs.length === 0}
		<p class="t-body slate">No retention operations recorded.</p>
	{:else}
		<ul class="ops-rows">
			{#each retentionLogs as log (log.logId)}
				<li>
					<Status {...runStatus(log.status)} />
					<div>
						<p class="t-ui">
							{log.action} · {log.targetTable} · <span class="t-code">{log.targetPartition || "—"}</span>
						</p>
						<p class="t-meta slate num">
							{formatDate(log.runAt)}, {formatTime(log.runAt)} · {formatCount(log.rowsAffected)} rows ·
							{log.dryRun ? "Dry run: yes" : "Dry run: no"}
						</p>
						{#if log.errorMessage}<p class="t-meta is-bad">{log.errorMessage}</p>{/if}
					</div>
				</li>
			{/each}
		</ul>
	{/if}
</Section>

<style>
	.act {
		display: flex;
		flex-wrap: wrap;
		gap: var(--space-3);
		padding-top: var(--space-3);
	}
	h3 {
		margin-top: var(--space-5);
	}
</style>
