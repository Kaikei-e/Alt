<script lang="ts">
import { type Snippet, tick } from "svelte";
import Section from "#lib/ui/Section.svelte";
import StateBlock from "#lib/ui/StateBlock.svelte";
import { RANGE_WORDS } from "./records.svelte.js";

interface Props {
	title: string;
	/** What is loaded, as in `Could not load recent activity.` */
	what: string;
	windowSeconds: number;
	records: {
		rows: unknown[];
		loading: boolean;
		busy: boolean;
		error: string | null;
		retry: () => Promise<void>;
	};
	/** The one sentence the reader came for. */
	summary: string;
	children: Snippet;
}

const { title, what, windowSeconds, records, summary, children }: Props =
	$props();

let heading = $state<HTMLElement | null>(null);

async function retry() {
	await records.retry();
	await tick();
	if (document.activeElement === document.body) heading?.focus();
}
</script>

{#snippet details()}
	<details>
		<summary class="t-ui">Details</summary>
		<p class="t-code">{records.error}</p>
	</details>
{/snippet}

<Section {title} bind:heading>
	{#if records.loading}
		<StateBlock state="loading" label="Loading {what}" />
	{:else if records.error !== null}
		<StateBlock
			state="error"
			title="Could not load {what}."
			busy={records.busy}
			onretry={retry}
			actions={details}
		/>
	{:else if records.rows.length === 0}
		<StateBlock
			state="empty"
			title="No {what} found."
			text="Nothing was recorded in the last {RANGE_WORDS[windowSeconds]}. Try a longer time range."
		/>
	{:else}
		<div class="body">
			<p class="summary t-title">{summary}</p>
			{@render children()}
		</div>
	{/if}
</Section>

<style>
	.summary {
		margin-top: var(--space-3);
		font-family: var(--font-body);
	}
	.body :global(.a-figs) {
		margin-top: var(--space-5);
	}
	.body :global(.a-table) {
		margin-top: var(--space-5);
	}
	/* Five columns have to fit a phone. */
	.body :global(.a-table th) {
		white-space: normal;
		padding-right: var(--space-2);
	}
	.body :global(.a-table td) {
		padding-right: var(--space-2);
	}
	/* A number broken over two lines reads as two numbers; only ids may break. */
	.body :global(.a-table td.r),
	.body :global(.a-table td.word) {
		white-space: nowrap;
	}
	.body :global(.a-table td.t-code) {
		overflow-wrap: anywhere;
	}
	.body :global(.a-table th:last-child),
	.body :global(.a-table td:last-child) {
		padding-right: 0;
	}
	.body :global(.note) {
		margin-top: var(--space-3);
	}
	details p {
		overflow-wrap: anywhere;
	}
</style>
