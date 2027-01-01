<script lang="ts">
import type { RecallMetricsData } from "#lib/connect/knowledge_home_admin.js";
import Figure from "#lib/ui/Figure.svelte";
import { formatCount } from "#lib/ui/format.js";
import Section from "#lib/ui/Section.svelte";

let { recall }: { recall: RecallMetricsData | null } = $props();

// Nothing writes these counters yet, so all zeros say nothing.
const reported = $derived(
	recall && Object.values(recall).some((value) => value !== 0),
);
</script>

<Section title="Recall pipeline" data-role="recall-pipeline">
	{#if recall && !reported}
		<p class="t-body slate">Not reported.</p>
	{:else if recall}
		<div class="a-figs figs">
			<Figure label="Signals" value={formatCount(recall.signalsAppended)} />
			<Figure
				label="Signal errors"
				value={formatCount(recall.signalErrors)}
				compare={recall.signalErrors ? "Since the process started" : undefined}
				tone={recall.signalErrors ? "bad" : undefined}
			/>
			<Figure label="Candidates generated" value={formatCount(recall.candidatesGenerated)} />
			<Figure label="Candidates empty" value={formatCount(recall.candidatesEmpty)} />
			<Figure label="Users processed" value={formatCount(recall.usersProcessed)} />
		</div>
		<p class="t-meta slate num duration">
			Duration: p50 {recall.projectorDurationMsP50} ms · p95 {recall.projectorDurationMsP95} ms
		</p>
	{:else}
		<p class="t-body slate">Could not read the recall metrics.</p>
	{/if}
</Section>

<style>
	.figs {
		padding-top: var(--space-3);
	}
	.duration {
		margin-top: var(--space-3);
	}
</style>
