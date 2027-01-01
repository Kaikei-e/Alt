<script lang="ts">
import type { Snippet } from "svelte";
import type { AnnotationStance } from "#lib/connect/reading.js";
import { formatSaved, langOf } from "#lib/ui/format.js";
import Passage from "#lib/ui/Passage.svelte";
import { stanceLabel } from "./curation-helpers.js";

interface Props {
	stance: AnnotationStance;
	note: string;
	excerpt: string;
	title?: string | null;
	sourceLabel?: string | null;
	savedAt?: Date | string | null;
	/** Replaces the stance and the saved date, as in "Your question, Dec 20". */
	label?: string;
	now?: Date;
	reason?: string;
	/** What was written when the question was closed. */
	resolution?: string;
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
	label,
	now,
	reason = "",
	resolution = "",
	onOpen,
	actions,
}: Props = $props();

const saved = $derived(formatSaved(savedAt, now));
const host = $derived(
	sourceLabel?.trim() === title?.trim() ? "" : sourceLabel?.trim(),
);
</script>

<div class="a-take" data-testid="takeaway-entry">
	<p class="t-meta slate">
		<span class="yours" data-testid="takeaway-stance">{label ?? stanceLabel(stance)}</span>
		{#if saved}
			· <span data-testid="takeaway-saved">{saved}</span>
		{/if}
		{#if reason}
			· <span data-testid="takeaway-reason">{reason}</span>
		{/if}
	</p>
	{#if note}
		<p class="t-note" lang={langOf(note)} data-testid="takeaway-note">{note}</p>
	{/if}
	{#if excerpt}
		<div data-testid="takeaway-excerpt"><Passage text={excerpt} /></div>
	{/if}
	{#if resolution}
		<p class="t-body resolution" lang={langOf(resolution)} data-testid="takeaway-resolution">{resolution}</p>
	{/if}
	{#if title}
		<p class="t-meta slate source" data-testid="takeaway-source">
			{#if onOpen}
				<button
					type="button"
					class="open"
					lang={langOf(title)}
					data-takeaway-open
					onclick={onOpen}
				>{title}</button>
			{:else}
				<span lang={langOf(title)}>{title}</span>
			{/if}
			{#if host}· {host}{/if}
		</p>
	{/if}
	{#if actions}
		<div class="a-acts">{@render actions()}</div>
	{/if}
</div>

<style>
	.resolution {
		overflow-wrap: anywhere;
	}

	.source {
		overflow-wrap: anywhere;
	}

	.open {
		min-height: var(--target-min);
		text-align: left;
		text-decoration: underline;
		text-decoration-color: var(--surface-border);
		text-underline-offset: 4px;
	}

	.open:hover {
		text-decoration-color: currentColor;
	}

	.a-acts > :global(:is(a, button)) {
		display: inline-flex;
		min-height: var(--target-min);
		align-items: center;
		color: var(--alt-primary);
		font-size: var(--text-ui);
		font-weight: 600;
		text-decoration: underline;
		text-underline-offset: 4px;
	}
</style>
