<script lang="ts">
import type { SovereignMetricsData } from "#lib/connect/knowledge_home_admin.js";
import Figure from "#lib/ui/Figure.svelte";
import { formatCount } from "#lib/ui/format.js";
import Section from "#lib/ui/Section.svelte";

let { sovereign }: { sovereign: SovereignMetricsData | null } = $props();

// Nothing writes these counters yet, so all zeros say nothing.
const reported = $derived(
	sovereign && Object.values(sovereign).some((value) => value !== 0),
);
</script>

<Section title="Sovereign mutations" data-role="sovereign-mutations">
	{#if sovereign && !reported}
		<p class="t-body slate">Not reported.</p>
	{:else if sovereign}
		<div class="a-figs figs">
			<Figure label="Applied" value={formatCount(sovereign.mutationsApplied)} />
			<Figure
				label="Errors"
				value={formatCount(sovereign.mutationsErrors)}
				compare={sovereign.mutationsErrors ? "Since the process started" : undefined}
				tone={sovereign.mutationsErrors ? "bad" : undefined}
			/>
			<Figure
				label="Error rate"
				value={`${sovereign.errorRatePct.toFixed(1)}%`}
				compare="Fails at 5%"
				tone={sovereign.errorRatePct >= 5 ? "bad" : sovereign.errorRatePct > 0 ? "warn" : undefined}
			/>
		</div>
		<p class="t-meta slate num duration">
			Duration: p50 {sovereign.mutationDurationMsP50} ms · p95 {sovereign.mutationDurationMsP95} ms
		</p>
	{:else}
		<p class="t-body slate">Could not read the mutation metrics.</p>
	{/if}
</Section>

<style>
	.figs {
		padding-top: var(--space-3);
	}
	.figs :global(.a-mark) {
		display: inline-block;
		margin-right: var(--space-1);
	}
	.duration {
		margin-top: var(--space-3);
	}
</style>
