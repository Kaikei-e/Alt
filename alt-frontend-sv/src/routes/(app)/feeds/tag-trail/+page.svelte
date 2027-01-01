<script lang="ts">
import TagTrailScreen from "#lib/components/mobile/tag-trail/TagTrailScreen.svelte";
import type { TagTrailTag } from "#lib/connect/index.js";

interface PageData {
	initialFeed?: {
		id: string;
		url: string;
		title?: string;
		description?: string;
		tags?: TagTrailTag[];
		latestArticleId?: string;
	} | null;
	error?: string;
}

const { data }: { data: PageData } = $props();
</script>

<svelte:head>
	<title>Tag Trail - Alt</title>
</svelte:head>

<TagTrailScreen initialFeed={data.initialFeed} initialError={data.error} />
