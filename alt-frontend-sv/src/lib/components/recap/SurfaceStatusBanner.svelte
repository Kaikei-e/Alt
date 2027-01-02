<script lang="ts">
import type { SurfaceStatus } from "#lib/domain/recap/types.js";
import Notice from "#lib/ui/Notice.svelte";
import { evaluateSurfaceStatus } from "#lib/utils/surface-status.js";

interface Props {
	surfaceStatus?: SurfaceStatus | null;
	degradedTestId?: string;
}

const { surfaceStatus = null, degradedTestId }: Props = $props();

const evaluation = $derived(evaluateSurfaceStatus(surfaceStatus));
const statusNotice = $derived(evaluation.statusNotice);
const degradationNotices = $derived(evaluation.degradationNotices);
const infoNotice = $derived(
	statusNotice?.tone === "info" ? statusNotice : null,
);
const alertStatusNotice = $derived(
	statusNotice && statusNotice.tone !== "info" ? statusNotice : null,
);
const hasAlert = $derived(
	Boolean(alertStatusNotice) || degradationNotices.length > 0,
);
const alertTone = $derived(
	alertStatusNotice?.tone === "error" ? "error" : "warning",
);
</script>

{#if infoNotice || hasAlert}
	<div class="surface-status-stack">
		{#if infoNotice}
			<Notice tone="none" data-tone="info">{infoNotice.text}</Notice>
		{/if}

		{#if hasAlert}
			<Notice
				tone={alertTone === "error" ? "bad" : "warn"}
				role="alert"
				data-tone={alertTone}
				data-testid={degradationNotices.length > 0 ? degradedTestId : undefined}
			>
				{#if alertStatusNotice}
					<span class="line">{alertStatusNotice.text}</span>
				{/if}
				{#each degradationNotices as notice}
					<span class="line">{notice}</span>
				{/each}
			</Notice>
		{/if}
	</div>
{/if}

<style>
	.surface-status-stack {
		display: flex;
		flex-direction: column;
		gap: var(--space-2);
		margin: var(--space-3) 0;
	}
	.line {
		display: block;
	}
	.line + .line {
		margin-top: var(--space-1);
	}
</style>
