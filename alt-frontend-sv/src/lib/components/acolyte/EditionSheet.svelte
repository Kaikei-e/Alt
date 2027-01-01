<script lang="ts">
import * as Sheet from "#lib/components/ui/sheet/index.js";
import type { AcolyteVersionSummary } from "#lib/connect/acolyte.js";
import { isDesktop } from "#lib/stores/viewport.svelte.js";
import { formatDate } from "#lib/ui/format.js";
import { changeLines, reasonLabel } from "./report-format.js";

interface Props {
	open: boolean;
	versions: readonly AcolyteVersionSummary[];
	onclose: () => void;
}

const { open, versions, onclose }: Props = $props();
</script>

<Sheet.Root {open} onOpenChange={(value) => !value && onclose()}>
	<Sheet.Content
		side={isDesktop() ? "right" : "bottom"}
		class="max-h-dvh gap-0 overflow-y-auto p-5"
		data-testid="history-sheet"
	>
		<Sheet.Title class="t-section">Editions</Sheet.Title>
		{#if versions.length === 0}
			<p class="t-meta slate">No editions yet.</p>
		{:else}
			<ol>
				{#each versions as version (version.versionNo)}
					<li>
						<p class="head">
							<span class="t-ui">Edition {version.versionNo}</span>
							<span class="t-meta slate">{formatDate(version.createdAt)}</span>
						</p>
						{#if version.changeReason}
							<p class="t-meta">{reasonLabel(version.changeReason)}</p>
						{/if}
						{#each changeLines(version.changeItems ?? []) as line (line)}
							<p class="t-meta slate">{line}</p>
						{/each}
					</li>
				{/each}
			</ol>
		{/if}
	</Sheet.Content>
</Sheet.Root>

<style>
	li {
		padding: var(--space-3) 0;
		border-bottom: var(--rule-row) solid var(--surface-border);
		overflow-wrap: anywhere;
	}

	.head {
		display: flex;
		justify-content: space-between;
		gap: var(--space-3);
	}
</style>
