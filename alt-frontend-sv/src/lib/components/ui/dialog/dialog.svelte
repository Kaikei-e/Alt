<script lang="ts">
import { Dialog as DialogPrimitive } from "bits-ui";
import { closeOnBack } from "#lib/panels/close-on-back.svelte.js";

let {
	open = $bindable(false),
	onOpenChange,
	...restProps
}: DialogPrimitive.RootProps = $props();

closeOnBack(
	() => open,
	() => {
		open = false;
		onOpenChange?.(false);
	},
);
</script>

<DialogPrimitive.Root bind:open {onOpenChange} {...restProps} />
