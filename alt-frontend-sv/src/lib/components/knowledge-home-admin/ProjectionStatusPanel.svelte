<script lang="ts">
import type { ProjectionHealthData } from "#lib/connect/knowledge_home_admin.js";
import {
	formatCount,
	formatDate,
	formatTime,
	pluralize,
} from "#lib/ui/format.js";
import Section from "#lib/ui/Section.svelte";
import Status from "#lib/ui/Status.svelte";

let { health }: { health: ProjectionHealthData | null } = $props();
</script>

<Section title="Projection" data-role="projection-status">
	{#if health}
		<div class="row">
			<!-- Version 0 is what the server sends when it could not look the version up. -->
			<Status
				tone={health.activeVersion ? "ok" : "none"}
				label={health.activeVersion ? "Active" : "Unknown"}
			/>
			<p>
				<span class="t-ui">Version {health.activeVersion}</span>
				<span class="t-meta slate num">
					{#if formatDate(health.lastUpdated)}
						Checkpoint updated {formatDate(health.lastUpdated)}, {formatTime(health.lastUpdated)} ·
					{/if}
					{pluralize(health.backfillJobs.length, "backfill job")}
				</span>
			</p>
			<p class="seq">
				<span class="t-ui num">{formatCount(health.checkpointSeq)}</span>
				<span class="t-meta slate">Checkpoint</span>
			</p>
		</div>
	{:else}
		<p class="t-body slate">Could not read the projection.</p>
	{/if}
</Section>

<style>
	.row {
		display: grid;
		grid-template-columns: auto minmax(0, 1fr) auto;
		align-items: center;
		gap: var(--space-3);
		padding: var(--space-3) 0;
		border-bottom: var(--rule-row) solid var(--surface-border);
		overflow-wrap: anywhere;
	}
	.row p > span {
		display: block;
	}
	.seq {
		text-align: right;
	}
</style>
