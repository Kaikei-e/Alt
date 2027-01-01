<script lang="ts">
import type { Snippet } from "svelte";

interface Props {
	/** The same word as the menu entry that leads here. */
	title: string;
	summary?: string;
	/** One way onward, in place of a summary. */
	action?: Snippet;
	/** For the screens that hold no reading matter: figures, settings, forms. */
	plain?: boolean;
}

const { title, summary, action, plain = false }: Props = $props();
</script>

<header class={["a-screen", plain && "a-screen--plain"]}>
	<h1 class="t-screen">{title}</h1>
	{#if summary}<p class="t-meta slate">{summary}</p>{/if}
	{@render action?.()}
</header>
