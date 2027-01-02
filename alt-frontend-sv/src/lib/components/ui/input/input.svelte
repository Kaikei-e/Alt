<script lang="ts">
import type { HTMLInputAttributes } from "svelte/elements";
import type { WithElementRef } from "#lib/utils.js";
import { cn } from "#lib/utils.js";

type InputProps = WithElementRef<HTMLInputAttributes>;

let {
	class: className,
	type = "text",
	ref = $bindable(null),
	value = $bindable(),
	...restProps
}: InputProps = $props();
</script>

<input
	bind:this={ref}
	bind:value={value}
	type={type}
	class={cn("a-input", className)}
	{...restProps}
/>

