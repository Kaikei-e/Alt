<script lang="ts">
import TagList from "#lib/components/desktop/tag-verse/TagList.svelte";
import TagVerseScreen from "#lib/components/desktop/tag-verse/TagVerseScreen.svelte";
import { isDesktop } from "#lib/stores/viewport.svelte.js";
</script>

<svelte:head>
	<title>Tag Verse - Alt</title>
</svelte:head>

<!-- The 3D view is built for a pointer and a wide canvas; the scene itself is only imported there. -->
{#if isDesktop()}
	<TagVerseScreen />
{:else}
	<TagList />
{/if}
