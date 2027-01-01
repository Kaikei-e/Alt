<script lang="ts">
import type { ProjectionAuditData } from "#lib/connect/knowledge_home_admin.js";
import Figure from "#lib/ui/Figure.svelte";
import { formatCount, formatDate, formatTime } from "#lib/ui/format.js";
import Section from "#lib/ui/Section.svelte";

let { audit }: { audit: ProjectionAuditData | null } = $props();

// The server counts how many of its three drift checks failed; a comparison that broke leaves an error.
const failure = $derived.by(() => {
	try {
		return JSON.parse(audit?.detailsJson || "{}").error as string | undefined;
	} catch {
		return undefined;
	}
});
const drifted = $derived(audit?.mismatchCount ?? 0);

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
				label="Checks that drifted"
				value={failure ? "—" : `${drifted} of 3`}
				compare={failure ? "Could not compare" : drifted ? "Count, score or empty summaries" : "No drift"}
				tone={failure || drifted > 1 ? "bad" : drifted ? "warn" : undefined}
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
