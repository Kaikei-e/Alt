<script lang="ts">
import type { Component } from "svelte";
import TagList from "#lib/components/desktop/tag-verse/TagList.svelte";
import { rememberList } from "#lib/lists/remember-list.js";
import { isDesktop } from "#lib/stores/viewport.svelte.js";
import { TagCloud } from "#lib/tag-verse/tag-cloud.svelte.js";
import ScreenHeader from "#lib/ui/ScreenHeader.svelte";
import StateBlock from "#lib/ui/StateBlock.svelte";

const cloud = new TagCloud();

// Fetched only where it is shown: it brings three.js with it.
let Screen = $state<Component<{ cloud: TagCloud }> | null>(null);
let screenFailed = $state(false);

async function loadScreen() {
	try {
		Screen = (
			await import("#lib/components/desktop/tag-verse/TagVerseScreen.svelte")
		).default;
	} catch {
		screenFailed = true;
	}
}

$effect(() => {
	if (isDesktop() && !Screen) void loadScreen();
});

rememberList(
	"tag-verse",
	() => cloud.snapshot(),
	(saved) => cloud.restore(saved),
);
</script>

<svelte:head>
	<title>Tag Verse - Alt</title>
</svelte:head>

{#if !isDesktop()}
	<TagList {cloud} />
{:else if Screen}
	<Screen {cloud} />
{:else}
	<div class="a-page">
		<ScreenHeader title="Tag Verse" />
		{#if screenFailed}
			<!-- A deploy replaces the files an open tab was going to ask for, so only a reload helps. -->
			<StateBlock
				state="error"
				title="Could not load the 3D view."
				text="Alt may have been updated. Retry reloads the page."
				onretry={() => location.reload()}
			/>
		{:else}
			<StateBlock state="loading" label="Loading the 3D view" />
		{/if}
	</div>
{/if}
