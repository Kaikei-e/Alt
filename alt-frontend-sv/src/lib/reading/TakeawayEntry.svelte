<script lang="ts">
import type { Snippet } from "svelte";
import type { AnnotationStance } from "#lib/connect/reading.js";
import { formatSavedAgo, stanceLabel } from "./curation-helpers.js";

interface Props {
	stance: AnnotationStance;
	note: string;
	excerpt: string;
	title?: string | null;
	sourceLabel?: string | null;
	savedAt?: Date | string | null;
	now?: Date;
	reason?: string;
	onOpen?: () => void;
	actions?: Snippet;
}

const {
	stance,
	note,
	excerpt,
	title = null,
	sourceLabel = null,
	savedAt = null,
	now,
	reason = "",
	onOpen,
	actions,
}: Props = $props();

const sourceMeta = $derived(
	[
		sourceLabel?.trim() === title?.trim() ? "" : sourceLabel?.trim(),
		formatSavedAgo(savedAt, now),
	]
		.filter(Boolean)
		.join(" · "),
);
</script>

<div class="takeaway" data-testid="takeaway-entry">
	<p class="takeaway-head">
		<span class="takeaway-stance" data-testid="takeaway-stance">
			{stanceLabel(stance)}
		</span>
		{#if reason}
			<span class="takeaway-sep" aria-hidden="true">·</span>
			<span class="takeaway-reason" data-testid="takeaway-reason">{reason}</span>
		{/if}
	</p>
	{#if note}
		<p class="takeaway-note" data-testid="takeaway-note">{note}</p>
	{/if}
	{#if excerpt}
		<blockquote class="takeaway-excerpt" data-testid="takeaway-excerpt">
			{excerpt}
		</blockquote>
	{/if}
	{#if title}
		<p class="takeaway-source" data-testid="takeaway-source">
			{#if onOpen}
				<button
					type="button"
					class="takeaway-title takeaway-title-btn"
					data-takeaway-open
					onclick={onOpen}
				>
					{title}
				</button>
			{:else}
				<span class="takeaway-title">{title}</span>
			{/if}
			{#if sourceMeta}
				<span class="takeaway-meta">{sourceMeta}</span>
			{/if}
		</p>
	{/if}
	{#if actions}
		<div class="takeaway-actions">
			{@render actions()}
		</div>
	{/if}
</div>

<style>
	.takeaway {
		display: flex;
		flex-direction: column;
		gap: 0.3rem;
		font-family: var(--font-body);
		min-width: 0;
	}

	.takeaway-head {
		margin: 0;
		display: flex;
		flex-wrap: wrap;
		align-items: baseline;
		gap: 0 0.4rem;
	}

	.takeaway-sep,
	.takeaway-reason {
		font-family: var(--font-body);
		font-size: 0.8rem;
		color: var(--alt-slate);
	}

	.takeaway-reason {
		overflow-wrap: anywhere;
	}

	.takeaway-stance {
		font-family: var(--font-mono);
		font-size: 0.68rem;
		font-weight: 600;
		letter-spacing: 0.06em;
		text-transform: uppercase;
		color: var(--alt-primary);
	}

	.takeaway-note {
		margin: 0;
		font-size: 0.95rem;
		line-height: 1.5;
		color: var(--alt-charcoal);
		overflow-wrap: anywhere;
	}

	.takeaway-excerpt {
		margin: 0;
		padding-left: 0.65rem;
		border-left: 2px solid var(--surface-border);
		font-family: var(--font-body);
		font-style: normal;
		font-size: 0.88rem;
		line-height: 1.5;
		color: var(--alt-slate);
		overflow-wrap: anywhere;
	}

	.takeaway-source {
		margin: 0.1rem 0 0;
		display: flex;
		flex-direction: column;
		gap: 0.1rem;
	}

	.takeaway-title {
		font-family: var(--font-display);
		font-size: 0.9rem;
		line-height: 1.3;
		color: var(--alt-charcoal);
		overflow-wrap: anywhere;
	}

	.takeaway-title-btn {
		min-height: 44px;
		padding: 0;
		border: none;
		background: transparent;
		text-align: left;
		font-weight: 600;
		color: var(--alt-primary);
		cursor: pointer;
		touch-action: manipulation;
	}

	.takeaway-meta {
		font-family: var(--font-mono);
		font-size: 0.68rem;
		color: var(--alt-slate);
	}

	.takeaway-actions {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		gap: 0.75rem;
	}

	.takeaway-actions :global(a),
	.takeaway-actions :global(button) {
		display: inline-flex;
		align-items: center;
		min-height: 44px;
		padding: 0 0.2rem;
		border: none;
		background: transparent;
		font-family: var(--font-mono);
		font-size: 0.72rem;
		color: var(--alt-slate);
		text-decoration: underline;
		text-underline-offset: 0.2em;
		cursor: pointer;
		touch-action: manipulation;
	}
</style>
