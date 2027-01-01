<script lang="ts">
import type { HTMLAnchorAttributes } from "svelte/elements";
import { formatCount, langOf } from "./format";

type Props = Omit<HTMLAnchorAttributes, "children" | "title" | "onclick"> & {
	title: string;
	/** The one line under the title: a reason if there is one, the source if not. */
	why?: string;
	source?: string;
	minutes?: number;
	/** Time left or a date. */
	side?: string;
	isRead?: boolean;
	/** The row whose content shows beside the list. */
	isOpen?: boolean;
	onclick?: (event: MouseEvent) => void;
};

const {
	title,
	why,
	source,
	minutes,
	side,
	isRead = false,
	isOpen = false,
	href,
	class: className,
	...rest
}: Props = $props();

const line = $derived(why || source);
</script>

<svelte:element
	this={href ? "a" : "button"}
	type={href ? undefined : "button"}
	{href}
	class={["a-row", isRead && "is-read", isOpen && "is-open", className]}
	aria-current={isOpen || undefined}
	{...rest}
>
	<span class="a-row__main">
		<span class="t-row" lang={langOf(title)}>{title}</span>
		{#if line}<span class="t-meta slate a-row__why" lang={langOf(line)}>{line}</span>{/if}
	</span>
	{#if minutes !== undefined || side || isRead}
		<span class="a-row__side">
			{#if minutes !== undefined}<span class="a-row__min">{formatCount(minutes)}<small>min</small></span>{/if}
			{#if side}<span class="t-meta slate">{side}</span>{/if}
			{#if isRead}<span class="sr-only">Read</span>{/if}
		</span>
	{/if}
</svelte:element>
