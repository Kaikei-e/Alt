<script lang="ts">
import {
	createClientTransport,
	type RecapSearchResultItem,
	searchRecapsByTag,
} from "#lib/connect/index.js";
import { genreLabel } from "#lib/reading/recap-summary.js";
import { formatDate, langOf } from "#lib/ui/format.js";
import StateBlock from "#lib/ui/StateBlock.svelte";
import RecapDetailModal from "./RecapDetailModal.svelte";

interface Props {
	tagName: string;
}

let { tagName }: Props = $props();

let results = $state<RecapSearchResultItem[]>([]);
let isLoading = $state(true);
let error = $state<string | null>(null);
let selectedRecap = $state<RecapSearchResultItem | null>(null);
let modalOpen = $state(false);

interface DateGroup {
	date: string;
	items: RecapSearchResultItem[];
}

const groupedResults = $derived<DateGroup[]>(groupByDate(results));

function groupByDate(items: RecapSearchResultItem[]): DateGroup[] {
	const groups = new Map<string, RecapSearchResultItem[]>();
	for (const item of items) {
		const date = formatDate(item.executedAt);
		if (!groups.has(date)) {
			groups.set(date, []);
		}
		groups.get(date)?.push(item);
	}
	return Array.from(groups.entries()).map(([date, groupItems]) => ({
		date,
		items: groupItems,
	}));
}

let lastTag: string | null = null;
let requestSeq = 0;

$effect(() => {
	if (tagName === lastTag) return;
	lastTag = tagName;
	results = [];
	void search();
});

async function search() {
	const seq = ++requestSeq;
	isLoading = true;
	error = null;
	try {
		const items = await searchRecapsByTag(createClientTransport(), tagName, 50);
		if (seq === requestSeq) results = items;
	} catch {
		if (seq === requestSeq) error = "Could not load recaps.";
	} finally {
		if (seq === requestSeq) isLoading = false;
	}
}
</script>

{#if isLoading}
	<StateBlock state="loading" label="Loading recaps" />
{:else if error}
	<StateBlock state="error" title={error} onretry={() => void search()} />
{:else if groupedResults.length === 0}
	<StateBlock
		state="empty"
		title="No recaps mention this tag."
		text="A recap lists it once it is among that recap's main terms."
	/>
{:else}
	{#each groupedResults as group (group.date)}
		<h3 class="t-meta slate date">{group.date}</h3>
		<ul>
			{#each group.items as item (item.jobId + item.genre)}
				<li>
					<h4 class="t-ui">
						<button
							type="button"
							onclick={() => {
								selectedRecap = item;
								modalOpen = true;
							}}
						>
							{genreLabel(item.genre)}
						</button>
					</h4>
					{#if item.bullets.length > 0}
						<ul class="points">
							{#each item.bullets as bullet}
								<li class="t-body" lang={langOf(bullet)}>{bullet}</li>
							{/each}
						</ul>
					{:else if item.summary}
						<p class="t-body summary" lang={langOf(item.summary)}>{item.summary}</p>
					{/if}
					{#if item.topTerms.length > 0}
						<p class="t-meta slate">{item.topTerms.slice(0, 6).join(" · ")}</p>
					{/if}
				</li>
			{/each}
		</ul>
	{/each}
{/if}

<RecapDetailModal
	recap={selectedRecap}
	open={modalOpen}
	onOpenChange={(v) => {
		modalOpen = v;
	}}
/>

<style>
	.date {
		padding-top: var(--space-3);
		border-bottom: var(--rule-control) solid var(--alt-charcoal);
	}

	li {
		position: relative;
		padding: var(--space-3) 0;
		border-bottom: var(--rule-row) solid var(--surface-border);
		overflow-wrap: anywhere;
	}

	.points > li {
		padding: 0;
		border-bottom: 0;
	}

	h4 {
		font-weight: 700;
	}

	/* The whole card opens the recap. */
	h4 button {
		min-height: var(--target-min);
		text-align: left;
		cursor: pointer;
	}

	h4 button::after {
		position: absolute;
		inset: 0;
		content: "";
	}

	.summary {
		display: -webkit-box;
		overflow: hidden;
		line-clamp: 3;
		-webkit-line-clamp: 3;
		-webkit-box-orient: vertical;
	}
</style>
