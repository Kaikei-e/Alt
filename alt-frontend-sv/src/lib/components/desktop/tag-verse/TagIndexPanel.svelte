<script lang="ts">
import type { TagCloudItem } from "#lib/connect/index.js";
import Button from "#lib/ui/Button.svelte";
import { formatCount, langOf, pluralize } from "#lib/ui/format.js";
import TextField from "#lib/ui/TextField.svelte";
import { clusterBaseInk } from "./scene/palette.js";
import { filterTagsForIndex } from "./tagIndex.js";

interface Props {
	tags: TagCloudItem[];
	selectedTag: string | null;
	onSelectTag: (tagName: string) => void;
	isOpen?: boolean;
	searchQuery?: string;
}

let {
	tags,
	selectedTag,
	onSelectTag,
	isOpen = $bindable(false),
	searchQuery = $bindable(""),
}: Props = $props();

const uid = $props.id();
const panelId = `${uid}-index-panel`;

const filteredTags = $derived(filterTagsForIndex(tags, searchQuery));
const hasNonEmptyQuery = $derived(searchQuery.trim().length > 0);
</script>

<nav aria-label="Tag index" class:is-open={isOpen}>
	<div class="toggle">
		<Button
			variant="quiet"
			aria-expanded={isOpen}
			aria-controls={panelId}
			onclick={() => {
				isOpen = !isOpen;
			}}
		>
			{isOpen ? "Hide the list" : "Show as a list"}
		</Button>
	</div>

	<div id={panelId} class="panel" hidden={!isOpen}>
		<TextField label="Find a tag" type="search" placeholder="Filter by tag name" bind:value={searchQuery} />

		{#if filteredTags.length === 0}
			{#if hasNonEmptyQuery}
				<p class="t-meta slate">No matching tags.</p>
			{/if}
		{:else}
			<ul>
				{#each filteredTags as item (item.tagName)}
					<li>
						<button
							type="button"
							class="t-ui row"
							aria-label="{item.tagName}, {pluralize(item.articleCount, 'article')}"
							aria-current={selectedTag === item.tagName ? "true" : undefined}
							onclick={() => onSelectTag(item.tagName)}
						>
							<span class="swatch" aria-hidden="true" style:background-color={clusterBaseInk(item.clusterId)}></span>
							<span class="name" lang={langOf(item.tagName)}>{item.tagName}</span>
							<span class="t-meta slate" aria-hidden="true">{formatCount(item.articleCount)}</span>
						</button>
					</li>
				{/each}
			</ul>
		{/if}
	</div>
</nav>

<style>
	/* Closed, it is only its button, in the corner of the view. */
	nav {
		position: absolute;
		left: 0;
		bottom: 0;
		z-index: 10;
	}

	nav.is-open {
		position: static;
		display: flex;
		flex-direction: column;
		flex: none;
		width: min(calc(var(--space-16) * 4), 30%);
		min-height: 0;
		padding-right: var(--space-4);
		border-right: var(--rule-row) solid var(--surface-border);
	}

	.panel:not([hidden]) {
		display: flex;
		flex: 1;
		flex-direction: column;
		gap: var(--space-3);
		min-height: 0;
	}

	ul {
		flex: 1;
		overflow-y: auto;
	}

	li {
		border-bottom: var(--rule-row) solid var(--surface-border);
	}

	.row {
		display: flex;
		align-items: center;
		gap: var(--space-2);
		width: 100%;
		min-height: var(--target-min);
		text-align: left;
		cursor: pointer;
	}

	.row[aria-current] {
		background: var(--surface-2);
		font-weight: 700;
	}

	.row:active {
		background: var(--surface-2);
	}

	@media (hover: hover) {
		.row:hover {
			background: var(--surface-2);
		}
	}

	.swatch {
		flex: none;
		width: var(--space-2);
		height: var(--space-2);
	}

	.name {
		flex: 1;
		min-width: 0;
		overflow-wrap: anywhere;
	}
</style>
