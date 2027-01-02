<script lang="ts">
import * as Dialog from "#lib/components/ui/dialog/index.js";
import type { RecapSearchResultItem } from "#lib/connect/index.js";
import { genreLabel } from "#lib/reading/recap-summary.js";
import { formatDate, langOf } from "#lib/ui/format.js";

interface Props {
	recap: RecapSearchResultItem | null;
	open: boolean;
	onOpenChange: (value: boolean) => void;
}

let { recap, open, onOpenChange }: Props = $props();
</script>

<Dialog.Root {open} {onOpenChange}>
	<Dialog.Content class="recap-detail" showCloseButton={true}>
		{#if recap}
			<Dialog.Header>
				<Dialog.Title class="t-title">{genreLabel(recap.genre)}</Dialog.Title>
				<Dialog.Description class="t-meta slate">
					{formatDate(recap.executedAt)} · {recap.windowDays}-day window
				</Dialog.Description>
			</Dialog.Header>

			{#if recap.bullets.length > 0}
				<div>
					<h3 class="t-section">Key points</h3>
					<ul>
						{#each recap.bullets as bullet}
							<li class="t-body" lang={langOf(bullet)}>{bullet}</li>
						{/each}
					</ul>
				</div>
			{/if}

			{#if recap.summary}
				<div>
					<h3 class="t-section">Summary</h3>
					<p class="t-body summary" lang={langOf(recap.summary)}>{recap.summary}</p>
				</div>
			{/if}

			{#if recap.topTerms.length > 0}
				<div>
					<h3 class="t-section">Keywords</h3>
					<p class="t-meta slate">{recap.topTerms.join(" · ")}</p>
				</div>
			{/if}
		{/if}
	</Dialog.Content>
</Dialog.Root>

<style>
	:global(.recap-detail) {
		max-height: 80dvh;
		overflow-y: auto;
		overflow-wrap: anywhere;
	}

	ul > li + li {
		margin-top: var(--space-2);
	}

	.summary {
		white-space: pre-wrap;
	}
</style>
