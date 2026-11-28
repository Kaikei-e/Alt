<script lang="ts">
import { onMount } from "svelte";
import { trackHomeActionClient } from "#lib/api/client/knowledge_home.js";

interface Props {
	articleId: string;
	onVisit?: (articleId: string) => void;
}

const { articleId, onVisit }: Props = $props();

onMount(() => {
	onVisit?.(articleId);
	void trackHomeActionClient(
		"open",
		`article:${articleId}`,
		JSON.stringify({ source: "article_page" }),
	);
});
</script>
