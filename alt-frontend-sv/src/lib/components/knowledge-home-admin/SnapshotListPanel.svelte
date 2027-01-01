<script lang="ts">
import { tick } from "svelte";
import type { ActionFailure as Failure } from "#lib/hooks/actionFailure.js";
import type { SnapshotMetadata } from "#lib/types/sovereign-admin.js";
import Button from "#lib/ui/Button.svelte";
import Figure from "#lib/ui/Figure.svelte";
import { formatCount, formatDate, formatTime } from "#lib/ui/format.js";
import Section from "#lib/ui/Section.svelte";
import Status from "#lib/ui/Status.svelte";
import ActionFailure from "./ActionFailure.svelte";
import ArmedConfirm from "./ArmedConfirm.svelte";
import { runStatus } from "./storage.js";
import "./rows.css";

interface Props {
	snapshots: SnapshotMetadata[];
	latestSnapshot: SnapshotMetadata | null;
	disabled?: boolean;
	running?: string | null;
	failure?: Failure | null;
	ondismiss?: () => void;
	onCreateSnapshot?: () => Promise<void> | void;
}

let {
	snapshots,
	latestSnapshot,
	disabled = false,
	running = null,
	failure = null,
	ondismiss,
	onCreateSnapshot,
}: Props = $props();

let asking = $state(false);
let createButton = $state<HTMLElement | null>(null);
let heading = $state<HTMLElement | null>(null);

async function create() {
	asking = false;
	await tick();
	heading?.focus();
	await onCreateSnapshot?.();
}
</script>

<Section title="Projection snapshots" data-role="snapshot-list" data-testid="snapshot-list-panel" bind:heading>
	<ActionFailure {failure} {ondismiss} />
	{#if latestSnapshot}
		<div class="a-figs figs">
			<Figure
				label="Latest snapshot"
				value={runStatus(latestSnapshot.status).label}
				compare={latestSnapshot.status === "valid" ? undefined : "Not valid"}
				tone={latestSnapshot.status === "valid" ? undefined : "warn"}
			/>
			<Figure label="Event boundary" value={formatCount(latestSnapshot.eventSeqBoundary)} />
			<Figure label="Items" value={formatCount(latestSnapshot.itemsRowCount)} />
			<Figure label="Schema" value={latestSnapshot.schemaVersion} />
		</div>
	{/if}

	{#if snapshots.length === 0}
		<p class="t-body slate">No snapshots.</p>
	{:else}
		<ul class="ops-rows">
			{#each snapshots as snap (snap.snapshotId)}
				<li>
					<Status {...runStatus(snap.status)} />
					<div>
						<p class="t-ui">
							Version {snap.projectionVersion} · {formatDate(snap.createdAt)}, {formatTime(snap.createdAt)}
						</p>
						<p class="t-meta slate num">
							{formatCount(snap.itemsRowCount)} items · {formatCount(snap.digestRowCount)} digest rows ·
							{formatCount(snap.recallRowCount)} recall rows · event {formatCount(snap.eventSeqBoundary)}
						</p>
						<p class="t-meta slate">build {snap.projectorBuildRef}</p>
					</div>
				</li>
			{/each}
		</ul>
	{/if}

	<div class="act">
		{#if asking}
			<ArmedConfirm
				title="Create a projection snapshot?"
				text="It exports knowledge_home_items, today_digest_view and recall_candidate_view to compressed JSONL files. It only reads."
				confirmLabel="Create the snapshot"
				returnTo={() => createButton}
				{disabled}
				onconfirm={() => void create()}
				oncancel={() => (asking = false)}
			/>
		{:else}
			<Button
				variant="secondary"
				bind:element={createButton}
				busy={running === "snapshot"}
				busyLabel="Creating…"
				aria-disabled={disabled || undefined}
				onclick={() => {
					if (!disabled) asking = true;
				}}
			>
				Create snapshot
			</Button>
		{/if}
	</div>
</Section>

<style>
	.figs {
		padding-top: var(--space-3);
		overflow-wrap: anywhere;
	}
	.act {
		margin-top: var(--space-4);
	}
</style>
