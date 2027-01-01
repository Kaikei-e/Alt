<script lang="ts">
import type { Snippet } from "svelte";
import type { HTMLAttributes } from "svelte/elements";

type Props = HTMLAttributes<HTMLElement> & {
	title: string;
	action?: Snippet;
	/** Takes the focus when what was focused inside is gone. */
	heading?: HTMLElement | null;
	children: Snippet;
};

let {
	title,
	action,
	heading = $bindable(null),
	children,
	class: className,
	...rest
}: Props = $props();

const id = $props.id();
</script>

<section class={["a-section", className]} aria-labelledby={id} {...rest}>
	<div class="a-section__head">
		<h2 bind:this={heading} class="t-section" {id} tabindex="-1">{title}</h2>
		{@render action?.()}
	</div>
	{@render children()}
</section>
