<script lang="ts">
import { langOf } from "./format";

interface Props {
	/** Words out of the article, never a summary. */
	text: string;
	/** What is being quoted, and when you read it. */
	source?: string;
}

const { text, source }: Props = $props();

const lang = $derived(langOf(text));
const bare = $derived(
	text
		.trim()
		.replace(/^「([^「」]*)」$/, "$1")
		.replace(/^[“"]([^“”"]*)[”"]$/, "$1"),
);
</script>

<div class="a-passage">
	{#if source}<p class="t-meta slate" lang={langOf(source)}>{source}</p>{/if}
	<blockquote class="t-passage" {lang}>{lang ? `「${bare}」` : `“${bare}”`}</blockquote>
</div>
