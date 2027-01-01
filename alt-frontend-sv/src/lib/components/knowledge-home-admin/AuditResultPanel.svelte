<script lang="ts">
import type { ProjectionAuditData } from "#lib/connect/knowledge_home_admin.js";
import Figure from "#lib/ui/Figure.svelte";
import { formatCount, formatDate, formatTime } from "#lib/ui/format.js";
import Section from "#lib/ui/Section.svelte";

let { audit }: { audit: ProjectionAuditData | null } = $props();

const rate = $derived(
	audit && audit.sampleSize > 0 ? audit.mismatchCount / audit.sampleSize : 0,
);
const tone = $derived(
	audit?.mismatchCount
		? rate > 0 && rate <= 0.05
			? "warn"
			: "bad"
		: undefined,
);

const details = $derived.by(() => {
	if (!audit?.detailsJson) return "";
	try {
		return JSON.stringify(JSON.parse(audit.detailsJson), null, 2);
	} catch {
		return audit.detailsJson;
	}
});
</script>

{#if audit}
	<Section title="Audit result" data-testid="audit-result-panel" data-role="audit-result">
		<div class="a-figs figs">
			<Figure label="Projection" value={`${audit.projectionName} v${audit.projectionVersion}`} />
			<Figure label="Sample size" value={formatCount(audit.sampleSize)} />
			<Figure
				label="Mismatches"
				value={formatCount(audit.mismatchCount)}
				compare={`${(rate * 100).toFixed(1)}% of the sample`}
				{tone}
			/>
		</div>
		<p class="t-meta slate num meta">
			Checked {formatDate(audit.checkedAt)}, {formatTime(audit.checkedAt)} · Audit
			<span class="t-code">{audit.auditId}</span>
		</p>
		{#if details}<pre class="t-code">{details}</pre>{/if}
	</Section>
{/if}

<style>
	.figs {
		padding-top: var(--space-3);
		overflow-wrap: anywhere;
	}
	.figs :global(.a-mark) {
		display: inline-block;
		margin-right: var(--space-1);
	}
	.meta {
		margin-top: var(--space-3);
		overflow-wrap: anywhere;
	}
	pre {
		margin-top: var(--space-3);
		max-height: 20rem;
		overflow: auto;
		white-space: pre-wrap;
		overflow-wrap: anywhere;
	}
</style>
