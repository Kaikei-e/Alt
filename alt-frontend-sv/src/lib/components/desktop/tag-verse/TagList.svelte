<script lang="ts">
import { onMount } from "svelte";
import {
	createClientTransport,
	fetchTagCloud,
	type TagCloudItem,
} from "#lib/connect/index.js";
import { langOf, pluralize } from "#lib/ui/format.js";
import ScreenHeader from "#lib/ui/ScreenHeader.svelte";
import Section from "#lib/ui/Section.svelte";
import StateBlock from "#lib/ui/StateBlock.svelte";
import TextField from "#lib/ui/TextField.svelte";
import { filterTagsForIndex, groupTagsByTopic } from "./tagIndex.js";

// The request is capped, so a full answer may not be all of them.
const LIMIT = 300;

let tags = $state<TagCloudItem[]>([]);
let isLoading = $state(true);
let failed = $state(false);
let query = $state("");

const topics = $derived(
	groupTagsByTopic(tags, filterTagsForIndex(tags, query)),
);

async function load() {
	isLoading = true;
	failed = false;
	try {
		tags = (await fetchTagCloud(createClientTransport(), LIMIT)).tags;
	} catch {
		failed = true;
	} finally {
		isLoading = false;
	}
}

onMount(() => {
	void load();
});
</script>

<div class="a-page">
	<ScreenHeader
		title="Tag Verse"
		summary={tags.length === 0
			? undefined
			: tags.length >= LIMIT
				? `The ${LIMIT} most used tags`
				: pluralize(tags.length, "tag")}
	/>

	{#if isLoading}
		<StateBlock state="loading" label="Loading tags" />
	{:else if failed}
		<StateBlock state="error" title="Could not load tags." onretry={() => void load()} />
	{:else if tags.length === 0}
		<StateBlock
			state="empty"
			title="No tags yet."
			text="Tags appear here once articles are tagged."
		/>
	{:else}
		<p class="t-body intro">The 3D view needs a wider screen. These are the same tags, by topic.</p>
		<TextField
			label="Find a tag"
			type="search"
			placeholder="Filter by tag name"
			bind:value={query}
		/>

		{#each topics as topic (topic.clusterId)}
			<Section title={topic.label}>
				<ul>
					{#each topic.tags as tag (tag.tagName)}
						<li>
							<a
								class="t-ui"
								href="/articles/by-tag?tag={encodeURIComponent(tag.tagName)}"
								aria-label="{tag.tagName}, {pluralize(tag.articleCount, 'article')}"
							>
								<span class="name" lang={langOf(tag.tagName)}>{tag.tagName}</span>
								<span class="t-meta slate">{tag.articleCount}</span>
							</a>
						</li>
					{/each}
				</ul>
			</Section>
		{:else}
			<p class="t-body slate intro">No matching tags.</p>
		{/each}
	{/if}
</div>

<style>
	.intro {
		margin: var(--space-3) 0;
	}

	li {
		border-bottom: var(--rule-row) solid var(--surface-border);
	}

	a {
		display: flex;
		align-items: center;
		justify-content: space-between;
		gap: var(--space-4);
		min-height: var(--target-min);
		font-weight: 700;
	}

	.name {
		min-width: 0;
		overflow-wrap: anywhere;
	}

	a:active {
		background: var(--surface-2);
	}

	@media (hover: hover) {
		a:hover {
			background: var(--surface-2);
		}
	}
</style>
