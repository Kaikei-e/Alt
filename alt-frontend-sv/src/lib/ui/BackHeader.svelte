<script lang="ts">
import { ChevronLeft } from "@lucide/svelte";
import type { Snippet } from "svelte";
import type { HTMLAttributes } from "svelte/elements";

type Props = Omit<HTMLAttributes<HTMLElement>, "class"> & {
	/** Where it goes back to, in words. */
	label: string;
	href?: string;
	onback?: () => void;
	aside?: Snippet;
};

const { label, href, onback, aside, ...rest }: Props = $props();
</script>

<header class="a-back" {...rest}>
	{#if href}
		<a class="a-back__to" {href} onclick={onback}>
			<ChevronLeft size={20} strokeWidth={1.8} aria-hidden="true" />{label}
		</a>
	{:else}
		<button type="button" class="a-back__to" onclick={onback}>
			<ChevronLeft size={20} strokeWidth={1.8} aria-hidden="true" />{label}
		</button>
	{/if}
	{@render aside?.()}
</header>
