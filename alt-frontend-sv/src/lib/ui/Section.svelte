<script lang="ts">
import type { Snippet } from "svelte";
import type { HTMLAttributes } from "svelte/elements";

type Props = HTMLAttributes<HTMLElement> & {
	title: string;
	action?: Snippet;
	children: Snippet;
};

const { title, action, children, class: className, ...rest }: Props = $props();

const id = $props.id();
</script>

<section class={["a-section", className]} aria-labelledby={id} {...rest}>
	<div class="a-section__head">
		<h2 class="t-section" {id}>{title}</h2>
		{@render action?.()}
	</div>
	{@render children()}
</section>
