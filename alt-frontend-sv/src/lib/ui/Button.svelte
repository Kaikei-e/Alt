<script lang="ts">
import type { Snippet } from "svelte";
import type {
	HTMLAnchorAttributes,
	HTMLButtonAttributes,
} from "svelte/elements";

type Props = Omit<
	HTMLButtonAttributes & HTMLAnchorAttributes,
	"children" | "onclick"
> & {
	onclick?: (event: MouseEvent) => void;
	/** One `primary` per screen. `danger` only answers a Confirm. */
	variant?: "primary" | "secondary" | "quiet" | "danger";
	busy?: boolean;
	busyLabel?: string;
	element?: HTMLElement | null;
	children: Snippet;
};

let {
	variant = "primary",
	busy = false,
	busyLabel,
	element = $bindable(null),
	href,
	type = "button",
	class: className,
	onclick,
	children,
	...rest
}: Props = $props();

const look = $derived([
	"a-btn",
	variant !== "primary" && `a-btn--${variant}`,
	className,
]);

// Staying enabled while it works keeps the focus where the reader left it.
function press(event: MouseEvent) {
	if (busy) {
		event.preventDefault();
		return;
	}
	onclick?.(event);
}
</script>

{#snippet label()}
	{#if busyLabel}
		<span class="a-btn__labels">
			<span style:visibility={busy ? "hidden" : undefined}>{@render children()}</span>
			<span style:visibility={busy ? undefined : "hidden"}>{busyLabel}</span>
		</span>
	{:else}
		{@render children()}
	{/if}
{/snippet}

{#if href !== undefined}
	<a
		bind:this={element}
		class={look}
		{href}
		aria-busy={busy || undefined}
		aria-disabled={busy || undefined}
		onclick={press}
		{...rest}
	>{@render label()}</a>
{:else}
	<button
		bind:this={element}
		class={look}
		{type}
		aria-busy={busy || undefined}
		aria-disabled={busy || undefined}
		onclick={press}
		{...rest}
	>{@render label()}</button>
{/if}
