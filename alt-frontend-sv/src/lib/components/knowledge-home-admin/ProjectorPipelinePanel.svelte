<script lang="ts">
import type { ProjectorMetricsData } from "#lib/connect/knowledge_home_admin.js";
import Figure from "#lib/ui/Figure.svelte";
import { formatCount } from "#lib/ui/format.js";
import Section from "#lib/ui/Section.svelte";
import { formatLag, LAG_WARNING_SECONDS, type Lag } from "./overview.js";

let {
	projector,
	lag = null,
}: {
	projector: ProjectorMetricsData | null;
	/** What the SLO measured, beside the projector's own counter. */
	lag?: Lag;
} = $props();

// Nothing writes these counters yet, so all zeros say nothing.
const reported = $derived(
	projector && Object.values(projector).some((value) => value !== 0),
);
</script>

<Section title="Projector" data-role="projector-pipeline">
	{#if projector && !reported}
		<p class="t-body slate">
			<span>Not reported.</span>
			{#if lag && lag !== "unmeasured"}<span>SLO lag {formatLag(lag.seconds)}</span>{/if}
		</p>
	{:else if projector}
		<div class="a-figs figs">
			<Figure label="Events processed" value={formatCount(projector.eventsProcessed)} />
			<Figure
				label="Projector lag"
				value={formatLag(projector.lagSeconds)}
				compare={lag && lag !== "unmeasured" ? `SLO lag ${formatLag(lag.seconds)}` : undefined}
				tone={projector.lagSeconds >= 300
					? "bad"
					: projector.lagSeconds >= LAG_WARNING_SECONDS
						? "warn"
						: undefined}
			/>
			<Figure
				label="Errors"
				value={formatCount(projector.errors)}
				tone={projector.errors ? "bad" : undefined}
				compare={projector.errors ? "Since the process started" : undefined}
			/>
		</div>
		<p class="t-meta slate num batch">
			Batch duration: p50 {projector.batchDurationMsP50} ms · p95 {projector.batchDurationMsP95} ms ·
			p99 {projector.batchDurationMsP99} ms
		</p>
	{:else}
		<p class="t-body slate">Could not read the projector metrics.</p>
	{/if}
</Section>

<style>
	.figs {
		padding-top: var(--space-3);
	}
	.batch {
		margin-top: var(--space-3);
	}
</style>
