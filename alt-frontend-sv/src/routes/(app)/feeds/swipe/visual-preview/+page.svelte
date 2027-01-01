<script lang="ts">
import { onMount } from "svelte";
import SwipeFeedScreen from "#lib/components/mobile/feeds/swipe/SwipeFeedScreen.svelte";
import {
	ReadingSurface,
	recordSurfaceViewed,
} from "#lib/reading/instrumentation.js";
import type { RenderFeed } from "#lib/schema/feed.js";
import { isMobile } from "#lib/stores/viewport.svelte.js";
import Button from "#lib/ui/Button.svelte";
import ScreenHeader from "#lib/ui/ScreenHeader.svelte";
import StateBlock from "#lib/ui/StateBlock.svelte";

interface PageData {
	initialFeeds: RenderFeed[];
	nextCursor: string | null;
}

const { data }: { data: PageData } = $props();

const firstFeed = $derived(data.initialFeeds[0]);

// A phone turned on its side is wide too, and must not lose the pile it was going through.
let wasNarrow = false;
const showsDeck = $derived.by(() => {
	wasNarrow ||= isMobile();
	return wasNarrow;
});

onMount(() => {
	recordSurfaceViewed(ReadingSurface.SWIPE);
});
</script>

<svelte:head>
	<title>Swipe - Alt</title>
	{#if firstFeed?.ogImageProxyUrl}
		<link rel="preload" as="image" href={firstFeed.ogImageProxyUrl} fetchpriority="high" />
	{/if}
</svelte:head>

{#if showsDeck}
	<SwipeFeedScreen
		initialFeeds={data.initialFeeds}
		initialNextCursor={data.nextCursor}
		mode="visual-preview"
	/>
{:else}
	<div class="a-page wide-note">
		<ScreenHeader title="Swipe" />
		<StateBlock state="empty" title="Swipe works on a phone." text="Read the same articles in Library, or make this window narrower.">
			{#snippet actions()}
				<Button variant="secondary" href="/feeds">Go to Library</Button>
			{/snippet}
		</StateBlock>
	</div>
{/if}

<style>
	@media (width >= 64rem) {
		.wide-note {
			padding: var(--space-2) var(--space-10) var(--space-10);
		}
	}
</style>
