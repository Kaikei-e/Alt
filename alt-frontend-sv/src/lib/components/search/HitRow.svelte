<script lang="ts">
import type { HTMLAnchorAttributes } from "svelte/elements";
import { langOf } from "#lib/ui/format.js";
import { markWords } from "./mark-words";

type Props = Omit<HTMLAnchorAttributes, "children" | "title" | "onclick"> & {
	title: string;
	snippet?: string;
	/** The words searched, set in bold where the snippet holds them. */
	query: string;
	meta?: string;
	onclick?: (event: MouseEvent) => void;
};

const { title, snippet, query, meta, href, onclick, ...rest }: Props = $props();

// A result with nowhere to go is text, not a control that does nothing.
const tag = $derived(href ? "a" : onclick ? "button" : "div");
</script>

<svelte:element
	this={tag}
	type={tag === "button" ? "button" : undefined}
	{href}
	{onclick}
	class="a-row"
	{...rest}
>
	<span class="a-row__main hit">
		<span class="t-row" lang={langOf(title)}>{title}</span>
		{#if snippet}
			<span class="hit__snippet" lang={langOf(snippet)}>
				{#each markWords(snippet, query) as part}
					{#if part.hit}<b>{part.text}</b>{:else}{part.text}{/if}
				{/each}
			</span>
		{/if}
		{#if meta}<span class="t-meta slate hit__meta" lang={langOf(meta)}>{meta}</span>{/if}
	</span>
</svelte:element>

<style>
	/* Feed text holds unbroken addresses far wider than a phone. */
	.hit {
		min-width: 0;
		overflow-wrap: anywhere;
	}

	.hit__snippet {
		display: -webkit-box;
		-webkit-box-orient: vertical;
		-webkit-line-clamp: 3;
		line-clamp: 3;
		overflow: hidden;
		margin-top: var(--space-1);
		font-size: var(--text-ui);
		line-height: var(--text-ui--line-height);
	}

	.hit__snippet b {
		font-weight: 700;
	}

	.hit__meta {
		display: block;
		margin-top: var(--space-1);
	}
</style>
