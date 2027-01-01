<script lang="ts">
import { type Snippet, tick } from "svelte";
import Button from "#lib/ui/Button.svelte";
import Notice from "#lib/ui/Notice.svelte";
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
	action?: Snippet;
	/** Added to the empty state: where these records come from. */
	source?: string;
}

const {
	title,
	what,
	windowSeconds,
	records,
	summary,
	children,
	action,
	source = "",
}: Props = $props();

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

<Section {title} {action} bind:heading>
	{#if records.loading}
		<StateBlock state="loading" label="Loading {what}" />
	{:else if records.error !== null && records.rows.length === 0}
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
			text="Nothing was recorded in the last {RANGE_WORDS[windowSeconds]}.{windowSeconds < 604800 ? ' Try a longer time window.' : ''} {source}"
		/>
	{:else}
		<div class="body">
			{#if records.error !== null}
				<Notice tone="warn">
					Could not refresh {what}. These are the last records received.
					{#snippet action()}
						<Button variant="quiet" busy={records.busy} onclick={retry}>Retry</Button>
					{/snippet}
				</Notice>
				{@render details()}
			{/if}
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
	.body :global(.a-notice) {
		margin-block: var(--space-3);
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
		vertical-align: top;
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
