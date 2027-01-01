<script lang="ts">
import type { Snippet } from "svelte";
import { langOf } from "./format";

interface Props {
	title: string;
	/** Where it comes from and how long it takes. */
	source?: string;
	/** Why it is here: your note, or words out of the article. Never words a model made up. */
	children?: Snippet;
	actions?: Snippet;
	level?: 1 | 2;
	/** Sets it across a desktop screen, as Today does. */
	wide?: boolean;
}

const {
	title,
	source,
	children,
	actions,
	level = 2,
	wide = false,
}: Props = $props();

const lang = $derived(langOf(title));
const isLong = $derived([...title].length > (lang ? 24 : 60));
</script>

<article class="a-lead">
	{#if source}<p class="t-meta slate" lang={langOf(source)}>{source}</p>{/if}
	<svelte:element this={`h${level}`} class={isLong ? "t-title" : ["t-lead", wide && "t-lead--wide"]} {lang}>{title}</svelte:element>
	{#if children}<div class="a-reasons">{@render children()}</div>{/if}
	{#if actions}<div class="a-lead__acts">{@render actions()}</div>{/if}
</article>
