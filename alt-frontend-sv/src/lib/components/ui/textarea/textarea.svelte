<script lang="ts">
import type { HTMLTextareaAttributes } from "svelte/elements";
import type { WithElementRef } from "#lib/utils.js";
import { cn } from "#lib/utils.js";

type TextareaProps = WithElementRef<HTMLTextareaAttributes>;

let {
	class: className,
	ref = $bindable(null),
	value = $bindable(),
	...restProps
}: TextareaProps = $props();
</script>

<textarea
	bind:this={ref}
	bind:value={value}
	class={cn("a-input", className)}
	{...restProps}
></textarea>
