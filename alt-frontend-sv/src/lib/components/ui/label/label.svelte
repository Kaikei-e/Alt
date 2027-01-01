<script lang="ts">
import type { Snippet } from "svelte";
import type { HTMLLabelAttributes } from "svelte/elements";
import type { WithElementRef } from "#lib/utils.js";
import { cn } from "#lib/utils.js";

type LabelProps = WithElementRef<HTMLLabelAttributes> & {
	children?: Snippet;
};

let {
	class: className,
	ref = $bindable(null),
	children,
	...restProps
}: LabelProps = $props();
</script>

<label
	bind:this={ref}
	class={cn("t-section block", className)}
	{...restProps}
>
	{@render children?.()}
</label>

